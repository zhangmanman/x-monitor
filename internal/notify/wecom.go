package notify

import (
	"context"
	"encoding/json"
	"fmt"
	"time"
)

const (
	// wecomMaxContentBytes is WeCom's documented cap for a markdown message.
	wecomMaxContentBytes = 4096
	// wecomTextBudget leaves room for the header, the link and the part marker.
	wecomTextBudget = 3600
)

// WecomNotifier posts to a WeCom group robot webhook.
type WecomNotifier struct {
	URL string
}

// NewWecom returns a notifier for url.
func NewWecom(url string) *WecomNotifier { return &WecomNotifier{URL: url} }

// Name identifies the channel.
func (w *WecomNotifier) Name() string { return "wecom" }

// Send delivers m as one or more markdown messages, splitting a post that is
// too long for a single message. A reply carries the text it answers.
func (w *WecomNotifier) Send(ctx context.Context, m Message) error {
	header := wecomHeader(m)
	block := ReplyBlock(m)
	footer := ""
	if m.URL != "" {
		footer = fmt.Sprintf("\n\n[查看原文](%s)", m.URL)
	}
	// Leave room for the header, the quoted post, the link and the part marker.
	budget := wecomMaxContentBytes - len(header) - len(block) - len(footer) - 16
	if budget < 200 {
		budget = 200
	}

	parts := SplitText(BodyText(m), budget, MaxParts)
	if len(parts) == 0 {
		parts = []string{""}
	}
	for i, body := range parts {
		content := body
		if i == 0 {
			content = header + block + body
		}
		content += footer
		if len(parts) > 1 {
			content = fmt.Sprintf("(%d/%d)\n\n", i+1, len(parts)) + content
		}
		if err := w.sendOne(ctx, content); err != nil {
			return err
		}
		if i < len(parts)-1 {
			time.Sleep(partDelay)
		}
	}
	return nil
}

// wecomHeader is the first line of a message: the author's nickname, and what
// they did.
func wecomHeader(m Message) string {
	if IsReply(m) {
		return fmt.Sprintf("**%s** 回复了 %s\n\n", DisplayName(m), QuotedShortName(m.ReplyTo))
	}
	return fmt.Sprintf("**%s** 发布了新推文\n\n", DisplayName(m))
}

func (w *WecomNotifier) sendOne(ctx context.Context, content string) error {
	payload := map[string]any{
		"msgtype":  "markdown",
		"markdown": map[string]string{"content": content},
	}
	body, err := postJSON(ctx, w.URL, payload)
	if err != nil {
		return fmt.Errorf("wecom: %w", err)
	}
	var resp struct {
		ErrCode int    `json:"errcode"`
		ErrMsg  string `json:"errmsg"`
	}
	if err := json.Unmarshal(body, &resp); err != nil {
		return fmt.Errorf("wecom: decode response: %w", err)
	}
	if resp.ErrCode != 0 {
		return fmt.Errorf("wecom: errcode %d: %s", resp.ErrCode, resp.ErrMsg)
	}
	return nil
}
