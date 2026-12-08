package config

import (
	"slices"
	"testing"
)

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
		cfg := Load()
		if cfg.PortMin != c.min || cfg.PortMax != c.max {
			t.Errorf("%q: got %d-%d, want %d-%d", c.raw, cfg.PortMin, cfg.PortMax, c.min, c.max)
		}
	}
}

func TestDescribeHidesSecrets(t *testing.T) {
	t.Setenv("ILOTS_OIDC_CLIENT_SECRET", "hunter2")
	for _, v := range Describe() {
		if v.Value == "hunter2" {
			t.Fatalf("%s printed in clear", v.Name)
		}
	}
}

func TestAuthSources(t *testing.T) {
	cases := map[string][]string{
		"local":       {"local"},
		"oidc, local": {"oidc", "local"},
		"oidc,oidc":   {"oidc"},
		"local,ldap":  {"local"},
		"":            {"local"},
	}
	for raw, want := range cases {
		t.Setenv("ILOTS_AUTH", raw)
		if got := Load().Auth; !slices.Equal(got, want) {
			t.Errorf("%q: got %v, want %v", raw, got, want)
		}
	}
}
