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
// Each section mirrors a top-level YAML key.
type Config struct {
	Server      Server
	Auth        Auth
	Paths       Paths
	Rooms       Rooms
	Modules     Modules
	Entrypoints []Entrypoint
}

type Server struct {
	Addr string
	// PublicURL is the site's own address: OIDC redirects and links from the game entry points.
	PublicURL string
	// SecureCookies marks cookies Secure. Browsers treat localhost as secure, so only plain HTTP
	// over a LAN address needs it off.
	SecureCookies bool
}

type Auth struct {
	// Type is the one login source: "local" (accounts made with the user CLI) or "oidc".
	Type string
	OIDC OIDC
}

// OIDC is a generic OpenID Connect provider such as Authelia.
type OIDC struct {
	Issuer       string
	ClientID     string
	ClientSecret string
	// Label names the provider on the login button.
	Label string
	// AdminGroup, when set, makes membership of that group the only way an OIDC account is admin.
	AdminGroup string
}

type Paths struct {
	Data string
	// Modules is the folder whose *.wasm files are loaded at startup.
	Modules     string
	Archipelago string
	Python      string
}

type Modules struct {
	// Timeout bounds one call into a module, so a looping one cannot stall its room's events.
	Timeout time.Duration
	// EnabledByDefault lists module IDs (file names without .wasm) turned on in new rooms.
	EnabledByDefault []string
	// Settings is each module's configuration by module ID, read in the module with pdk.GetConfig.
	Settings map[string]map[string]string
}

type Rooms struct {
	// IdleShutdown is MultiServer's --auto_shutdown: a room with nobody connected sleeps after it.
	IdleShutdown time.Duration
}

func (c Config) DBPath() string { return filepath.Join(c.Paths.Data, "ilots.db") }

func (c Config) RoomsDir() string { return filepath.Join(c.Paths.Data, "rooms") }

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
	return l.load()
}

// Describe lists every setting from the reads themselves, so `config print` cannot drift.
func Describe() ([]Setting, error) {
	l, err := newLoader(true)
	if err != nil {
		return nil, err
	}
	if _, err := l.load(); err != nil {
		return nil, err
	}
	return l.settings, nil
}

type loader struct {
	record   bool
	settings []Setting
	// file holds the YAML's scalars by dotted key, such as "auth.oidc.client_id".
	file           map[string]string
	used           map[string]bool
	entrypoints    []rawEntrypoint
	moduleSettings map[string]map[string]string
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
	// Lists of objects and free-form maps don't fit the scalar-per-key model: they are YAML only.
	var typed struct {
		Entrypoints []rawEntrypoint `yaml:"entrypoints"`
		Modules     struct {
			Settings map[string]map[string]string `yaml:"settings"`
		} `yaml:"modules"`
	}
	if err := yaml.Unmarshal(data, &typed); err != nil {
		return nil, fmt.Errorf("config file %s: %w", path, err)
	}
	l.entrypoints = typed.Entrypoints
	l.moduleSettings = typed.Modules.Settings
	delete(root, "entrypoints")
	if mods, ok := root["modules"].(map[string]any); ok {
		delete(mods, "settings")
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
		if list, ok := v.([]any); ok {
			items := make([]string, len(list))
			for i, item := range list {
				items[i] = fmt.Sprint(item)
			}
			out[key] = strings.Join(items, ",")
			continue
		}
		if v != nil {
			out[key] = fmt.Sprint(v)
		}
	}
}

