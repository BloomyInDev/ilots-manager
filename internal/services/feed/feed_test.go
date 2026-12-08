package feed

import (
	"fmt"
	"strings"
	"testing"

	"github.com/bloomyindev/ilots-manager/internal/models"
)

type fakeNames struct{}

func (fakeNames) Player(slot int) string { return map[int]string{1: "Alice", 2: "Bob"}[slot] }
func (fakeNames) Item(slot int, id int64) string {
	return fmt.Sprintf("item %d for %d", id, slot)
}
func (fakeNames) Location(slot int, id int64) string {
	return fmt.Sprintf("location %d of %d", id, slot)
}

func text(l Line) string {
	var b strings.Builder
	for _, p := range l.Parts {
		b.WriteString(p.Text)
	}
	return b.String()
}

func TestRenderItemSend(t *testing.T) {
	payload := `{"cmd":"PrintJSON","type":"ItemSend","receiving":2,"data":[
		{"text":"1","type":"player_id"},{"text":" sent "},
		{"text":"80000","type":"item_id","player":2,"flags":1},{"text":" to "},
		{"text":"2","type":"player_id"},{"text":" ("},
		{"text":"81000","type":"location_id","player":1},{"text":")"}]}`
	l := render(models.Event{ID: 7, Type: "ItemSend", Payload: []byte(payload)}, fakeNames{})
	if got, want := text(l), "Alice sent item 80000 for 2 to Bob (location 81000 of 1)"; got != want {
		t.Errorf("text = %q, want %q", got, want)
	}
	if l.Parts[2].Class != "item progression" || l.Parts[0].Class != "player" || l.Parts[6].Class != "location" {
		t.Errorf("classes = %+v", l.Parts)
	}
	if l.Parts[0].Slot != 1 || l.Parts[2].Slot != 2 || l.Parts[6].Slot != 1 {
		t.Errorf("slots = %+v", l.Parts)
	}
}

func TestRenderDeathLink(t *testing.T) {
	withCause := `{"cmd":"Bounced","tags":["DeathLink"],"data":{"source":"Bob","cause":"Bob fell in a pit"}}`
	if got := text(render(models.Event{Type: "DeathLink", Payload: []byte(withCause)}, fakeNames{})); got != "Bob fell in a pit" {
		t.Errorf("with cause = %q", got)
	}
	bare := `{"cmd":"Bounced","tags":["DeathLink"],"data":{"source":"Bob"}}`
	if got := text(render(models.Event{Type: "DeathLink", Payload: []byte(bare)}, fakeNames{})); got != "Bob died" {
		t.Errorf("without cause = %q", got)
	}
}
