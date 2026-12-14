// Package tracker builds the multiworld and per-player trackers that WebHost shows, from a room's
// multidata and its MultiServer save.
package tracker

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"os"
	"slices"
	"strconv"
	"sync"
	"time"

	"github.com/bloomyindev/ilots-manager/internal/services/apexport"
)

// Source is the part of the rooms service the tracker reads from.
type Source interface {
	Multidata(ctx context.Context, id string) (apexport.Multidata, error)
	SavePath(id string) string
	RequestSave(id string) bool
}

type Service struct {
	Rooms    Source
	Exporter apexport.Exporter
	// SaveEvery bounds how often a visit makes a running room write its save before we read it.
	SaveEvery time.Duration
	// SaveWait bounds how long a visit waits for that save to land.
	SaveWait time.Duration

	mu    sync.Mutex
	rooms map[string]*room
}

type room struct {
	mu      sync.Mutex
	data    *data
	save    apexport.Save
	saveMod time.Time
	asked   time.Time
}

// data is the multidata with its name lookups built once: it never changes for a room.
type data struct {
	md        apexport.Multidata
	slots     map[int]apexport.Slot
	items     map[string]map[int64]string
	locations map[string]map[int64]string
	// placedFlags ORs the flags of every placed copy, by receiving slot then item: the multidata
	// keeps no flags for starting items, so they borrow these.
	placedFlags map[int]map[int64]int
}

func (s *Service) entry(id string) *room {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.rooms == nil {
		s.rooms = map[string]*room{}
	}
	r, ok := s.rooms[id]
	if !ok {
		r = &room{}
		s.rooms[id] = r
	}
	return r
}

func (s *Service) load(ctx context.Context, id string) (*data, apexport.Save, error) {
	r := s.entry(id)
	r.mu.Lock()
	defer r.mu.Unlock()

	if err := s.loadData(ctx, r, id); err != nil {
		return nil, apexport.Save{}, err
	}

	path := s.Rooms.SavePath(id)
	before := modTime(path)
	if time.Since(r.asked) >= s.SaveEvery && s.Rooms.RequestSave(id) {
		r.asked = time.Now()
		for deadline := time.Now().Add(s.SaveWait); time.Now().Before(deadline); time.Sleep(50 * time.Millisecond) {
			if !modTime(path).Equal(before) {
				break
			}
		}
	}

	mod := modTime(path)
	if mod.IsZero() {
		return r.data, apexport.Save{}, nil
	}
	if !mod.Equal(r.saveMod) {
		sv, err := s.Exporter.Save(ctx, path)
		if err != nil {
			return nil, apexport.Save{}, err
		}
		r.save, r.saveMod = sv, mod
	}
	return r.data, r.save, nil
}

// loadData needs r.mu held.
func (s *Service) loadData(ctx context.Context, r *room, id string) error {
	if r.data != nil {
		return nil
	}
	md, err := s.Rooms.Multidata(ctx, id)
	if err != nil {
		return err
	}
	r.data = newData(md)
	return nil
}

// Locations counts the locations in each slot's world.
func (s *Service) Locations(ctx context.Context, id string) (map[int]int, error) {
	names, err := s.Names(ctx, id)
	if err != nil {
		return nil, err
	}
	out := make(map[int]int, len(names.d.slots))
	for slot := range names.d.slots {
		out[slot] = len(names.d.md.Locations[strconv.Itoa(slot)])
	}
	return out, nil
}

// Names resolves the slot, item and location ids found in a room's packets.
type Names struct{ d *data }

func (s *Service) Names(ctx context.Context, id string) (Names, error) {
	r := s.entry(id)
	r.mu.Lock()
	defer r.mu.Unlock()
	if err := s.loadData(ctx, r, id); err != nil {
		return Names{}, err
	}
	return Names{r.data}, nil
}

func (n Names) Player(slot int) string {
	if sl, ok := n.d.slots[slot]; ok {
		return sl.Name
	}
	return fmt.Sprintf("Player %d", slot)
}

// Item takes the slot that receives the item: its game decides the name.
func (n Names) Item(slot int, id int64) string { return n.d.itemName(slot, id) }

// Location takes the slot whose world holds the location.
func (n Names) Location(slot int, id int64) string { return n.d.locationName(slot, id) }

// Forget drops a deleted room's cache.
func (s *Service) Forget(id string) {
	s.mu.Lock()
	delete(s.rooms, id)
	s.mu.Unlock()
}

func modTime(path string) time.Time {
	fi, err := os.Stat(path)
	if err != nil {
		return time.Time{}
	}
	return fi.ModTime()
}

