package modules

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"slices"
)

// Policy is what happens to a bounce when transform_bounce fails or times out.
type Policy string

const (
	// FailOpen hands the bounce on as the module received it.
	FailOpen Policy = "open"
	// FailClosed drops the bounce.
	FailClosed Policy = "closed"
)

func (h *Host) policy(m *Module) (Policy, string) {
	if p, ok := h.BounceFailure[m.ID]; ok {
		return p, "config"
	}
	if m.BounceFailure != "" {
		return m.BounceFailure, "manifest"
	}
	return FailOpen, "default"
}

type bounceInput struct {
	Room   Room            `json:"room"`
	Slot   int             `json:"slot"`
	Bounce json.RawMessage `json:"bounce"`
}

type bounceOutput struct {
	Bounce json.RawMessage `json:"bounce"`
	Drop   bool            `json:"drop"`
}

// TransformBounce runs a Bounce a player sent through every module the room enabled that claims
// one of its tags, in module ID order, each getting the previous one's result. It returns the
// packet to forward, or false to drop it.
func (h *Host) TransformBounce(ctx context.Context, roomID string, slot int, packet json.RawMessage) (json.RawMessage, bool) {
	if h.closed.Load() {
		return packet, true
	}
	var p struct {
		Tags []string `json:"tags"`
	}
	if err := json.Unmarshal(packet, &p); err != nil || len(p.Tags) == 0 {
		return packet, true
	}
	enabled, err := h.DB.EnabledModules(roomID)
	if err != nil {
		slog.Error("modules of room", "room", roomID, "err", err)
		return packet, true
	}
	var info *roomInfo
	for _, m := range h.modules {
		if !slices.Contains(enabled, m.ID) || !slices.ContainsFunc(m.BounceTags, func(t string) bool { return slices.Contains(p.Tags, t) }) {
			continue
		}
		if info == nil {
			room, err := h.DB.Room(roomID)
			if err != nil {
				slog.Error("bounce room", "room", roomID, "err", err)
				return packet, true
			}
			i := h.roomInfo(room)
			info = &i
		}
		out, err := h.transform(ctx, m, *info, slot, packet)
		if err != nil {
			policy, _ := h.policy(m)
			slog.Error("module transform_bounce", "module", m.ID, "room", roomID, "on_failure", policy, "err", err)
			if policy == FailClosed {
				return nil, false
			}
			continue
		}
		if out == nil {
			return nil, false
		}
		packet = out
	}
	return packet, true
}

// transform returns nil when the module drops the bounce.
func (h *Host) transform(ctx context.Context, m *Module, info roomInfo, slot int, packet json.RawMessage) (json.RawMessage, error) {
	if h.BounceTimeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, h.BounceTimeout)
		defer cancel()
	}
	raw, err := m.call(ctx, info.room.ID, "transform_bounce", bounceInput{Room: info.For(m.ID), Slot: slot, Bounce: packet})
	if err != nil {
		return nil, err
	}
	var out bounceOutput
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil, err
	}
	if out.Drop {
		return nil, nil
	}
	// A module only reshapes a Bounce: it never turns it into another command, such as a Say.
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(out.Bounce, &fields); err != nil || fields == nil {
		return nil, errors.New("transform_bounce returned no bounce")
	}
	fields["cmd"] = json.RawMessage(`"Bounce"`)
	return json.Marshal(fields)
}
