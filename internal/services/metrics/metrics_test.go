package metrics

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/bloomyindev/ilots-manager/internal/services/modules"
)

func TestHandler(t *testing.T) {
	m := New(Sources{
		Rooms:   func() (int, error) { return 3, nil },
		Awake:   func() []string { return []string{"a", "b"} },
		Online:  func(id string) int { return map[string]int{"a": 2, "b": 1}[id] },
		Modules: func() []*modules.Module { return nil },
	})
	m.Recorded("ItemSend")
	h := m.Handler("s3cret")

	for _, auth := range []string{"", "Bearer wrong", "s3cret", "Bearer s3cret2"} {
		r := httptest.NewRequest(http.MethodGet, "/metrics", nil)
		if auth != "" {
			r.Header.Set("Authorization", auth)
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != http.StatusUnauthorized {
			t.Errorf("Authorization %q: status %d", auth, w.Code)
		}
	}

	r := httptest.NewRequest(http.MethodGet, "/metrics", nil)
	r.Header.Set("Authorization", "Bearer s3cret")
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	body, _ := io.ReadAll(w.Body)
	for _, want := range []string{"ilots_rooms 3\n", "ilots_rooms_awake 2\n", "ilots_players_online 3\n",
		`ilots_events_recorded_total{type="ItemSend"} 1`} {
		if !strings.Contains(string(body), want) {
			t.Errorf("metrics lack %q", want)
		}
	}
}
