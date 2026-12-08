package config

import (
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"go.yaml.in/yaml/v3"
)

// Config holds runtime configuration: defaults, then the YAML file, then ILOTS_* variables.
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

// Setting is one setting as `config print` shows it.
type Setting struct {
	Key    string
	Env    string
	Value  string
	Source string
}

const defaultFile = "ilots.yaml"

// Load reads the file named by ILOTS_CONFIG, or ./ilots.yaml when it exists, then the environment.
func Load() (Config, error) {
	l, err := newLoader(false)
	if err != nil {
		return Config{}, err
	}
	return l.load(), nil
}

// Describe lists every setting from the reads themselves, so `config print` cannot drift.
func Describe() ([]Setting, error) {
	l, err := newLoader(true)
	if err != nil {
		return nil, err
	}
	l.load()
	return l.settings, nil
}

type loader struct {
	record   bool
	settings []Setting
	// file holds the YAML's scalars by dotted key, such as "oidc.client_id".
	file map[string]string
	used map[string]bool
}

func newLoader(record bool) (*loader, error) {
	l := &loader{record: record, file: map[string]string{}, used: map[string]bool{}}
	path, explicit := os.LookupEnv("ILOTS_CONFIG")
	if !explicit {
		path = defaultFile
	}
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) && !explicit {
		return l, nil
	}
	if err != nil {
		return nil, fmt.Errorf("config file: %w", err)
	}
	var root map[string]any
	if err := yaml.Unmarshal(data, &root); err != nil {
		return nil, fmt.Errorf("config file %s: %w", path, err)
	}
	flatten("", root, l.file)
	return l, nil
}

func flatten(prefix string, m map[string]any, out map[string]string) {
	for k, v := range m {
		key := k
		if prefix != "" {
			key = prefix + "." + k
		}
		if sub, ok := v.(map[string]any); ok {
			flatten(key, sub, out)
			continue
		}
		if v != nil {
			out[key] = fmt.Sprint(v)
		}
	}
}

func (l *loader) load() Config {
	cfg := Config{
		Addr:    l.str("addr", "ILOTS_ADDR", ":8080"),
		DataDir: l.str("data", "ILOTS_DATA", "data"),
		Auth:    l.choice("auth", "ILOTS_AUTH", "local", "oidc"),
		OIDC: OIDC{
			Issuer:       l.str("oidc.issuer", "ILOTS_OIDC_ISSUER", ""),
			ClientID:     l.str("oidc.client_id", "ILOTS_OIDC_CLIENT_ID", ""),
			ClientSecret: l.secret("oidc.client_secret", "ILOTS_OIDC_CLIENT_SECRET"),
			Label:        l.str("oidc.label", "ILOTS_OIDC_LABEL", "Single sign-on"),
			PublicURL:    strings.TrimSuffix(l.str("oidc.public_url", "ILOTS_PUBLIC_URL", "http://localhost:8080"), "/"),
			AdminGroup:   l.str("oidc.admin_group", "ILOTS_OIDC_ADMIN_GROUP", ""),
		},
		PublicHost: l.str("public_host", "ILOTS_PUBLIC_HOST", "localhost"),
		BindHost:   l.str("bind_host", "ILOTS_BIND_HOST", "0.0.0.0"),
	}
	cfg.PortMin, cfg.PortMax = l.portRange("ports", "ILOTS_PORTS", 38281, 38380)
	cfg.IdleShutdown = l.duration("idle_shutdown", "ILOTS_IDLE_SHUTDOWN", 2*time.Hour)
	cfg.SecureCookies = l.boolean("secure_cookies", "ILOTS_SECURE_COOKIES", true)
	cfg.Archipelago = l.str("archipelago", "ILOTS_ARCHIPELAGO", "third_party/archipelago")
	cfg.Python = l.str("python", "ILOTS_PYTHON", "third_party/.venv/bin/python")
	cfg.Modules = l.str("modules", "ILOTS_MODULES", "modules")
	l.warnUnknown()
	return cfg
}

// raw resolves one setting: the environment wins over the file, which wins over the default.
func (l *loader) raw(key, env, fallback string) (string, string) {
	l.used[key] = true
	if v := os.Getenv(env); v != "" {
		return v, "env"
	}
	if v, ok := l.file[key]; ok {
		return v, "file"
	}
	return fallback, "default"
}

func (l *loader) str(key, env, fallback string) string {
	v, src := l.raw(key, env, fallback)
	l.note(key, env, v, src)
	return v
}

// choice reads one of allowed, the first being the default.
func (l *loader) choice(key, env string, allowed ...string) string {
	v, src := l.raw(key, env, allowed[0])
	if !slices.Contains(allowed, v) {
		l.warn(key, v, allowed[0])
		v, src = allowed[0], "default"
	}
	l.note(key, env, v, src)
	return v
}

func (l *loader) secret(key, env string) string {
	v, src := l.raw(key, env, "")
	shown := "(unset)"
	if v != "" {
		shown = "(set)"
	}
	l.note(key, env, shown, src)
	return v
}

func (l *loader) duration(key, env string, fallback time.Duration) time.Duration {
	raw, src := l.raw(key, env, fallback.String())
	d, err := time.ParseDuration(raw)
	if err != nil || d <= 0 {
		l.warn(key, raw, fallback.String())
		d, src = fallback, "default"
	}
	l.note(key, env, d.String(), src)
	return d
}

func (l *loader) boolean(key, env string, fallback bool) bool {
	raw, src := l.raw(key, env, strconv.FormatBool(fallback))
	v, err := strconv.ParseBool(raw)
	if err != nil {
		l.warn(key, raw, strconv.FormatBool(fallback))
		v, src = fallback, "default"
	}
	l.note(key, env, strconv.FormatBool(v), src)
	return v
}

func (l *loader) portRange(key, env string, fallbackMin, fallbackMax int) (int, int) {
	fallback := fmt.Sprintf("%d-%d", fallbackMin, fallbackMax)
	raw, src := l.raw(key, env, fallback)
	lo, hi, ok := strings.Cut(raw, "-")
	minPort, errMin := strconv.Atoi(strings.TrimSpace(lo))
	maxPort, errMax := strconv.Atoi(strings.TrimSpace(hi))
	if !ok || errMin != nil || errMax != nil || minPort < 1 || maxPort > 65535 || minPort > maxPort {
		l.warn(key, raw, fallback)
		minPort, maxPort, src = fallbackMin, fallbackMax, "default"
	}
	l.note(key, env, fmt.Sprintf("%d-%d", minPort, maxPort), src)
	return minPort, maxPort
}

func (l *loader) note(key, env, v, src string) {
	if l.record {
		l.settings = append(l.settings, Setting{Key: key, Env: env, Value: v, Source: src})
	}
}

func (l *loader) warn(key, raw, fallback string) {
	if !l.record {
		slog.Warn("malformed setting, using default", "setting", key, "value", raw, "default", fallback)
	}
}

// warnUnknown catches typos in the file, which would otherwise be ignored silently.
func (l *loader) warnUnknown() {
	if l.record {
		return
	}
	for key := range l.file {
		if !l.used[key] {
			slog.Warn("unknown setting in the config file", "setting", key)
		}
	}
}
