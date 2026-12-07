package notify

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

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
	if !strings.Contains(content, "OpenAI") || strings.Contains(content, "@openai") ||
		!strings.Contains(content, "hello world") ||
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
	if err := NewGeneric(srv.URL).Send(context.Background(), m); err != nil {
		t.Fatalf("Send: %v", err)
	}
	for k, want := range map[string]any{
		"source": "x-monitor", "account": "openai", "author_name": "OpenAI",
		"id": "123", "url": "https://x.com/openai/status/123",
		"text":       "hello world",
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

func TestSplitTextShortIsSinglePart(t *testing.T) {
	got := SplitText("hello", 100, 5)
	if len(got) != 1 || got[0] != "hello" {
		t.Fatalf("got %q", got)
	}
}

func TestSplitTextRespectsByteLimit(t *testing.T) {
	text := strings.Repeat("这是一条很长的推文内容。", 300) // ~3000 runes, ~9000 bytes
	parts := SplitText(text, 1000, 20)
	if len(parts) < 2 {
		t.Fatalf("expected multiple parts, got %d", len(parts))
	}
	for i, p := range parts {
		if len(p) > 1000 {
			t.Errorf("part %d is %d bytes, limit 1000", i, len(p))
		}
		if !utf8.ValidString(p) {
			t.Errorf("part %d is not valid UTF-8", i)
		}
	}
	// nothing lost: joined content equals the original once whitespace is normalised
	joined := strings.Join(parts, "")
	norm := func(s string) string { return strings.Join(strings.Fields(s), "") }
	if norm(joined) != norm(text) {
		t.Errorf("content lost in split: got %d runes, want %d", len([]rune(norm(joined))), len([]rune(norm(text))))
	}
}

func TestSplitTextPrefersParagraphBreak(t *testing.T) {
	para1 := strings.Repeat("一", 30) // 90 bytes
	para2 := strings.Repeat("二", 40) // 120 bytes
	text := para1 + "\n\n" + para2

	parts := SplitText(text, 130, 10)
	if len(parts) != 2 {
		t.Fatalf("expected 2 parts, got %d: %q", len(parts), parts)
	}
	if strings.TrimSpace(parts[0]) != para1 {
		t.Errorf("first part should be the first paragraph, got %q", parts[0])
	}
	if parts[1] != para2 {
		t.Errorf("second part should be the second paragraph, got %q", parts[1])
	}
}

func TestSplitTextMaxPartsMarksTruncation(t *testing.T) {
	text := strings.Repeat("内容内容内容内容。", 500)
	parts := SplitText(text, 200, 3)
	if len(parts) != 3 {
		t.Fatalf("expected 3 parts, got %d", len(parts))
	}
	if !strings.Contains(parts[len(parts)-1], "原文") {
		t.Errorf("last part should point at the original post: %q", parts[len(parts)-1])
	}
	for i, p := range parts {
		if len(p) > 200 {
			t.Errorf("part %d is %d bytes, limit 200", i, len(p))
		}
	}
}

func TestWecomSplitsLongTextIntoMultipleMessages(t *testing.T) {
	var bodies []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var payload map[string]any
		json.NewDecoder(r.Body).Decode(&payload)
		body, _ := json.Marshal(payload)
		bodies = append(bodies, string(body))
		w.Write([]byte(`{"errcode":0}`))
	}))
	defer srv.Close()

	m := sample()
	m.Text = strings.Repeat("很长的一段中文推文，需要被拆成多条消息发送。", 200)
	if err := NewWecom(srv.URL).Send(context.Background(), m); err != nil {
		t.Fatalf("Send: %v", err)
	}
	if len(bodies) < 2 {
		t.Fatalf("expected several messages, got %d", len(bodies))
	}
	for i, b := range bodies {
		var payload map[string]any
		if err := json.Unmarshal([]byte(b), &payload); err != nil {
			t.Fatal(err)
		}
		content := payload["markdown"].(map[string]any)["content"].(string)
		if len(content) > wecomMaxContentBytes {
			t.Errorf("message %d content is %d bytes, WeCom allows %d", i, len(content), wecomMaxContentBytes)
		}
	}
	if !strings.Contains(bodies[0], "1/") {
		t.Errorf("first message should carry a part marker: %s", bodies[0][:80])
	}
}

func TestFeishuSplitsLongTextIntoMultipleMessages(t *testing.T) {
	var bodies []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var payload map[string]any
		json.NewDecoder(r.Body).Decode(&payload)
		b, _ := json.Marshal(payload)
		bodies = append(bodies, string(b))
		w.Write([]byte(`{"code":0}`))
	}))
	defer srv.Close()

	m := sample()
	m.Text = strings.Repeat("很长的一段中文推文，需要被拆成多条消息发送。", 400)
	if err := NewFeishu(srv.URL).Send(context.Background(), m); err != nil {
		t.Fatalf("Send: %v", err)
	}
	if len(bodies) < 2 {
		t.Fatalf("expected several messages, got %d", len(bodies))
	}
	for i, b := range bodies {
		if len(b) > feishuMaxBodyBytes {
			t.Errorf("message %d body is %d bytes, limit %d", i, len(b), feishuMaxBodyBytes)
		}
	}
}

