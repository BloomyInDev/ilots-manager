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
