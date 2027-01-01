// Package webclient connects to a room as a player's text client on behalf of a browser tab.
package webclient

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
)

// Commands answers the chat commands of the room's modules, as the proxy does for game clients.
type Commands interface {
	Command(roomID string, slot int, text string) func(context.Context) []string
}

type Service struct {
	Commands Commands

	mu       sync.Mutex
	sessions map[string]*Session
}

// Target is the room and slot a session joins.
type Target struct {
	RoomID   string
	Port     int
	Password string
	Slot     int
	SlotName string
}

// Message is a PrintJSON the room sent, or one we answered ourselves.
type Message struct {
	Time    time.Time
	Type    string
	Payload []byte
}

// Hint is a hint as MultiServer stores it in _read_hints_<team>_<slot>.
type Hint struct {
	Receiving int    `json:"receiving_player"`
	Finding   int    `json:"finding_player"`
	Location  int64  `json:"location"`
	Item      int64  `json:"item"`
	Found     bool   `json:"found"`
	Entrance  string `json:"entrance"`
	ItemFlags int    `json:"item_flags"`
}

// State is what the hint helper needs, as the room last reported it.
type State struct {
	Points int
	// HintCost is a percentage of the slot's locations.
	HintCost  int
	Locations int
	Checked   map[int64]bool
	// Found counts each item received from a location, starting items left out.
	Found map[int64]int
	Hints []Hint
}

// Cost is the points one hint takes, as MultiServer's get_hint_cost works it out.
func (s State) Cost() int {
	if s.HintCost == 0 {
		return 0
	}
	return max(1, int(float64(s.HintCost)*0.01*float64(s.Locations)))
}

// ErrRefused carries MultiServer's reasons, such as InvalidPassword.
var ErrRefused = errors.New("the room refused the connection")

type Session struct {
	ID     string
	target Target
	svc    *Service
	conn   *websocket.Conn
	cancel context.CancelFunc
	done   chan struct{}

	changed chan struct{}
	mu      sync.Mutex
	pending []Message
	state   State
	// stateDirty is set when state changed since the last Take.
	stateDirty bool
}

// readLimit fits a Connected packet listing every slot of a large room.
const readLimit = 64 << 20

// Open joins the room as the target's slot and returns once MultiServer accepted the connection.
// ctx bounds the session's whole life.
func (s *Service) Open(ctx context.Context, t Target) (*Session, error) {
	ctx, cancel := context.WithCancel(ctx)
	sess := &Session{ID: newID(), target: t, svc: s, cancel: cancel, done: make(chan struct{}),
		changed: make(chan struct{}, 1), state: State{Checked: map[int64]bool{}, Found: map[int64]int{}}}
	if err := sess.connect(ctx); err != nil {
		cancel()
		return nil, err
	}
	s.mu.Lock()
	if s.sessions == nil {
		s.sessions = map[string]*Session{}
	}
	s.sessions[sess.ID] = sess
	s.mu.Unlock()
	go sess.run(ctx)
	return sess, nil
}

// Get finds an open session of the room and slot.
func (s *Service) Get(id, roomID string, slot int) (*Session, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	sess, ok := s.sessions[id]
	if !ok || sess.target.RoomID != roomID || sess.target.Slot != slot {
		return nil, false
	}
	return sess, true
}

// Clients counts the room's open sessions.
func (s *Service) Clients(roomID string) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	n := 0
	for _, sess := range s.sessions {
		if sess.target.RoomID == roomID {
			n++
		}
	}
	return n
}

