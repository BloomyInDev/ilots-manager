// Package rooms turns an uploaded seed into a hosted room: files on disk, rows in the DB, a process.
package rooms

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/rand"
	"encoding/base32"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/bloomyindev/ilots-manager/internal/db"
	"github.com/bloomyindev/ilots-manager/internal/models"
	"github.com/bloomyindev/ilots-manager/internal/services/apexport"
	"github.com/bloomyindev/ilots-manager/internal/services/entrypoints"
	"github.com/bloomyindev/ilots-manager/internal/services/observer"
	"github.com/bloomyindev/ilots-manager/internal/services/runner"
)

const multidataFile = "multidata.json"

var (
	ErrNotAMultiworld = errors.New("not a generated Archipelago multiworld")
	ErrNoSuchFile     = errors.New("no such file in this room")
)

// TooNewError is a seed that needs a newer MultiServer than the rooms run.
type TooNewError struct{ Needs, Runs string }

func (e *TooNewError) Error() string {
	return "the seed needs Archipelago " + e.Needs + ", the server runs " + e.Runs
}

type Service struct {
	DB          *db.DB
	Exporter    apexport.Exporter
	Runner      *runner.Runner
	Observer    *observer.Observer
	Entrypoints *entrypoints.Service
	Dir         string
	// Changed runs when a room's State or addresses change.
	Changed func(id string)

	mu       sync.Mutex
	starting map[string]bool
	failed   map[string]bool

	passwordMu sync.Mutex
}

// State is how far a room's server is from taking players.
type State string

const (
	Asleep   State = "asleep"
	Starting State = "starting"
	Running  State = "running"
)

// File is a download players need, such as a patch, read from inside the uploaded zip.
type File struct {
	Name string
	Size uint64
}

// Create takes ext from the uploaded name: MultiServer picks its reader from the extension.
// entrypoints maps entry point names to on or off; nil means the defaults.
func (s *Service) Create(ctx context.Context, ownerID int64, name, password, ext string, upload io.Reader,
	entrypoints map[string]bool) (models.Room, error) {
	ext = strings.ToLower(ext)
	if ext != ".zip" && ext != ".archipelago" {
		return models.Room{}, ErrNotAMultiworld
	}

	id, err := randomString(8)
	if err != nil {
		return models.Room{}, err
	}
	dir := s.roomDir(id)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return models.Room{}, err
	}
	if entrypoints == nil {
		entrypoints = s.Entrypoints.Defaults()
	}
	room, err := s.create(ctx, id, ownerID, name, password, filepath.Join(dir, "seed"+ext), upload, entrypoints)
	if err != nil {
		_ = os.RemoveAll(dir)
	}
	return room, err
}

func (s *Service) create(ctx context.Context, id string, ownerID int64, name, password, seed string, upload io.Reader,
	entrypoints map[string]bool) (models.Room, error) {
	if err := writeFile(seed, upload); err != nil {
		return models.Room{}, err
	}
	md, err := s.Exporter.Multidata(ctx, seed)
	if err != nil {
		return models.Room{}, fmt.Errorf("%w: %v", ErrNotAMultiworld, err)
	}
	if md.TooNew() {
		return models.Room{}, &TooNewError{Needs: apexport.VersionString(md.MinimumServer),
			Runs: apexport.VersionString(md.ServerVersion)}
	}
	serverPassword, err := randomString(16)
	if err != nil {
		return models.Room{}, err
	}

	if err := writeJSON(filepath.Join(filepath.Dir(seed), multidataFile), md); err != nil {
		return models.Room{}, err
	}

	slots := make([]models.Slot, len(md.Slots))
	for i, sl := range md.Slots {
		slots[i] = models.Slot{Slot: sl.Slot, Name: sl.Name, Game: sl.Game, Type: sl.Type}
	}

	room := models.Room{ID: id, Name: name, Password: password, ServerPassword: serverPassword,
		SeedName: md.SeedName, APVersion: md.VersionString(), OwnerID: &ownerID, CreatedAt: time.Now()}
	if err := s.DB.CreateRoom(room, slots); err != nil {
		return models.Room{}, err
	}
	if err := s.Entrypoints.Choose(id, entrypoints); err != nil {
		_ = s.DB.DeleteRoom(id)
		return models.Room{}, err
	}
	return room, nil
}

func (s *Service) Room(id string) (models.Room, []models.Slot, error) {
	room, err := s.DB.Room(id)
	if err != nil {
		return models.Room{}, nil, err
	}
	slots, err := s.DB.Slots(id)
	return room, slots, err
}

func (s *Service) List() ([]models.Room, error) { return s.DB.Rooms() }

func (s *Service) OwnedBy(userID int64) ([]models.Room, error) { return s.DB.RoomsOwnedBy(userID) }

