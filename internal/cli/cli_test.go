package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/zhangmanman/x-monitor/internal/config"
	"github.com/zhangmanman/x-monitor/internal/source"
)

// TestMain removes the inter-account delay so the suite stays fast.
func TestMain(m *testing.M) {
	feedDelay = 0
	m.Run()
}

// isolate points XDG dirs at temp dirs and returns them.
func isolate(t *testing.T) (cfgDir, stDir string) {
	t.Helper()
	base := t.TempDir()
	cfgDir = filepath.Join(base, "config")
	stDir = filepath.Join(base, "state")
	t.Setenv("XDG_CONFIG_HOME", cfgDir)
	t.Setenv("XDG_STATE_HOME", stDir)
	return
}

// fakeSrc lets health/once/run avoid the network.
func fakeSrc(t *testing.T, tweets []source.Tweet, err error) {
	t.Helper()
	old := sourceFactory
	t.Cleanup(func() { sourceFactory = old })
	sourceFactory = func(string) source.Source { return &stubSource{tweets: tweets, err: err} }
}

type stubSource struct {
	tweets []source.Tweet
	err    error
}

func (s *stubSource) Fetch(context.Context, string, int) ([]source.Tweet, error) {
	return s.tweets, s.err
}

func run(t *testing.T, args ...string) (code int, stdout, stderr string) {
	t.Helper()
	var out, errb bytes.Buffer
	code = Run(args, &out, &errb)
	return code, out.String(), errb.String()
}

func TestHelpAndVersion(t *testing.T) {
	isolate(t)
	if code, out, _ := run(t, "help"); code != 0 || !strings.Contains(out, "Usage:") {
		t.Errorf("help: code=%d out=%q", code, out)
	}
	if code, out, _ := run(t, "version"); code != 0 || strings.TrimSpace(out) == "" {
		t.Errorf("version: code=%d out=%q", code, out)
	}
	if code, _, _ := run(t, "bogus"); code != 1 {
		t.Errorf("unknown command exit = %d, want 1", code)
	}
}

func TestAddAndList(t *testing.T) {
	isolate(t)
	if code, _, errb := run(t, "add", "ElonMusk", "--name", "Elon Musk"); code != 0 {
		t.Fatalf("add: code=%d err=%q", code, errb)
	}
	if code, _, _ := run(t, "add", "elonmusk"); code != 0 {
		t.Fatal("duplicate add should succeed")
	}

	cfg, err := config.Load(config.Path())
	if err != nil {
		t.Fatal(err)
	}
	if len(cfg.Feeds) != 1 || cfg.Feeds[0].ScreenName != "elonmusk" {
		t.Fatalf("feeds = %+v", cfg.Feeds)
	}

	code, out, _ := run(t, "list")
	if code != 0 || !strings.Contains(out, "@elonmusk") {
		t.Errorf("list: code=%d out=%q", code, out)
	}
}

func TestAddWithoutArg(t *testing.T) {
	isolate(t)
	if code, _, _ := run(t, "add"); code != 1 {
		t.Errorf("exit = %d, want 1", code)
	}
}

func TestRemove(t *testing.T) {
	isolate(t)
	run(t, "add", "foo")
	if code, _, _ := run(t, "remove", "bar"); code != 1 {
		t.Error("removing unknown account should exit 1")
	}
	if code, _, _ := run(t, "remove", "FOO"); code != 0 {
		t.Error("remove should be case-insensitive")
	}
}

func TestListMasksWebhook(t *testing.T) {
	isolate(t)
	run(t, "add", "foo")
	if code, _, _ := run(t, "webhook", "wecom", "https://example.com/hook/ABCDEF123456"); code != 0 {
		t.Fatal("webhook configure failed")
	}
	_, out, _ := run(t, "list")
	if strings.Contains(out, "ABCDEF123456") {
		t.Errorf("list must not print the full webhook:\n%s", out)
	}
	if !strings.Contains(out, "…") {
		t.Errorf("list should show a masked webhook:\n%s", out)
	}
}

func TestWebhookValidation(t *testing.T) {
	isolate(t)
	if code, _, _ := run(t, "webhook", "bad", "https://x"); code != 1 {
		t.Error("unknown channel should exit 1")
	}
	if code, _, _ := run(t, "webhook", "wecom"); code != 1 {
		t.Error("missing url should exit 1")
	}
}

func TestTestCommandSendsAndReports(t *testing.T) {
	var hits int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits++
		w.Write([]byte(`{"errcode":0}`))
	}))
	defer srv.Close()

	isolate(t)
	run(t, "webhook", "wecom", srv.URL)
	if code, out, errb := run(t, "test"); code != 0 {
		t.Fatalf("test: code=%d out=%q err=%q", code, out, errb)
	}
	if hits != 1 {
		t.Errorf("want 1 webhook hit, got %d", hits)
	}
}

