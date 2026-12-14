// Package sdk is the module side of ABI v1 (docs/architecture/overview.md): the JSON each export
// receives and returns, and the host functions. Exports stay in the module's main package.
package sdk

import "encoding/json"

type Manifest struct {
	Name    string   `json:"name"`
	Version string   `json:"version"`
	Events  []string `json:"events"`
	Panel   bool     `json:"panel"`
	Routes  bool     `json:"routes"`
	// Tick is how often, in seconds, on_tick runs in each awake room; 0 means never.
	Tick int `json:"tick,omitempty"`
	// BounceTags are the Bounce tags transform_bounce is called for.
	BounceTags []string `json:"bounce_tags,omitempty"`
	// BounceFailure is FailOpen or FailClosed; the server's modules.bounce_failure overrides it.
	BounceFailure string `json:"bounce_failure,omitempty"`
	// Commands are the chat commands on_command answers.
	Commands []Command `json:"commands,omitempty"`
	// Scripts are the assets loaded, in order, by the pages showing this module. The host then
	// leaves the panel alone: the script keeps it fresh, from Send and the events overview.md lists.
	Scripts []string `json:"scripts,omitempty"`
}

// Command is typed !name in the game chat. The host refuses MultiServer's own names, and a name
// another module of the room already declares.
type Command struct {
	// Name is matched without regard to case.
	Name string `json:"name"`
	// Args is a hint !help shows, such as "[player]".
	Args string `json:"args,omitempty"`
	Help string `json:"help"`
}

const (
	// FailOpen forwards the bounce as the module received it when transform_bounce fails.
	FailOpen = "open"
	// FailClosed drops the bounce when transform_bounce fails.
	FailClosed = "closed"
)

type Room struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	// Base is the URL prefix of the module's routes in this room, without a trailing slash.
	Base  string `json:"base"`
	Slots []Slot `json:"slots"`
}

type Slot struct {
	Slot int    `json:"slot"`
	Name string `json:"name"`
	Game string `json:"game"`
	// Type is "player", or "group" for an item link.
	Type string `json:"type"`
	// Locations is how many the slot's world holds. Only panel and handle_route get it; 0 is unknown.
	Locations int `json:"locations,omitempty"`
}

type Viewer struct {
	// Manager is the room's owner or an admin: check it before acting on a form.
	Manager bool  `json:"manager"`
	Slots   []int `json:"slots"`
}

type Event struct {
	ID int64 `json:"id"`
	// Time is Unix milliseconds.
	Time int64  `json:"ts"`
	Type string `json:"type"`
	// Payload is the packet as the observer logged it.
	Payload json.RawMessage `json:"payload"`
	Text    string          `json:"text"`
	Parts   []Part          `json:"parts"`
}

type Part struct {
	Text string `json:"text"`
	// Class is player, item (plus progression, useful or trap), location or entrance.
	Class string `json:"class"`
	Slot  int    `json:"slot"`
}

type EventInput struct {
	Room  Room  `json:"room"`
	Event Event `json:"event"`
}

// ReplayInput is a batch of the room's past events, oldest first. Each batch is its own call, so
// what one leaves for the next goes through the storage.
type ReplayInput struct {
	Room   Room    `json:"room"`
	Events []Event `json:"events"`
}

type TickInput struct {
	Room Room `json:"room"`
	// Now is Unix milliseconds.
	Now int64 `json:"now"`
}

// CommandInput is a chat command a player typed; MultiServer never sees it.
type CommandInput struct {
	Room Room `json:"room"`
	// Slot is the sender's, as the server authenticated it.
	Slot int `json:"slot"`
	// Command is the name, lowercase and without the "!".
	Command string `json:"command"`
	Args    string `json:"args"`
	// Now is Unix milliseconds.
	Now int64 `json:"now"`
}

type PanelInput struct {
	Room   Room   `json:"room"`
	Viewer Viewer `json:"viewer"`
}

type Request struct {
	Method string              `json:"method"`
	Path   string              `json:"path"`
	Query  map[string][]string `json:"query"`
	Form   map[string][]string `json:"form"`
	Room   Room                `json:"room"`
	Viewer Viewer              `json:"viewer"`
}

type Response struct {
	Status int    `json:"status"`
	HTML   string `json:"html,omitempty"`
	// ContentType, when set, has Body sent as is, with no page around it.
	ContentType string `json:"content_type,omitempty"`
	Body        string `json:"body,omitempty"`
}

// BounceInput is a Bounce a player sent, before MultiServer delivers it.
type BounceInput struct {
	Room Room `json:"room"`
	// Slot is the sender's, as the server authenticated it.
	Slot int `json:"slot"`
	// Bounce is the packet as received: re-encode it from a map, not a struct, so that an absent
	// field (no filter) never turns into an empty one (nobody).
	Bounce json.RawMessage `json:"bounce"`
}

// BounceOutput is the packet to forward, or Drop to deliver it to nobody; cmd stays "Bounce".
type BounceOutput struct {
	Bounce json.RawMessage `json:"bounce,omitempty"`
	Drop   bool            `json:"drop,omitempty"`
}

type Action struct {
	Type string `json:"type"`
	Text string `json:"text,omitempty"`
}

// Say is a [Server]: chat line in the room; a leading "/" is stripped by the host.
func Say(text string) Action { return Action{Type: "say", Text: text} }

// Reply is a line for the sender of the command alone; only on_command may return it.
func Reply(text string) Action { return Action{Type: "reply", Text: text} }

type RoomState struct {
	Running bool     `json:"running"`
	Players []Player `json:"players"`
}

type Player struct {
	Slot   int  `json:"slot"`
	Online bool `json:"online"`
	Goal   bool `json:"goal"`
}