func (s *Service) Running(id string) bool { return s.Runner.Running(id) }

func (s *Service) State(id string) State {
	s.mu.Lock()
	starting := s.starting[id]
	s.mu.Unlock()
	switch {
	case starting:
		return Starting
	case s.Runner.Ready(id):
		return Running
	case s.Runner.Running(id):
		return Starting
	}
	return Asleep
}

func (s *Service) Ready(id string) bool { return s.State(id) == Running }

// Port is the running room's private port, for clients of our own.
func (s *Service) Port(id string) (int, bool) { return s.Runner.Port(id) }

// WakeFailed is true when the last WakeAsync of the room failed.
func (s *Service) WakeFailed(id string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.failed[id]
}

// WakeAsync starts a sleeping room in the background; State and Changed follow its progress.
func (s *Service) WakeAsync(room models.Room) {
	s.mu.Lock()
	if s.starting[room.ID] || s.Runner.Ready(room.ID) {
		s.mu.Unlock()
		return
	}
	if s.starting == nil {
		s.starting, s.failed = map[string]bool{}, map[string]bool{}
	}
	s.starting[room.ID] = true
	delete(s.failed, room.ID)
	s.mu.Unlock()
	s.changed(room.ID)

	go func() {
		_, err := s.Wake(context.Background(), room)
		if err != nil {
			slog.Error("wake room", "room", room.ID, "err", err)
		}
		s.mu.Lock()
		delete(s.starting, room.ID)
		if err != nil {
			s.failed[room.ID] = true
		}
		s.mu.Unlock()
		s.changed(room.ID)
	}()
}

func (s *Service) changed(id string) {
	if s.Changed != nil {
		s.Changed(id)
	}
}

// Wake starts the room if needed and returns its private port, the one the proxy relays to.
func (s *Service) Wake(ctx context.Context, room models.Room) (int, error) {
	seed, err := s.seedPath(room.ID)
	if err != nil {
		return 0, err
	}
	port, err := s.Runner.Ensure(ctx, runner.Room{ID: room.ID, Password: room.Password,
		ServerPassword: room.ServerPassword, Seed: seed, LogFile: s.logPath(room.ID),
		BeforeReady: func() { s.syncPassword(room.ID) }})
	if err != nil {
		return 0, err
	}
	if err := s.Entrypoints.Acquire(room.ID); err != nil {
		return 0, err
	}
	// The page shows addresses once running; pool ones only exist from here.
	s.changed(room.ID)
	slots, err := s.DB.Slots(room.ID)
	if err != nil || len(slots) == 0 {
		return port, err
	}
	return port, s.watch(room.ID, port, slots[0].Name)
}

// SetEntrypoint turns an entry point on or off for the room, leasing or dropping its address now.
func (s *Service) SetEntrypoint(id, name string, enabled bool) error {
	return s.Entrypoints.Set(id, name, enabled, s.Running(id))
}

// Addresses are where players connect; a wake pool only has one for a running room.
func (s *Service) Addresses(id string) ([]entrypoints.Address, error) {
	return s.Entrypoints.Addresses(id)
}

// Multidata is kept next to the seed at upload; rooms from before that get it on first use.
func (s *Service) Multidata(ctx context.Context, id string) (apexport.Multidata, error) {
	var md apexport.Multidata
	path := filepath.Join(s.roomDir(id), multidataFile)
	data, err := os.ReadFile(path)
	if err == nil {
		return md, json.Unmarshal(data, &md)
	}
	if !errors.Is(err, os.ErrNotExist) {
		return md, err
	}
	seed, err := s.seedPath(id)
	if err != nil {
		return md, err
	}
	if md, err = s.Exporter.Multidata(ctx, seed); err != nil {
		return md, err
	}
	return md, writeJSON(path, md)
}

func (s *Service) SavePath(id string) string { return filepath.Join(s.roomDir(id), "seed.apsave") }

// RequestSave asks a running room to write its save now; false when it sleeps.
func (s *Service) RequestSave(id string) bool { return s.Runner.Command(id, "/save") }

// Console types a server command, as the owner would in MultiServer's terminal; false when asleep.
func (s *Service) Console(id, line string) bool { return s.Runner.Command(id, line) }

// ServerLog is the end of the room's server output, at most limit bytes, cut at a line start.
func (s *Service) ServerLog(id string, limit int64) (string, error) {
	f, err := os.Open(s.logPath(id))
	if errors.Is(err, os.ErrNotExist) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil {
		return "", err
	}
	start := max(fi.Size()-limit, 0)
	data := make([]byte, fi.Size()-start)
	if _, err := f.ReadAt(data, start); err != nil && !errors.Is(err, io.EOF) {
		return "", err
	}
	if start > 0 {
		if i := bytes.IndexByte(data, '\n'); i >= 0 {
			data = data[i+1:]
		}
	}
	return string(data), nil
}

