package proxy

import (
	"context"
	"net"
	"net/http"
	"net/netip"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/coder/websocket"

	"github.com/bloomyindev/ilots-manager/internal/config"
	"github.com/bloomyindev/ilots-manager/internal/db"
	"github.com/bloomyindev/ilots-manager/internal/models"
	"github.com/bloomyindev/ilots-manager/internal/services/entrypoints"
	"github.com/bloomyindev/ilots-manager/internal/services/runner"
)

// fakeRooms keeps one real room, run by the repo's MultiServer.
type fakeRooms struct {
	room  models.Room
	run   *runner.Runner
	eps   *entrypoints.Service
	seed  string
	wakes atomic.Int32
}

func (f *fakeRooms) Room(id string) (models.Room, []models.Slot, error) {
	if id != f.room.ID {
		return models.Room{}, nil, db.ErrNotFound
	}
	return f.room, nil, nil
}

func (f *fakeRooms) Wake(ctx context.Context, room models.Room) (int, error) {
	f.wakes.Add(1)
	port, err := f.run.Ensure(ctx, runner.Room{ID: room.ID, Password: "pw", ServerPassword: "admin", Seed: f.seed,
		LogFile: filepath.Join(filepath.Dir(f.seed), "server.log")})
	if err != nil {
		return 0, err
	}
	return port, f.eps.Acquire(room.ID)
}

func (f *fakeRooms) WakeAsync(room models.Room) {
	go func() { _, _ = f.Wake(context.Background(), room) }()
}

func (f *fakeRooms) Ready(id string) bool { return f.run.Ready(id) }

func freePort(t *testing.T) int {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	return l.Addr().(*net.TCPAddr).Port
}

