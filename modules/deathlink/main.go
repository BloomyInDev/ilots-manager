// The deathlink counter: counts each player's deaths in a room and announces them in the chat.
package main

import (
	"cmp"
	"encoding/json"
	"fmt"
	"html"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/extism/go-pdk"
)

//go:wasmimport extism:host/user kv_get
func kvGet(key uint64) uint64

//go:wasmimport extism:host/user kv_set
func kvSet(key, value uint64)

// historySize caps the stored deaths; the counts keep growing past it.
const historySize = 500

type death struct {
	Time   int64  `json:"ts"`
	Source string `json:"source"`
	Cause  string `json:"cause"`
}

type state struct {
	Counts  map[string]int `json:"counts"`
	History []death        `json:"history"`
}

func load() state {
	st := state{Counts: map[string]int{}}
	key := pdk.AllocateString("state")
	defer key.Free()
	if off := kvGet(key.Offset()); off != 0 {
		mem := pdk.FindMemory(off)
		_ = json.Unmarshal(mem.ReadBytes(), &st)
		mem.Free()
	}
	if st.Counts == nil {
		st.Counts = map[string]int{}
	}
	return st
}

func save(st state) {
	data, _ := json.Marshal(st)
	key, value := pdk.AllocateString("state"), pdk.AllocateBytes(data)
	kvSet(key.Offset(), value.Offset())
	key.Free()
	value.Free()
}

type room struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Base string `json:"base"`
}

//go:wasmexport manifest
func manifest() int32 {
	_ = pdk.OutputJSON(map[string]any{"name": "Deathlink counter", "version": "1.0.0",
		"events": []string{"DeathLink"}, "panel": true, "routes": true})
	return 0
}

type eventInput struct {
	Room   room `json:"room"`
	Replay bool `json:"replay"`
	Event  struct {
		Time    int64           `json:"ts"`
		Payload json.RawMessage `json:"payload"`
	} `json:"event"`
}

//go:wasmexport on_event
func onEvent() int32 {
	var in eventInput
	if err := pdk.InputJSON(&in); err != nil {
		pdk.SetError(err)
		return 1
	}
	var p struct {
		Data struct {
			Source string `json:"source"`
			Cause  string `json:"cause"`
		} `json:"data"`
	}
	_ = json.Unmarshal(in.Event.Payload, &p)
	source := cmp.Or(p.Data.Source, "Someone")

	st := load()
	st.Counts[source]++
	st.History = append(st.History, death{Time: in.Event.Time, Source: source, Cause: p.Data.Cause})
	if n := len(st.History); n > historySize {
		st.History = st.History[n-historySize:]
	}
	save(st)

	actions := []map[string]string{}
	if !in.Replay {
		total := 0
		for _, n := range st.Counts {
			total += n
		}
		actions = append(actions, map[string]string{"type": "say",
			"text": fmt.Sprintf("%s's %s death (%d in this room)", source, ordinal(st.Counts[source]), total)})
	}
	_ = pdk.OutputJSON(actions)
	return 0
}

func ordinal(n int) string {
	suffix := "th"
	if n%100 < 11 || n%100 > 13 {
		switch n % 10 {
		case 1:
			suffix = "st"
		case 2:
			suffix = "nd"
		case 3:
			suffix = "rd"
		}
	}
	return strconv.Itoa(n) + suffix
}

type count struct {
	Player string
	Deaths int
}

func ranking(st state) []count {
	out := make([]count, 0, len(st.Counts))
	for p, n := range st.Counts {
		out = append(out, count{p, n})
	}
	slices.SortFunc(out, func(a, b count) int {
		return cmp.Or(cmp.Compare(b.Deaths, a.Deaths), cmp.Compare(a.Player, b.Player))
	})
	return out
}

func countsTable(st state) string {
	var b strings.Builder
	b.WriteString(`<table><thead><tr><th>Player</th><th class="center">Deaths</th></tr></thead><tbody>`)
	for _, c := range ranking(st) {
		fmt.Fprintf(&b, `<tr><td>%s</td><td class="center">%d</td></tr>`, html.EscapeString(c.Player), c.Deaths)
	}
	b.WriteString(`</tbody></table>`)
	return b.String()
}

//go:wasmexport panel
func panel() int32 {
	var in struct {
		Room room `json:"room"`
	}
	if err := pdk.InputJSON(&in); err != nil {
		pdk.SetError(err)
		return 1
	}
	st := load()
	if len(st.Counts) == 0 {
		pdk.OutputString(`<p class="muted">Nobody has died yet.</p>`)
		return 0
	}
	pdk.OutputString(countsTable(st) +
		fmt.Sprintf(`<p><a href="%s/">Every death</a></p>`, html.EscapeString(in.Room.Base)))
	return 0
}

//go:wasmexport handle_route
func handleRoute() int32 {
	var in struct {
		Path string `json:"path"`
	}
	if err := pdk.InputJSON(&in); err != nil {
		pdk.SetError(err)
		return 1
	}
	if in.Path != "/" {
		_ = pdk.OutputJSON(map[string]any{"status": 404, "html": `<p>No such page.</p>`})
		return 0
	}
	st := load()
	var b strings.Builder
	b.WriteString(`<h2>Deaths per player</h2>`)
	if len(st.Counts) == 0 {
		b.WriteString(`<p class="muted">Nobody has died yet.</p>`)
	} else {
		b.WriteString(countsTable(st))
		b.WriteString(`<h2>Every death</h2><table><thead><tr><th>When</th><th>Player</th><th>Cause</th></tr></thead><tbody>`)
		for i := len(st.History) - 1; i >= 0; i-- {
			d := st.History[i]
			when := time.UnixMilli(d.Time).UTC()
			fmt.Fprintf(&b, `<tr><td><time datetime="%s">%s</time></td><td>%s</td><td>%s</td></tr>`,
				when.Format(time.RFC3339), when.Format("Jan 2 15:04 UTC"),
				html.EscapeString(d.Source), html.EscapeString(d.Cause))
		}
		b.WriteString(`</tbody></table>`)
	}
	_ = pdk.OutputJSON(map[string]any{"status": 200, "html": b.String()})
	return 0
}

func main() {}
