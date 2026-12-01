package notify

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/zhangmanman/x-monitor/internal/config"
)

func sample() Message {
	return Message{
		Account:    "openai",
		AuthorName: "OpenAI",
		ID:         "123",
		URL:        "https://x.com/openai/status/123",
		Text:       "hello world",
		CreatedAt:  time.Date(2026, 11, 30, 6, 52, 26, 0, time.UTC),
	}
}

func TestTruncate(t *testing.T) {
	if got, cut := Truncate("short", 10); got != "short" || cut {
		t.Errorf("Truncate(short) = %q,%v", got, cut)
	}
	got, cut := Truncate("abcdefghij", 5)
	if !cut {
		t.Error("want truncation reported")
	}
	if got != "abcd…" {
		t.Errorf("got %q", got)
	}
	// rune-aware: a 3-rune Chinese string cut at 2 keeps 1 rune + ellipsis
	got, _ = Truncate("中文测试", 3)
	if got != "中文…" {
		t.Errorf("rune truncation got %q", got)
	}
}

func TestBodyText(t *testing.T) {
	m := sample()
	if BodyText(m) != "hello world" {
		t.Error("text passthrough failed")
	}
	m.Text = ""
	m.Media = []string{"https://pbs.twimg.com/a.jpg"}
	if BodyText(m) != "[图片]" {
		t.Errorf("photo placeholder = %q", BodyText(m))
	}
	m.Media = []string{"https://video/x.mp4"}
	if BodyText(m) != "[视频]" {
		t.Errorf("video placeholder = %q", BodyText(m))
	}
}

func TestWecomPayloadAndErrcode(t *testing.T) {
	var got map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		json.NewDecoder(r.Body).Decode(&got)
		w.Write([]byte(`{"errcode":0,"errmsg":"ok"}`))
	}))
	defer srv.Close()

	if err := NewWecom(srv.URL).Send(context.Background(), sample()); err != nil {
		t.Fatalf("Send: %v", err)
	}
	if got["msgtype"] != "markdown" {
		t.Errorf("msgtype = %v", got["msgtype"])
	}
	content := got["markdown"].(map[string]any)["content"].(string)
	if !strings.Contains(content, "@openai") || !strings.Contains(content, "hello world") ||
		!strings.Contains(content, "https://x.com/openai/status/123") {
		t.Errorf("content = %q", content)
	}
}

func TestWecomNonZeroErrcodeIsError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`{"errcode":93000,"errmsg":"invalid webhook url"}`))
	}))
	defer srv.Close()
	if err := NewWecom(srv.URL).Send(context.Background(), sample()); err == nil {
		t.Fatal("want error for errcode 93000")
	}
}

func TestFeishuPayload(t *testing.T) {
	var got map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		json.NewDecoder(r.Body).Decode(&got)
		w.Write([]byte(`{"code":0,"msg":"success"}`))
	}))
	defer srv.Close()

	if err := NewFeishu(srv.URL).Send(context.Background(), sample()); err != nil {
		t.Fatalf("Send: %v", err)
	}
	if got["msg_type"] != "interactive" {
		t.Errorf("msg_type = %v", got["msg_type"])
	}
	card := got["card"].(map[string]any)
	els := card["elements"].([]any)
	if len(els) < 2 {
		t.Fatalf("want div + action, got %v", els)
	}
	action := els[len(els)-1].(map[string]any)
	if action["tag"] != "action" {
		t.Errorf("last element should be an action button, got %v", action["tag"])
	}
}

func TestFeishuNonZeroCodeIsError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`{"code":19001,"msg":"param invalid"}`))
	}))
	defer srv.Close()
	if err := NewFeishu(srv.URL).Send(context.Background(), sample()); err == nil {
		t.Fatal("want error for code 19001")
	}
}

