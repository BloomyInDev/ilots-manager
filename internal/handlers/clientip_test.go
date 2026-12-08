package handlers

import (
	"net/http"
	"net/http/httptest"
	"net/netip"
	"testing"
)

func TestClientIP(t *testing.T) {
	trusted := []netip.Prefix{netip.MustParsePrefix("10.0.0.0/8")}
	var got string
	h := clientIP(trusted)(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) { got = r.RemoteAddr }))
	for _, c := range []struct{ peer, xff, want string }{
		{"10.0.0.2:5000", "203.0.113.7", "203.0.113.7:0"},
		{"10.0.0.2:5000", "198.51.100.1, 203.0.113.7, 10.0.0.9", "203.0.113.7:0"},
		{"10.0.0.2:5000", "10.0.0.5", "10.0.0.5:0"},
		{"10.0.0.2:5000", "", "10.0.0.2:5000"},
		{"10.0.0.2:5000", "not-an-ip", "10.0.0.2:5000"},
		{"203.0.113.9:5000", "1.2.3.4", "203.0.113.9:5000"},
	} {
		r := httptest.NewRequest(http.MethodGet, "/", nil)
		r.RemoteAddr = c.peer
		if c.xff != "" {
			r.Header.Set("X-Forwarded-For", c.xff)
		}
		h.ServeHTTP(httptest.NewRecorder(), r)
		if got != c.want {
			t.Errorf("%s via %q: %s, want %s", c.peer, c.xff, got, c.want)
		}
	}
}
