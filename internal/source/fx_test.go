package source

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestFetchParsesFields(t *testing.T) {
	body := `{"code":200,"results":[
	  {"id":"1","url":"https://x.com/a/status/1","text":"hello",
	   "created_timestamp":1796021546,
	   "author":{"screen_name":"Foo","name":"Foo Bar","avatar_url":"https://img/a.png"},
	   "replying_to":null,"reposted_by":null,
	   "media":{"all":[{"url":"https://img/1.jpg"},{"url":"https://img/2.jpg"}]}},
	  {"id":"2","url":"https://x.com/a/status/2","text":"reply",
	   "created_timestamp":1796021547,
	   "author":{"screen_name":"Foo","name":"Foo Bar"},
	   "replying_to":{"screen_name":"someone","status":"999","url":"https://x.com/someone/status/999"},
	   "reposted_by":{"screen_name":"reposter","name":"R","url":"https://x.com/reposter"},
	   "media":{}}
	],"cursor":{"top":"t","bottom":""}}`
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if got, want := r.URL.Path, "/2/profile/foo/statuses"; got != want {
			t.Errorf("path = %q, want %q", got, want)
		}
		w.Write([]byte(body))
	}))
	defer srv.Close()

	got, err := fastSource(srv.URL).Fetch(context.Background(), "foo", 3)
	if err != nil {
		t.Fatalf("Fetch: %v", err)
	}
	if len(got) != 2 {
		t.Fatalf("want 2 tweets, got %d", len(got))
	}
	tw := got[0]
	if tw.ID != "1" || tw.Text != "hello" || tw.AuthorScreenName != "Foo" || tw.AuthorName != "Foo Bar" {
		t.Errorf("tweet = %+v", tw)
	}
	if !tw.CreatedAt.Equal(time.Unix(1796021546, 0).UTC()) {
		t.Errorf("created = %v", tw.CreatedAt)
	}
	if len(tw.Media) != 2 || tw.Media[0] != "https://img/1.jpg" {
		t.Errorf("media = %v", tw.Media)
	}
	if tw.ReplyTo != nil || tw.RepostedBy != nil {
		t.Errorf("null fields should stay nil: %+v", tw)
	}
	if got[1].ReplyTo == nil || got[1].ReplyTo.ScreenName != "someone" || got[1].ReplyTo.StatusID != "999" {
		t.Errorf("replying_to = %+v", got[1].ReplyTo)
	}
	if got[1].RepostedBy == nil || *got[1].RepostedBy != "reposter" {
		t.Errorf("reposted_by = %v", got[1].RepostedBy)
	}
	// media of {} (empty object, as served for text-only posts) yields no URLs
	if len(got[1].Media) != 0 {
		t.Errorf("empty media object should yield no urls, got %v", got[1].Media)
	}
}

func TestFetchHTTP200ButCodeNot200(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`{"code":404,"message":"NOT_FOUND","results":[]}`))
	}))
	defer srv.Close()
	if _, err := fastSource(srv.URL).Fetch(context.Background(), "x", 1); err == nil {
		t.Fatal("want error when code != 200")
	}
}

func TestFetchMissingResultsDoesNotPanic(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`{"code":200}`))
	}))
	defer srv.Close()
	if _, err := fastSource(srv.URL).Fetch(context.Background(), "x", 1); err == nil {
		t.Fatal("want error when results is missing")
	}
}