func TestGenericPayloadContract(t *testing.T) {
	var got map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if ct := r.Header.Get("Content-Type"); ct != "application/json" {
			t.Errorf("content-type = %q", ct)
		}
		json.NewDecoder(r.Body).Decode(&got)
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	m := sample()
	m.TextTruncated = true
	if err := NewGeneric(srv.URL).Send(context.Background(), m); err != nil {
		t.Fatalf("Send: %v", err)
	}
	for k, want := range map[string]any{
		"source": "x-monitor", "account": "openai", "author_name": "OpenAI",
		"id": "123", "url": "https://x.com/openai/status/123",
		"text": "hello world", "text_truncated": true,
		"created_at": "2026-11-30T06:52:26Z",
	} {
		if got[k] != want {
			t.Errorf("%s = %v, want %v", k, got[k], want)
		}
	}
	if media, ok := got["media"].([]any); !ok || len(media) != 0 {
		t.Errorf("media should be an empty array, got %v", got["media"])
	}
}

func TestGenericHTTPError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer srv.Close()
	if err := NewGeneric(srv.URL).Send(context.Background(), sample()); err == nil {
		t.Fatal("want error on HTTP 500")
	}
}

func TestSendAllPartialSuccess(t *testing.T) {
	good := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`{"errcode":0}`))
	}))
	defer good.Close()
	bad := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`{"code":1,"msg":"bad"}`)) // feishu reports failures as code
	}))
	defer bad.Close()

	ok, errs := SendAll(context.Background(), []Notifier{
		NewWecom(good.URL), NewFeishu(bad.URL),
	}, sample())
	if !ok {
		t.Error("want ok when one channel succeeds")
	}
	if len(errs) != 1 {
		t.Errorf("want 1 failure, got %v", errs)
	}
	if _, found := errs["feishu"]; !found {
		t.Errorf("feishu should be the failing channel, got %v", errs)
	}
}

func TestSendAllAllFail(t *testing.T) {
	bad := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusBadGateway)
	}))
	defer bad.Close()
	ok, errs := SendAll(context.Background(), []Notifier{NewGeneric(bad.URL)}, sample())
	if ok {
		t.Error("want ok=false when every channel fails")
	}
	if len(errs) != 1 {
		t.Errorf("errs = %v", errs)
	}
}

func TestBuildOnlyConfiguredChannels(t *testing.T) {
	if ns := Build(config.NotifyConfig{}); len(ns) != 0 {
		t.Errorf("empty config should build nothing, got %d", len(ns))
	}
	ns := Build(config.NotifyConfig{WecomWebhook: "https://a", GenericWebhook: "https://b"})
	if len(ns) != 2 || ns[0].Name() != "wecom" || ns[1].Name() != "generic" {
		t.Errorf("names = %v", []string{ns[0].Name(), ns[1].Name()})
	}
}

// Fix: webhook URLs carry secrets in the query string; errors must not echo
// them into logs (brew services keeps stderr on disk).
func TestErrorsRedactWebhookSecret(t *testing.T) {
	// port 1 refuses connections, producing a *url.Error that embeds the URL
	secret := "SUPERSECRET123"
	u := "http://127.0.0.1:1/hook?key=" + secret
	for name, n := range map[string]Notifier{
		"wecom":   NewWecom(u),
		"feishu":  NewFeishu(u),
		"generic": NewGeneric(u),
	} {
		err := n.Send(context.Background(), sample())
		if err == nil {
			t.Fatalf("%s: want an error for an unreachable host", name)
		}
		if strings.Contains(err.Error(), secret) {
			t.Errorf("%s: error leaks the webhook secret: %v", name, err)
		}
	}
}

// Fix: video URLs carry query strings (?tag=12); the placeholder must still
// say [视频].
func TestBodyTextVideoWithQuery(t *testing.T) {
	m := sample()
	m.Text = ""
	m.Media = []string{"https://video.twimg.com/ext_tw_video/1/pu/vid/avc1/x.mp4?tag=12"}
	if got := BodyText(m); got != "[视频]" {
		t.Errorf("BodyText = %q, want [视频]", got)
	}
}
