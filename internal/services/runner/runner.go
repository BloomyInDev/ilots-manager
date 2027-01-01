// Package runner starts and stops one upstream MultiServer.py per room.
package runner

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
)

// Room is what a MultiServer process needs; paths are absolute or relative to the working directory.
type Room struct {
	ID             string
	Password       string
	ServerPassword string
	Seed           string
	LogFile        string
	// BeforeReady runs once per start, when the server is up; every Ensure waits for it.
	BeforeReady func()
}

// SaveFile is where MultiServer keeps progress. 0.6.8 parses --savefile but ignores it, so this
// is its own rule: next to the seed. That is why each room's seed needs a folder of its own.
func (r Room) SaveFile() string {
	return strings.TrimSuffix(r.Seed, filepath.Ext(r.Seed)) + ".apsave"
}

type Runner struct {
	Python       string
	Archipelago  string
	IdleShutdown time.Duration
	// ReadyTimeout bounds how long Ensure waits for the port to accept connections.
	ReadyTimeout time.Duration
	// OnReady runs once a room just started accepts connections.
	OnReady func(id string)
	// OnExit runs after a room's process is gone, whatever stopped it; ready says whether it ever
	// accepted connections.
	OnExit func(id string, ready bool)

	mu    sync.Mutex
	procs map[string]*proc
}

type proc struct {
	cmd   *exec.Cmd
	port  int
	stdin io.WriteCloser
	done  chan struct{}
	// gone closes once reap has forgotten the process and run OnExit.
	gone  chan struct{}
	err   error
	ready atomic.Bool
	// prepared guards Room.BeforeReady.
	prepared sync.Once
}

var ErrExited = errors.New("server exited before accepting connections")

func (r *Runner) Running(id string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	_, ok := r.procs[id]
	return ok
}

// Ready is true once the room's server accepts connections.
func (r *Runner) Ready(id string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	p, ok := r.procs[id]
	return ok && p.ready.Load()
}

// Awake lists the rooms whose server runs.
func (r *Runner) Awake() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	ids := make([]string, 0, len(r.procs))
	for id := range r.procs {
		ids = append(ids, id)
	}
	return ids
}

// Ensure starts the room if it is asleep, then waits until it accepts connections on the
// returned 127.0.0.1 port. Rooms are only reached through the proxy, never directly.
func (r *Runner) Ensure(ctx context.Context, room Room) (int, error) {
	p, err := r.startLocked(room)
	if err != nil {
		return 0, err
	}
	if err := r.waitReady(ctx, p); err != nil {
		return 0, err
	}
	if room.BeforeReady != nil {
		p.prepared.Do(room.BeforeReady)
	}
	// Swap: of the callers waiting on one start, only the first reports it.
	if !p.ready.Swap(true) && r.OnReady != nil {
		r.OnReady(room.ID)
	}
	return p.port, nil
}

// Port is the running room's private port.
func (r *Runner) Port(id string) (int, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	p, ok := r.procs[id]
	if !ok {
		return 0, false
	}
	return p.port, true
}

func (r *Runner) startLocked(room Room) (*proc, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if p, ok := r.procs[room.ID]; ok {
		return p, nil
	}

	p, err := r.start(room)
	if err != nil {
		return nil, err
	}
	if r.procs == nil {
		r.procs = map[string]*proc{}
	}
	r.procs[room.ID] = p
	go r.reap(room.ID, p)
	return p, nil
}