func TestFetchPaginatesWithCursorAndStopsAtMaxPages(t *testing.T) {
	var calls int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		if c := r.URL.Query().Get("cursor"); c == "" {
			w.Write([]byte(`{"code":200,"results":[{"id":"1"}],"cursor":{"bottom":"CUR1"}}`))
			return
		}
		if r.URL.Query().Get("cursor") != "CUR1" {
			t.Errorf("unexpected cursor %q", r.URL.Query().Get("cursor"))
		}
		w.Write([]byte(`{"code":200,"results":[{"id":"2"}],"cursor":{"bottom":"CUR2"}}`))
	}))
	defer srv.Close()

	got, err := fastSource(srv.URL).Fetch(context.Background(), "x", 2)
	if err != nil {
		t.Fatalf("Fetch: %v", err)
	}
	if calls != 2 {
		t.Errorf("want 2 requests with maxPages=2, got %d", calls)
	}
	if len(got) != 2 || got[0].ID != "1" || got[1].ID != "2" {
		t.Errorf("tweets = %+v", got)
	}
}

func TestFetchStopsWhenNoCursor(t *testing.T) {
	var calls int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		w.Write([]byte(`{"code":200,"results":[{"id":"1"}],"cursor":{"bottom":""}}`))
	}))
	defer srv.Close()
	if _, err := fastSource(srv.URL).Fetch(context.Background(), "x", 5); err != nil {
		t.Fatalf("Fetch: %v", err)
	}
	if calls != 1 {
		t.Errorf("want 1 request, got %d", calls)
	}
}

func TestFetchHTTPError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusBadGateway)
	}))
	defer srv.Close()
	if _, err := fastSource(srv.URL).Fetch(context.Background(), "x", 1); err == nil {
		t.Fatal("want error on HTTP 502")
	}
}

func TestFetchNetworkError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	url := srv.URL
	srv.Close() // closed server → connection refused
	if _, err := fastSource(url).Fetch(context.Background(), "x", 1); err == nil {
		t.Fatal("want error on connection failure")
	}
}

func TestParseTimeFallbacks(t *testing.T) {
	ts := parseTime(1796021546, "")
	if ts.Unix() != 1796021546 {
		t.Errorf("timestamp path = %v", ts)
	}
	// RFC1123 with GMT suffix
	if got := parseTime(0, "Mon, 30 Nov 2026 06:52:26 GMT"); got.IsZero() {
		t.Error("RFC1123 parse failed")
	}
	// Twitter's own layout
	if got := parseTime(0, "Mon Nov 30 18:22:21 +0000 2026"); got.IsZero() {
		t.Error("twitter layout parse failed")
	}
	if got := parseTime(0, "garbage"); !got.IsZero() {
		t.Errorf("unparseable should be zero, got %v", got)
	}
}

// fastSource disables retries so failure-path tests stay quick.
func fastSource(baseURL string) *FxSource {
	s := NewFxSource(baseURL)
	s.RetryBackoff = nil
	return s
}

func TestFetchRetriesTransientFailure(t *testing.T) {
	var calls int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		if calls == 1 {
			w.WriteHeader(http.StatusNotFound)
			w.Write([]byte(`{"code":404,"message":"NOT_FOUND"}`))
			return
		}
		w.Write([]byte(`{"code":200,"results":[{"id":"1"}],"cursor":{"bottom":""}}`))
	}))
	defer srv.Close()

	s := NewFxSource(srv.URL)
	s.RetryBackoff = []time.Duration{time.Millisecond}
	got, err := s.Fetch(context.Background(), "x", 1)
	if err != nil {
		t.Fatalf("Fetch should recover from a transient 404: %v", err)
	}
	if calls != 2 {
		t.Errorf("calls = %d, want 2 (one retry)", calls)
	}
	if len(got) != 1 {
		t.Errorf("tweets = %d, want 1", len(got))
	}
}

func TestFetchGivesUpAfterRetries(t *testing.T) {
	var calls int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		w.WriteHeader(http.StatusNotFound)
	}))
	defer srv.Close()

	s := NewFxSource(srv.URL)
	s.RetryBackoff = []time.Duration{time.Millisecond, time.Millisecond}
	if _, err := s.Fetch(context.Background(), "x", 1); err == nil {
		t.Fatal("want an error after all attempts fail")
	}
	if calls != 3 {
		t.Errorf("calls = %d, want 3 (initial + 2 retries)", calls)
	}
}

