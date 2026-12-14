package sdk

import (
	"encoding/json"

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

//go:wasmimport extism:host/user next_event
func nextEvent() uint64

// next is the following event of an on_events call; ok is false after the last one.
func next() (e Event, ok bool, err error) {
	off := nextEvent()
	if off == 0 {
		return e, false, nil
	}
	mem := pdk.FindMemory(off)
	defer mem.Free()
	err = json.Unmarshal(mem.ReadBytes(), &e)
	return e, err == nil, err
}

// KVGet reads a key of this module's storage in this room; nil when it was never set.
func KVGet(key string) []byte {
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

// KVSet also makes the open room pages load this module's box again, unless it has Scripts.
func KVSet(key string, value []byte) {
	k, v := pdk.AllocateString(key), pdk.AllocateBytes(value)
	defer k.Free()
	defer v.Free()
	kvSet(k.Offset(), v.Offset())
}

// State is the room as it is now, even while a replay feeds old events.
func State() RoomState {
	mem := pdk.FindMemory(roomState())
	defer mem.Free()
	var st RoomState
	_ = json.Unmarshal(mem.ReadBytes(), &st)
	return st
}

// Send hands v, as JSON, to this module's box on every page open on the room: never put in it what
// only some viewers may see. It is dropped during a replay and from panel.
func Send(v any) {
	data, err := json.Marshal(v)
	if err != nil {
		return
	}
	mem := pdk.AllocateBytes(data)
	defer mem.Free()
	send(mem.Offset())
}
