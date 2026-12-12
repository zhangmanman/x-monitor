package source

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"time"
)

// httpError is a non-2xx answer from the API. Retry only when the status
// suggests a transient problem: 500 and 429 mean it is overloaded or throttling
// us, and retrying immediately only burns more of the allowance.
type httpError struct {
	ScreenName string
	Status     int
	Body       string
}

func (e *httpError) Error() string {
	return fmt.Sprintf("fx: %s returned HTTP %d: %s", e.ScreenName, e.Status, e.Body)
}

func (e *httpError) retryable() bool {
	switch e.Status {
	// 404 is what this API answers when its own upstream fetch hiccups, which
	// is intermittent and worth one more try.
	case http.StatusNotFound, http.StatusBadGateway, http.StatusServiceUnavailable, http.StatusGatewayTimeout:
		return true
	}
	// 500 means it is overloaded or throttling this IP; 429 is explicit.
	// Retrying either only burns more allowance.
	return false
}

// FxSource reads posts from a FxTwitter-compatible API.
type FxSource struct {
	BaseURL    string
	HTTPClient *http.Client
	// RetryBackoff is the wait before each retry attempt. The upstream API
	// intermittently answers 404 or times out for an account that exists, so a
	// failed attempt is worth repeating. nil disables retries.
	RetryBackoff []time.Duration
}

// NewFxSource returns a source pointed at baseURL.
func NewFxSource(baseURL string) *FxSource {
	return &FxSource{
		BaseURL:      baseURL,
		HTTPClient:   &http.Client{Timeout: 60 * time.Second},
		RetryBackoff: []time.Duration{3 * time.Second, 8 * time.Second},
	}
}

// singleResponse is the shape of /2/status/{id}.
type singleResponse struct {
	Code   int       `json:"code"`
	Status *fxResult `json:"status"`
}

type fxResponse struct {
	Code    int         `json:"code"`
	Results *[]fxResult `json:"results"`
	Cursor  struct {
		Top    string `json:"top"`
		Bottom string `json:"bottom"`
	} `json:"cursor"`
}

type fxResult struct {
	Type             string `json:"type"`
	ID               string `json:"id"`
	URL              string `json:"url"`
	Text             string `json:"text"`
	CreatedAt        string `json:"created_at"`
	CreatedTimestamp int64  `json:"created_timestamp"`
	Author           *struct {
		ScreenName string `json:"screen_name"`
		Name       string `json:"name"`
		AvatarURL  string `json:"avatar_url"`
	} `json:"author"`
	// Both are objects on the wire (e.g. {"screen_name":"OpenAI","status":"..."}),
	// nullable. Only the screen name matters to callers.
	ReplyingTo *struct {
		ScreenName string `json:"screen_name"`
		Status     string `json:"status"`
	} `json:"replying_to"`
	RepostedBy *struct {
		ScreenName string `json:"screen_name"`
	} `json:"reposted_by"`
	Media *struct {
		All []struct {
			URL string `json:"url"`
		} `json:"all"`
	} `json:"media"`
}

// Fetch pulls up to maxPages pages of posts for screenName.
func (f *FxSource) Fetch(ctx context.Context, screenName string, maxPages int) ([]Tweet, error) {
	if maxPages < 1 {
		maxPages = 1
	}
	var out []Tweet
	cursor := ""
	for page := 0; page < maxPages; page++ {
		resp, err := f.fetchPage(ctx, screenName, cursor)
		if err != nil {
			return nil, err
		}
		if resp.Results == nil {
			return nil, fmt.Errorf("fx: response for %s has no results field", screenName)
		}
		for _, r := range *resp.Results {
			out = append(out, r.toTweet())
		}
		cursor = resp.Cursor.Bottom
		if cursor == "" || len(*resp.Results) == 0 {
			break
		}
	}
	return out, nil
}

// fetchPage retries a failed attempt according to RetryBackoff.
func (f *FxSource) fetchPage(ctx context.Context, screenName, cursor string) (*fxResponse, error) {
	var lastErr error
	for attempt := 0; attempt <= len(f.RetryBackoff); attempt++ {
		if attempt > 0 {
			select {
			case <-ctx.Done():
				return nil, ctx.Err()
			case <-time.After(f.RetryBackoff[attempt-1]):
			}
		}
		resp, err := f.fetchPageOnce(ctx, screenName, cursor)
		if err == nil {
			return resp, nil
		}
		lastErr = err
		if ctx.Err() != nil || !retryable(err) {
			return nil, err
		}
	}
	return nil, lastErr
}