func TestProxy(t *testing.T) {
	python := "../../../third_party/.venv/bin/python"
	if _, err := os.Stat(python); err != nil {
		t.Skip("no Archipelago venv; run make archipelago")
	}
	dir := t.TempDir()
	data, err := os.ReadFile("../apexport/testdata/checksfinder-2p.zip")
	if err != nil {
		t.Fatal(err)
	}
	seed := filepath.Join(dir, "seed.zip")
	if err := os.WriteFile(seed, data, 0o600); err != nil {
		t.Fatal(err)
	}
	database, err := db.Open(filepath.Join(dir, "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = database.Close() })
	room := models.Room{ID: "abcd2345", Name: "Test", ServerPassword: "admin", CreatedAt: time.Now()}
	if err := database.CreateRoom(room, nil); err != nil {
		t.Fatal(err)
	}

	domainPort, poolPort, ipPort := freePort(t), freePort(t), freePort(t)
	eps := &entrypoints.Service{DB: database, List: []config.Entrypoint{
		{Type: config.Domain, Name: "domain", Label: "Domain", Default: true, Host: "{room}.ap.test", Listen: "127.0.0.1:" + strconv.Itoa(domainPort),
			PublicPort: 443},
		{Type: config.PortPool, Name: "vps", Label: "VPS", Default: true, ListenIP: "127.0.0.1", PublicHost: "vps.test", Ports: []int{poolPort},
			Lease: config.LeaseWake},
		{Type: config.IPPool, Name: "ips", Label: "IPs", Default: true, IPs: []netip.Addr{netip.MustParseAddr("127.0.0.2")}, Port: ipPort,
			Lease: config.LeasePermanent},
	}}
	run := &runner.Runner{Python: python, Archipelago: "../../../third_party/archipelago", IdleShutdown: time.Hour,
		ReadyTimeout: 30 * time.Second, OnExit: func(id string, _ bool) { _ = eps.Release(id) }}
	t.Cleanup(func() { run.StopAll(10 * time.Second) })
	rooms := &fakeRooms{room: room, run: run, eps: eps, seed: seed}
	p := &Proxy{Rooms: rooms, Entrypoints: eps, PublicURL: "https://ilots.test", WakeTimeout: 30 * time.Second}
	if err := p.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { p.Close(context.Background()) })

	// connect dials like a game client and expects MultiServer's greeting.
	connect := func(addr, host string) error {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		c, _, err := websocket.Dial(ctx, "ws://"+addr, &websocket.DialOptions{Host: host})
		if err != nil {
			return err
		}
		defer func() { _ = c.CloseNow() }()
		c.SetReadLimit(1 << 20)
		_, msg, err := c.Read(ctx)
		if err != nil {
			return err
		}
		if !strings.Contains(string(msg), "RoomInfo") {
			t.Errorf("first message from %s: %.100s", addr, msg)
		}
		return nil
	}
	domainAddr := "127.0.0.1:" + strconv.Itoa(domainPort)
	poolAddr := "127.0.0.1:" + strconv.Itoa(poolPort)
	ipAddr := "127.0.0.2:" + strconv.Itoa(ipPort)

	// No room ever held the pool's port yet, so it leads nowhere until a wake.
	if err := connect(poolAddr, ""); err == nil {
		t.Error("pool port reached a room before any lease")
	}

	// The domain turns a client away from a sleeping room, starting it meanwhile.
	turnedAway(t, domainAddr, "abcd2345.ap.test:443")
	for deadline := time.Now().Add(30 * time.Second); !run.Ready(room.ID); time.Sleep(100 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("turning a client away did not start the room")
		}
	}
	if err := connect(domainAddr, "abcd2345.ap.test:443"); err != nil {
		t.Fatalf("domain: %v", err)
	}
	if err := connect(poolAddr, ""); err != nil {
		t.Fatalf("pool: %v", err)
	}
	if err := connect(ipAddr, ""); err != nil {
		t.Fatalf("ip pool: %v", err)
	}
	if err := connect(domainAddr, "zzzz2345.ap.test"); err == nil {
		t.Error("unknown room reached")
	}

	// A sleeping room wakes on connect, through the port it held last.
	run.Stop(room.ID, 10*time.Second)
	wakes := rooms.wakes.Load()
	if err := connect(poolAddr, ""); err != nil {
		t.Fatalf("pool after sleep: %v", err)
	}
	if rooms.wakes.Load() != wakes+1 || !run.Running(room.ID) {
		t.Error("connecting did not wake the room")
	}

	addrs, err := eps.Addresses(room.ID)
	var vals []string
	for _, a := range addrs {
		vals = append(vals, a.Value)
	}
	if got, want := strings.Join(vals, " "), "abcd2345.ap.test:443 vps.test:"+strconv.Itoa(poolPort)+" "+ipAddr; err != nil ||
		got != want {
		t.Errorf("addresses = %q, want %q (err %v)", got, want, err)
	}

	// A room that turned an entry point off is not there anymore.
	if err := eps.Set(room.ID, "domain", false, true); err != nil {
		t.Fatal(err)
	}
	if err := connect(domainAddr, "abcd2345.ap.test:443"); err == nil {
		t.Error("domain reached the room after it turned the domain off")
	}

	// A browser opening the game address lands on the room page.
	client := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	resp, err := client.Get("http://" + poolAddr)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if loc := resp.Header.Get("Location"); resp.StatusCode != http.StatusFound || loc != "https://ilots.test/rooms/abcd2345" {
		t.Errorf("browser: %d %s", resp.StatusCode, loc)
	}
}

func turnedAway(t *testing.T, addr, host string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	c, _, err := websocket.Dial(ctx, "ws://"+addr, &websocket.DialOptions{Host: host})
	if err != nil {
		t.Fatalf("turned away: %v", err)
	}
	defer func() { _ = c.CloseNow() }()
	_, msg, err := c.Read(ctx)
	if err != nil || !strings.Contains(string(msg), "PrintJSON") || !strings.Contains(string(msg), "starting") {
		t.Fatalf("turned away: message %q, err %v", msg, err)
	}
	if _, _, err := c.Read(ctx); websocket.CloseStatus(err) != websocket.StatusNormalClosure {
		t.Errorf("turned away: closed with %v, want a normal close", err)
	}
}
