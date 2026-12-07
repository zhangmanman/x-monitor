package notify

import (
	"context"
	"fmt"
	"net/url"
	"path"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/zhangmanman/x-monitor/internal/config"
)

// Quoted is another post shown inside a message: the post being replied to, or
// the post being quoted.
type Quoted struct {
	Author string // display name, may be empty
	Handle string // screen name, without "@"
	Text   string
}

// Message is a normalised post ready for delivery.
type Message struct {
	Account    string // screen name of the monitored account
	AuthorName string // display name of the monitored account, may be empty
	ID         string
	URL        string
	Text       string
	ReplyTo    *Quoted
	CreatedAt  time.Time
	Media      []string
}

// DisplayName is the name shown to readers: the nickname when known, otherwise
// the @handle.
func DisplayName(m Message) string {
	if strings.TrimSpace(m.AuthorName) != "" {
		return m.AuthorName
	}
	return "@" + m.Account
}

// QuotedName is how a referenced post's author is shown.
func QuotedName(q *Quoted) string {
	if q == nil {
		return ""
	}
	name := strings.TrimSpace(q.Author)
	handle := strings.TrimPrefix(strings.TrimSpace(q.Handle), "@")
	switch {
	case name != "" && handle != "":
		return fmt.Sprintf("%s (@%s)", name, handle)
	case name != "":
		return name
	case handle != "":
		return "@" + handle
	}
	return "原帖作者"
}

// QuotedShortName is the bare name used in a header line, without the handle.
func QuotedShortName(q *Quoted) string {
	if q == nil {
		return ""
	}
	if name := strings.TrimSpace(q.Author); name != "" {
		return name
	}
	if handle := strings.TrimPrefix(strings.TrimSpace(q.Handle), "@"); handle != "" {
		return "@" + handle
	}
	return "原帖作者"
}

// ReplyBlock renders the referenced post, or "" when there is nothing to show.
// It is plain markdown, which both WeCom and Feishu render.
func ReplyBlock(m Message) string {
	if m.ReplyTo == nil || strings.TrimSpace(m.ReplyTo.Text) == "" {
		return ""
	}
	return fmt.Sprintf("**%s 原帖：**\n%s\n\n", QuotedName(m.ReplyTo), m.ReplyTo.Text)
}

// IsReply reports whether the message carries a referenced post.
func IsReply(m Message) bool {
	return m.ReplyTo != nil && strings.TrimSpace(m.ReplyTo.Text) != ""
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

const (
	// MaxParts bounds how many messages one post may become. Posts longer than
	// this are cut and the final part points at the original.
	MaxParts = 10

	// truncatedMarker ends the last part when MaxParts is reached.
	truncatedMarker = "…（内容过长，其余请查看原文）"

	// partDelay spaces consecutive parts of the same post so a long post does
	// not burn through a channel's per-minute limit.
	partDelay = 500 * time.Millisecond
)

// splitSeps are the boundaries SplitText prefers, most desirable first.
var splitSeps = []string{
	"\n\n", "\n", "。", "！", "？", "；", ". ", "! ", "? ", "; ", "，", ", ", " ",
}

// SplitText cuts s into parts of at most limit bytes each, preferring paragraph,
// then line, then sentence, then clause boundaries, and never splitting a rune.
// At most maxParts parts are returned; when content remains, the last part ends
// with a marker telling the reader to open the original post.
func SplitText(s string, limit, maxParts int) []string {
	s = strings.TrimSpace(s)
	if s == "" {
		return nil
	}
	if limit < 128 {
		limit = 128
	}
	if maxParts < 1 {
		maxParts = 1
	}

	var parts []string
	rest := s
	for {
		if len(rest) <= limit {
			return append(parts, rest)
		}
		if len(parts) == maxParts-1 {
			cut := cutAt(rest, limit-len(truncatedMarker))
			return append(parts, cut+truncatedMarker)
		}
		cut := cutAt(rest, limit)
		parts = append(parts, cut)
		rest = strings.TrimSpace(rest[len(cut):])
		if rest == "" {
			return parts
		}
	}
}

// cutAt returns the longest natural prefix of s that is at most limit bytes and
// ends on a rune boundary.
func cutAt(s string, limit int) string {
	if limit <= 0 {
		limit = 128
	}
	if len(s) <= limit {
		return s
	}
	i := limit
	for i > 0 && !utf8.RuneStart(s[i]) {
		i--
	}
	if i == 0 {
		i = limit
	}
	head := s[:i]
	minKeep := i * 3 / 5
	for _, sep := range splitSeps {
		if j := strings.LastIndex(head, sep); j >= minKeep {
			return strings.TrimRight(s[:j+len(sep)], " \t")
		}
	}
	return strings.TrimRight(head, " \t\n")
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
