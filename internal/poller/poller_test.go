package poller

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/zhangmanman/x-monitor/internal/config"
	"github.com/zhangmanman/x-monitor/internal/notify"
	"github.com/zhangmanman/x-monitor/internal/source"
	"github.com/zhangmanman/x-monitor/internal/state"
)

// fakeSource returns canned tweets per account.
type fakeSource struct {
	tweets map[string][]source.Tweet
	err    error
}

func (f *fakeSource) Fetch(_ context.Context, name string, _ int) ([]source.Tweet, error) {
	if f.err != nil {
		return nil, f.err
	}
	return f.tweets[name], nil
}

func ptr(s string) *string { return &s }

func baseTweet(id, author string) source.Tweet {
	return source.Tweet{
		ID:               id,
		URL:              "https://x.com/" + author + "/status/" + id,
		Text:             "text " + id,
		AuthorScreenName: author,
		CreatedAt:        time.Now(),
	}
}

func TestFilterTweets(t *testing.T) {
	mixed := []source.Tweet{
		baseTweet("1", "OpenAI"),
		baseTweet("2", "SomeFan"), // not ours
		func() source.Tweet { t := baseTweet("3", "OpenAI"); t.ReplyingTo = ptr("someone"); return t }(), // reply
		func() source.Tweet { t := baseTweet("4", "Other"); t.RepostedBy = ptr("openai"); return t }(),   // our repost of someone else
		func() source.Tweet { t := baseTweet("5", "Someone"); t.RepostedBy = ptr("fan"); return t }(),    // their repost of us — not ours
	}

	feed := config.Feed{ScreenName: "openai"}
	got := ids(FilterTweets(mixed, feed))
	if want := []string{"1"}; !equal(got, want) {
		t.Errorf("default filter = %v, want %v", got, want)
	}

	feed.IncludeReplies = true
	got = ids(FilterTweets(mixed, feed))
	if want := []string{"1", "3"}; !equal(got, want) {
		t.Errorf("with replies = %v, want %v", got, want)
	}

	feed.IncludeRetweets = true
	got = ids(FilterTweets(mixed, feed))
	if want := []string{"1", "3", "4"}; !equal(got, want) {
		t.Errorf("with retweets+replies = %v, want %v", got, want)
	}
}

func TestFilterTweetsCaseInsensitive(t *testing.T) {
	got := FilterTweets([]source.Tweet{baseTweet("1", "OpenAI")}, config.Feed{ScreenName: "openai"})
	if len(got) != 1 {
		t.Fatal("case-insensitive author match failed")
	}
}

func newPoller(t *testing.T, tweets map[string][]source.Tweet, webhookURL string) *Poller {
	t.Helper()
	dir := t.TempDir()
	return &Poller{
		Cfg: &config.Config{
			PushIntervalMS: 0,
			Source:         config.SourceConfig{MaxPages: 1},
			Feeds:          []config.Feed{{ScreenName: "openai", Name: "OpenAI"}},
			Notify:         config.NotifyConfig{GenericWebhook: webhookURL},
		},
		Src:       &fakeSource{tweets: tweets},
		State:     state.NewInMemory(),
		StatePath: filepath.Join(dir, "state.json"),
		Notifiers: notify.Build(config.NotifyConfig{GenericWebhook: webhookURL}),
		Logger:    log.New(io.Discard, "", 0),
		Sleep:     func(time.Duration) {},
	}
}

func TestFirstRunRecordsWithoutPushing(t *testing.T) {
	var posts int32
	var mu sync.Mutex
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		posts++
		mu.Unlock()
		w.WriteHeader(200)
	}))
	defer srv.Close()

	p := newPoller(t, map[string][]source.Tweet{"openai": {
		baseTweet("1", "OpenAI"), baseTweet("2", "OpenAI"),
	}}, srv.URL)

	st, err := p.RunOnce(context.Background())
	if err != nil {
		t.Fatalf("RunOnce: %v", err)
	}
	if posts != 0 {
		t.Errorf("first run pushed %d posts, want 0", posts)
	}
	if st.Firsts != 1 {
		t.Errorf("Firsts = %d, want 1", st.Firsts)
	}
	fs, ok := p.State.Get("openai")
	if !ok || !fs.Initialized {
		t.Fatal("state should be initialized")
	}
	if !p.State.Seen("openai", "1") || !p.State.Seen("openai", "2") {
		t.Error("first run should record existing ids")
	}
}