func TestTestCommandWithoutChannel(t *testing.T) {
	isolate(t)
	if code, _, errb := run(t, "test"); code != 2 || !strings.Contains(errb, "webhook") {
		t.Errorf("code=%d err=%q, want 2 with a webhook hint", code, errb)
	}
}

func TestTestCommandChannelFilter(t *testing.T) {
	var wecomHits, feishuHits int
	wecom := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		wecomHits++
		w.Write([]byte(`{"errcode":0}`))
	}))
	defer wecom.Close()
	feishu := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		feishuHits++
		w.Write([]byte(`{"code":0}`))
	}))
	defer feishu.Close()

	isolate(t)
	run(t, "webhook", "wecom", wecom.URL)
	run(t, "webhook", "feishu", feishu.URL)
	if code, _, _ := run(t, "test", "--channel", "wecom"); code != 0 {
		t.Fatal("filtered test failed")
	}
	if wecomHits != 1 || feishuHits != 0 {
		t.Errorf("hits wecom=%d feishu=%d, want 1 and 0", wecomHits, feishuHits)
	}
	if code, _, _ := run(t, "test", "--channel", "generic"); code != 1 {
		t.Error("unconfigured channel should exit 1")
	}
}

func TestRunAndOnceWithoutConfigExit2(t *testing.T) {
	isolate(t)
	for _, c := range []string{"once", "run"} {
		code, _, errb := run(t, c)
		if code != 2 {
			t.Errorf("%s exit = %d, want 2 (err=%q)", c, code, errb)
		}
		if !strings.Contains(errb, "x-monitor webhook") {
			t.Errorf("%s should print the setup hint, got %q", c, errb)
		}
	}
}

func TestOncePushesWithFakeSource(t *testing.T) {
	var pushed int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var m map[string]any
		json.NewDecoder(r.Body).Decode(&m)
		pushed++
		w.WriteHeader(200)
	}))
	defer srv.Close()

	isolate(t)
	tweets := []source.Tweet{{ID: "1", URL: "https://x.com/a/status/1", Text: "hi", AuthorScreenName: "a", CreatedAt: time.Now()}}
	fakeSrc(t, tweets, nil)
	run(t, "webhook", "generic", srv.URL)
	run(t, "add", "a")

	// first cycle initialises
	code, out, _ := run(t, "once")
	if code != 0 || !strings.Contains(out, "first-run feeds 1") {
		t.Fatalf("first once: code=%d out=%q", code, out)
	}
	if pushed != 0 {
		t.Error("first cycle must not push")
	}

	// second cycle with a new tweet
	fakeSrc(t, append([]source.Tweet{{ID: "2", URL: "https://x.com/a/status/2", Text: "new", AuthorScreenName: "a", CreatedAt: time.Now()}}, tweets...), nil)
	code, out, _ = run(t, "once")
	if code != 0 || !strings.Contains(out, "pushed 1") {
		t.Fatalf("second once: code=%d out=%q", code, out)
	}
}

func TestHealthReportsFailure(t *testing.T) {
	isolate(t)
	run(t, "add", "a")
	fakeSrc(t, nil, context.DeadlineExceeded)
	code, out, _ := run(t, "health")
	if code != 1 {
		t.Errorf("health exit = %d, want 1", code)
	}
	if !strings.Contains(out, "FAIL") {
		t.Errorf("health output = %q", out)
	}
}

func TestHealthOK(t *testing.T) {
	isolate(t)
	run(t, "add", "a")
	fakeSrc(t, []source.Tweet{{ID: "1", AuthorScreenName: "a"}}, nil)
	code, out, _ := run(t, "health")
	if code != 0 || !strings.Contains(out, "ok") {
		t.Errorf("health: code=%d out=%q", code, out)
	}
}

func TestConfigFilePersistedAtXDGPath(t *testing.T) {
	cfgDir, _ := isolate(t)
	run(t, "add", "a")
	if _, err := os.Stat(filepath.Join(cfgDir, "x-monitor", "config.toml")); err != nil {
		t.Errorf("config not written to XDG path: %v", err)
	}
}

func TestAddSupportsRepliesAndRetweetsFlags(t *testing.T) {
	isolate(t)
	if code, _, errb := run(t, "add", "sama", "--replies", "--retweets"); code != 0 {
		t.Fatalf("add: code=%d err=%q", code, errb)
	}
	cfg, err := config.Load(config.Path())
	if err != nil {
		t.Fatal(err)
	}
	if len(cfg.Feeds) != 1 {
		t.Fatalf("feeds = %+v", cfg.Feeds)
	}
	if !cfg.Feeds[0].IncludeReplies || !cfg.Feeds[0].IncludeRetweets {
		t.Errorf("flags not persisted: %+v", cfg.Feeds[0])
	}

	// re-adding without flags resets them
	run(t, "add", "sama")
	cfg, _ = config.Load(config.Path())
	if cfg.Feeds[0].IncludeReplies || cfg.Feeds[0].IncludeRetweets {
		t.Errorf("re-add should reset flags: %+v", cfg.Feeds[0])
	}
}
