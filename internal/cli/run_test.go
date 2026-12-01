package cli

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/zhangmanman/x-monitor/internal/config"
	"github.com/zhangmanman/x-monitor/internal/source"
	"github.com/zhangmanman/x-monitor/internal/state"
)

// recordingSource records which feeds were polled.
type recordingSource struct {
	mu    sync.Mutex
	feeds []string
}

func (r *recordingSource) Fetch(_ context.Context, name string, _ int) ([]source.Tweet, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.feeds = append(r.feeds, name)
	return nil, nil
}

func (r *recordingSource) polled() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]string(nil), r.feeds...)
}

func TestRunLoopReloadsConfig(t *testing.T) {
	cfgDir, stDir := isolate(t)
	t.Setenv("XDG_STATE_HOME", stDir)

	cfgPath := filepath.Join(cfgDir, "x-monitor", "config.toml")
	c := config.Default()
	c.IntervalSeconds = 1
	_ = c.AddFeed(config.Feed{ScreenName: "one"})
	_ = c.SetWebhook("generic", "https://example.com/hook")
	if err := c.Save(cfgPath); err != nil {
		t.Fatal(err)
	}

	rec := &recordingSource{}
	old := sourceFactory
	t.Cleanup(func() { sourceFactory = old })
	sourceFactory = func(string) source.Source { return rec }

	// Add a second account after the loop has started.
	go func() {
		time.Sleep(300 * time.Millisecond)
		c2, _ := config.Load(cfgPath)
		_ = c2.AddFeed(config.Feed{ScreenName: "two"})
		_ = c2.Save(cfgPath)
	}()

	ctx, cancel := context.WithTimeout(context.Background(), 2500*time.Millisecond)
	defer cancel()

	var out, errb bytes.Buffer
	code := loop(ctx, c, state.NewInMemory(), &out, &errb)
	if code != 0 {
		t.Fatalf("loop exit = %d, stderr=%s", code, errb.String())
	}

	polled := rec.polled()
	if !contains(polled, "one") {
		t.Fatalf("feed one never polled; polled=%v", polled)
	}
	if !contains(polled, "two") {
		t.Fatalf("feed two (added at runtime) never polled; polled=%v", polled)
	}
}

func TestRunLoopKeepsPreviousConfigWhenDiskIsBroken(t *testing.T) {
	cfgDir, _ := isolate(t)
	cfgPath := filepath.Join(cfgDir, "x-monitor", "config.toml")

	c := config.Default()
	c.IntervalSeconds = 1
	_ = c.AddFeed(config.Feed{ScreenName: "good"})
	_ = c.SetWebhook("generic", "https://example.com/hook")
	if err := c.Save(cfgPath); err != nil {
		t.Fatal(err)
	}

	rec := &recordingSource{}
	old := sourceFactory
	t.Cleanup(func() { sourceFactory = old })
	sourceFactory = func(string) source.Source { return rec }

	go func() {
		time.Sleep(300 * time.Millisecond)
		_ = os.WriteFile(cfgPath, []byte("this is = = not toml ["), 0o644)
	}()

	ctx, cancel := context.WithTimeout(context.Background(), 2500*time.Millisecond)
	defer cancel()

	var out, errb bytes.Buffer
	code := loop(ctx, c, state.NewInMemory(), &out, &errb)
	if code != 0 {
		t.Fatalf("loop must not abort on a broken config file, exit=%d", code)
	}
	polled := rec.polled()
	if !contains(polled, "good") {
		t.Fatalf("previous config should keep polling; polled=%v", polled)
	}
	if len(polled) < 2 {
		t.Errorf("loop should have run at least two cycles; polled=%v", polled)
	}
	if !bytes.Contains(errb.Bytes(), []byte("keeping previous")) {
		t.Errorf("stderr should say it kept the previous config, got %q", errb.String())
	}
}

func contains(xs []string, want string) bool {
	for _, x := range xs {
		if x == want {
			return true
		}
	}
	return false
}