func TestGenericSendsFullTextUnsplit(t *testing.T) {
	var got []map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var m map[string]any
		json.NewDecoder(r.Body).Decode(&m)
		got = append(got, m)
		w.WriteHeader(200)
	}))
	defer srv.Close()

	long := strings.Repeat("很长的一段中文推文。", 500)
	m := sample()
	m.Text = long
	if err := NewGeneric(srv.URL).Send(context.Background(), m); err != nil {
		t.Fatalf("Send: %v", err)
	}
	if len(got) != 1 {
		t.Fatalf("generic webhook must send exactly one request, got %d", len(got))
	}
	if got[0]["text"] != long {
		t.Error("generic payload should carry the full text")
	}
}

func replyMessage() Message {
	m := sample()
	m.ReplyTo = &Quoted{
		Author: "Sam Altman",
		Handle: "sama",
		Text:   "This is an interesting phenomenon:",
	}
	return m
}

func TestWecomShowsNicknameNotHandle(t *testing.T) {
	var got map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		json.NewDecoder(r.Body).Decode(&got)
		w.Write([]byte(`{"errcode":0}`))
	}))
	defer srv.Close()

	if err := NewWecom(srv.URL).Send(context.Background(), sample()); err != nil {
		t.Fatal(err)
	}
	content := got["markdown"].(map[string]any)["content"].(string)
	if !strings.HasPrefix(content, "**OpenAI**") {
		t.Errorf("header should use the nickname, got %q", content)
	}
	if strings.Contains(content, "@openai") {
		t.Errorf("header must not fall back to the handle when a nickname exists: %q", content)
	}
}

func TestWecomFallsBackToHandleWithoutNickname(t *testing.T) {
	var got map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		json.NewDecoder(r.Body).Decode(&got)
		w.Write([]byte(`{"errcode":0}`))
	}))
	defer srv.Close()

	m := sample()
	m.AuthorName = ""
	if err := NewWecom(srv.URL).Send(context.Background(), m); err != nil {
		t.Fatal(err)
	}
	content := got["markdown"].(map[string]any)["content"].(string)
	if !strings.Contains(content, "@openai") {
		t.Errorf("without a nickname the handle should show: %q", content)
	}
}

func TestWecomReplyShowsParentText(t *testing.T) {
	var got map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		json.NewDecoder(r.Body).Decode(&got)
		w.Write([]byte(`{"errcode":0}`))
	}))
	defer srv.Close()

	if err := NewWecom(srv.URL).Send(context.Background(), replyMessage()); err != nil {
		t.Fatal(err)
	}
	content := got["markdown"].(map[string]any)["content"].(string)
	for _, want := range []string{"回复了", "Sam Altman (@sama)", "This is an interesting phenomenon:", "hello world"} {
		if !strings.Contains(content, want) {
			t.Errorf("content missing %q:\n%s", want, content)
		}
	}
	if len(content) > wecomMaxContentBytes {
		t.Errorf("content is %d bytes, cap %d", len(content), wecomMaxContentBytes)
	}
}

func TestWecomReplyStaysUnderCapWithLongParent(t *testing.T) {
	var bodies []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var payload map[string]any
		json.NewDecoder(r.Body).Decode(&payload)
		b, _ := json.Marshal(payload)
		bodies = append(bodies, string(b))
		w.Write([]byte(`{"errcode":0}`))
	}))
	defer srv.Close()

	m := replyMessage()
	m.ReplyTo.Text = strings.Repeat("父帖内容很长。", 100) // ~1200 bytes
	m.Text = strings.Repeat("回复内容也很长。", 300)

	if err := NewWecom(srv.URL).Send(context.Background(), m); err != nil {
		t.Fatal(err)
	}
	for i, b := range bodies {
		var payload map[string]any
		json.Unmarshal([]byte(b), &payload)
		content := payload["markdown"].(map[string]any)["content"].(string)
		if len(content) > wecomMaxContentBytes {
			t.Errorf("part %d is %d bytes, cap %d", i, len(content), wecomMaxContentBytes)
		}
	}
}

func TestFeishuReplyTitleAndBody(t *testing.T) {
	var got map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		json.NewDecoder(r.Body).Decode(&got)
		w.Write([]byte(`{"code":0}`))
	}))
	defer srv.Close()

	if err := NewFeishu(srv.URL).Send(context.Background(), replyMessage()); err != nil {
		t.Fatal(err)
	}
	card := got["card"].(map[string]any)
	title := card["header"].(map[string]any)["title"].(map[string]any)["content"].(string)
	if !strings.Contains(title, "OpenAI") || !strings.Contains(title, "回复了") || strings.Contains(title, "@openai ") {
		t.Errorf("title = %q", title)
	}
	raw, _ := json.Marshal(card["elements"])
	if !strings.Contains(string(raw), "This is an interesting phenomenon:") {
		t.Errorf("card body should carry the parent text: %s", raw)
	}
}

func TestGenericCarriesReplyTo(t *testing.T) {
	var got map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		json.NewDecoder(r.Body).Decode(&got)
		w.WriteHeader(200)
	}))
	defer srv.Close()

	if err := NewGeneric(srv.URL).Send(context.Background(), replyMessage()); err != nil {
		t.Fatal(err)
	}
	rt, ok := got["reply_to"].(map[string]any)
	if !ok {
		t.Fatalf("reply_to = %v", got["reply_to"])
	}
	if rt["handle"] != "sama" || rt["author"] != "Sam Altman" || rt["text"] != "This is an interesting phenomenon:" {
		t.Errorf("reply_to = %v", rt)
	}

	got = nil
	if err := NewGeneric(srv.URL).Send(context.Background(), sample()); err != nil {
		t.Fatal(err)
	}
	if got["reply_to"] != nil {
		t.Errorf("a plain post must carry reply_to = null, got %v", got["reply_to"])
	}
}
