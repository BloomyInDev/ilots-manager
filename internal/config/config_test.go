package config

import (
	"os"
	"path/filepath"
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

func TestPortRange(t *testing.T) {
	cases := []struct {
		raw      string
		min, max int
	}{
		{"40000-40010", 40000, 40010},
		{"40010-40000", 38281, 38380},
		{"0-10", 38281, 38380},
		{"40000", 38281, 38380},
		{"a-b", 38281, 38380},
	}
	for _, c := range cases {
		t.Setenv("ILOTS_PORTS", c.raw)
		cfg := load(t)
		if cfg.PortMin != c.min || cfg.PortMax != c.max {
			t.Errorf("%q: got %d-%d, want %d-%d", c.raw, cfg.PortMin, cfg.PortMax, c.min, c.max)
		}
	}
}

func TestDescribeHidesSecrets(t *testing.T) {
	writeConfig(t, "oidc:\n  client_secret: from-file\n")
	t.Setenv("ILOTS_OIDC_CLIENT_SECRET", "hunter2")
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
		t.Setenv("ILOTS_AUTH", raw)
		if got := load(t).Auth; got != want {
			t.Errorf("%q: got %q, want %q", raw, got, want)
		}
	}
}

func TestFileThenEnvironment(t *testing.T) {
	writeConfig(t, `
addr: 127.0.0.1:9999
data: /srv/ilots
idle_shutdown: 30m
secure_cookies: false
ports: 40000-40009
oidc:
  issuer: https://auth.example
  client_id: ilots
`)
	t.Setenv("ILOTS_DATA", "/override")
	cfg := load(t)
	if cfg.Addr != "127.0.0.1:9999" || cfg.DataDir != "/override" || cfg.IdleShutdown.Minutes() != 30 ||
		cfg.SecureCookies || cfg.PortMin != 40000 || cfg.OIDC.Issuer != "https://auth.example" ||
		cfg.OIDC.ClientID != "ilots" || cfg.Python != "third_party/.venv/bin/python" {
		t.Errorf("cfg = %+v", cfg)
	}

	settings, err := Describe()
	if err != nil {
		t.Fatal(err)
	}
	sources := map[string]string{}
	for _, s := range settings {
		sources[s.Key] = s.Source
	}
	if sources["addr"] != "file" || sources["data"] != "env" || sources["python"] != "default" {
		t.Errorf("sources = %v", sources)
	}
}

func TestConfigFileErrors(t *testing.T) {
	t.Setenv("ILOTS_CONFIG", filepath.Join(t.TempDir(), "missing.yaml"))
	if _, err := Load(); err == nil {
		t.Error("a missing ILOTS_CONFIG file loaded")
	}
	writeConfig(t, "addr: [unclosed\n")
	if _, err := Load(); err == nil {
		t.Error("malformed YAML loaded")
	}
}