func TestFetchStopsRetryingWhenContextCancelled(t *testing.T) {
	var calls int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer srv.Close()

	s := NewFxSource(srv.URL)
	s.RetryBackoff = []time.Duration{time.Hour}
	ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
	defer cancel()

	start := time.Now()
	if _, err := s.Fetch(ctx, "x", 1); err == nil {
		t.Fatal("want an error")
	}
	if elapsed := time.Since(start); elapsed > 5*time.Second {
		t.Errorf("cancelled context should stop retries promptly, took %v", elapsed)
	}
	if calls != 1 {
		t.Errorf("calls = %d, want 1", calls)
	}
}

func TestFetchMarksReplies(t *testing.T) {
	body := `{"code":200,"results":[
	  {"id":"1","text":"reply text","author":{"screen_name":"Foo","name":"Foo Bar"},
	   "replying_to":{"screen_name":"bar","status":"999","url":"https://x.com/bar/status/999"}},
	  {"id":"2","text":"plain","author":{"screen_name":"Foo","name":"Foo Bar"},"replying_to":null}
	],"cursor":{"bottom":""}}`
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(body))
	}))
	defer srv.Close()

	got, err := fastSource(srv.URL).Fetch(context.Background(), "foo", 1)
	if err != nil {
		t.Fatalf("Fetch: %v", err)
	}
	if got[0].ReplyTo == nil {
		t.Fatal("reply should carry ReplyTo")
	}
	if got[0].ReplyTo.ScreenName != "bar" || got[0].ReplyTo.StatusID != "999" {
		t.Errorf("ReplyTo = %+v", got[0].ReplyTo)
	}
	if got[0].ReplyTo.Text != "" {
		t.Error("parent text is not available in the timeline payload")
	}
	if got[1].ReplyTo != nil {
		t.Error("plain post must not have ReplyTo")
	}
}

func TestFetchStatusParsesParent(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if got, want := r.URL.Path, "/2/status/999"; got != want {
			t.Errorf("path = %q, want %q", got, want)
		}
		w.Write([]byte(`{"code":200,"author":{"screen_name":"bar","name":"Bar B"},
		  "status":{"id":"999","text":"the original post",
		    "author":{"screen_name":"bar","name":"Bar B"}}}`))
	}))
	defer srv.Close()

	got, err := fastSource(srv.URL).FetchStatus(context.Background(), "999")
	if err != nil {
		t.Fatalf("FetchStatus: %v", err)
	}
	if got.ID != "999" || got.Text != "the original post" || got.AuthorName != "Bar B" {
		t.Errorf("tweet = %+v", got)
	}
}

func TestServerErrorsAreNotRetried(t *testing.T) {
	var calls int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		w.WriteHeader(http.StatusInternalServerError)
		w.Write([]byte(`{"code":500,"results":[]}`))
	}))
	defer srv.Close()

	s := NewFxSource(srv.URL)
	s.RetryBackoff = []time.Duration{time.Millisecond, time.Millisecond}
	if _, err := s.Fetch(context.Background(), "x", 1); err == nil {
		t.Fatal("want an error")
	}
	if calls != 1 {
		t.Errorf("HTTP 500 must not be retried (it burns the rate limit); calls = %d", calls)
	}
}

func TestUnavailableIsRetried(t *testing.T) {
	var calls int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		if calls == 1 {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		w.Write([]byte(`{"code":200,"results":[{"id":"1"}],"cursor":{"bottom":""}}`))
	}))
	defer srv.Close()

	s := NewFxSource(srv.URL)
	s.RetryBackoff = []time.Duration{time.Millisecond}
	got, err := s.Fetch(context.Background(), "x", 1)
	if err != nil {
		t.Fatalf("503 should be retried: %v", err)
	}
	if calls != 2 || len(got) != 1 {
		t.Errorf("calls = %d, tweets = %d", calls, len(got))
	}
}