func (r *Runner) start(room Room) (*proc, error) {
	// exec resolves a relative program path against cmd.Dir, not against our working directory.
	python, archipelago := r.Python, r.Archipelago
	paths := map[string]*string{"seed": &room.Seed, "log": &room.LogFile, "python": &python, "archipelago": &archipelago}
	for name, path := range paths {
		abs, err := filepath.Abs(*path)
		if err != nil {
			return nil, fmt.Errorf("%s path: %w", name, err)
		}
		*path = abs
	}

	port, err := freePort()
	if err != nil {
		return nil, err
	}
	logFile, err := os.OpenFile(room.LogFile, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return nil, fmt.Errorf("open room log: %w", err)
	}

	// -u: console command results are print()ed, and a piped stdout would hold them in a buffer.
	args := []string{"-u", "-W", "ignore", "MultiServer.py", room.Seed,
		"--host", "127.0.0.1",
		"--port", strconv.Itoa(port),
		"--server_password", room.ServerPassword,
		"--auto_shutdown", strconv.Itoa(int(r.IdleShutdown.Seconds())),
	}
	if room.Password != "" {
		// One argument: argparse takes a separate value starting with "-" for a flag.
		args = append(args, "--password="+room.Password)
	}

	cmd := exec.Command(python, args...)
	cmd.Dir = archipelago
	cmd.Stdout, cmd.Stderr = logFile, logFile
	// Own process group: a Ctrl-C in the dev terminal must not reach rooms before Stop does.
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	// MultiServer reads console commands from stdin; an open pipe keeps that loop idle.
	stdin, err := cmd.StdinPipe()
	if err != nil {
		_ = logFile.Close()
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		_ = logFile.Close()
		return nil, fmt.Errorf("start MultiServer: %w", err)
	}
	slog.Info("room started", "room", room.ID, "port", port, "pid", cmd.Process.Pid)

	p := &proc{cmd: cmd, port: port, stdin: stdin, done: make(chan struct{}), gone: make(chan struct{})}
	go func() {
		p.err = cmd.Wait()
		_ = logFile.Close()
		close(p.done)
	}()
	return p, nil
}

func (r *Runner) reap(id string, p *proc) {
	<-p.done
	r.mu.Lock()
	if r.procs[id] == p {
		delete(r.procs, id)
	}
	r.mu.Unlock()
	slog.Info("room stopped", "room", id, "exit", p.err)
	if r.OnExit != nil {
		r.OnExit(id, p.ready.Load())
	}
	close(p.gone)
}

// freePort can race with another process taking the port before MultiServer binds it; the room
// then exits and the next connection retries.
func freePort() (int, error) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return 0, fmt.Errorf("pick a room port: %w", err)
	}
	defer l.Close()
	return l.Addr().(*net.TCPAddr).Port, nil
}

func (r *Runner) waitReady(ctx context.Context, p *proc) error {
	port := p.port
	ctx, cancel := context.WithTimeout(ctx, r.ReadyTimeout)
	defer cancel()
	addr := net.JoinHostPort("127.0.0.1", strconv.Itoa(port))
	tick := time.NewTicker(100 * time.Millisecond)
	defer tick.Stop()
	for {
		if conn, err := net.DialTimeout("tcp", addr, 200*time.Millisecond); err == nil {
			_ = conn.Close()
			return nil
		}
		select {
		case <-p.done:
			return ErrExited
		case <-ctx.Done():
			return fmt.Errorf("waiting for port %d: %w", port, ctx.Err())
		case <-tick.C:
		}
	}
}

// Command types one line on a running room's console; false when the room is asleep.
func (r *Runner) Command(id, line string) bool {
	r.mu.Lock()
	p, ok := r.procs[id]
	r.mu.Unlock()
	if !ok {
		return false
	}
	_, err := io.WriteString(p.stdin, line+"\n")
	return err == nil
}

// Stop asks the room to save and exit (MultiServer handles SIGTERM that way), then kills it after grace.
func (r *Runner) Stop(id string, grace time.Duration) {
	r.mu.Lock()
	p, ok := r.procs[id]
	r.mu.Unlock()
	if !ok {
		return
	}
	_ = p.cmd.Process.Signal(syscall.SIGTERM)
	select {
	case <-p.gone:
	case <-time.After(grace):
		slog.Warn("room did not stop in time, killing it", "room", id)
		_ = p.cmd.Process.Kill()
		<-p.gone
	}
}

func (r *Runner) StopAll(grace time.Duration) {
	r.mu.Lock()
	ids := make([]string, 0, len(r.procs))
	for id := range r.procs {
		ids = append(ids, id)
	}
	r.mu.Unlock()

	var wg sync.WaitGroup
	for _, id := range ids {
		wg.Go(func() { r.Stop(id, grace) })
	}
	wg.Wait()
}
