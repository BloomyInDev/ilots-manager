package templates

import (
	"context"
	"strings"
	"testing"

	"github.com/bloomyindev/ilots-manager/internal/services/feed"
)

func TestFeedLinesKeepSpacing(t *testing.T) {
	var b strings.Builder
	lines := []feed.Line{{ID: 3, Type: "ItemSend", Parts: []feed.Part{
		{Text: "Alice", Class: "player"}, {Text: " sent "}, {Text: "Sword", Class: "item progression"}}}}
	if err := FeedLines(lines).Render(context.Background(), &b); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(b.String(), `<span class="player">Alice</span><span class=""> sent </span><span class="item progression" data-tip="Progression">Sword</span>`) {
		t.Errorf("parts lost their spacing or classes:\n%s", b.String())
	}
}
