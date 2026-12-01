package state

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"
)

// MaxLastIDs bounds how many seen ids are retained per feed.
const MaxLastIDs = 500

// FeedState is the persisted bookkeeping for a single monitored account.
type FeedState struct {
	Initialized bool      `json:"initialized"`
	LastIDs     []string  `json:"last_ids"`
	UpdatedAt   time.Time `json:"updated_at"`
}

// Store is the whole persisted state document.
type Store struct {
	Version int                  `json:"version"`
	Feeds   map[string]FeedState `json:"feeds"`
}

// Dir returns the directory holding state.json, honouring XDG_STATE_HOME.
func Dir() string {
	if x := os.Getenv("XDG_STATE_HOME"); x != "" {
		return filepath.Join(x, "x-monitor")
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return filepath.Join(".", ".x-monitor")
	}
	return filepath.Join(home, ".local", "state", "x-monitor")
}

// Path returns the full path of state.json.
func Path() string { return filepath.Join(Dir(), "state.json") }

func newStore() *Store {
	return &Store{Version: 1, Feeds: map[string]FeedState{}}
}

// NewInMemory returns an empty store that is not bound to any file.
func NewInMemory() *Store { return newStore() }

// Load reads state from path. A missing file yields an empty Store and no
// error. A corrupted file is renamed aside and reported, with an empty Store
// returned so the caller can carry on.
func Load(path string) (*Store, error) {
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return newStore(), nil
	}
	if err != nil {
		return newStore(), err
	}

	s := newStore()
	if err := json.Unmarshal(data, s); err != nil {
		backup := fmt.Sprintf("%s.bak.%d", path, time.Now().Unix())
		if renameErr := os.Rename(path, backup); renameErr != nil {
			return newStore(), fmt.Errorf("state corrupt (%v) and could not back up: %v", err, renameErr)
		}
		return newStore(), fmt.Errorf("state corrupt, moved to %s: %w", backup, err)
	}
	if s.Feeds == nil {
		s.Feeds = map[string]FeedState{}
	}
	if s.Version == 0 {
		s.Version = 1
	}
	return s, nil
}

// Save writes the state atomically via a temp file and rename.
func (s *Store) Save(path string) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	data, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".state-*.json")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)

	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmpName, path)
}

// Get returns the state for feed.
func (s *Store) Get(feed string) (FeedState, bool) {
	st, ok := s.Feeds[feed]
	return st, ok
}

// Set stores st for feed.
func (s *Store) Set(feed string, st FeedState) {
	if s.Feeds == nil {
		s.Feeds = map[string]FeedState{}
	}
	st.UpdatedAt = time.Now().UTC()
	s.Feeds[feed] = st
}

// Seen reports whether id was already recorded for feed.
func (s *Store) Seen(feed, id string) bool {
	st, ok := s.Feeds[feed]
	if !ok {
		return false
	}
	for _, v := range st.LastIDs {
		if v == id {
			return true
		}
	}
	return false
}

// MarkSeen records id for feed, trimming the list to MaxLastIDs.
func (s *Store) MarkSeen(feed, id string) {
	st, _ := s.Get(feed)
	if st.Seen(id) {
		return
	}
	st.LastIDs = append(st.LastIDs, id)
	if len(st.LastIDs) > MaxLastIDs {
		st.LastIDs = st.LastIDs[len(st.LastIDs)-MaxLastIDs:]
	}
	s.Set(feed, st)
}

// Seen is the FeedState-local variant used by MarkSeen.
func (f FeedState) Seen(id string) bool {
	for _, v := range f.LastIDs {
		if v == id {
			return true
		}
	}
	return false
}
