package auth

import (
	"cmp"
	"context"
	"crypto/subtle"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"
	"golang.org/x/oauth2"

	"github.com/bloomyindev/ilots-manager/internal/config"
	"github.com/bloomyindev/ilots-manager/internal/db"
	"github.com/bloomyindev/ilots-manager/internal/models"
)

const (
	oidcCookie     = "oidc_login"
	oidcCookiePath = "/auth/oidc"
	CallbackPath   = "/auth/oidc/callback"
)

var ErrOIDCLogin = errors.New("OIDC login failed")

// OIDC logs users in through an OpenID Connect provider. A subject seen for the first time gets a
// new account; it is never matched to an existing account by name or email.
type OIDC struct {
	DB            *db.DB
	SecureCookies bool
	Label         string
	// AdminGroup, when set, decides admin at every login; otherwise the user CLI does.
	AdminGroup string

	provider *oidc.Provider
	verifier *oidc.IDTokenVerifier
	oauth    oauth2.Config
}

// NewOIDC fetches the provider's discovery document, so a wrong issuer fails at startup.
func NewOIDC(ctx context.Context, cfg config.OIDC, publicURL string, database *db.DB, secureCookies bool) (*OIDC, error) {
	if cfg.Issuer == "" || cfg.ClientID == "" {
		return nil, errors.New("ILOTS_AUTH is oidc but ILOTS_OIDC_ISSUER or ILOTS_OIDC_CLIENT_ID is empty")
	}
	provider, err := oidc.NewProvider(ctx, cfg.Issuer)
	if err != nil {
		return nil, fmt.Errorf("OIDC discovery: %w", err)
	}
	scopes := []string{oidc.ScopeOpenID, "profile", "email"}
	if cfg.AdminGroup != "" {
		scopes = append(scopes, "groups")
	}
	return &OIDC{
		DB: database, SecureCookies: secureCookies, Label: cfg.Label, AdminGroup: cfg.AdminGroup,
		provider: provider,
		verifier: provider.Verifier(&oidc.Config{ClientID: cfg.ClientID}),
		oauth: oauth2.Config{
			ClientID: cfg.ClientID, ClientSecret: cfg.ClientSecret, Endpoint: provider.Endpoint(),
			RedirectURL: publicURL + CallbackPath, Scopes: scopes,
		},
	}, nil
}

// Redirect sends the browser to the provider, keeping state, nonce and PKCE verifier in a cookie.
func (o *OIDC) Redirect(w http.ResponseWriter, r *http.Request) {
	var parts [3]string
	for i := range parts {
		var err error
		if parts[i], err = randomToken(); err != nil {
			http.Error(w, "internal error", http.StatusInternalServerError)
			return
		}
	}
	state, nonce, verifier := parts[0], parts[1], parts[2]
	http.SetCookie(w, &http.Cookie{Name: oidcCookie, Value: strings.Join(parts[:], "."), Path: oidcCookiePath,
		MaxAge: int((10 * time.Minute).Seconds()), HttpOnly: true, Secure: o.SecureCookies, SameSite: http.SameSiteLaxMode})
	http.Redirect(w, r, o.oauth.AuthCodeURL(state, oidc.Nonce(nonce), oauth2.S256ChallengeOption(verifier)),
		http.StatusFound)
}

type claims struct {
	Subject           string   `json:"sub"`
	PreferredUsername string   `json:"preferred_username"`
	Email             string   `json:"email"`
	Groups            []string `json:"groups"`
}

