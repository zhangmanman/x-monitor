package notify

import (
	"context"
	"encoding/json"
	"fmt"
)

// WecomNotifier posts to a WeCom group robot webhook.
type WecomNotifier struct {
	URL string
}

// NewWecom returns a notifier for url.
func NewWecom(url string) *WecomNotifier { return &WecomNotifier{URL: url} }

// Name identifies the channel.
func (w *WecomNotifier) Name() string { return "wecom" }

// Send delivers m as a markdown message.
func (w *WecomNotifier) Send(ctx context.Context, m Message) error {
	content := fmt.Sprintf("**@%s** 发布了新推文\n\n%s", m.Account, BodyText(m))
	if m.URL != "" {
		content += fmt.Sprintf("\n\n[查看原文](%s)", m.URL)
	}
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