func (f *FxSource) fetchPageOnce(ctx context.Context, screenName, cursor string) (*fxResponse, error) {
	u := f.BaseURL + "/2/profile/" + url.PathEscape(screenName) + "/statuses"
	if cursor != "" {
		u += "?cursor=" + url.QueryEscape(cursor)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "x-monitor (+https://github.com/zhangmanman/x-monitor)")
	req.Header.Set("Accept", "application/json")

	httpResp, err := f.client().Do(req)
	if err != nil {
		return nil, fmt.Errorf("fx: request for %s: %w", screenName, err)
	}
	defer httpResp.Body.Close()

	body, err := io.ReadAll(io.LimitReader(httpResp.Body, 8<<20))
	if err != nil {
		return nil, fmt.Errorf("fx: read body: %w", err)
	}
	if httpResp.StatusCode != http.StatusOK {
		return nil, &httpError{ScreenName: screenName, Status: httpResp.StatusCode, Body: head(body, 120)}
	}

	var resp fxResponse
	if err := json.Unmarshal(body, &resp); err != nil {
		return nil, fmt.Errorf("fx: decode response: %w", err)
	}
	if resp.Code != 200 {
		return nil, fmt.Errorf("fx: %s returned code %d", screenName, resp.Code)
	}
	return &resp, nil
}

func (f *FxSource) client() *http.Client {
	if f.HTTPClient != nil {
		return f.HTTPClient
	}
	return http.DefaultClient
}

func (r fxResult) toTweet() Tweet {
	t := Tweet{
		ID:               r.ID,
		URL:              r.URL,
		Text:             r.Text,
		CreatedAt:        parseTime(r.CreatedTimestamp, r.CreatedAt),
		AuthorScreenName: "",
	}
	if r.ReplyingTo != nil {
		t.ReplyTo = &ReplyContext{
			ScreenName: r.ReplyingTo.ScreenName,
			StatusID:   r.ReplyingTo.Status,
		}
	}
	if r.RepostedBy != nil {
		t.RepostedBy = &r.RepostedBy.ScreenName
	}
	if r.Author != nil {
		t.AuthorScreenName = r.Author.ScreenName
		t.AuthorName = r.Author.Name
		t.AvatarURL = r.Author.AvatarURL
	}
	if r.Media != nil {
		for _, m := range r.Media.All {
			if m.URL != "" {
				t.Media = append(t.Media, m.URL)
			}
		}
	}
	return t
}

// parseTime prefers the unix timestamp; the API serves inconsistent string
// formats ("Mon, 30 Nov 2026 06:52:26 GMT" and "Mon Nov 30 18:22:21 +0000 2026").
func parseTime(ts int64, s string) time.Time {
	if ts > 0 {
		return time.Unix(ts, 0).UTC()
	}
	for _, layout := range []string{time.RFC1123, "Mon Jan 02 15:04:05 -0700 2006", time.RFC3339} {
		if t, err := time.Parse(layout, s); err == nil {
			return t.UTC()
		}
	}
	return time.Time{}
}

// head returns at most n bytes of b, for error messages.
func head(b []byte, n int) string {
	if len(b) > n {
		return string(b[:n]) + "…"
	}
	return string(b)
}

// FetchStatus fetches one post by id, used to resolve a reply's parent text.
func (f *FxSource) FetchStatus(ctx context.Context, id string) (Tweet, error) {
	var lastErr error
	for attempt := 0; attempt <= len(f.RetryBackoff); attempt++ {
		if attempt > 0 {
			select {
			case <-ctx.Done():
				return Tweet{}, ctx.Err()
			case <-time.After(f.RetryBackoff[attempt-1]):
			}
		}
		t, err := f.fetchStatusOnce(ctx, id)
		if err == nil {
			return t, nil
		}
		lastErr = err
		if ctx.Err() != nil || !retryable(err) {
			return Tweet{}, err
		}
	}
	return Tweet{}, lastErr
}

func (f *FxSource) fetchStatusOnce(ctx context.Context, id string) (Tweet, error) {
	u := f.BaseURL + "/2/status/" + url.PathEscape(id)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return Tweet{}, err
	}
	req.Header.Set("User-Agent", "x-monitor (+https://github.com/zhangmanman/x-monitor)")
	req.Header.Set("Accept", "application/json")

	httpResp, err := f.client().Do(req)
	if err != nil {
		return Tweet{}, fmt.Errorf("fx: request status %s: %w", id, err)
	}
	defer httpResp.Body.Close()

	body, err := io.ReadAll(io.LimitReader(httpResp.Body, 8<<20))
	if err != nil {
		return Tweet{}, fmt.Errorf("fx: read body: %w", err)
	}
	if httpResp.StatusCode != http.StatusOK {
		return Tweet{}, fmt.Errorf("fx: status %s returned HTTP %d: %s", id, httpResp.StatusCode, head(body, 120))
	}

	var resp singleResponse
	if err := json.Unmarshal(body, &resp); err != nil {
		return Tweet{}, fmt.Errorf("fx: decode status: %w", err)
	}
	if resp.Code != 200 || resp.Status == nil {
		return Tweet{}, fmt.Errorf("fx: status %s returned code %d", id, resp.Code)
	}
	return resp.Status.toTweet(), nil
}

// retryable reports whether err is worth another attempt.
func retryable(err error) bool {
	var he *httpError
	if errors.As(err, &he) {
		return he.retryable()
	}
	// transport-level failures (timeouts, connection resets) are worth retrying
	return true
}
