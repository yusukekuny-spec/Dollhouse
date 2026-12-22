// Package state keeps what must survive a restart: the choice in use, the
// choices before it, and the keys of the people and apps that may connect.
package state

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/base32"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"syscall"
	"time"

	"dollhouse/engine/internal/adapter"
)

const (
	schema      = 1
	keepChoices = 10
	// LocalAddress is used until setup is told to serve the network.
	LocalAddress   = "127.0.0.1:8411"
	NetworkAddress = "0.0.0.0:8411"
)

// Choice is one working setup, with what the user asked for and what came of it.
type Choice struct {
	Asked       adapter.Settings `json:"asked"`
	Config      adapter.Config   `json:"config"`
	Fingerprint string           `json:"fingerprint"` // of the computer it was made on
	At          time.Time        `json:"at"`
	TokensPerS  float64          `json:"tokens_per_s,omitempty"` // from the test message, a rough figure
}

// Serving is what the shared address needs to reach the running engine.
type Serving struct {
	Endpoint adapter.Endpoint `json:"endpoint"`
	Model    string           `json:"model"`
	Context  int              `json:"context"`
	Images   bool             `json:"images"`
}

type State struct {
	Schema   int      `json:"schema"`
	Listen   string   `json:"listen"`
	Models   string   `json:"models"`
	Current  *Choice  `json:"current,omitempty"`
	Previous []Choice `json:"previous,omitempty"` // newest last
	Serving  *Serving `json:"serving,omitempty"`  // nil while stopped
}

// Key is one person or app. Only the key's fingerprint is kept.
type Key struct {
	Name    string    `json:"name"`
	SHA256  string    `json:"sha256"`
	Created time.Time `json:"created"`
}

// Store is the engine's folder.
type Store struct{ Home string }

// DefaultHome is /var/lib for the system's own account and the user's data folder otherwise.
func DefaultHome() (string, error) {
	if h := os.Getenv("ENGINE_HOME"); h != "" {
		return filepath.Abs(h)
	}
	if os.Geteuid() == 0 {
		return "/var/lib/dollhouse-engine", nil
	}
	if d := os.Getenv("XDG_DATA_HOME"); filepath.IsAbs(d) {
		return filepath.Join(d, "dollhouse-engine"), nil
	}
	h, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(h, ".local", "share", "dollhouse-engine"), nil
}

func (s Store) Path(name string) string { return filepath.Join(s.Home, name) }

func (s Store) Paths(st State) adapter.Paths {
	return adapter.Paths{Engines: s.Path("engines"), Models: st.Models, State: s.Path("run")}
}

// Lock lets one command change things at a time. Call the result to release it.
func (s Store) Lock() (func(), error) {
	if err := os.MkdirAll(s.Home, 0o700); err != nil {
		return nil, err
	}
	f, err := os.OpenFile(s.Path("lock"), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		f.Close()
		return nil, errors.New("another engine command is still working; wait for it to finish")
	}
	return func() { f.Close() }, nil
}

func (s Store) Load() (State, error) {
	st := State{Schema: schema, Listen: LocalAddress, Models: s.Path("models")}
	if err := s.read("state.json", &st); err != nil {
		return st, err
	}
	if st.Schema > schema {
		return st, fmt.Errorf("%s was written by a newer version of this program", s.Path("state.json"))
	}
	return st, nil
}

func (s Store) Save(st State) error { return s.write("state.json", st) }

// Use makes c the current choice and remembers the one before it.
func (st *State) Use(c Choice) {
	if st.Current != nil {
		st.Previous = append(st.Previous, *st.Current)
		if n := len(st.Previous) - keepChoices; n > 0 {
			st.Previous = slices.Delete(st.Previous, 0, n)
		}
	}
	st.Current = &c
}

// Undo returns to the choice before the current one.
func (st *State) Undo() {
	last := len(st.Previous) - 1
	st.Current = &st.Previous[last]
	st.Previous = st.Previous[:last:last]
}

func (s Store) read(name string, v any) error {
	b, err := os.ReadFile(s.Path(name))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if err := json.Unmarshal(b, v); err != nil {
		return fmt.Errorf("%s is damaged: %w", s.Path(name), err)
	}
	return nil
}

// write replaces a file in one step, so a power cut leaves the old or the new one.
func (s Store) write(name string, v any) error {
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(s.Home, 0o700); err != nil {
		return err
	}
	f, err := os.CreateTemp(s.Home, "."+name+"-") // made readable by its owner only
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	_, err = f.Write(append(b, '\n'))
	if err = errors.Join(err, f.Sync(), f.Close()); err != nil {
		return err
	}
	return os.Rename(f.Name(), s.Path(name))
}

// --- keys

var keyName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9 ._-]{0,39}$`)

func NewSecret() string {
	b := make([]byte, 32)
	rand.Read(b) // never fails
	return "eng_" + strings.ToLower(base32.StdEncoding.WithPadding(base32.NoPadding).EncodeToString(b))
}

func fingerprint(secret string) string {
	sum := sha256.Sum256([]byte(secret))
	return hex.EncodeToString(sum[:])
}

func (s Store) Keys() ([]Key, error) {
	var keys []Key
	err := s.read("keys.json", &keys)
	return keys, err
}

// AddKey makes a key for a person or app. The key itself is returned once and not kept.
func (s Store) AddKey(name string) (string, error) {
	if !keyName.MatchString(name) {
		return "", errors.New("a name has up to 40 letters, numbers, spaces, dots, dashes or underscores")
	}
	keys, err := s.Keys()
	if err != nil {
		return "", err
	}
	if slices.ContainsFunc(keys, func(k Key) bool { return strings.EqualFold(k.Name, name) }) {
		return "", fmt.Errorf("%q already has a key. To replace it, first run: engine connect --remove %q", name, name)
	}
	secret := NewSecret()
	keys = append(keys, Key{Name: name, SHA256: fingerprint(secret), Created: time.Now().UTC().Truncate(time.Second)})
	return secret, s.write("keys.json", keys)
}

func (s Store) RemoveKey(name string) error {
	keys, err := s.Keys()
	if err != nil {
		return err
	}
	left := slices.DeleteFunc(slices.Clone(keys), func(k Key) bool { return strings.EqualFold(k.Name, name) })
	if len(left) == len(keys) {
		return fmt.Errorf("nobody named %q has a key", name)
	}
	return s.write("keys.json", left)
}

// Owner says whose key this is.
func (s Store) Owner(secret string) (string, bool) {
	if secret == "" {
		return "", false
	}
	keys, err := s.Keys()
	if err != nil {
		return "", false
	}
	// The fingerprints are compared, not the keys, so timing tells nothing useful.
	want := fingerprint(secret)
	for _, k := range keys {
		if k.SHA256 == want {
			return k.Name, true
		}
	}
	return "", false
}
