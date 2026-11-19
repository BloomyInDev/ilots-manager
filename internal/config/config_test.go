package config

import "testing"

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
	t.Setenv("ILOTS_ADMIN_PASSWORD", "hunter2")
	for _, v := range Describe() {
		if v.Value == "hunter2" {
			t.Fatalf("%s printed in clear", v.Name)
		}
	}
}
