package config

import (
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func load(t *testing.T) Config {
	t.Helper()
	cfg, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	return cfg
}

// writeConfig points ILOTS_CONFIG at a fresh file with this content.
func writeConfig(t *testing.T, content string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "ilots.yaml")
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("ILOTS_CONFIG", path)
}

func TestDescribeHidesSecrets(t *testing.T) {
	writeConfig(t, "auth:\n  oidc:\n    client_secret: from-file\n")
	t.Setenv("ILOTS_AUTH_OIDC_CLIENT_SECRET", "hunter2")
	settings, err := Describe()
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range settings {
		if s.Value == "hunter2" || s.Value == "from-file" {
			t.Fatalf("%s printed in clear", s.Key)
		}
	}
}

func TestAuthSource(t *testing.T) {
	cases := map[string]string{"local": "local", "oidc": "oidc", "local,oidc": "local", "ldap": "local", "": "local"}
	for raw, want := range cases {
		t.Setenv("ILOTS_AUTH_TYPE", raw)
		if got := load(t).Auth.Type; got != want {
			t.Errorf("%q: got %q, want %q", raw, got, want)
		}
	}
}

func TestFileThenEnvironment(t *testing.T) {
	writeConfig(t, `
server:
  addr: 127.0.0.1:9999
  secure_cookies: false
  public_url: https://ilots.example/
auth:
  oidc:
    issuer: https://auth.example
    client_id: ilots
paths:
  data: /srv/ilots
rooms:
  idle_shutdown: 30m
`)
	t.Setenv("ILOTS_PATHS_DATA", "/override")
	cfg := load(t)
	if cfg.Server.Addr != "127.0.0.1:9999" || cfg.Paths.Data != "/override" || cfg.Rooms.IdleShutdown.Minutes() != 30 ||
		cfg.Server.SecureCookies || cfg.Server.PublicURL != "https://ilots.example" ||
		cfg.Auth.OIDC.Issuer != "https://auth.example" || cfg.Auth.OIDC.ClientID != "ilots" ||
		cfg.Paths.Python != "third_party/.venv/bin/python" {
		t.Errorf("cfg = %+v", cfg)
	}

	settings, err := Describe()
	if err != nil {
		t.Fatal(err)
	}
	sources, envs := map[string]string{}, map[string]string{}
	for _, s := range settings {
		sources[s.Key], envs[s.Key] = s.Source, s.Env
	}
	if sources["server.addr"] != "file" || sources["paths.data"] != "env" || sources["paths.python"] != "default" {
		t.Errorf("sources = %v", sources)
	}
	if envs["auth.oidc.client_id"] != "ILOTS_AUTH_OIDC_CLIENT_ID" || envs["entrypoints[0]"] != "" {
		t.Errorf("variables = %v", envs)
	}
}

func TestConfigFileErrors(t *testing.T) {
	t.Setenv("ILOTS_CONFIG", filepath.Join(t.TempDir(), "missing.yaml"))
	if _, err := Load(); err == nil {
		t.Error("a missing ILOTS_CONFIG file loaded")
	}
	writeConfig(t, "server: [unclosed\n")
	if _, err := Load(); err == nil {
		t.Error("malformed YAML loaded")
	}
}

func TestEntrypoints(t *testing.T) {
	writeConfig(t, `
entrypoints:
  - type: domain
    label: Some way in
    host: "{room}.ap.example.org"
    listen: 127.0.0.1:9000
    public_port: 443
    tls: true
  - type: port_pool
    label: Some way in
    name: vps
    public_host: vps.example.org
    ports: {from: 40000, to: 40003}
    public_ports: [50000, 50001, 50002, 50003]
  - type: port_pool
    label: Some way in
    name: spare
    public_host: vps.example.org
    ports: [41000, 41005]
    lease: permanent
    default: false
  - type: ip_pool
    label: Some way in
    name: v6
    ips: "2001:db8::100-2001:db8::103"
  - type: ip_pool
    label: Some way in
    name: v4
    ips: [192.0.2.8/30, 198.51.100.1]
`)
	eps := load(t).Entrypoints
	if len(eps) != 5 {
		t.Fatalf("entrypoints = %+v", eps)
	}
	if d := eps[0]; d.Name != "domain" || d.PublicPort != 443 || !d.TLS || d.Pool() {
		t.Errorf("domain = %+v", d)
	}
	if p := eps[1]; len(p.Ports) != 4 || p.Ports[3] != 40003 || p.ListenIP != "0.0.0.0" || p.Lease != LeaseWake ||
		p.PublicPorts[0] != 50000 || p.TLS {
		t.Errorf("vps = %+v", p)
	}
	if p := eps[2]; len(p.Ports) != 2 || p.Lease != LeasePermanent || p.Default || !eps[0].Default ||
		p.Label != "Some way in" {
		t.Errorf("spare = %+v", p)
	}
	if p := eps[3]; len(p.IPs) != 4 || p.Port != DefaultGamePort || p.Slots()[3] != "2001:db8::103" {
		t.Errorf("v6 = %+v", p)
	}
	if p := eps[4]; len(p.IPs) != 5 || p.IPs[4].String() != "198.51.100.1" {
		t.Errorf("v4 = %v", p.IPs)
	}
}

