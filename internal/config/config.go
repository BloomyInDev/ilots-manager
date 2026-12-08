package config

import (
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"
)

// Config holds runtime configuration, sourced from ILOTS_* environment variables.
type Config struct {
	Addr    string
	DataDir string
	// Auth is the one login source: "local" (accounts made with the user CLI) or "oidc".
	Auth string
	OIDC OIDC
	// PublicHost is what players type in their client; BindHost is what MultiServer listens on.
	PublicHost string
	BindHost   string
	PortMin    int
	PortMax    int
	// IdleShutdown is MultiServer's --auto_shutdown: a room with nobody connected sleeps after it.
	IdleShutdown time.Duration
	Archipelago  string
	Python       string
	// SecureCookies marks cookies Secure. Browsers treat localhost as secure, so only plain HTTP
	// over a LAN address needs it off.
	SecureCookies bool
	// Modules is the folder whose *.wasm files are loaded at startup.
	Modules string
}

// OIDC is a generic OpenID Connect provider such as Authelia.
type OIDC struct {
	Issuer       string
	ClientID     string
	ClientSecret string
	// Label names the provider on the login button.
	Label string
	// PublicURL is the site's own address, which the provider redirects back to.
	PublicURL string
	// AdminGroup, when set, makes membership of that group the only way an OIDC account is admin.
	AdminGroup string
}

func (c Config) DBPath() string { return filepath.Join(c.DataDir, "ilots.db") }

func (c Config) RoomsDir() string { return filepath.Join(c.DataDir, "rooms") }

// Var is one variable the binary reads, with what it resolved to.
type Var struct {
	Name  string
	Value string
}

func Load() Config {
	l := &loader{}
	return l.load()
}

// Describe lists every variable from the reads themselves, so `config print` cannot drift.
func Describe() []Var {
	l := &loader{record: true}
	l.load()
	return l.vars
}

type loader struct {
	record bool
	vars   []Var
}

func (l *loader) load() Config {
	minPort, maxPort := l.portRange("ILOTS_PORTS", 38281, 38380)
	return Config{
		Addr:    l.env("ILOTS_ADDR", ":8080"),
		DataDir: l.env("ILOTS_DATA", "data"),
		Auth:    l.choice("ILOTS_AUTH", "local", "oidc"),
		OIDC: OIDC{
			Issuer:       l.env("ILOTS_OIDC_ISSUER", ""),
			ClientID:     l.env("ILOTS_OIDC_CLIENT_ID", ""),
			ClientSecret: l.secret("ILOTS_OIDC_CLIENT_SECRET"),
			Label:        l.env("ILOTS_OIDC_LABEL", "Single sign-on"),
			PublicURL:    strings.TrimSuffix(l.env("ILOTS_PUBLIC_URL", "http://localhost:8080"), "/"),
			AdminGroup:   l.env("ILOTS_OIDC_ADMIN_GROUP", ""),
		},
		PublicHost:    l.env("ILOTS_PUBLIC_HOST", "localhost"),
		BindHost:      l.env("ILOTS_BIND_HOST", "0.0.0.0"),
		PortMin:       minPort,
		PortMax:       maxPort,
		IdleShutdown:  l.duration("ILOTS_IDLE_SHUTDOWN", 2*time.Hour),
		Archipelago:   l.env("ILOTS_ARCHIPELAGO", "third_party/archipelago"),
		Python:        l.env("ILOTS_PYTHON", "third_party/.venv/bin/python"),
		SecureCookies: l.boolean("ILOTS_SECURE_COOKIES", true),
		Modules:       l.env("ILOTS_MODULES", "modules"),
	}
}

func (l *loader) env(key, fallback string) string {
	v := os.Getenv(key)
	if v == "" {
		v = fallback
	}
	l.note(key, v)
	return v
}

// choice reads one of allowed, the first being the default.
func (l *loader) choice(key string, allowed ...string) string {
	raw := l.env(key, allowed[0])
	if !slices.Contains(allowed, raw) {
		l.warn(key, raw, allowed[0])
		return allowed[0]
	}
	return raw
}

func (l *loader) secret(key string) string {
	v := os.Getenv(key)
	shown := "(unset)"
	if v != "" {
		shown = "(set)"
	}
	l.note(key, shown)
	return v
}

func (l *loader) duration(key string, fallback time.Duration) time.Duration {
	raw := l.env(key, fallback.String())
	d, err := time.ParseDuration(raw)
	if err != nil || d <= 0 {
		l.warn(key, raw, fallback.String())
		return fallback
	}
	return d
}

func (l *loader) boolean(key string, fallback bool) bool {
	raw := l.env(key, strconv.FormatBool(fallback))
	v, err := strconv.ParseBool(raw)
	if err != nil {
		l.warn(key, raw, strconv.FormatBool(fallback))
		return fallback
	}
	return v
}

func (l *loader) portRange(key string, fallbackMin, fallbackMax int) (int, int) {
	fallback := fmt.Sprintf("%d-%d", fallbackMin, fallbackMax)
	raw := l.env(key, fallback)
	lo, hi, ok := strings.Cut(raw, "-")
	minPort, errMin := strconv.Atoi(lo)
	maxPort, errMax := strconv.Atoi(hi)
	if !ok || errMin != nil || errMax != nil || minPort < 1 || maxPort > 65535 || minPort > maxPort {
		l.warn(key, raw, fallback)
		return fallbackMin, fallbackMax
	}
	return minPort, maxPort
}

func (l *loader) note(key, v string) {
	if l.record {
		l.vars = append(l.vars, Var{Name: key, Value: v})
	}
}

func (l *loader) warn(key, raw, fallback string) {
	if !l.record {
		slog.Warn("malformed variable, using default", "var", key, "value", raw, "default", fallback)
	}
}
