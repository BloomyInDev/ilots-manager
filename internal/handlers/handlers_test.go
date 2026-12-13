package handlers

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestFailLogsCanceledRequestsAtDebug(t *testing.T) {
	var logs bytes.Buffer
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logs, nil)))
	defer slog.SetDefault(prev)

	killed := errors.New("ap-export save: signal: killed: ")
	ctx, cancel := context.WithCancel(context.Background())
	r := httptest.NewRequestWithContext(ctx, http.MethodGet, "/rooms/x/tracker", nil)

	w := httptest.NewRecorder()
	fail(w, r, killed)
	if w.Code != http.StatusInternalServerError || !strings.Contains(logs.String(), "level=ERROR") {
		t.Errorf("live request: status %d, logs %q", w.Code, logs.String())
	}

	logs.Reset()
	cancel()
	fail(httptest.NewRecorder(), r, killed)
	if logs.Len() != 0 {
		t.Errorf("canceled request logged %q", logs.String())
	}
}
