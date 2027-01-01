package proxy

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"
)

// pinger answers !ping, as a module declaring it would.
type pinger struct {
	mu    sync.Mutex
	slots []int
}

func (p *pinger) Command(_ string, slot int, text string) func(context.Context) []string {
	if !strings.HasPrefix(text, "!ping") {
		return nil
	}
	return func(context.Context) []string {
		p.mu.Lock()
		p.slots = append(p.slots, slot)
		p.mu.Unlock()
		return []string{"pong", "for " + strconv.Itoa(slot)}
	}
}

// fakeServer lets every client in as slot 2 and hands on each message it gets.
func fakeServer(t *testing.T) (int, <-chan string) {
	t.Helper()
	got := make(chan string, 16)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer func() { _ = c.CloseNow() }()
		for {
			_, msg, err := c.Read(r.Context())
			if err != nil {
				return
			}
			got <- string(msg)
			if strings.Contains(string(msg), `"Connect"`) {
				_ = c.Write(r.Context(), websocket.MessageText, []byte(`[{"cmd":"Connected","slot":2}]`))
			}
		}
	}))
	t.Cleanup(srv.Close)
	u, _ := url.Parse(srv.URL)
	port, _ := strconv.Atoi(u.Port())
	return port, got
}

func TestRelayCommands(t *testing.T) {
	port, upstream := fakeServer(t)
	cmds := &pinger{}
	p := &Proxy{Commands: cmds}
	front := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p.relay(w, r, "abc", port)
	}))
	t.Cleanup(front.Close)

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	c, _, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(front.URL, "http"), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = c.CloseNow() }()
	send := func(msg string) {
		t.Helper()
		if err := c.Write(ctx, websocket.MessageText, []byte(msg)); err != nil {
			t.Fatal(err)
		}
	}
	next := func() string {
		t.Helper()
		select {
		case msg := <-upstream:
			return msg
		case <-ctx.Done():
			t.Fatal("the server got nothing")
			return ""
		}
	}

	// Before Connected nobody is known to answer for, and the server ignores a Say anyway.
	early := `[{"cmd":"Connect","name":"Bob"},{"cmd":"Say","text":"!ping early"}]`
	send(early)
	if got := next(); got != early {
		t.Errorf("before Connected the server got %s", got)
	}
	if _, msg, err := c.Read(ctx); err != nil || !strings.Contains(string(msg), "Connected") {
		t.Fatalf("no Connected: %s %v", msg, err)
	}

	send(`[{"cmd":"Say","text":"!ping x"},{"cmd":"Say","text":"hello"},{"cmd":"Sync"}]`)
	if got := next(); got != `[{"cmd":"Say","text":"hello"},{"cmd":"Sync"}]` {
		t.Errorf("the server got %s", got)
	}
	_, msg, err := c.Read(ctx)
	if err != nil {
		t.Fatal(err)
	}
	want := `[{"cmd":"PrintJSON","type":"CommandResult","data":[{"text":"pong"}]},` +
		`{"cmd":"PrintJSON","type":"CommandResult","data":[{"text":"for 2"}]}]`
	if string(msg) != want {
		t.Errorf("the client got %s", msg)
	}

	send(`[{"cmd":"Say","text":"!ping"}]`)
	send(`[{"cmd":"Say","text":"!players"}]`)
	if got := next(); got != `[{"cmd":"Say","text":"!players"}]` {
		t.Errorf("a lone command reached the server, or the next Say did not: %s", got)
	}
	if _, msg, err := c.Read(ctx); err != nil || !strings.Contains(string(msg), "pong") {
		t.Fatalf("no answer to the lone command: %s %v", msg, err)
	}
	cmds.mu.Lock()
	defer cmds.mu.Unlock()
	if len(cmds.slots) != 2 || cmds.slots[0] != 2 {
		t.Errorf("commands ran for slots %v", cmds.slots)
	}
}

func TestRelayCountsClients(t *testing.T) {
	port, _ := fakeServer(t)
	counts := make(chan int, 4)
	p := &Proxy{}
	p.Changed = func(id string) { counts <- p.Clients(id) }
	front := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p.relay(w, r, "abc", port)
	}))
	t.Cleanup(front.Close)

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	want := func(n int) {
		t.Helper()
		select {
		case got := <-counts:
			if got != n {
				t.Errorf("%d clients, want %d", got, n)
			}
		case <-ctx.Done():
			t.Fatalf("the count never became %d", n)
		}
	}
	c, _, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(front.URL, "http"), nil)
	if err != nil {
		t.Fatal(err)
	}
	want(1)
	// A client that vanishes without a close frame has to be uncounted too.
	_ = c.CloseNow()
	want(0)
}
