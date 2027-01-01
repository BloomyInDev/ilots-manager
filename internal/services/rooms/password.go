package rooms

import (
	"errors"
	"log/slog"
	"os"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/bloomyindev/ilots-manager/internal/services/observer"
)

var ErrBadPassword = errors.New("MultiServer can't take this password")

// passwordEcho is what MultiServer prints once it has run our /option command.
const passwordEcho = "Set option password to "

func (s *Service) Rename(id, name string) error {
	if err := s.DB.RenameRoom(id, name); err != nil {
		return err
	}
	s.changed(id)
	return nil
}

// SetPassword changes it for the page and the game at once. Whoever is connected stays in.
func (s *Service) SetPassword(id, password string) error {
	if !typeable(password) {
		return ErrBadPassword
	}
	if err := s.DB.SetRoomPassword(id, password); err != nil {
		return err
	}
	if _, err := s.typePassword(id); err != nil {
		return err
	}
	s.changed(id)
	return nil
}

// typePassword gives the room's MultiServer the password in the database: once a save exists, the
// one in it wins over the flag. typed is false when there was nothing to type or nobody to type to.
func (s *Service) typePassword(id string) (typed bool, err error) {
	// Two calls at once could otherwise type the older password last.
	s.passwordMu.Lock()
	defer s.passwordMu.Unlock()
	room, err := s.DB.Room(id)
	if err != nil {
		return false, err
	}
	s.Observer.SetPassword(id, room.Password)
	// A room created with a password the console can't take already has it in its save.
	if !typeable(room.Password) {
		return false, nil
	}
	return s.Runner.Command(id, "/option password "+shellQuote(room.Password)), nil
}

// syncPassword returns once MultiServer uses the database's password, so that the player who woke the
// room is not refused for knowing the new one.
func (s *Service) syncPassword(id string) {
	var start int64
	if fi, err := os.Stat(s.logPath(id)); err == nil {
		start = fi.Size()
	}
	typed, err := s.typePassword(id)
	if err != nil {
		slog.Error("set room password", "room", id, "err", err)
	}
	if !typed {
		return
	}
	for deadline := time.Now().Add(3 * time.Second); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
		if logged(s.logPath(id), start, passwordEcho) {
			return
		}
	}
	slog.Warn("room did not confirm its password", "room", id)
}

// watch holds passwordMu so that a password changed meanwhile reaches the observer either way.
func (s *Service) watch(id string, port int, slotName string) error {
	s.passwordMu.Lock()
	defer s.passwordMu.Unlock()
	room, err := s.DB.Room(id)
	if err != nil {
		return err
	}
	s.Observer.Watch(observer.Room{ID: id, Port: port, Password: room.Password, SlotName: slotName})
	return nil
}

func logged(path string, from int64, text string) bool {
	data, err := os.ReadFile(path)
	return err == nil && int64(len(data)) > from && strings.Contains(string(data[from:]), text)
}

// typeable: the console takes one line, and its /option reads these words as "no password".
func typeable(password string) bool {
	switch strings.ToLower(password) {
	case "none", "null", `""`, "''":
		return false
	}
	return utf8.ValidString(password) && !strings.ContainsFunc(password, unicode.IsControl)
}

// shellQuote quotes for Python's shlex, which MultiServer splits its commands with.
func shellQuote(s string) string { return "'" + strings.ReplaceAll(s, "'", `'"'"'`) + "'" }
