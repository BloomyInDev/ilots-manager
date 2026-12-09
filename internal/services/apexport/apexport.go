// Package apexport is the one place that runs tools/ap-export; the rest of the code sees these types.
package apexport

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"

	script "github.com/bloomyindev/ilots-manager/tools/ap-export"
)

type Slot struct {
	Slot         int    `json:"slot"`
	Name         string `json:"name"`
	Game         string `json:"game"`
	Type         string `json:"type"`
	GroupMembers []int  `json:"group_members"`
}

type Placement struct {
	Item     int64 `json:"item"`
	Receiver int   `json:"receiver"`
	Flags    int   `json:"flags"`
}

type GameNames struct {
	Items     map[string]int64 `json:"items"`
	Locations map[string]int64 `json:"locations"`
}

type Multidata struct {
	SeedName string `json:"seed_name"`
	// Version is the Archipelago that generated the seed.
	Version []int `json:"version"`
	// MinimumServer is the oldest MultiServer the seed runs on; ServerVersion is ours.
	MinimumServer []int  `json:"minimum_server_version"`
	ServerVersion []int  `json:"server_version"`
	Slots         []Slot `json:"slots"`
	// Locations is keyed by slot, then location id, both as strings: that is how JSON carries them.
	Locations map[string]map[string]Placement `json:"locations"`
	Games     map[string]GameNames            `json:"games"`
	// Precollected is each slot's starting inventory, item ids keyed by slot.
	Precollected map[string][]int64 `json:"precollected"`
}

// Save is a MultiServer save for team 0, every map keyed by slot as a string.
type Save struct {
	LocationChecks map[string][]int64 `json:"location_checks"`
	// ReceivedItems lists, in the order received: item, location, sending slot, flags.
	ReceivedItems map[string][][4]int64 `json:"received_items"`
	Hints         map[string][]Hint     `json:"hints"`
	ClientStatus  map[string]int        `json:"client_status"`
	// LastActivity is a Unix time in seconds.
	LastActivity map[string]float64 `json:"last_activity"`
	Aliases      map[string]string  `json:"aliases"`
}

type Hint struct {
	ReceivingPlayer int    `json:"receiving_player"`
	FindingPlayer   int    `json:"finding_player"`
	Location        int64  `json:"location"`
	Item            int64  `json:"item"`
	Found           bool   `json:"found"`
	Entrance        string `json:"entrance"`
	ItemFlags       int    `json:"item_flags"`
}

func (m Multidata) VersionString() string { return VersionString(m.Version) }

// TooNew: MultiServer would refuse to start on the seed.
func (m Multidata) TooNew() bool { return slices.Compare(m.MinimumServer, m.ServerVersion) > 0 }

func VersionString(v []int) string {
	parts := make([]string, len(v))
	for i, n := range v {
		parts[i] = fmt.Sprint(n)
	}
	return strings.Join(parts, ".")
}

type Exporter struct {
	Python      string
	Archipelago string
}

func (e Exporter) Multidata(ctx context.Context, file string) (Multidata, error) {
	var out Multidata
	err := e.run(ctx, &out, "multidata", file)
	return out, err
}

// Version is the Archipelago version the rooms run.
func (e Exporter) Version(ctx context.Context) ([]int, error) {
	var out struct {
		Version []int `json:"version"`
	}
	err := e.run(ctx, &out, "version")
	return out.Version, err
}

// ServerCommand is a ! command MultiServer answers in chat.
type ServerCommand struct {
	Name string `json:"name"`
	// Args reads like "<item_name> [filter_text]": <required>, [optional].
	Args string `json:"args"`
	Doc  string `json:"doc"`
}

// Commands are MultiServer's own chat commands, in the order its !help lists them.
func (e Exporter) Commands(ctx context.Context) ([]ServerCommand, error) {
	var out struct {
		Commands []ServerCommand `json:"commands"`
	}
	err := e.run(ctx, &out, "commands")
	return out.Commands, err
}

func (e Exporter) Save(ctx context.Context, file string) (Save, error) {
	var out Save
	err := e.run(ctx, &out, "save", file)
	return out, err
}

func (e Exporter) run(ctx context.Context, dest any, args ...string) error {
	archipelago, err := filepath.Abs(e.Archipelago)
	if err != nil {
		return err
	}
	// "-" reads the program from stdin, which is how the embedded script gets in.
	cmd := exec.CommandContext(ctx, e.Python, append([]string{"-W", "ignore", "-", "--archipelago", archipelago}, args...)...)
	cmd.Stdin = bytes.NewReader(script.Script)
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("ap-export %s: %w: %s", args[0], err, lastLine(stderr.String()))
	}
	if err := json.Unmarshal(stdout.Bytes(), dest); err != nil {
		return fmt.Errorf("ap-export %s: decode: %w", args[0], err)
	}
	return nil
}

func lastLine(s string) string {
	s = strings.TrimSpace(s)
	if i := strings.LastIndexByte(s, '\n'); i >= 0 {
		return s[i+1:]
	}
	return s
}
