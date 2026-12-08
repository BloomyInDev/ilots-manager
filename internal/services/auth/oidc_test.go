package auth

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"
	"time"

	"github.com/go-jose/go-jose/v4"

	"github.com/bloomyindev/ilots-manager/internal/config"
)

// fakeProvider is just enough of an OpenID Connect provider for the code flow with PKCE.
type fakeProvider struct {
	srv       *httptest.Server
	key       *rsa.PrivateKey
	sub, name string
	// groups is served by userinfo only, as Authelia does by default.
	groups []string
	// nonce and challenge are what the last authorize URL carried.
	nonce, challenge string
}

func newFakeProvider(t *testing.T) *fakeProvider {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	p := &fakeProvider{key: key, sub: "sub-1", name: "alice"}
	mux := http.NewServeMux()
	p.srv = httptest.NewServer(mux)
	t.Cleanup(p.srv.Close)
	mux.HandleFunc("/.well-known/openid-configuration", func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"issuer": p.srv.URL, "authorization_endpoint": p.srv.URL + "/authorize",
			"token_endpoint": p.srv.URL + "/token", "jwks_uri": p.srv.URL + "/jwks",
			"userinfo_endpoint":                     p.srv.URL + "/userinfo",
			"id_token_signing_alg_values_supported": []string{"RS256"},
		})
	})
	mux.HandleFunc("/jwks", func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(jose.JSONWebKeySet{Keys: []jose.JSONWebKey{
			{Key: &p.key.PublicKey, KeyID: "k", Algorithm: "RS256", Use: "sig"}}})
	})
	mux.HandleFunc("/userinfo", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer at" {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"sub": p.sub, "preferred_username": p.name, "groups": p.groups})
	})
	mux.HandleFunc("/token", func(w http.ResponseWriter, r *http.Request) {
		sum := sha256.Sum256([]byte(r.PostFormValue("code_verifier")))
		if base64.RawURLEncoding.EncodeToString(sum[:]) != p.challenge || r.PostFormValue("code") != "good" {
			http.Error(w, `{"error":"invalid_grant"}`, http.StatusBadRequest)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"access_token": "at", "token_type": "Bearer",
			"id_token": p.idToken(t)})
	})
	return p
}

func (p *fakeProvider) idToken(t *testing.T) string {
	signer, err := jose.NewSigner(jose.SigningKey{Algorithm: jose.RS256, Key: p.key},
		(&jose.SignerOptions{}).WithHeader("kid", "k"))
	if err != nil {
		t.Fatal(err)
	}
	payload, _ := json.Marshal(map[string]any{"iss": p.srv.URL, "aud": "ilots", "sub": p.sub,
		"exp": time.Now().Add(time.Hour).Unix(), "iat": time.Now().Unix(), "nonce": p.nonce})
	jws, err := signer.Sign(payload)
	if err != nil {
		t.Fatal(err)
	}
	out, err := jws.CompactSerialize()
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// login runs Redirect then Callback with the given code, as the browser would.
func (p *fakeProvider) login(t *testing.T, o *OIDC, code string) (string, error) {
	t.Helper()
	w := httptest.NewRecorder()
	o.Redirect(w, httptest.NewRequest(http.MethodGet, "/auth/oidc", nil))
	loc, err := url.Parse(w.Header().Get("Location"))
	if err != nil {
		t.Fatal(err)
	}
	q := loc.Query()
	p.nonce, p.challenge = q.Get("nonce"), q.Get("code_challenge")

	cb := httptest.NewRequest(http.MethodGet, CallbackPath+"?state="+url.QueryEscape(q.Get("state"))+"&code="+code, nil)
	for _, c := range w.Result().Cookies() {
		cb.AddCookie(c)
	}
	u, err := o.Callback(httptest.NewRecorder(), cb)
	return u.Username, err
}

func TestOIDCLogin(t *testing.T) {
	p := newFakeProvider(t)
	database := openDB(t)
	addUser(t, database, "alice", "pw", true)
	o, err := NewOIDC(context.Background(), config.OIDC{Issuer: p.srv.URL, ClientID: "ilots", ClientSecret: "s",
		PublicURL: "http://ilots.test"}, database, false)
	if err != nil {
		t.Fatal(err)
	}

	// The local "alice" exists: the provider's alice must get an account of her own, never that one.
	name, err := p.login(t, o, "good")
	if err != nil || name != "alice-2" {
		t.Fatalf("first login = %q, %v", name, err)
	}
	if name, err := p.login(t, o, "good"); err != nil || name != "alice-2" {
		t.Errorf("second login = %q, %v", name, err)
	}
	if u, _ := database.UserByName("alice-2"); u.Admin || u.OIDCSub != "sub-1" {
		t.Errorf("new account = %+v", u)
	}

	if _, err := p.login(t, o, "bad"); err == nil {
		t.Error("a refused code logged in")
	}

	// A callback without the cookie from Redirect is someone else's login.
	r := httptest.NewRequest(http.MethodGet, CallbackPath+"?state=x&code=good", nil)
	if _, err := o.Callback(httptest.NewRecorder(), r); err == nil {
		t.Error("a callback with no login in progress succeeded")
	}
}

func TestOIDCAdminGroup(t *testing.T) {
	p := newFakeProvider(t)
	database := openDB(t)
	o, err := NewOIDC(context.Background(), config.OIDC{Issuer: p.srv.URL, ClientID: "ilots", ClientSecret: "s",
		PublicURL: "http://ilots.test", AdminGroup: "ilots-admins"}, database, false)
	if err != nil {
		t.Fatal(err)
	}
	admin := func() bool {
		t.Helper()
		u, err := database.UserByName("alice")
		if err != nil {
			t.Fatal(err)
		}
		return u.Admin
	}

	p.groups = []string{"family", "ilots-admins"}
	if _, err := p.login(t, o, "good"); err != nil || !admin() {
		t.Fatalf("in the group: admin %v, err %v", admin(), err)
	}
	p.groups = []string{"family"}
	if _, err := p.login(t, o, "good"); err != nil || admin() {
		t.Errorf("left the group: admin %v, err %v", admin(), err)
	}
	p.groups = []string{"ilots-admins"}
	if _, err := p.login(t, o, "good"); err != nil || !admin() {
		t.Errorf("back in the group: admin %v, err %v", admin(), err)
	}
}

func TestOIDCWithoutAdminGroupKeepsTheCLIsChoice(t *testing.T) {
	p := newFakeProvider(t)
	p.groups = []string{"ilots-admins"}
	database := openDB(t)
	o, err := NewOIDC(context.Background(), config.OIDC{Issuer: p.srv.URL, ClientID: "ilots", ClientSecret: "s",
		PublicURL: "http://ilots.test"}, database, false)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.login(t, o, "good"); err != nil {
		t.Fatal(err)
	}
	if u, _ := database.UserByName("alice"); u.Admin {
		t.Fatal("a group made an admin with no ILOTS_OIDC_ADMIN_GROUP")
	}
	if err := database.SetAdmin("alice", true); err != nil {
		t.Fatal(err)
	}
	if _, err := p.login(t, o, "good"); err != nil {
		t.Fatal(err)
	}
	if u, _ := database.UserByName("alice"); !u.Admin {
		t.Error("a login undid the CLI's admin")
	}
}
