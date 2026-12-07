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
		if t.ReplyingTo != nil && !feed.IncludeReplies {
			continue
		}
		out = append(out, t)
	}
	return out
}

// RunOnce polls every configured feed and delivers new posts.
func (p *Poller) RunOnce(ctx context.Context) (Stats, error) {
	var st Stats
	for _, feed := range p.Cfg.Feeds {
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
		for i := len(tweets) - 1; i >= 0; i-- {
			t := tweets[i]
			if t.ID == "" || p.State.Seen(key, t.ID) {
				st.Skipped++
				continue
			}
			// The full text travels to the notifier, which splits it across as
			// many messages as its channel allows.
			msg := notify.Message{
				Account:    key,
				AuthorName: firstNonEmpty(feed.Name, t.AuthorName),
				ID:         t.ID,
				URL:        t.URL,
				Text:       t.Text,
				CreatedAt:  t.CreatedAt,
				Media:      t.Media,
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
