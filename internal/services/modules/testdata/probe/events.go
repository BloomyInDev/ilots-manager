//go:build !noevents

package main

import (
	"encoding/json"

	"github.com/extism/go-pdk"
)

//go:wasmimport extism:host/user next_event
func nextEvent() uint64

// on_events stores its input with the last event taken, as {room, replay, event}.
//
//go:wasmexport on_events
func onEvents() int32 {
	var in map[string]any
	_ = json.Unmarshal(pdk.Input(), &in)
	if in["replay"] == true {
		switch mode, _ := pdk.GetConfig("replay"); mode {
		case "fail":
			pdk.SetErrorString("asked to fail")
			return 1
		case "ignore":
			return 0
		}
	}
	say, _ := pdk.GetConfig("say")
	msg, sends := pdk.GetConfig("send")
	actions := []map[string]any{}
	for off := nextEvent(); off != 0; off = nextEvent() {
		mem := pdk.FindMemory(off)
		var e map[string]any
		_ = json.Unmarshal(mem.ReadBytes(), &e)
		mem.Free()
		in["event"] = e
		if say == "1" {
			actions = append(actions, map[string]any{"type": "say", "text": e["text"]})
		}
		if sends {
			mem := pdk.AllocateString(msg)
			send(mem.Offset())
			mem.Free()
		}
	}
	data, _ := json.Marshal(in)
	set("event", data)
	_ = pdk.OutputJSON(actions)
	return 0
}
