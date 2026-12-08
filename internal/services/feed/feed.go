// Package feed turns a room's recorded events into readable lines, the way an Archipelago text
// client prints them.
package feed

import (
	"context"
	"encoding/json"
	"strconv"
	"time"

	"github.com/bloomyindev/ilots-manager/internal/db"
	"github.com/bloomyindev/ilots-manager/internal/models"
	"github.com/bloomyindev/ilots-manager/internal/services/tracker"
)

type Service struct {
	DB      *db.DB
	Tracker *tracker.Service
}

type Line struct {
	ID    int64
	Time  time.Time
	Type  string
	Parts []Part
}

// Part is a run of text; Class says what it names, for styling: player, item, location, entrance.
type Part struct {
	Text  string
	Class string
	// Slot is the player a player part names, or whose world an item or location belongs to.
	Slot int
}

// Lines returns the newest events after afterID, oldest first.
func (s *Service) Lines(ctx context.Context, roomID string, afterID int64, limit int) ([]Line, error) {
	events, err := s.DB.Events(roomID, afterID, limit)
	if err != nil || len(events) == 0 {
		return nil, err
	}
	names, err := s.Tracker.Names(ctx, roomID)
	if err != nil {
		return nil, err
	}
	lines := make([]Line, len(events))
	for i, ev := range events {
		lines[i] = render(ev, names)
	}
	return lines, nil
}

// Describe renders one event alone, for a module.
func (s *Service) Describe(ctx context.Context, ev models.Event) (Line, error) {
	names, err := s.Tracker.Names(ctx, ev.RoomID)
	if err != nil {
		return Line{}, err
	}
	return render(ev, names), nil
}

type names interface {
	Player(slot int) string
	Item(slot int, id int64) string
	Location(slot int, id int64) string
}

// jsonPart is one JSONMessagePart of a PrintJSON packet; see docs/network protocol.md upstream.
type jsonPart struct {
	Text   string `json:"text"`
	Type   string `json:"type"`
	Player int    `json:"player"`
	Flags  int    `json:"flags"`
}

// Item flags, from NetUtils.ItemClassification as sent on the wire.
const (
	flagProgression = 1
	flagUseful      = 2
	flagTrap        = 4
)

func render(ev models.Event, n names) Line {
	line := Line{ID: ev.ID, Time: ev.Time, Type: ev.Type}
	if ev.Type == "DeathLink" {
		var p struct {
			Data struct {
				Source string `json:"source"`
				Cause  string `json:"cause"`
			} `json:"data"`
		}
		_ = json.Unmarshal(ev.Payload, &p)
		if p.Data.Cause != "" {
			line.Parts = []Part{{Text: p.Data.Cause}}
		} else {
			line.Parts = []Part{{Text: p.Data.Source, Class: "player"}, {Text: " died"}}
		}
		return line
	}

	var p struct {
		Data []jsonPart `json:"data"`
	}
	_ = json.Unmarshal(ev.Payload, &p)
	for _, jp := range p.Data {
		line.Parts = append(line.Parts, part(jp, n))
	}
	return line
}

func part(jp jsonPart, n names) Part {
	id, err := strconv.ParseInt(jp.Text, 10, 64)
	switch {
	case jp.Type == "player_id" && err == nil:
		return Part{Text: n.Player(int(id)), Class: "player", Slot: int(id)}
	case jp.Type == "player_name":
		return Part{Text: jp.Text, Class: "player"}
	case jp.Type == "item_id" && err == nil:
		return Part{Text: n.Item(jp.Player, id), Class: itemClass(jp.Flags), Slot: jp.Player}
	case jp.Type == "item_name":
		return Part{Text: jp.Text, Class: itemClass(jp.Flags), Slot: jp.Player}
	case jp.Type == "location_id" && err == nil:
		return Part{Text: n.Location(jp.Player, id), Class: "location", Slot: jp.Player}
	case jp.Type == "location_name":
		return Part{Text: jp.Text, Class: "location", Slot: jp.Player}
	case jp.Type == "entrance_name":
		return Part{Text: jp.Text, Class: "entrance"}
	}
	return Part{Text: jp.Text}
}

func itemClass(flags int) string {
	switch {
	case flags&flagProgression != 0:
		return "item progression"
	case flags&flagTrap != 0:
		return "item trap"
	case flags&flagUseful != 0:
		return "item useful"
	}
	return "item"
}
