// Package sdk is what a module is written with: its init calls Define, then registers a handler for
// each thing it does. The package owns the exports and builds the manifest from what is registered.
package sdk

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"slices"
	"strings"
)

var (
	manifest  Manifest
	onEvent   = map[string][]func(*EventCtx) error{}
	onTick    func(*TickCtx)
	onCommand = map[string]func(*CommandCtx){}
	onBounce  func(*BounceCtx) error
	panel     func(PanelInput) Component
	// routes is by method and path, such as "GET /data".
	routes = map[string]func(Request) (Response, error){}
)

// Component is templ.Component, spelled out so that a module without HTML does not link templ, a
// quarter of the WASM of one that does.
type Component interface {
	Render(ctx context.Context, w io.Writer) error
}

func Define(name, version string) { manifest.Name, manifest.Version = name, version }

// Scripts names the assets the pages showing this module load, in order; see Manifest.Scripts.
func Scripts(files ...string) { manifest.Scripts = files }

// Ctx is what the handlers of events, ticks and commands share.
type Ctx struct {
	Room    Room
	actions []Action
}

// Say is a [Server]: chat line in the room; a leading "/" is stripped by the host.
func (c *Ctx) Say(format string, args ...any) {
	c.actions = append(c.actions, Action{Type: "say", Text: fmt.Sprintf(format, args...)})
}

type EventCtx struct {
	Ctx
	Event
	replay bool
}

// Say does nothing while the room's past events are replayed.
func (c *EventCtx) Say(format string, args ...any) {
	if !c.replay {
		c.Ctx.Say(format, args...)
	}
}

// On runs fn for each event of type E, past ones included when a room turns the module on.
func On[E Payload](fn func(*EventCtx, E)) {
	var zero E
	typ := zero.EventType()
	if !slices.Contains(manifest.Events, typ) {
		manifest.Events = append(manifest.Events, typ)
	}
	onEvent[typ] = append(onEvent[typ], func(c *EventCtx) error {
		var e E
		err := json.Unmarshal(c.Payload, &e)
		fn(c, e)
		return err
	})
}

type TickCtx struct {
	Ctx
	// Now is Unix milliseconds.
	Now int64
}

// OnTick runs fn every so many seconds, 5 at least, in each awake room.
func OnTick(seconds int, fn func(*TickCtx)) { manifest.Tick, onTick = seconds, fn }

type CommandCtx struct {
	Ctx
	// Slot is the sender's, as the server authenticated it.
	Slot int
	// Args is what follows the command's name, trimmed.
	Args string
	// Now is Unix milliseconds.
	Now   int64
	usage string
}

// Reply is a line for the sender of the command alone.
func (c *CommandCtx) Reply(format string, args ...any) {
	c.actions = append(c.actions, Action{Type: "reply", Text: fmt.Sprintf(format, args...)})
}

// Player finds the one the arguments name, or replies why not. Two slot names may differ only by
// case, so the exact one wins.
func (c *CommandCtx) Player() (p Slot, ok bool) {
	if c.Args == "" {
		c.Reply("Usage: !%s", c.usage)
		return p, false
	}
	all := c.Room.Players()
	i := slices.IndexFunc(all, func(s Slot) bool { return s.Name == c.Args })
	if i < 0 {
		i = slices.IndexFunc(all, func(s Slot) bool { return strings.EqualFold(s.Name, c.Args) })
	}
	if i < 0 {
		c.Reply("No player is named %q. Usage: !%s", c.Args, c.usage)
		return p, false
	}
	return all[i], true
}

// OnCommand answers a chat command, usage being its name and the arguments !help shows, such as
// "last <player>". See Command for the names the host refuses.
func OnCommand(usage, help string, fn func(*CommandCtx)) {
	name, args, _ := strings.Cut(usage, " ")
	manifest.Commands = append(manifest.Commands, Command{Name: name, Args: args, Help: help})
	onCommand[strings.ToLower(name)] = func(c *CommandCtx) {
		c.usage = usage
		fn(c)
	}
}

// BounceCtx is a Bounce a player sent, before MultiServer delivers it.
type BounceCtx struct {
	Room Room
	// Slot is the sender's, as the server authenticated it.
	Slot int
	// Packet is the bounce as received.
	Packet json.RawMessage
	set    map[string]any
	drop   bool
}

// Set replaces one field of the packet; the others go on exactly as they came.
func (c *BounceCtx) Set(field string, v any) { c.set[field] = v }

// Drop delivers the bounce to nobody.
func (c *BounceCtx) Drop() { c.drop = true }

// OnBounce runs fn on each bounce carrying one of tags. failure, FailOpen or FailClosed, is what
// becomes of the bounce when fn returns an error or takes too long.
func OnBounce(tags []string, failure string, fn func(*BounceCtx) error) {
	manifest.BounceTags, manifest.BounceFailure, onBounce = tags, failure, fn
}

// Panel is the module's box on the room page.
func Panel(fn func(PanelInput) Component) { manifest.Panel, panel = true, fn }

// Page answers GET path, under Room.Base, with HTML in the room's layout. "/" is the module's page.
func Page(path string, fn func(Request) Component) {
	route("GET", path, func(r Request) (Response, error) { return page(fn(r)) })
}

// JSON answers GET path, under Room.Base, with what fn returns.
func JSON(path string, fn func(Request) any) {
	route("GET", path, func(r Request) (Response, error) {
		data, err := json.Marshal(fn(r))
		return Response{Status: 200, ContentType: "application/json", Body: string(data)}, err
	})
}

// ManagerPost answers a form posted to path by the room's owner or an admin; anyone else gets a 403.
func ManagerPost(path string, fn func(Request) Component) {
	route("POST", path, func(r Request) (Response, error) {
		if !r.Viewer.Manager {
			return Response{Status: 403, HTML: "<p>Only the room's owner can do this.</p>"}, nil
		}
		return page(fn(r))
	})
}

func route(method, path string, fn func(Request) (Response, error)) {
	manifest.Routes = true
	routes[method+" "+path] = fn
}

func page(c Component) (Response, error) {
	html, err := render(c)
	return Response{Status: 200, HTML: html}, err
}

func render(c Component) (string, error) {
	var b strings.Builder
	err := c.Render(context.Background(), &b)
	return b.String(), err
}
