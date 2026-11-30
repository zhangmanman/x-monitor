package state

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLoadMissingReturnsEmpty(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state.json")
	s, err := Load(path)
	if err != nil {
		t.Fatalf("Load missing: %v", err)
	}
	if len(s.Feeds) != 0 {
		t.Errorf("want empty feeds, got %v", s.Feeds)
	}
}

func TestSaveLoadRoundTrip(t *testing.T) {
	path := filepath.Join(t.TempDir(), "nested", "state.json")
	s := newStore()
	s.Set("elonmusk", FeedState{Initialized: true, LastIDs: []string{"1", "2"}})
	if err := s.Save(path); err != nil {
		t.Fatalf("Save: %v", err)
	}

	got, err := Load(path)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	st, ok := got.Get("elonmusk")
	if !ok {
		t.Fatal("feed missing after round trip")
	}
	if !st.Initialized || len(st.LastIDs) != 2 {
		t.Errorf("state = %+v", st)
	}
}

func TestCorruptedFileIsBackedUp(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "state.json")
	if err := os.WriteFile(path, []byte("{not json"), 0o644); err != nil {
		t.Fatal(err)
	}

	s, err := Load(path)
	if err == nil {
		t.Fatal("want error for corrupt state")
	}
	if len(s.Feeds) != 0 {
		t.Errorf("corrupt load should give empty store, got %v", s.Feeds)
	}

	entries, _ := os.ReadDir(dir)
	var backups []string
	for _, e := range entries {
		if strings.Contains(e.Name(), ".bak.") {
			backups = append(backups, e.Name())
		}
	}
	if len(backups) != 1 {
		t.Fatalf("want 1 backup file, got %v", backups)
	}
	if _, statErr := os.Stat(path); !os.IsNotExist(statErr) {
		t.Error("original corrupt file should have been renamed away")
	}
}

func TestMarkSeenTrimsToMax(t *testing.T) {
	s := newStore()
	for i := 0; i < MaxLastIDs+1; i++ {
		s.MarkSeen("feed", fmt.Sprintf("id-%d", i))
	}
	st, _ := s.Get("feed")
	if len(st.LastIDs) != MaxLastIDs {
		t.Fatalf("want %d ids, got %d", MaxLastIDs, len(st.LastIDs))
	}
}

func TestMarkSeenIsIdempotent(t *testing.T) {
	s := newStore()
	s.MarkSeen("feed", "x")
	s.MarkSeen("feed", "x")
	st, _ := s.Get("feed")
	if len(st.LastIDs) != 1 {
		t.Errorf("duplicate id should not be appended, got %v", st.LastIDs)
	}
}

func TestSeen(t *testing.T) {
	s := newStore()
	if s.Seen("feed", "x") {
		t.Error("unknown feed should not look seen")
	}
	s.MarkSeen("feed", "x")
	if !s.Seen("feed", "x") {
		t.Error("x should be seen")
	}
	if s.Seen("feed", "y") {
		t.Error("y should not be seen")
	}
}

func TestPathHonoursXDG(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", "/custom/state")
	if got := Path(); got != "/custom/state/x-monitor/state.json" {
		t.Errorf("Path() = %q", got)
	}
}