func TestDefaultEntrypoint(t *testing.T) {
	writeConfig(t, "server:\n  addr: :8080\n")
	eps := load(t).Entrypoints
	if len(eps) != 1 || eps[0].Type != PortPool || eps[0].Lease != LeasePermanent || eps[0].Ports[0] != 38281 ||
		eps[0].Label == "" {
		t.Errorf("default = %+v", eps)
	}
}

func TestBadEntrypoints(t *testing.T) {
	for name, yaml := range map[string]string{
		"no {room}":         "- {label: x, type: domain, host: ap.example.org, listen: ':9000'}",
		"no listen":         "- {label: x, type: domain, host: '{room}.ap.example.org'}",
		"unknown type":      "- {label: x, type: tunnel}",
		"duplicate name":    "- {label: x, type: ip_pool, ips: 10.0.0.1}\n  - {label: x, type: ip_pool, ips: 10.0.0.2}",
		"public_ports":      "- {label: x, type: port_pool, public_host: x, ports: [1, 2], public_ports: [3]}",
		"huge v6 prefix":    "- {label: x, type: ip_pool, ips: '2001:db8::/64'}",
		"bad lease":         "- {label: x, type: ip_pool, ips: 10.0.0.1, lease: forever}",
		"no label":          "- {type: ip_pool, ips: 10.0.0.1}",
		"blank label":       "- {label: ' ', type: ip_pool, ips: 10.0.0.1}",
		"port out of range": "- {label: x, type: port_pool, public_host: x, ports: [70000]}",
	} {
		writeConfig(t, "entrypoints:\n  "+yaml+"\n")
		if _, err := Load(); err == nil {
			t.Errorf("%s: loaded", name)
		}
	}
}

func TestExampleFileKeys(t *testing.T) {
	t.Setenv("ILOTS_CONFIG", "../../example.ilots.yaml")
	l, err := newLoader(true)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := l.load(); err != nil {
		t.Fatal(err)
	}
	if unknown := l.unknown(); len(unknown) > 0 {
		t.Errorf("example.ilots.yaml has keys the loader ignores: %v", unknown)
	}
}

func TestModules(t *testing.T) {
	writeConfig(t, `
modules:
  timeout: 2s
  enabled_by_default: [deathlink, tracker]
  settings:
    deathlink:
      threshold: 10
      message: "{player} died"
  bounce_timeout: 100ms
  bounce_failure:
    dlgroups: closed
`)
	m := load(t).Modules
	if m.Timeout.Seconds() != 2 || strings.Join(m.EnabledByDefault, " ") != "deathlink tracker" ||
		m.Settings["deathlink"]["threshold"] != "10" || m.Settings["deathlink"]["message"] != "{player} died" ||
		m.BounceTimeout.Milliseconds() != 100 || m.BounceFailure["dlgroups"] != "closed" {
		t.Errorf("modules = %+v", m)
	}
	writeConfig(t, "modules:\n  bounce_failure:\n    dlgroups: close\n")
	if _, err := Load(); err == nil {
		t.Error("a bounce_failure that is neither open nor closed loaded")
	}
	writeConfig(t, "")
	t.Setenv("ILOTS_MODULES_ENABLED_BY_DEFAULT", "a, b")
	if got := load(t).Modules.EnabledByDefault; strings.Join(got, " ") != "a b" {
		t.Errorf("from the variable: %v", got)
	}
}

func TestServerAndRoomLimits(t *testing.T) {
	writeConfig(t, `
server:
  log: {level: debug, format: json}
  trusted_proxies: [10.0.0.0/8, "2001:db8::1"]
auth:
  session_ttl: 168h
rooms:
  start_timeout: 1m
  max_upload: 256MB
  max_per_user: 3
`)
	cfg := load(t)
	if cfg.Server.Log.Level != slog.LevelDebug || cfg.Server.Log.Format != "json" || cfg.Auth.SessionTTL.Hours() != 168 ||
		cfg.Rooms.StartTimeout.Minutes() != 1 || cfg.Rooms.MaxUpload != 256<<20 || cfg.Rooms.MaxPerUser != 3 {
		t.Errorf("cfg = %+v", cfg)
	}
	if p := cfg.Server.TrustedProxies; len(p) != 2 || p[0].String() != "10.0.0.0/8" || p[1].String() != "2001:db8::1/128" {
		t.Errorf("trusted = %v", p)
	}

	t.Setenv("ILOTS_SERVER_TRUSTED_PROXIES", "10.0.0.0/33")
	if _, err := Load(); err == nil {
		t.Error("a bad trusted proxy loaded")
	}
}

func TestSizes(t *testing.T) {
	for raw, want := range map[string]int64{"64MB": 64 << 20, "1 gb": 1 << 30, "512KB": 512 << 10, "1000": 1000} {
		if got, err := parseSize(raw); err != nil || got != want {
			t.Errorf("%s: %d, %v", raw, got, err)
		}
	}
	if formatSize(64<<20) != "64MB" || formatSize(1000) != "1000B" {
		t.Error(formatSize(64<<20), formatSize(1000))
	}
}