// Callback finishes the login the provider redirected back from and returns the account.
func (o *OIDC) Callback(w http.ResponseWriter, r *http.Request) (models.User, error) {
	c, err := r.Cookie(oidcCookie)
	http.SetCookie(w, &http.Cookie{Name: oidcCookie, Path: oidcCookiePath, MaxAge: -1, HttpOnly: true,
		Secure: o.SecureCookies, SameSite: http.SameSiteLaxMode})
	if err != nil {
		return models.User{}, fmt.Errorf("%w: no login in progress", ErrOIDCLogin)
	}
	parts := strings.Split(c.Value, ".")
	q := r.URL.Query()
	if len(parts) != 3 || subtle.ConstantTimeCompare([]byte(parts[0]), []byte(q.Get("state"))) != 1 {
		return models.User{}, fmt.Errorf("%w: state mismatch", ErrOIDCLogin)
	}
	if e := q.Get("error"); e != "" {
		return models.User{}, fmt.Errorf("%w: provider said %s", ErrOIDCLogin, e)
	}
	token, err := o.oauth.Exchange(r.Context(), q.Get("code"), oauth2.VerifierOption(parts[2]))
	if err != nil {
		return models.User{}, fmt.Errorf("%w: code exchange: %v", ErrOIDCLogin, err)
	}
	raw, _ := token.Extra("id_token").(string)
	idToken, err := o.verifier.Verify(r.Context(), raw)
	if err != nil {
		return models.User{}, fmt.Errorf("%w: id token: %v", ErrOIDCLogin, err)
	}
	if subtle.ConstantTimeCompare([]byte(idToken.Nonce), []byte(parts[1])) != 1 {
		return models.User{}, fmt.Errorf("%w: nonce mismatch", ErrOIDCLogin)
	}
	var cl claims
	if err := idToken.Claims(&cl); err != nil {
		return models.User{}, fmt.Errorf("%w: claims: %v", ErrOIDCLogin, err)
	}
	if err := o.userInfo(r.Context(), token, &cl); err != nil {
		return models.User{}, err
	}
	return o.account(cl)
}

// userInfo fills claims from the userinfo endpoint: Authelia, for one, leaves profile and groups
// out of the ID token by default.
func (o *OIDC) userInfo(ctx context.Context, token *oauth2.Token, cl *claims) error {
	if o.provider.UserInfoEndpoint() == "" {
		return nil
	}
	info, err := o.provider.UserInfo(ctx, oauth2.StaticTokenSource(token))
	if err != nil {
		return fmt.Errorf("%w: userinfo: %v", ErrOIDCLogin, err)
	}
	var more claims
	if err := info.Claims(&more); err != nil {
		return fmt.Errorf("%w: userinfo claims: %v", ErrOIDCLogin, err)
	}
	if more.Subject != cl.Subject {
		return fmt.Errorf("%w: userinfo is for another subject", ErrOIDCLogin)
	}
	cl.PreferredUsername = cmp.Or(cl.PreferredUsername, more.PreferredUsername)
	cl.Email = cmp.Or(cl.Email, more.Email)
	if cl.Groups == nil {
		cl.Groups = more.Groups
	}
	return nil
}

func (o *OIDC) account(cl claims) (models.User, error) {
	u, err := o.DB.UserByOIDCSub(cl.Subject)
	if err == nil {
		return o.syncAdmin(u, cl)
	}
	if !errors.Is(err, db.ErrNotFound) {
		return u, err
	}
	base := cl.PreferredUsername
	if base == "" {
		base, _, _ = strings.Cut(cl.Email, "@")
	}
	base = strings.TrimSpace(base)
	if base == "" {
		base = "user"
	}
	// A taken name gets a suffix: matching it to an account left from ILOTS_AUTH=local would let
	// the provider's users take it over.
	for i := 1; i <= 100; i++ {
		name := base
		if i > 1 {
			name += "-" + strconv.Itoa(i)
		}
		u, err = o.DB.CreateUser(models.User{Username: name, OIDCSub: cl.Subject, Admin: o.inAdminGroup(cl),
			CreatedAt: time.Now()})
		if !errors.Is(err, db.ErrUsernameTaken) {
			return u, err
		}
	}
	return models.User{}, fmt.Errorf("%w: no free username for %q", ErrOIDCLogin, base)
}

func (o *OIDC) inAdminGroup(cl claims) bool {
	return o.AdminGroup != "" && slices.Contains(cl.Groups, o.AdminGroup)
}

// syncAdmin follows the provider's groups, so leaving the group drops admin at the next login.
func (o *OIDC) syncAdmin(u models.User, cl claims) (models.User, error) {
	if o.AdminGroup == "" || u.Admin == o.inAdminGroup(cl) {
		return u, nil
	}
	u.Admin = !u.Admin
	return u, o.DB.SetAdmin(u.Username, u.Admin)
}
