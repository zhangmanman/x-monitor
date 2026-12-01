package notify

import (
	"context"
	"net/url"
	"path"
	"strings"
	"time"

	"github.com/zhangmanman/x-monitor/internal/config"
)

// Message is a normalised post ready for delivery.
type Message struct {
	Account       string
	AuthorName    string
	ID            string
	URL           string
	Text          string
	TextTruncated bool
	CreatedAt     time.Time
	Media         []string
}

// Notifier delivers a Message to one channel.
type Notifier interface {
	Name() string
	Send(ctx context.Context, m Message) error
}

// Build returns the notifiers whose channel is configured.
func Build(cfg config.NotifyConfig) []Notifier {
	var ns []Notifier
	if cfg.WecomWebhook != "" {
		ns = append(ns, NewWecom(cfg.WecomWebhook))
	}
	if cfg.FeishuWebhook != "" {
		ns = append(ns, NewFeishu(cfg.FeishuWebhook))
	}
	if cfg.GenericWebhook != "" {
		ns = append(ns, NewGeneric(cfg.GenericWebhook))
	}
	return ns
}

// SendAll delivers m to every notifier. ok is true when at least one channel
// succeeded; errs carries the failures keyed by channel name.
func SendAll(ctx context.Context, ns []Notifier, m Message) (ok bool, errs map[string]error) {
	errs = map[string]error{}
	for _, n := range ns {
		if err := n.Send(ctx, m); err != nil {
			errs[n.Name()] = err
			continue
		}
		ok = true
	}
	return ok, errs
}

// Truncate cuts s to at most limit runes and reports whether it changed.
// The cut is marked with an ellipsis.
func Truncate(s string, limit int) (string, bool) {
	if limit <= 0 {
		return s, false
	}
	r := []rune(s)
	if len(r) <= limit {
		return s, false
	}
	if limit == 1 {
		return "…", true
	}
	return string(r[:limit-1]) + "…", true
}

// BodyText returns the text to show, substituting a placeholder for
// media-only posts.
func BodyText(m Message) string {
	if strings.TrimSpace(m.Text) != "" {
		return m.Text
	}
	for _, raw := range m.Media {
		if ext := mediaExt(raw); ext == ".mp4" || ext == ".m3u8" {
			return "[视频]"
		}
	}
	if len(m.Media) > 0 {
		return "[图片]"
	}
	return ""
}

// mediaExt returns the lower-case file extension of a media URL, ignoring the
// query string ("…/x.mp4?tag=12" → ".mp4").
func mediaExt(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return ""
	}
	return strings.ToLower(path.Ext(u.Path))
}