type PlayerState struct {
	Online   bool `json:"online"`
	Goal     bool `json:"goal"`
	Released bool `json:"released"`
}

// PlayerStates is who is online now, and who finished even while the room sleeps.
func (s *Service) PlayerStates(id string) (map[int]PlayerState, error) {
	slots, err := s.DB.Slots(id)
	if err != nil {
		return nil, err
	}
	live := s.Observer.States(id)
	states := make(map[int]PlayerState, len(slots))
	for _, sl := range slots {
		now := live[sl.Slot]
		states[sl.Slot] = PlayerState{Online: now.Online, Goal: now.Goal || sl.Goal, Released: sl.Released}
	}
	return states, nil
}

// Stop puts the room to sleep now; MultiServer saves on its way out. The next connection wakes it.
func (s *Service) Stop(id string) {
	s.Observer.Forget(id)
	s.Runner.Stop(id, 10*time.Second)
}

// Delete removes the folder last: if the row cannot go, the room stays whole rather than half gone.
func (s *Service) Delete(id string) error {
	s.Stop(id)
	if err := s.DB.DeleteRoom(id); err != nil {
		return err
	}
	return os.RemoveAll(s.roomDir(id))
}

// Files lists the zip's player downloads. The spoiler is left out: only the owner may read it.
func (s *Service) Files(id string) ([]File, error) {
	zr, err := s.openZip(id)
	if err != nil || zr == nil {
		return nil, err
	}
	defer zr.Close()

	var files []File
	for _, f := range zr.File {
		if f.FileInfo().IsDir() || isServerOnly(f.Name) {
			continue
		}
		files = append(files, File{Name: f.Name, Size: f.UncompressedSize64})
	}
	return files, nil
}

// OpenFile serves one entry of the zip by name; spoiler says whether the caller may read the spoiler.
func (s *Service) OpenFile(id, name string, spoiler bool) (io.ReadCloser, error) {
	if strings.HasSuffix(name, ".archipelago") || (isSpoiler(name) && !spoiler) {
		return nil, ErrNoSuchFile
	}
	zr, err := s.openZip(id)
	if err != nil {
		return nil, err
	}
	if zr == nil {
		return nil, ErrNoSuchFile
	}
	for _, f := range zr.File {
		if f.Name == name {
			rc, err := f.Open()
			if err != nil {
				zr.Close()
				return nil, err
			}
			return readCloser{rc, zr}, nil
		}
	}
	zr.Close()
	return nil, ErrNoSuchFile
}

func (s *Service) SpoilerName(id string) string {
	zr, err := s.openZip(id)
	if err != nil || zr == nil {
		return ""
	}
	defer zr.Close()
	for _, f := range zr.File {
		if isSpoiler(f.Name) {
			return f.Name
		}
	}
	return ""
}

// openZip returns nil, nil for a room uploaded as a bare .archipelago: it has no downloads.
func (s *Service) openZip(id string) (*zip.ReadCloser, error) {
	seed, err := s.seedPath(id)
	if err != nil || filepath.Ext(seed) != ".zip" {
		return nil, err
	}
	return zip.OpenReader(seed)
}

func (s *Service) seedPath(id string) (string, error) {
	for _, ext := range []string{".zip", ".archipelago"} {
		p := filepath.Join(s.roomDir(id), "seed"+ext)
		if _, err := os.Stat(p); err == nil {
			return p, nil
		}
	}
	return "", fmt.Errorf("room %s has no seed on disk", id)
}

func (s *Service) roomDir(id string) string { return filepath.Join(s.Dir, id) }

func (s *Service) logPath(id string) string { return filepath.Join(s.roomDir(id), "server.log") }

func isSpoiler(name string) bool { return strings.HasSuffix(name, "_Spoiler.txt") }

func isServerOnly(name string) bool {
	return strings.HasSuffix(name, ".archipelago") || isSpoiler(name)
}

type readCloser struct {
	io.ReadCloser
	zip *zip.ReadCloser
}

func (r readCloser) Close() error { return errors.Join(r.ReadCloser.Close(), r.zip.Close()) }

func writeJSON(path string, v any) error {
	data, err := json.Marshal(v)
	if err != nil {
		return err
	}
	return os.WriteFile(path, data, 0o600)
}

func writeFile(path string, src io.Reader) error {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	if _, err := io.Copy(f, src); err != nil {
		_ = f.Close()
		return err
	}
	return f.Close()
}

var idEncoding = base32.NewEncoding("abcdefghijklmnopqrstuvwxyz234567").WithPadding(base32.NoPadding)

func randomString(n int) (string, error) {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return idEncoding.EncodeToString(b)[:n], nil
}