func newData(md apexport.Multidata) *data {
	d := &data{md: md, slots: map[int]apexport.Slot{},
		items: map[string]map[int64]string{}, locations: map[string]map[int64]string{},
		placedFlags: map[int]map[int64]int{}}
	for _, s := range md.Slots {
		d.slots[s.Slot] = s
	}
	for _, locs := range md.Locations {
		for _, pl := range locs {
			if d.placedFlags[pl.Receiver] == nil {
				d.placedFlags[pl.Receiver] = map[int64]int{}
			}
			d.placedFlags[pl.Receiver][pl.Item] |= pl.Flags
		}
	}
	for game, names := range md.Games {
		d.items[game] = invert(names.Items)
		d.locations[game] = invert(names.Locations)
	}
	return d
}

func invert(m map[string]int64) map[int64]string {
	out := make(map[int64]string, len(m))
	for name, id := range m {
		out[id] = name
	}
	return out
}

func (d *data) itemName(slot int, id int64) string {
	if name, ok := d.items[d.slots[slot].Game][id]; ok {
		return name
	}
	return fmt.Sprintf("Unknown item (%d)", id)
}

func (d *data) locationName(slot int, id int64) string {
	if name, ok := d.locations[d.slots[slot].Game][id]; ok {
		return name
	}
	return fmt.Sprintf("Unknown location (%d)", id)
}

// name is "alias (name)" once a player set an alias, as on WebHost.
func (d *data) name(sv apexport.Save, slot int) string {
	name := d.slots[slot].Name
	if alias := sv.Aliases[strconv.Itoa(slot)]; alias != "" {
		return alias + " (" + name + ")"
	}
	return name
}

type Room struct {
	Players []PlayerRow
	Total   Total
	Hints   []HintRow
}

type PlayerRow struct {
	Slot           int
	Name, Game     string
	Status         string
	Checked, Total int
	Percent        string
	// LastActivity is zero when the player was never active.
	LastActivity time.Time
}

type Total struct {
	Completed, Players int
	Checked, Locations int
	Percent            string
}

type HintRow struct {
	FinderSlot, ReceiverSlot int
	Finder, Receiver         string
	Item, Location, Game     string
	ItemClass                string
	Entrance                 string
	Found                    bool
}

type Player struct {
	Slot           int
	Name, Game     string
	Checked, Total int
	Percent        string
	Items          []ItemRow
	Locations      []LocationRow
	Hints          []HintRow
}

type ItemRow struct {
	Name      string
	Class     string
	Count     int
	LastOrder int
}

type LocationRow struct {
	Name    string
	Checked bool
}

// statusLabels are WebHost's words for ClientStatus.
var statusLabels = map[int]string{0: "Disconnected", 5: "Connected", 10: "Ready", 20: "Playing", 30: "Goal Completed"}

const goal = 30

func percent(done, total int) string {
	if total == 0 {
		return "100.00"
	}
	return fmt.Sprintf("%.2f", float64(done)/float64(total)*100)
}

func (s *Service) Room(ctx context.Context, id string) (Room, error) {
	d, sv, err := s.load(ctx, id)
	if err != nil {
		return Room{}, err
	}
	var out Room
	seen := map[[4]int64]bool{}
	for _, sl := range d.md.Slots {
		key := strconv.Itoa(sl.Slot)
		for _, h := range sv.Hints[key] {
			k := [4]int64{int64(h.FindingPlayer), h.Location, int64(h.ReceivingPlayer), h.Item}
			if !seen[k] {
				seen[k] = true
				out.Hints = append(out.Hints, d.hint(sv, h))
			}
		}
		// Item links' group slots carry hints but no world of their own, as on WebHost.
		if sl.Type != "player" {
			continue
		}
		row := PlayerRow{Slot: sl.Slot, Name: d.name(sv, sl.Slot), Game: sl.Game,
			Checked: len(sv.LocationChecks[key]), Total: len(d.md.Locations[key])}
		status := sv.ClientStatus[key]
		row.Status = cmp.Or(statusLabels[status], "Unknown State")
		row.Percent = percent(row.Checked, row.Total)
		if ts := sv.LastActivity[key]; ts > 0 {
			row.LastActivity = time.Unix(0, int64(ts*float64(time.Second)))
		}
		out.Players = append(out.Players, row)

		out.Total.Players++
		out.Total.Checked += row.Checked
		out.Total.Locations += row.Total
		if status == goal {
			out.Total.Completed++
		}
	}
	out.Total.Percent = percent(out.Total.Checked, out.Total.Locations)
	return out, nil
}

// ErrNoSuchPlayer is for a slot number the room doesn't have.
var ErrNoSuchPlayer = errors.New("no such player in this room")