func (l *loader) load() (Config, error) {
	cfg := Config{
		Server: Server{
			Addr:          l.str("server.addr", ":8080"),
			PublicURL:     strings.TrimSuffix(l.str("server.public_url", "http://localhost:8080"), "/"),
			SecureCookies: l.boolean("server.secure_cookies", true),
		},
		Auth: Auth{
			Type: l.choice("auth.type", "local", "oidc"),
			OIDC: OIDC{
				Issuer:       l.str("auth.oidc.issuer", ""),
				ClientID:     l.str("auth.oidc.client_id", ""),
				ClientSecret: l.secret("auth.oidc.client_secret"),
				Label:        l.str("auth.oidc.label", "Single sign-on"),
				AdminGroup:   l.str("auth.oidc.admin_group", ""),
			},
		},
		Paths: Paths{
			Data:        l.str("paths.data", "data"),
			Modules:     l.str("paths.modules", "modules"),
			Archipelago: l.str("paths.archipelago", "third_party/archipelago"),
			Python:      l.str("paths.python", "third_party/.venv/bin/python"),
		},
		Rooms: Rooms{
			IdleShutdown: l.duration("rooms.idle_shutdown", 2*time.Hour),
		},
		Modules: Modules{
			Timeout:          l.duration("modules.timeout", 5*time.Second),
			EnabledByDefault: l.list("modules.enabled_by_default"),
			Settings:         l.moduleSettings,
		},
	}
	for id, settings := range l.moduleSettings {
		for k, v := range settings {
			l.notePlain("modules.settings."+id+"."+k, v, "file")
		}
	}
	l.warnUnknown()
	eps, err := parseEntrypoints(l.entrypoints)
	if err != nil {
		return Config{}, fmt.Errorf("config file: %w", err)
	}
	cfg.Entrypoints = eps
	src := "file"
	if len(l.entrypoints) == 0 {
		src = "default"
	}
	for i, e := range eps {
		l.notePlain(fmt.Sprintf("entrypoints[%d]", i), e.describe(), src)
	}
	return cfg, nil
}

// EnvName is the variable overriding a YAML key: "auth.oidc.issuer" is ILOTS_AUTH_OIDC_ISSUER.
func EnvName(key string) string {
	return "ILOTS_" + strings.ToUpper(strings.ReplaceAll(key, ".", "_"))
}

// raw resolves one setting: the environment wins over the file, which wins over the default.
func (l *loader) raw(key, fallback string) (string, string) {
	l.used[key] = true
	if v := os.Getenv(EnvName(key)); v != "" {
		return v, "env"
	}
	if v, ok := l.file[key]; ok {
		return v, "file"
	}
	return fallback, "default"
}

func (l *loader) str(key, fallback string) string {
	v, src := l.raw(key, fallback)
	l.note(key, v, src)
	return v
}

// choice reads one of allowed, the first being the default.
func (l *loader) choice(key string, allowed ...string) string {
	v, src := l.raw(key, allowed[0])
	if !slices.Contains(allowed, v) {
		l.warn(key, v, allowed[0])
		v, src = allowed[0], "default"
	}
	l.note(key, v, src)
	return v
}

// list reads a YAML list, or a comma-separated variable.
func (l *loader) list(key string) []string {
	v, src := l.raw(key, "")
	var out []string
	for item := range strings.SplitSeq(v, ",") {
		if item = strings.TrimSpace(item); item != "" {
			out = append(out, item)
		}
	}
	l.note(key, strings.Join(out, ","), src)
	return out
}

func (l *loader) secret(key string) string {
	v, src := l.raw(key, "")
	shown := "(unset)"
	if v != "" {
		shown = "(set)"
	}
	l.note(key, shown, src)
	return v
}

func (l *loader) duration(key string, fallback time.Duration) time.Duration {
	raw, src := l.raw(key, fallback.String())
	d, err := time.ParseDuration(raw)
	if err != nil || d <= 0 {
		l.warn(key, raw, fallback.String())
		d, src = fallback, "default"
	}
	l.note(key, d.String(), src)
	return d
}

func (l *loader) boolean(key string, fallback bool) bool {
	raw, src := l.raw(key, strconv.FormatBool(fallback))
	v, err := strconv.ParseBool(raw)
	if err != nil {
		l.warn(key, raw, strconv.FormatBool(fallback))
		v, src = fallback, "default"
	}
	l.note(key, strconv.FormatBool(v), src)
	return v
}

func (l *loader) note(key, v, src string) {
	if l.record {
		l.settings = append(l.settings, Setting{Key: key, Env: EnvName(key), Value: v, Source: src})
	}
}

// notePlain records a YAML-only setting, which has no variable.
func (l *loader) notePlain(key, v, src string) {
	if l.record {
		l.settings = append(l.settings, Setting{Key: key, Value: v, Source: src})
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
	for _, key := range l.unknown() {
		slog.Warn("unknown setting in the config file", "setting", key)
	}
}

func (l *loader) unknown() []string {
	var out []string
	for key := range l.file {
		if !l.used[key] {
			out = append(out, key)
		}
	}
	return out
}
