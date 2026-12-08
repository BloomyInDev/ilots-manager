package proxy

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"slices"
	"strconv"
	"sync/atomic"

	"github.com/coder/websocket"
)

// Bounces reshapes a Bounce a player sent; false drops it.
type Bounces interface {
	TransformBounce(ctx context.Context, roomID string, slot int, packet json.RawMessage) (json.RawMessage, bool)
}

// readLimit fits the server's Connected and DataPackage, which grow with the room.
const readLimit = 64 << 20

// relay joins a game client to its room's MultiServer, one message at a time. Server messages go
// through untouched; the client's Bounce packets go through Bounces first.
func (p *Proxy) relay(w http.ResponseWriter, r *http.Request, roomID string, port int) {
	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()
	// Without compression MultiServer sends a warning; the client may still not ask for any.
	up, _, err := websocket.Dial(ctx, "ws://"+net.JoinHostPort("127.0.0.1", strconv.Itoa(port)),
		&websocket.DialOptions{CompressionMode: websocket.CompressionContextTakeover})
	if err != nil {
		slog.Warn("relay to room", "room", roomID, "err", err)
		http.Error(w, "the room did not answer", http.StatusBadGateway)
		return
	}
	defer func() { _ = up.CloseNow() }()
	// Game clients run anywhere, web ones included: no origin check, as before the relay existed.
	client, err := websocket.Accept(w, r, &websocket.AcceptOptions{InsecureSkipVerify: true,
		CompressionMode: websocket.CompressionContextTakeover})
	if err != nil {
		return
	}
	defer func() { _ = client.CloseNow() }()
	up.SetReadLimit(readLimit)
	client.SetReadLimit(readLimit)

	c := &conn{p: p, room: roomID}
	type ended struct {
		err  error
		peer *websocket.Conn
	}
	done := make(chan ended, 2)
	go func() { done <- ended{c.down(ctx, up, client), client} }()
	go func() { done <- ended{c.up(ctx, client, up), up} }()
	first := <-done
	// One side hung up: tell the other with the same status, then stop both loops.
	status := websocket.CloseStatus(first.err)
	if status == -1 {
		status = websocket.StatusGoingAway
	}
	_ = first.peer.Close(status, "")
	cancel()
	<-done
}

// conn is one relayed connection.
type conn struct {
	p    *Proxy
	room string
	// slot is the player's once the server said Connected, 0 before.
	slot atomic.Int64
}

func (c *conn) down(ctx context.Context, from, to *websocket.Conn) error {
	for {
		typ, msg, err := from.Read(ctx)
		if err != nil {
			return err
		}
		if typ == websocket.MessageText && c.slot.Load() == 0 && bytes.Contains(msg, []byte(`"Connected"`)) {
			c.connected(msg)
		}
		if err := to.Write(ctx, typ, msg); err != nil {
			return err
		}
	}
}

func (c *conn) connected(msg []byte) {
	var cmds []struct {
		Cmd  string `json:"cmd"`
		Slot int    `json:"slot"`
	}
	if json.Unmarshal(msg, &cmds) != nil {
		return
	}
	for _, cmd := range cmds {
		if cmd.Cmd == "Connected" {
			c.slot.Store(int64(cmd.Slot))
		}
	}
}

func (c *conn) up(ctx context.Context, from, to *websocket.Conn) error {
	for {
		typ, msg, err := from.Read(ctx)
		if err != nil {
			return err
		}
		if typ == websocket.MessageText && bytes.Contains(msg, []byte(`"Bounce"`)) {
			if msg = c.bounces(ctx, msg); msg == nil {
				continue
			}
		}
		if err := to.Write(ctx, typ, msg); err != nil {
			return err
		}
	}
}

// bounces records each DeathLink the player sends and runs every Bounce through Bounces. It
// returns the message to forward, nil when nothing is left of it.
func (c *conn) bounces(ctx context.Context, msg []byte) []byte {
	var cmds []json.RawMessage
	if json.Unmarshal(msg, &cmds) != nil {
		return msg
	}
	changed := false
	kept := cmds[:0]
	for _, cmd := range cmds {
		var head struct {
			Cmd  string   `json:"cmd"`
			Tags []string `json:"tags"`
		}
		if json.Unmarshal(cmd, &head) != nil || head.Cmd != "Bounce" {
			kept = append(kept, cmd)
			continue
		}
		slot := int(c.slot.Load())
		if slot == 0 {
			// Not connected yet: the server would refuse it, and nobody is there to record.
			changed = true
			continue
		}
		if slices.Contains(head.Tags, "DeathLink") && c.p.Record != nil {
			if payload, err := asBounced(cmd); err == nil {
				go c.p.Record(c.room, "DeathLink", payload)
			}
		}
		if c.p.Bounces != nil {
			out, ok := c.p.Bounces.TransformBounce(ctx, c.room, slot, cmd)
			if !ok {
				changed = true
				continue
			}
			if !bytes.Equal(out, cmd) {
				changed, cmd = true, out
			}
		}
		kept = append(kept, cmd)
	}
	if !changed {
		return msg
	}
	if len(kept) == 0 {
		return nil
	}
	out, err := json.Marshal(kept)
	if err != nil {
		return msg
	}
	return out
}

// asBounced is the packet as MultiServer delivers it, which is what the event log has always held.
func asBounced(cmd json.RawMessage) ([]byte, error) {
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(cmd, &fields); err != nil {
		return nil, err
	}
	if fields == nil {
		return nil, errors.New("not an object")
	}
	fields["cmd"] = json.RawMessage(`"Bounced"`)
	return json.Marshal(fields)
}
