package config

import "os"

// Config holds runtime configuration, sourced from ILOTS_* environment variables.
type Config struct {
	Addr    string
	DataDir string
}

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
	return Config{
		Addr:    l.env("ILOTS_ADDR", ":8080"),
		DataDir: l.env("ILOTS_DATA", "data"),
	}
}

func (l *loader) env(key, fallback string) string {
	v := os.Getenv(key)
	if v == "" {
		v = fallback
	}
	if l.record {
		l.vars = append(l.vars, Var{Name: key, Value: v})
	}
	return v
}
