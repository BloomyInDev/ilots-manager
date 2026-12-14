// The probe stores what the host hands it, so tests can read it back through its routes.
package main

import (
	"encoding/json"
	"strings"

	"github.com/extism/go-pdk"
)

//go:wasmimport extism:host/user kv_get
func kvGet(key uint64) uint64

//go:wasmimport extism:host/user kv_set
func kvSet(key, value uint64)

//go:wasmimport extism:host/user room_state
func roomState() uint64

//go:wasmimport extism:host/user send
func send(data uint64)

func get(key string) []byte {
	k := pdk.AllocateString(key)
	defer k.Free()
	off := kvGet(k.Offset())
	if off == 0 {
		return nil
	}
	mem := pdk.FindMemory(off)
	defer mem.Free()
	return mem.ReadBytes()
}

func set(key string, value []byte) {
	k, v := pdk.AllocateString(key), pdk.AllocateBytes(value)
	kvSet(k.Offset(), v.Offset())
	k.Free()
	v.Free()
}

//go:wasmexport manifest
func manifest() int32 {
	m := map[string]any{"name": "Probe", "version": "0",
		"events": []string{"ItemSend", "Chat"}, "panel": true, "routes": true, "tick": 1}
	if tags, ok := pdk.GetConfig("bounce_tags"); ok {
		m["bounce_tags"] = strings.Split(tags, ",")
	}
	if policy, ok := pdk.GetConfig("bounce_failure"); ok {
		m["bounce_failure"] = policy
	}
	if cmds, ok := pdk.GetConfig("commands"); ok {
		var list []map[string]string
		for name := range strings.SplitSeq(cmds, ",") {
			list = append(list, map[string]string{"name": name, "args": "[text]", "help": "Answers " + name})
		}
		m["commands"] = list
	}
	if scripts, ok := pdk.GetConfig("scripts"); ok {
		m["scripts"] = strings.Split(scripts, ",")
	}
	_ = pdk.OutputJSON(m)
	return 0
}

//go:wasmexport assets
func assets() int32 {
	_ = pdk.OutputJSON(map[string][]byte{"probe.js": []byte(strings.Repeat("// probe\n", 100)), "tiny.css": []byte("a{}")})
	return 0
}

// transform_bounce does what its "bounce" setting says; by default it appends its "mark" to data.via.
//
//go:wasmexport transform_bounce
func transformBounce() int32 {
	in := pdk.Input()
	set("bounce", in)
	var req struct {
		Bounce map[string]any `json:"bounce"`
	}
	_ = json.Unmarshal(in, &req)
	mode, _ := pdk.GetConfig("bounce")
	switch mode {
	case "drop":
		_ = pdk.OutputJSON(map[string]any{"drop": true})
		return 0
	case "fail":
		pdk.SetErrorString("asked to fail")
		return 1
	case "hang":
		for {
		}
	case "say":
		req.Bounce["cmd"] = "Say"
	}
	data, _ := req.Bounce["data"].(map[string]any)
	if data == nil {
		data = map[string]any{}
	}
	via, _ := data["via"].([]any)
	mark, _ := pdk.GetConfig("mark")
	data["via"] = append(via, mark)
	req.Bounce["data"] = data
	_ = pdk.OutputJSON(map[string]any{"bounce": req.Bounce})
	return 0
}

//go:wasmexport on_event
func onEvent() int32 {
	in := pdk.Input()
	set("event", in)
	var e struct {
		Event struct {
			Text string `json:"text"`
		} `json:"event"`
	}
	_ = json.Unmarshal(in, &e)
	if msg, ok := pdk.GetConfig("send"); ok {
		mem := pdk.AllocateString(msg)
		send(mem.Offset())
		mem.Free()
	}
	if say, _ := pdk.GetConfig("say"); say == "1" {
		_ = pdk.OutputJSON([]map[string]string{{"type": "say", "text": e.Event.Text}})
		return 0
	}
	pdk.OutputString("[]")
	return 0
}

// on_command replies "pong" and its arguments, and says them to the room.
//
//go:wasmexport on_command
func onCommand() int32 {
	in := pdk.Input()
	set("command", in)
	var req struct {
		Args string `json:"args"`
	}
	_ = json.Unmarshal(in, &req)
	_ = pdk.OutputJSON([]map[string]string{{"type": "reply", "text": "pong " + req.Args},
		{"type": "say", "text": "someone said " + req.Args}})
	return 0
}

//go:wasmexport on_tick
func onTick() int32 {
	set("tick", pdk.Input())
	mem := pdk.FindMemory(roomState())
	set("state", mem.ReadBytes())
	mem.Free()
	_ = pdk.OutputJSON([]map[string]string{{"type": "say", "text": "tick"}})
	return 0
}

//go:wasmexport panel
func panel() int32 {
	pdk.Output(pdk.Input())
	return 0
}

//go:wasmexport handle_route
func handleRoute() int32 {
	in := pdk.Input()
	var req struct {
		Path string `json:"path"`
	}
	_ = json.Unmarshal(in, &req)
	if req.Path == "/fail" {
		pdk.SetErrorString("asked to fail")
		return 1
	}
	if req.Path == "/json" {
		_ = pdk.OutputJSON(map[string]any{"content_type": "application/json", "body": "{}"})
		return 0
	}
	html := string(in)
	if key, ok := strings.CutPrefix(req.Path, "/kv/"); ok {
		html = string(get(key))
	}
	_ = pdk.OutputJSON(map[string]any{"status": 200, "html": html})
	return 0
}

func main() {}
