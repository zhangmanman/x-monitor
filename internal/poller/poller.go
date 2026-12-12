package poller

import (
	"context"
	"log"
	"os"
	"strings"
	"time"

	"github.com/zhangmanman/x-monitor/internal/config"
	"github.com/zhangmanman/x-monitor/internal/notify"
	"github.com/zhangmanman/x-monitor/internal/source"
	"github.com/zhangmanman/x-monitor/internal/state"
)

const (
	// maxReplyLookups bounds the extra parent-post requests one cycle may make.
	// The upstream API throttles a single IP hard, so keep this small.
	maxReplyLookups = 5
	// replyTextLimit caps how much of the parent post is shown, in runes.
	replyTextLimit = 280
)

// DefaultFeedDelay spaces consecutive accounts so one cycle does not arrive as
// a burst at the API, which throttles a single IP hard.
const DefaultFeedDelay = 3 * time.Second

// Stats summarises one RunOnce cycle.
type Stats struct {
	Pushed      int
	Failed      int
	Skipped     int
	Firsts      int
	FetchFailed int
}

// Poller wires a source, state store and notifiers together.
type Poller struct {
	Cfg       *config.Config
	Src       source.Source
	State     *state.Store
	StatePath string
	Notifiers []notify.Notifier
	Logger    *log.Logger
	// Sleep is injectable so tests need not wait real intervals.
	Sleep func(time.Duration)
	// FeedDelay waits between accounts; zero means no wait.
	FeedDelay time.Duration
}

func (p *Poller) sleep(d time.Duration) {
	if d <= 0 {
		return
	}
	if p.Sleep != nil {
		p.Sleep(d)
		return
	}
	time.Sleep(d)
}

func (p *Poller) logger() *log.Logger {
	if p.Logger != nil {
		return p.Logger
	}
	return log.New(os.Stderr, "x-monitor: ", log.LstdFlags)
}

// FilterTweets keeps the posts that belong to feed under its filter settings.
// A post belongs to the account when it authored it, or when the account
// reposted someone else's (author is then the original poster).
func FilterTweets(tweets []source.Tweet, feed config.Feed) []source.Tweet {
	out := make([]source.Tweet, 0, len(tweets))
	for _, t := range tweets {
		isAuthor := strings.EqualFold(t.AuthorScreenName, feed.ScreenName)
		isReposter := t.RepostedBy != nil && strings.EqualFold(*t.RepostedBy, feed.ScreenName)
		if !isAuthor && !isReposter {
			continue
		}
		// Any record carrying reposted_by is a repost of something, whether
		// we made it or someone reposted us; include_retweets gates them all.
		if t.RepostedBy != nil && !feed.IncludeRetweets {
			continue
		}
		if t.ReplyTo != nil && !feed.IncludeReplies {
			continue
		}
		out = append(out, t)
	}
	return out
}

// RunOnce polls every configured feed and delivers new posts.
func (p *Poller) RunOnce(ctx context.Context) (Stats, error) {
	var st Stats
	for i, feed := range p.Cfg.Feeds {
		if i > 0 && p.FeedDelay > 0 {
			select {
			case <-ctx.Done():
				return st, ctx.Err()
			case <-time.After(p.FeedDelay):
			}
		}
		tweets, err := p.Src.Fetch(ctx, feed.ScreenName, p.Cfg.Source.MaxPages)
		if err != nil {
			st.FetchFailed++
			p.logger().Printf("feed %s: fetch failed: %v", feed.ScreenName, err)
			continue
		}
		tweets = FilterTweets(tweets, feed)
		key := strings.ToLower(feed.ScreenName)

		fs, known := p.State.Get(key)
		if !known || !fs.Initialized {
			for _, t := range tweets {
				p.State.MarkSeen(key, t.ID)
			}
			fs = mustGet(p.State, key)
			fs.Initialized = true
			p.State.Set(key, fs)
			if err := p.State.Save(p.StatePath); err != nil {
				return st, err
			}
			p.logger().Printf("feed %s: first run, recorded %d existing posts (nothing pushed)", feed.ScreenName, len(tweets))
			st.Firsts++
			continue
		}

		// Oldest first so a burst arrives in reading order.
		lookups := maxReplyLookups
		for i := len(tweets) - 1; i >= 0; i-- {
			t := tweets[i]
			if t.ID == "" || p.State.Seen(key, t.ID) {
				st.Skipped++
				continue
			}
			p.enrichReply(ctx, &t, &lookups)

			// The full text travels to the notifier, which splits it across as
			// many messages as its channel allows.
			msg := notify.Message{
				Account:    key,
				AuthorName: displayName(feed, t),
				ID:         t.ID,
				URL:        t.URL,
				Text:       t.Text,
				CreatedAt:  t.CreatedAt,
				Media:      t.Media,
			}
			if t.ReplyTo != nil && t.ReplyTo.Text != "" {
				msg.ReplyTo = &notify.Quoted{
					Author: t.ReplyTo.AuthorName,
					Handle: t.ReplyTo.ScreenName,
					Text:   t.ReplyTo.Text,
				}
			}
			ok, errs := notify.SendAll(ctx, p.Notifiers, msg)
			if !ok {
				st.Failed++
				for name, e := range errs {
					p.logger().Printf("feed %s: push %s via %s failed: %v", feed.ScreenName, t.ID, name, e)
				}
				continue
			}
			p.State.MarkSeen(key, t.ID)
			if err := p.State.Save(p.StatePath); err != nil {
				return st, err
			}
			st.Pushed++
			p.sleep(time.Duration(p.Cfg.PushIntervalMS) * time.Millisecond)
		}
	}
	return st, nil
}

// enrichReply fills in the author and text of the post a tweet answers. The
// timeline payload only carries the parent's id, so this costs one request per
// reply, capped per cycle. A failure leaves the reference empty: the reply is
// still delivered, just without its parent's text.
func (p *Poller) enrichReply(ctx context.Context, t *source.Tweet, budget *int) {
	if t.ReplyTo == nil || t.ReplyTo.Text != "" || t.ReplyTo.StatusID == "" {
		return
	}
	if *budget <= 0 {
		return
	}
	sf, ok := p.Src.(source.SingleFetcher)
	if !ok {
		return
	}
	*budget--
	parent, err := sf.FetchStatus(ctx, t.ReplyTo.StatusID)
	if err != nil {
		p.logger().Printf("reply parent %s unavailable: %v", t.ReplyTo.StatusID, err)
		return
	}
	if t.ReplyTo.ScreenName == "" {
		t.ReplyTo.ScreenName = parent.AuthorScreenName
	}
	t.ReplyTo.AuthorName = parent.AuthorName
	t.ReplyTo.Text = ellipsis(parent.Text, replyTextLimit)
}

// displayName is the nickname to show: the configured name, then the post
// author's name when the account wrote it, then nothing (the handle is used).
func displayName(feed config.Feed, t source.Tweet) string {
	if feed.Name != "" {
		return feed.Name
	}
	if strings.EqualFold(t.AuthorScreenName, feed.ScreenName) {
		return t.AuthorName
	}
	return ""
}

func ellipsis(s string, limit int) string {
	r := []rune(s)
	if len(r) <= limit {
		return s
	}
	if limit < 1 {
		return ""
	}
	return string(r[:limit-1]) + "…"
}

func mustGet(s *state.Store, key string) state.FeedState {
	fs, _ := s.Get(key)
	return fs
}

func firstNonEmpty(a, b string) string {
	if a != "" {
		return a
	}
	return b
}
