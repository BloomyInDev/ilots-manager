//go:build !noreplay

package main

import "github.com/extism/go-pdk"

//go:wasmexport replay
func replay() int32 {
	if mode, _ := pdk.GetConfig("replay"); mode == "fail" {
		pdk.SetErrorString("asked to fail")
		return 1
	}
	set("replay", pdk.Input())
	if msg, ok := pdk.GetConfig("send"); ok {
		mem := pdk.AllocateString(msg)
		send(mem.Offset())
		mem.Free()
	}
	return 0
}
