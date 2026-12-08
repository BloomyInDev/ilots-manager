package config

import (
	"errors"
	"fmt"
	"log/slog"
	"net/netip"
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
	Log  Log
	// TrustedProxies may set X-Forwarded-For; from anyone else the header is ignored.
	TrustedProxies []netip.Prefix
	// PublicURL is the site's own address: OIDC redirects and links from the game entry points.
	PublicURL string
	// MetricsToken, when set, serves /metrics to requests bearing it; unset, there is no /metrics.
	MetricsToken string
	// SecureCookies marks cookies Secure. Browsers treat localhost as secure, so only plain HTTP
	// over a LAN address needs it off.
	SecureCookies bool
}

type Log struct {
	Level slog.Level
	// Format is "text" or "json".
	Format string
}

type Auth struct {
	// Type is the one login source: "local" (accounts made with the user CLI) or "oidc".
	Type       string
	SessionTTL time.Duration
	OIDC       OIDC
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
	// BounceTimeout bounds one transform_bounce call, which holds up the player's packets.
	BounceTimeout time.Duration
	// BounceFailure is "open" or "closed" by module ID, overriding what the module declares.
	BounceFailure map[string]string
}

type Rooms struct {
	// IdleShutdown is MultiServer's --auto_shutdown: a room with nobody connected sleeps after it.
	IdleShutdown time.Duration
	// StartTimeout bounds how long a wake waits for MultiServer to accept connections.
	StartTimeout time.Duration
	MaxUpload    int64
	// MaxPerUser caps the rooms a non-admin account owns; 0 means no cap.
	MaxPerUser int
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
	bounceFailure  map[string]string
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
			Settings      map[string]map[string]string `yaml:"settings"`
			BounceFailure map[string]string            `yaml:"bounce_failure"`
		} `yaml:"modules"`
	}
	if err := yaml.Unmarshal(data, &typed); err != nil {
		return nil, fmt.Errorf("config file %s: %w", path, err)
	}
	l.entrypoints = typed.Entrypoints
	l.moduleSettings = typed.Modules.Settings
	l.bounceFailure = typed.Modules.BounceFailure
	delete(root, "entrypoints")
	if mods, ok := root["modules"].(map[string]any); ok {
		delete(mods, "settings")
		delete(mods, "bounce_failure")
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
			MetricsToken:  l.secret("server.metrics_token"),
			Log: Log{
				Level:  logLevels[l.choice("server.log.level", "info", "debug", "warn", "error")],
				Format: l.choice("server.log.format", "text", "json"),
			},
		},
		Auth: Auth{
			Type:       l.choice("auth.type", "local", "oidc"),
			SessionTTL: l.duration("auth.session_ttl", 30*24*time.Hour),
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
			StartTimeout: l.duration("rooms.start_timeout", 30*time.Second),
			MaxUpload:    l.size("rooms.max_upload", 64<<20),
			MaxPerUser:   l.count("rooms.max_per_user", 0),
		},
		Modules: Modules{
			Timeout:          l.duration("modules.timeout", 5*time.Second),
			EnabledByDefault: l.list("modules.enabled_by_default"),
			Settings:         l.moduleSettings,
			BounceTimeout:    l.duration("modules.bounce_timeout", 250*time.Millisecond),
			BounceFailure:    l.bounceFailure,
		},
	}
	var err error
	if cfg.Server.TrustedProxies, err = parsePrefixes(l.list("server.trusted_proxies")); err != nil {
		return Config{}, fmt.Errorf("server.trusted_proxies: %w", err)
	}
	for id, settings := range l.moduleSettings {
		for k, v := range settings {
			l.notePlain("modules.settings."+id+"."+k, v, "file")
		}
	}
	for id, policy := range l.bounceFailure {
		if policy != "open" && policy != "closed" {
			return Config{}, fmt.Errorf("modules.bounce_failure.%s: %q is neither open nor closed", id, policy)
		}
		l.notePlain("modules.bounce_failure."+id, policy, "file")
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

var logLevels = map[string]slog.Level{"debug": slog.LevelDebug, "info": slog.LevelInfo, "warn": slog.LevelWarn,
	"error": slog.LevelError}

// size reads a byte count: a plain number, or one followed by KB, MB or GB (powers of 1024).
func (l *loader) size(key string, fallback int64) int64 {
	raw, src := l.raw(key, formatSize(fallback))
	n, err := parseSize(raw)
	if err != nil || n <= 0 {
		l.warn(key, raw, formatSize(fallback))
		n, src = fallback, "default"
	}
	l.note(key, formatSize(n), src)
	return n
}

var sizeUnits = []struct {
	suffix string
	shift  uint
}{{"GB", 30}, {"MB", 20}, {"KB", 10}, {"B", 0}}

func parseSize(raw string) (int64, error) {
	s := strings.ToUpper(strings.TrimSpace(raw))
	for _, u := range sizeUnits {
		if num, ok := strings.CutSuffix(s, u.suffix); ok {
			n, err := strconv.ParseInt(strings.TrimSpace(num), 10, 64)
			return n << u.shift, err
		}
	}
	return strconv.ParseInt(s, 10, 64)
}

func formatSize(n int64) string {
	for _, u := range sizeUnits {
		if n%(1<<u.shift) == 0 {
			return strconv.FormatInt(n>>u.shift, 10) + u.suffix
		}
	}
	return strconv.FormatInt(n, 10)
}

// count reads a number of things, never negative.
func (l *loader) count(key string, fallback int) int {
	raw, src := l.raw(key, strconv.Itoa(fallback))
	n, err := strconv.Atoi(raw)
	if err != nil || n < 0 {
		l.warn(key, raw, strconv.Itoa(fallback))
		n, src = fallback, "default"
	}
	l.note(key, strconv.Itoa(n), src)
	return n
}

// parsePrefixes takes IPs or CIDRs. A wrong entry fails startup: guessing would trust the wrong peer.
func parsePrefixes(items []string) ([]netip.Prefix, error) {
	var out []netip.Prefix
	for _, item := range items {
		if strings.Contains(item, "/") {
			p, err := netip.ParsePrefix(item)
			if err != nil {
				return nil, err
			}
			out = append(out, p.Masked())
			continue
		}
		ip, err := netip.ParseAddr(item)
		if err != nil {
			return nil, err
		}
		out = append(out, netip.PrefixFrom(ip, ip.BitLen()))
	}
	return out, nil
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
