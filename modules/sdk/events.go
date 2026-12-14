package sdk

// Payload is an event's, named after the type the event log gives it. A module may define its own
// for a type missing here.
type Payload interface{ EventType() string }

type ItemSend struct {
	// Receiver is the slot the item is for.
	Receiver int `json:"receiving"`
	Item     struct {
		// Finder is the slot whose world held the item.
		Finder int `json:"player"`
		Flags  int `json:"flags"`
	} `json:"item"`
}

func (ItemSend) EventType() string { return "ItemSend" }

// Trap reads NetUtils.ItemClassification.trap.
func (e ItemSend) Trap() bool { return e.Item.Flags&4 != 0 }

type Goal struct {
	Slot int `json:"slot"`
}

func (Goal) EventType() string { return "Goal" }

type Release struct {
	Slot int `json:"slot"`
}

func (Release) EventType() string { return "Release" }

type Collect struct {
	Slot int `json:"slot"`
}

func (Collect) EventType() string { return "Collect" }

type Join struct {
	Slot int `json:"slot"`
}

func (Join) EventType() string { return "Join" }

type DeathLink struct {
	Data struct {
		Source string `json:"source"`
		Cause  string `json:"cause"`
	} `json:"data"`
}

func (DeathLink) EventType() string { return "DeathLink" }

// RoomWake is a started room accepting connections.
type RoomWake struct{}

func (RoomWake) EventType() string { return "RoomWake" }

// RoomSleep is missing from the log of a room that crashed.
type RoomSleep struct{}

func (RoomSleep) EventType() string { return "RoomSleep" }

// ObserverGap bounds, in Unix milliseconds, a time when nothing was recorded.
type ObserverGap struct {
	From int64 `json:"from"`
	To   int64 `json:"to"`
}

func (ObserverGap) EventType() string { return "ObserverGap" }