func (s *Service) Player(ctx context.Context, id string, slot int) (Player, error) {
	d, sv, err := s.load(ctx, id)
	if err != nil {
		return Player{}, err
	}
	sl, ok := d.slots[slot]
	if !ok || sl.Type != "player" {
		return Player{}, ErrNoSuchPlayer
	}
	key := strconv.Itoa(slot)
	p := Player{Slot: slot, Name: d.name(sv, slot), Game: sl.Game,
		Checked: len(sv.LocationChecks[key]), Total: len(d.md.Locations[key])}
	p.Percent = percent(p.Checked, p.Total)

	// Starting items come first in the received order, as on WebHost.
	counts, last, flags := map[int64]int{}, map[int64]int{}, map[int64]int{}
	order := 0
	for _, item := range d.md.Precollected[key] {
		counts[item]++
		last[item] = order
		flags[item] |= d.placedFlags[slot][item]
		order++
	}
	for _, it := range sv.ReceivedItems[key] {
		counts[it[0]]++
		last[it[0]] = order
		flags[it[0]] |= int(it[3])
		order++
	}
	for item, n := range counts {
		p.Items = append(p.Items, ItemRow{Name: d.itemName(slot, item), Class: ItemClass(flags[item]),
			Count: n, LastOrder: last[item]})
	}
	slices.SortFunc(p.Items, func(a, b ItemRow) int { return cmp.Compare(a.Name, b.Name) })

	checked := map[int64]bool{}
	for _, loc := range sv.LocationChecks[key] {
		checked[loc] = true
	}
	for locKey := range d.md.Locations[key] {
		loc, err := strconv.ParseInt(locKey, 10, 64)
		if err != nil {
			continue
		}
		p.Locations = append(p.Locations, LocationRow{Name: d.locationName(slot, loc), Checked: checked[loc]})
	}
	slices.SortFunc(p.Locations, func(a, b LocationRow) int { return cmp.Compare(a.Name, b.Name) })

	for _, h := range sv.Hints[key] {
		p.Hints = append(p.Hints, d.hint(sv, h))
	}
	return p, nil
}

func (d *data) hint(sv apexport.Save, h apexport.Hint) HintRow {
	entrance := h.Entrance
	if entrance == "" {
		entrance = "Vanilla"
	}
	return HintRow{
		FinderSlot: h.FindingPlayer, ReceiverSlot: h.ReceivingPlayer,
		Finder: d.name(sv, h.FindingPlayer), Receiver: d.name(sv, h.ReceivingPlayer),
		Item:      d.itemName(h.ReceivingPlayer, h.Item),
		Location:  d.locationName(h.FindingPlayer, h.Location),
		ItemClass: ItemClass(h.ItemFlags),
		Game:      d.slots[h.FindingPlayer].Game,
		Entrance:  entrance, Found: h.Found,
	}
}

// Item flags, from NetUtils.ItemClassification as sent on the wire.
const (
	flagProgression = 1
	flagUseful      = 2
	flagTrap        = 4
)

// ItemClass is the CSS class for an item with these flags.
func ItemClass(flags int) string {
	switch {
	case flags&flagProgression != 0:
		return "item progression"
	case flags&flagTrap != 0:
		return "item trap"
	case flags&flagUseful != 0:
		return "item useful"
	}
	return "item"
}

// Catalog is what one player can ask a hint for: the items the seed placed for them and the
// locations of their world.
type Catalog struct {
	Items     []CatalogItem
	Locations []CatalogLocation
}

type CatalogItem struct {
	ID     int64
	Name   string
	Class  string
	Copies int
}

type CatalogLocation struct {
	ID   int64
	Name string
}

// Catalog leaves out starting items: there is no location to hint for them.
func (s *Service) Catalog(ctx context.Context, id string, slot int) (Catalog, error) {
	r := s.entry(id)
	r.mu.Lock()
	err := s.loadData(ctx, r, id)
	d := r.data
	r.mu.Unlock()
	if err != nil {
		return Catalog{}, err
	}
	sl, ok := d.slots[slot]
	if !ok || sl.Type != "player" {
		return Catalog{}, ErrNoSuchPlayer
	}
	copies := map[int64]int{}
	for _, locs := range d.md.Locations {
		for _, pl := range locs {
			if pl.Receiver == slot {
				copies[pl.Item]++
			}
		}
	}
	var c Catalog
	for item, n := range copies {
		c.Items = append(c.Items, CatalogItem{ID: item, Name: d.itemName(slot, item),
			Class: ItemClass(d.placedFlags[slot][item]), Copies: n})
	}
	slices.SortFunc(c.Items, func(a, b CatalogItem) int { return cmp.Compare(a.Name, b.Name) })
	for locKey := range d.md.Locations[strconv.Itoa(slot)] {
		loc, err := strconv.ParseInt(locKey, 10, 64)
		if err != nil {
			continue
		}
		c.Locations = append(c.Locations, CatalogLocation{ID: loc, Name: d.locationName(slot, loc)})
	}
	slices.SortFunc(c.Locations, func(a, b CatalogLocation) int { return cmp.Compare(a.Name, b.Name) })
	return c, nil
}