func newID() string {
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

type packet struct {
	Cmd        string                     `json:"cmd"`
	Type       string                     `json:"type"`
	Errors     []string                   `json:"errors"`
	Team       int                        `json:"team"`
	Slot       int                        `json:"slot"`
	HintCost   *int                       `json:"hint_cost"`
	HintPoints *int                       `json:"hint_points"`
	Missing    []int64                    `json:"missing_locations"`
	Checked    []int64                    `json:"checked_locations"`
	Index      int                        `json:"index"`
	Items      []networkItem              `json:"items"`
	Key        string                     `json:"key"`
	Value      json.RawMessage            `json:"value"`
	Keys       map[string]json.RawMessage `json:"keys"`
}

type networkItem struct {
	Item     int64 `json:"item"`
	Location int64 `json:"location"`
}

func (sess *Session) connect(ctx context.Context) error {
	dialCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	// Without compression MultiServer sends a warning, which would show in the log.
	c, _, err := websocket.Dial(dialCtx, "ws://"+net.JoinHostPort("127.0.0.1", strconv.Itoa(sess.target.Port)),
		&websocket.DialOptions{CompressionMode: websocket.CompressionContextTakeover})
	if err != nil {
		return err
	}
	c.SetReadLimit(readLimit)
	sess.conn = c

	// items_handling 7 only means we hear about every item too, as the text client does.
	connect := map[string]any{
		"cmd": "Connect", "name": sess.target.SlotName, "game": "", "password": sess.target.Password,
		"tags": []string{"TextOnly"}, "items_handling": 7, "uuid": "ilots-manager-web", "slot_data": false,
		"version": map[string]any{"major": 0, "minor": 6, "build": 8, "class": "Version"},
	}
	if err := wsjson.Write(dialCtx, c, []any{connect}); err != nil {
		_ = c.CloseNow()
		return err
	}
	for {
		packets, err := sess.read(dialCtx)
		if err != nil {
			_ = c.CloseNow()
			return err
		}
		connected := false
		for _, p := range packets {
			if p.Cmd == "ConnectionRefused" {
				_ = c.CloseNow()
				return fmt.Errorf("%w: %s", ErrRefused, strings.Join(p.Errors, ", "))
			}
			connected = connected || p.Cmd == "Connected"
		}
		if connected {
			return nil
		}
	}
}

// read takes the next frame and applies what it says to the session.
func (sess *Session) read(ctx context.Context) ([]packet, error) {
	var raws []json.RawMessage
	if err := wsjson.Read(ctx, sess.conn, &raws); err != nil {
		return nil, err
	}
	packets := make([]packet, 0, len(raws))
	for _, raw := range raws {
		var p packet
		if err := json.Unmarshal(raw, &p); err != nil {
			return nil, err
		}
		packets = append(packets, p)
		sess.apply(p, raw)
		if p.Cmd == "Connected" {
			keys := []string{fmt.Sprintf("_read_hints_%d_%d", p.Team, p.Slot)}
			for _, cmd := range []string{"Get", "SetNotify"} {
				if err := wsjson.Write(ctx, sess.conn, []any{map[string]any{"cmd": cmd, "keys": keys}}); err != nil {
					return nil, err
				}
			}
		}
	}
	return packets, nil
}

func (sess *Session) apply(p packet, raw json.RawMessage) {
	sess.mu.Lock()
	defer sess.signal()
	defer sess.mu.Unlock()
	st := &sess.state
	switch p.Cmd {
	case "PrintJSON":
		typ := p.Type
		if typ == "" {
			typ = "Text"
		}
		sess.pending = append(sess.pending, Message{Time: time.Now(), Type: typ, Payload: raw})
		return
	case "RoomInfo":
		if p.HintCost != nil {
			st.HintCost = *p.HintCost
		}
	case "Connected":
		if p.HintPoints != nil {
			st.Points = *p.HintPoints
		}
		st.Locations = len(p.Missing) + len(p.Checked)
		clear(st.Checked)
		for _, loc := range p.Checked {
			st.Checked[loc] = true
		}
	case "RoomUpdate":
		if p.HintPoints != nil {
			st.Points = *p.HintPoints
		}
		for _, loc := range p.Checked {
			st.Checked[loc] = true
		}
	case "ReceivedItems":
		if p.Index == 0 {
			clear(st.Found)
		}
		for _, it := range p.Items {
			// Starting items come from location -2, server gifts from -1.
			if it.Location >= 0 {
				st.Found[it.Item]++
			}
		}
	case "Retrieved":
		for k, v := range p.Keys {
			if strings.HasPrefix(k, "_read_hints_") {
				st.Hints = decodeHints(v)
			}
		}
	case "SetReply":
		if !strings.HasPrefix(p.Key, "_read_hints_") {
			return
		}
		st.Hints = decodeHints(p.Value)
	default:
		return
	}
	sess.stateDirty = true
}

func decodeHints(v json.RawMessage) []Hint {
	var hints []Hint
	_ = json.Unmarshal(v, &hints)
	return hints
}

func (sess *Session) signal() {
	select {
	case sess.changed <- struct{}{}:
	default:
	}
}

func (sess *Session) run(ctx context.Context) {
	defer close(sess.done)
	defer sess.Close()
	for {
		if _, err := sess.read(ctx); err != nil {
			return
		}
	}
}

// Changed receives after new messages or a state change; signals coalesce.
func (sess *Session) Changed() <-chan struct{} { return sess.changed }

// Done closes once the connection to the room is gone.
func (sess *Session) Done() <-chan struct{} { return sess.done }

// Take hands over the messages since the last call, and the state when it changed since then.
func (sess *Session) Take() ([]Message, *State) {
	sess.mu.Lock()
	defer sess.mu.Unlock()
	msgs := sess.pending
	sess.pending = nil
	if !sess.stateDirty {
		return msgs, nil
	}
	sess.stateDirty = false
	st := sess.state
	st.Checked = make(map[int64]bool, len(sess.state.Checked))
	for k, v := range sess.state.Checked {
		st.Checked[k] = v
	}
	st.Found = make(map[int64]int, len(sess.state.Found))
	for k, v := range sess.state.Found {
		st.Found[k] = v
	}
	st.Hints = append([]Hint(nil), sess.state.Hints...)
	return msgs, &st
}

// ErrBadText is a line MultiServer would refuse: empty, or with a control character.
var ErrBadText = errors.New("say needs one line of printable text")

// Say sends a chat line or a command. The room's module commands are answered here and never
// reach MultiServer, as through the proxy.
func (sess *Session) Say(ctx context.Context, text string) error {
	text = strings.TrimSpace(text)
	if text == "" || strings.ContainsFunc(text, func(r rune) bool { return !unicode.IsPrint(r) }) {
		return ErrBadText
	}
	if c := sess.svc.Commands; c != nil {
		if answer := c.Command(sess.target.RoomID, sess.target.Slot, text); answer != nil {
			go sess.reply(answer(context.WithoutCancel(ctx)))
			return nil
		}
	}
	return wsjson.Write(ctx, sess.conn, []any{map[string]any{"cmd": "Say", "text": text}})
}

func (sess *Session) reply(lines []string) {
	sess.mu.Lock()
	for _, l := range lines {
		payload, _ := json.Marshal(map[string]any{"cmd": "PrintJSON", "type": "CommandResult",
			"data": []map[string]string{{"text": l}}})
		sess.pending = append(sess.pending, Message{Time: time.Now(), Type: "CommandResult", Payload: payload})
	}
	sess.mu.Unlock()
	sess.signal()
}

// Close leaves the room; it is safe to call more than once.
func (sess *Session) Close() {
	sess.svc.mu.Lock()
	delete(sess.svc.sessions, sess.ID)
	sess.svc.mu.Unlock()
	_ = sess.conn.Close(websocket.StatusNormalClosure, "")
	sess.cancel()
}