func TestSecondRunPushesOnlyNew(t *testing.T) {
	var got []map[string]any
	var mu sync.Mutex
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var m map[string]any
		json.NewDecoder(r.Body).Decode(&m)
		mu.Lock()
		got = append(got, m)
		mu.Unlock()
		w.WriteHeader(200)
	}))
	defer srv.Close()

	p := newPoller(t, map[string][]source.Tweet{"openai": {baseTweet("1", "OpenAI")}}, srv.URL)
	if _, err := p.RunOnce(context.Background()); err != nil {
		t.Fatal(err)
	}

	// next cycle: "2" is new, list is newest-first as the API returns it
	p.Src = &fakeSource{tweets: map[string][]source.Tweet{"openai": {
		baseTweet("2", "OpenAI"), baseTweet("1", "OpenAI"),
	}}}
	st, err := p.RunOnce(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if st.Pushed != 1 {
		t.Errorf("Pushed = %d, want 1", st.Pushed)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(got) != 1 || got[0]["id"] != "2" {
		t.Errorf("pushed %v, want only id 2", got)
	}
	if !p.State.Seen("openai", "2") {
		t.Error("id 2 should be marked seen")
	}
}

func TestPushFailureDoesNotMarkSeen(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(400)
	}))
	defer srv.Close()

	p := newPoller(t, map[string][]source.Tweet{"openai": {baseTweet("1", "OpenAI")}}, srv.URL)
	p.State.Set("openai", state.FeedState{Initialized: true}) // already initialised

	st, err := p.RunOnce(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if st.Failed != 1 || st.Pushed != 0 {
		t.Errorf("stats = %+v, want 1 failed 0 pushed", st)
	}
	if p.State.Seen("openai", "1") {
		t.Error("failed push must not be marked seen")
	}
}

func TestFetchErrorDoesNotAbortOtherFeeds(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(200)
	}))
	defer srv.Close()

	p := newPoller(t, nil, srv.URL)
	p.Cfg.Feeds = []config.Feed{{ScreenName: "a"}, {ScreenName: "b"}}
	p.Src = &fakeSource{err: errors.New("boom")}
	st, err := p.RunOnce(context.Background())
	if err != nil {
		t.Fatalf("feed failures should not abort the cycle: %v", err)
	}
	if st.Pushed != 0 {
		t.Errorf("stats = %+v", st)
	}
}

func TestPushesOldestFirst(t *testing.T) {
	var order []string
	var mu sync.Mutex
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var m map[string]any
		json.NewDecoder(r.Body).Decode(&m)
		mu.Lock()
		order = append(order, m["id"].(string))
		mu.Unlock()
		w.WriteHeader(200)
	}))
	defer srv.Close()

	p := newPoller(t, map[string][]source.Tweet{"openai": {
		baseTweet("3", "OpenAI"), baseTweet("2", "OpenAI"), baseTweet("1", "OpenAI"),
	}}, srv.URL)
	p.State.Set("openai", state.FeedState{Initialized: true})

	if _, err := p.RunOnce(context.Background()); err != nil {
		t.Fatal(err)
	}
	if want := []string{"1", "2", "3"}; !equal(order, want) {
		t.Errorf("push order = %v, want oldest first %v", order, want)
	}
}

func TestFullTextReachesNotifier(t *testing.T) {
	var got map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		json.NewDecoder(r.Body).Decode(&got)
		w.WriteHeader(200)
	}))
	defer srv.Close()

	p := newPoller(t, nil, srv.URL)
	long := strings.Repeat("很长的一段推文。", 40)
	tw := baseTweet("1", "OpenAI")
	tw.Text = long
	p.Src = &fakeSource{tweets: map[string][]source.Tweet{"openai": {tw}}}
	p.State.Set("openai", state.FeedState{Initialized: true})

	if _, err := p.RunOnce(context.Background()); err != nil {
		t.Fatal(err)
	}
	if got["text"] != long {
		t.Errorf("the poller must not truncate: got %d bytes, want %d", len(got["text"].(string)), len(long))
	}
}

func ids(ts []source.Tweet) []string {
	out := make([]string, len(ts))
	for i, t := range ts {
		out[i] = t.ID
	}
	return out
}

func equal(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// Fix: include_retweets=false must drop every record carrying reposted_by,
// including someone else's repost of the monitored account.
func TestFilterDropsForeignRepostOfUs(t *testing.T) {
	tw := baseTweet("9", "openai")
	tw.RepostedBy = ptr("fan") // a fan reposted us; not an original post
	feed := config.Feed{ScreenName: "openai"}
	if got := FilterTweets([]source.Tweet{tw}, feed); len(got) != 0 {
		t.Errorf("default filter kept a repost record: %+v", got)
	}
	feed.IncludeRetweets = true
	if got := FilterTweets([]source.Tweet{tw}, feed); len(got) != 1 {
		t.Errorf("include_retweets=true should keep it, got %d", len(got))
	}
}
