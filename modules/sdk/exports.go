package sdk

import (
	"encoding/json"
	"fmt"

	"github.com/extism/go-pdk"
)

// serve decodes a call's input, runs fn, saves what it stored, then returns its output as JSON.
func serve[In any](fn func(In) (any, error)) int32 {
	var in In
	err := pdk.InputJSON(&in)
	var out any
	if err == nil {
		out, err = fn(in)
	}
	if err == nil {
		err = flush()
	}
	if err == nil && out != nil {
		err = pdk.OutputJSON(out)
	}
	if err != nil {
		pdk.SetError(err)
		return 1
	}
	return 0
}

//go:wasmexport manifest
func exportManifest() int32 {
	if err := pdk.OutputJSON(manifest); err != nil {
		pdk.SetError(err)
		return 1
	}
	return 0
}

func (c *EventCtx) handle(e Event) {
	c.Event = e
	for _, fn := range onEvent[e.Type] {
		// Clients send deathlinks in any shape, so a field of the wrong type must not lose the event.
		if err := fn(c); err != nil {
			pdk.Log(pdk.LogWarn, fmt.Sprintf("event %d, %s: %v", e.ID, e.Type, err))
		}
	}
}

//go:wasmexport on_event
func exportEvent() int32 {
	return serve(func(in EventInput) (any, error) {
		c := &EventCtx{Ctx: Ctx{Room: in.Room}}
		c.handle(in.Event)
		return c.actions, nil
	})
}

//go:wasmexport replay
func exportReplay() int32 {
	return serve(func(in ReplayInput) (any, error) {
		c := &EventCtx{Ctx: Ctx{Room: in.Room}, replay: true}
		for _, e := range in.Events {
			c.handle(e)
		}
		return nil, nil
	})
}

//go:wasmexport on_tick
func exportTick() int32 {
	return serve(func(in TickInput) (any, error) {
		c := &TickCtx{Ctx: Ctx{Room: in.Room}, Now: in.Now}
		onTick(c)
		return c.actions, nil
	})
}

//go:wasmexport on_command
func exportCommand() int32 {
	return serve(func(in CommandInput) (any, error) {
		fn := onCommand[in.Command]
		if fn == nil {
			return nil, fmt.Errorf("no command !%s", in.Command)
		}
		c := &CommandCtx{Ctx: Ctx{Room: in.Room}, Slot: in.Slot, Args: in.Args, Now: in.Now}
		fn(c)
		return c.actions, nil
	})
}

//go:wasmexport transform_bounce
func exportBounce() int32 {
	return serve(func(in BounceInput) (any, error) {
		c := &BounceCtx{Room: in.Room, Slot: in.Slot, Packet: in.Bounce, set: map[string]any{}}
		if err := onBounce(c); err != nil {
			return nil, err
		}
		if c.drop || len(c.set) == 0 {
			return BounceOutput{Bounce: in.Bounce, Drop: c.drop}, nil
		}
		var fields map[string]json.RawMessage
		if err := json.Unmarshal(in.Bounce, &fields); err != nil {
			return nil, err
		}
		for field, v := range c.set {
			data, err := json.Marshal(v)
			if err != nil {
				return nil, err
			}
			fields[field] = data
		}
		data, err := json.Marshal(fields)
		return BounceOutput{Bounce: data}, err
	})
}

//go:wasmexport panel
func exportPanel() int32 {
	return serve(func(in PanelInput) (any, error) {
		html, err := render(panel(in))
		pdk.OutputString(html)
		return nil, err
	})
}

//go:wasmexport handle_route
func exportRoute() int32 {
	return serve(func(in Request) (any, error) {
		fn := routes[in.Method+" "+in.Path]
		if fn == nil {
			return Response{Status: 404, HTML: "<p>No such page.</p>"}, nil
		}
		return fn(in)
	})
}
