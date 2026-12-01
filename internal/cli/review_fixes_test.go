package cli

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/zhangmanman/x-monitor/internal/config"
	"github.com/zhangmanman/x-monitor/internal/lockfile"
	"github.com/zhangmanman/x-monitor/internal/source"
	"github.com/zhangmanman/x-monitor/internal/state"
)

// Fix: a valid config that became empty (last account removed) must be
// adopted on reload, not silently ignored.
func TestReloadAdoptsEmptyButValidConfig(t *testing.T) {
	cfgDir, _ := isolate(t)
	cfgPath := filepath.Join(cfgDir, "x-monitor", "config.toml")

	prev := config.Default()
	_ = prev.AddFeed(config.Feed{ScreenName: "one"})
	_ = prev.SetWebhook("generic", "https://example.com/hook")

	// valid TOML with no accounts, but a channel still configured
	if err := os.MkdirAll(filepath.Dir(cfgPath), 0o755); err != nil {
		t.Fatal(err)
	}
	content := "interval_seconds = 1800\n[notify]\ngeneric_webhook = \"https://example.com/hook\"\n"
	if err := os.WriteFile(cfgPath, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}

	got := reloadConfig(prev, io.Discard)
	if len(got.Feeds) != 0 {
		t.Fatalf("reload should adopt the emptied feed list, got %+v", got.Feeds)
	}
}

// Fix: test must exit non-zero when any configured channel fails.
func TestTestExitsNonZeroOnPartialFailure(t *testing.T) {
	good := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`{"errcode":0}`))
	}))
	defer good.Close()
	bad := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`{"code":19001,"msg":"invalid"}`))
	}))
	defer bad.Close()

	isolate(t)
	run(t, "webhook", "wecom", good.URL)
	run(t, "webhook", "feishu", bad.URL)

	code, _, errb := run(t, "test")
	if code != 1 {
		t.Fatalf("exit = %d, want 1 when feishu failed (err=%q)", code, errb)
	}
	if !strings.Contains(errb, "feishu") {
		t.Errorf("stderr should name the failing channel: %q", errb)
	}
}

// Fix: `once` must refuse to run while `run` holds the state lock.
func TestOnceRefusesWhenAnotherInstanceRuns(t *testing.T) {
	_, stDir := isolate(t)
	fakeSrc(t, []source.Tweet{{ID: "1", AuthorScreenName: "a"}}, nil)
	run(t, "webhook", "generic", "https://example.com/hook")
	run(t, "add", "a")

	lockPath := filepath.Join(stDir, "x-monitor", "lock")
	held, err := lockfile.Acquire(lockPath)
	if err != nil {
		t.Fatalf("hold lock: %v", err)
	}
	defer held.Release()

	code, _, errb := run(t, "once")
	if code != 1 {
		t.Fatalf("exit = %d, want 1 while the lock is held", code)
	}
	if !strings.Contains(errb, "another x-monitor") {
		t.Errorf("stderr = %q, want a lock explanation", errb)
	}
}

// Guard: after the lock is released, once works again.
func TestOnceWorksWhenLockFree(t *testing.T) {
	isolate(t)
	fakeSrc(t, []source.Tweet{{ID: "1", AuthorScreenName: "a"}}, nil)
	run(t, "webhook", "generic", "https://example.com/hook")
	run(t, "add", "a")

	if code, _, errb := run(t, "once"); code != 0 {
		t.Fatalf("exit = %d, err=%q", code, errb)
	}
}

// Guard: the loop holds the lock for its lifetime and releases on exit.
func TestRunLoopReleasesLock(t *testing.T) {
	_, stDir := isolate(t)
	fakeSrc(t, nil, nil)

	c := config.Default()
	c.IntervalSeconds = 1
	_ = c.AddFeed(config.Feed{ScreenName: "a"})
	_ = c.SetWebhook("generic", "https://example.com/hook")

	ctx, cancel := context.WithCancel(context.Background())
	go func() {
		time.Sleep(300 * time.Millisecond)
		cancel()
	}()
	var out, errb bytes.Buffer
	if code := loop(ctx, c, state.NewInMemory(), &out, &errb); code != 0 {
		t.Fatalf("loop exit = %d, stderr = %s", code, errb.String())
	}
	l, err := lockfile.Acquire(filepath.Join(stDir, "x-monitor", "lock"))
	if err != nil {
		t.Fatalf("lock should be free after the loop exits: %v", err)
	}
	l.Release()
}

// Fix: `once` must exit non-zero when every account fails to fetch, so a cron
// job notices instead of reporting success.
func TestOnceExitsNonZeroWhenAllFeedsFail(t *testing.T) {
	isolate(t)
	fakeSrc(t, nil, context.DeadlineExceeded)
	run(t, "webhook", "generic", "https://example.com/hook")
	run(t, "add", "a")
	code, _, errb := run(t, "once")
	if code != 1 {
		t.Fatalf("exit = %d, want 1 when every feed fetch failed (err=%q)", code, errb)
	}
}

// Guard: a partial fetch failure is still a successful cycle.
func TestOnceStaysZeroWhenSomeFeedsFail(t *testing.T) {
	isolate(t)
	run(t, "webhook", "generic", "https://example.com/hook")
	run(t, "add", "a")
	run(t, "add", "b")

	old := sourceFactory
	t.Cleanup(func() { sourceFactory = old })
	sourceFactory = func(string) source.Source { return &partialSource{} }

	code, _, _ := run(t, "once")
	if code != 0 {
		t.Fatalf("exit = %d, want 0 when only some feeds fail", code)
	}
}

type partialSource struct{}

func (p *partialSource) Fetch(_ context.Context, name string, _ int) ([]source.Tweet, error) {
	if name == "a" {
		return nil, context.DeadlineExceeded
	}
	return []source.Tweet{{ID: "1", AuthorScreenName: name}}, nil
}
