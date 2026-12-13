package modules

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"time"
	"unicode"
)

// Command is a chat command a module answers: a player types !name followed by its arguments.
type Command struct {
	Name string `json:"name"`
	// Args is a hint shown by !help, such as "[player]".
	Args string `json:"args"`
	Help string `json:"help"`
}

// ErrCommandTaken refuses to enable a module whose command another enabled module already has.
var ErrCommandTaken = errors.New("chat command taken")

// upstreamWording replaces, in !help, the first line of a MultiServer command's docstring. A
// command missing here still shows, with that line.
var upstreamWording = map[string]string{
	"help":          "Lists the commands",
	"license":       "Archipelago's license",
	"options":       "Lists the server options",
	"admin":         "Remote administration, after !admin login <password>",
	"players":       "Connected and missing players",
	"status":        "Status of your team, or who has a tag",
	"release":       "Sends the remaining items of your world to their recipients",
	"collect":       "Sends your remaining items to yourself",
	"countdown":     "Starts a countdown",
	"remaining":     "Remaining items in your game",
	"missing":       "Missing location checks",
	"checked":       "Done location checks",
	"alias":         "Sets your alias",
	"getitem":       "Cheats in an item, if the server allows it",
	"hint":          "Hints an item",
	"hint_location": "Hints a location",
}

// checkCommands normalizes a module's command names and refuses an empty, spaced or upstream one.
func (h *Host) checkCommands(cmds []Command) error {
	for i := range cmds {
		name := strings.ToLower(strings.TrimPrefix(cmds[i].Name, "!"))
		if name == "" || strings.ContainsFunc(name, unicode.IsSpace) {
			return fmt.Errorf("invalid chat command %q", cmds[i].Name)
		}
		if slices.ContainsFunc(h.Upstream, func(c Command) bool { return c.Name == name }) {
			return fmt.Errorf("chat command !%s is MultiServer's", name)
		}
		cmds[i].Name = name
	}
	return nil
}

func declares(m *Module, name string) bool {
	return slices.ContainsFunc(m.Commands, func(c Command) bool { return c.Name == name })
}

// commandClash names the first command of m that another enabled module of the room declares.
func (h *Host) commandClash(m *Module, roomID string) error {
	mods, err := h.Enabled(roomID)
	if err != nil {
		return err
	}
	for _, other := range mods {
		if other == m {
			continue
		}
		for _, c := range m.Commands {
			if declares(other, c.Name) {
				return fmt.Errorf("%w: !%s already belongs to %s", ErrCommandTaken, c.Name, other.Name)
			}
		}
	}
	return nil
}

// parseCommand splits "!name args" into its lowercase name and its arguments.
func parseCommand(text string) (name, args string, ok bool) {
	text = strings.TrimLeftFunc(text, unicode.IsSpace)
	end := strings.IndexFunc(text, unicode.IsSpace)
	if end < 0 {
		end = len(text)
	}
	word, args := text[:end], text[end:]
	if len(word) < 2 || word[0] != '!' {
		return "", "", false
	}
	return strings.ToLower(word[1:]), strings.TrimSpace(args), true
}

type commandInput struct {
	Room    Room   `json:"room"`
	Slot    int    `json:"slot"`
	Command string `json:"command"`
	Args    string `json:"args"`
	Now     int64  `json:"now"`
}

// Command returns how to answer text, a chat line from the player in slot, when it is !help or a
// command of a module the room enabled; nil otherwise, and the line goes on to MultiServer. The
// answer carries out the module's say actions and returns its replies, the lines for the sender only.
func (h *Host) Command(roomID string, slot int, text string) func(context.Context) []string {
	name, args, ok := parseCommand(text)
	if !ok || h.closed.Load() {
		return nil
	}
	mods, err := h.Enabled(roomID)
	if err != nil {
		slog.Error("modules of room", "room", roomID, "err", err)
		return nil
	}
	if name == "help" {
		return func(context.Context) []string { return h.help(mods) }
	}
	i := slices.IndexFunc(mods, func(m *Module) bool { return declares(m, name) })
	if i < 0 {
		return nil
	}
	m := mods[i]
	return func(ctx context.Context) []string {
		room, err := h.DB.Room(roomID)
		if err != nil {
			slog.Error("command room", "room", roomID, "err", err)
			return nil
		}
		in := commandInput{Room: h.roomInfo(room).For(m.ID), Slot: slot, Command: name, Args: args,
			Now: time.Now().UnixMilli()}
		out, err := m.call(ctx, roomID, "on_command", in)
		if err != nil {
			slog.Error("module on_command", "module", m.ID, "room", roomID, "command", name, "err", err)
			return []string{"!" + name + " failed."}
		}
		var actions []action
		if len(out) > 0 {
			if err := json.Unmarshal(out, &actions); err != nil {
				slog.Error("module actions", "module", m.ID, "room", roomID, "err", err)
				return []string{"!" + name + " failed."}
			}
		}
		var replies []string
		for _, a := range actions {
			if a.Type == "reply" {
				replies = append(replies, a.Text)
				continue
			}
			h.do(m, room, a)
		}
		return replies
	}
}

func (h *Host) help(mods []*Module) []string {
	line := func(c Command) string {
		return strings.Join(strings.Fields("!"+c.Name+" "+c.Args), " ") + ": " + c.Help
	}
	var out []string
	for _, m := range mods {
		for _, c := range m.Commands {
			if len(out) == 0 {
				out = append(out, "Commands of this room's modules:")
			}
			out = append(out, line(c)+" ("+m.Name+")")
		}
	}
	out = append(out, "Archipelago commands:")
	for _, c := range h.Upstream {
		first, _, _ := strings.Cut(c.Help, "\n")
		c.Help = cmp.Or(upstreamWording[c.Name], first)
		out = append(out, line(c))
	}
	return out
}
