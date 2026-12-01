package config

import (
	"os"
	"path/filepath"
	"testing"
)

func TestLoadMissingFileGivesDefaults(t *testing.T) {
	dir := t.TempDir()
	cfg, err := Load(filepath.Join(dir, "config.toml"))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.IntervalSeconds != DefaultIntervalSeconds {
		t.Errorf("interval = %d, want %d", cfg.IntervalSeconds, DefaultIntervalSeconds)
	}
	if cfg.MaxTextLen != DefaultMaxTextLen {
		t.Errorf("max_text_len = %d, want %d", cfg.MaxTextLen, DefaultMaxTextLen)
	}
	if cfg.PushIntervalMS != DefaultPushIntervalMS {
		t.Errorf("push_interval_ms = %d, want %d", cfg.PushIntervalMS, DefaultPushIntervalMS)
	}
	if cfg.Source.BaseURL != DefaultBaseURL {
		t.Errorf("base_url = %q, want %q", cfg.Source.BaseURL, DefaultBaseURL)
	}
	if cfg.Source.MaxPages != DefaultMaxPages {
		t.Errorf("max_pages = %d, want %d", cfg.Source.MaxPages, DefaultMaxPages)
	}
}

func TestLoadPartialFileKeepsDefaultsForOmitted(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.toml")
	if err := os.WriteFile(path, []byte("interval_seconds = 60\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg, err := Load(path)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.IntervalSeconds != 60 {
		t.Errorf("interval = %d, want 60", cfg.IntervalSeconds)
	}
	if cfg.MaxTextLen != DefaultMaxTextLen {
		t.Errorf("max_text_len should keep default, got %d", cfg.MaxTextLen)
	}
}

func TestSaveLoadRoundTrip(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "nested", "config.toml")

	cfg := Default()
	cfg.IntervalSeconds = 120
	if err := cfg.AddFeed(Feed{ScreenName: "ElonMusk", Name: "Elon Musk"}); err != nil {
		t.Fatal(err)
	}
	if err := cfg.SetWebhook("wecom", "https://example.com/hook"); err != nil {
		t.Fatal(err)
	}
	if err := cfg.Save(path); err != nil {
		t.Fatalf("Save: %v", err)
	}

	got, err := Load(path)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if got.IntervalSeconds != 120 {
		t.Errorf("interval = %d, want 120", got.IntervalSeconds)
	}
	if len(got.Feeds) != 1 || got.Feeds[0].ScreenName != "elonmusk" {
		t.Errorf("feeds = %+v, want one elonmusk", got.Feeds)
	}
	if got.Notify.WecomWebhook != "https://example.com/hook" {
		t.Errorf("wecom = %q", got.Notify.WecomWebhook)
	}
}

func TestAddFeedCaseInsensitiveDedupe(t *testing.T) {
	cfg := Default()
	if err := cfg.AddFeed(Feed{ScreenName: "@OpenAI"}); err != nil {
		t.Fatal(err)
	}
	if err := cfg.AddFeed(Feed{ScreenName: "openai", Name: "OpenAI"}); err != nil {
		t.Fatal(err)
	}
	if len(cfg.Feeds) != 1 {
		t.Fatalf("want 1 feed after dedupe, got %d", len(cfg.Feeds))
	}
	if cfg.Feeds[0].ScreenName != "openai" {
		t.Errorf("screen_name = %q, want lower-case", cfg.Feeds[0].ScreenName)
	}
	if cfg.Feeds[0].Name != "OpenAI" {
		t.Errorf("second add should update Name, got %q", cfg.Feeds[0].Name)
	}
}

func TestAddFeedEmptyNameRejected(t *testing.T) {
	cfg := Default()
	if err := cfg.AddFeed(Feed{ScreenName: "  "}); err == nil {
		t.Fatal("want error for empty screen name")
	}
}

func TestRemoveFeed(t *testing.T) {
	cfg := Default()
	_ = cfg.AddFeed(Feed{ScreenName: "a"})
	_ = cfg.AddFeed(Feed{ScreenName: "b"})
	if !cfg.RemoveFeed("A") {
		t.Fatal("RemoveFeed should find a case-insensitively")
	}
	if cfg.RemoveFeed("nope") {
		t.Fatal("RemoveFeed should report false for missing")
	}
	if len(cfg.Feeds) != 1 || cfg.Feeds[0].ScreenName != "b" {
		t.Errorf("feeds = %+v", cfg.Feeds)
	}
}

func TestValidate(t *testing.T) {
	cfg := Default()
	if err := cfg.Validate(); err == nil {
		t.Error("empty config should fail validation")
	}

	_ = cfg.AddFeed(Feed{ScreenName: "x"})
	if err := cfg.Validate(); err == nil {
		t.Error("config without channel should fail validation")
	}

	_ = cfg.SetWebhook("feishu", "https://example.com/hook")
	if err := cfg.Validate(); err != nil {
		t.Errorf("complete config should validate, got %v", err)
	}
}

func TestSetWebhookValidation(t *testing.T) {
	cfg := Default()
	if err := cfg.SetWebhook("bad", "https://x"); err == nil {
		t.Error("unknown channel should error")
	}
	if err := cfg.SetWebhook("wecom", "ftp://nope"); err == nil {
		t.Error("non-http url should error")
	}
}

func TestPathHonoursXDG(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", "/custom/cfg")
	if got := Path(); got != "/custom/cfg/x-monitor/config.toml" {
		t.Errorf("Path() = %q", got)
	}
}

// Fix: a hand-edited config may write "@ElonMusk"; normalize on load so the
// author filter still matches (otherwise the feed silently never pushes).
func TestLoadNormalizesFeedNames(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.toml")
	content := "[[feeds]]\nscreen_name = \"@ElonMusk\"\n"
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(cfg.Feeds) != 1 || cfg.Feeds[0].ScreenName != "elonmusk" {
		t.Errorf("feeds = %+v, want normalized elonmusk", cfg.Feeds)
	}
}
