package notify

import (
	"context"
	"encoding/json"
	"fmt"
	"time"
)

const (
	// feishuMaxBodyBytes is a conservative cap for one Feishu custom-bot request
	// (the documented limit for the whole request is 30 KB).
	feishuMaxBodyBytes = 20000
	// feishuTextBudget leaves room for the card wrapper and JSON escaping.
	feishuTextBudget = 12000
)

// FeishuNotifier posts an interactive card to a Feishu group robot webhook.
type FeishuNotifier struct {
	URL string
}

// NewFeishu returns a notifier for url.
func NewFeishu(url string) *FeishuNotifier { return &FeishuNotifier{URL: url} }

// Name identifies the channel.
func (f *FeishuNotifier) Name() string { return "feishu" }

// Send delivers m as one or more interactive cards, splitting a post that is
// too long for a single message.
func (f *FeishuNotifier) Send(ctx context.Context, m Message) error {
	parts := SplitText(BodyText(m), feishuTextBudget, MaxParts)
	if len(parts) == 0 {
		parts = []string{""}
	}
	for i, body := range parts {
		title := feishuTitle(m)
		if len(parts) > 1 {
			title = fmt.Sprintf("%s (%d/%d)", title, i+1, len(parts))
		}
		content := body
		if i == 0 {
			content = ReplyBlock(m) + body
		}
		if err := f.sendOne(ctx, m, title, content); err != nil {
			return err
		}
		if i < len(parts)-1 {
			time.Sleep(partDelay)
		}
	}
	return nil
}

// feishuTitle is the card title: the author's nickname, and what they did.
func feishuTitle(m Message) string {
	if IsReply(m) {
		return fmt.Sprintf("%s 回复了 %s", DisplayName(m), QuotedShortName(m.ReplyTo))
	}
	return DisplayName(m) + " 新推文"
}

func (f *FeishuNotifier) sendOne(ctx context.Context, m Message, title, body string) error {
	elements := []map[string]any{
		{
			"tag":  "div",
			"text": map[string]string{"tag": "lark_md", "content": body},
		},
	}
	if m.URL != "" {
		elements = append(elements, map[string]any{
			"tag": "action",
			"actions": []map[string]any{{
				"tag":  "button",
				"text": map[string]string{"tag": "plain_text", "content": "查看原文"},
				"url":  m.URL,
				"type": "default",
			}},
		})
	}
	payload := map[string]any{
		"msg_type": "interactive",
		"card": map[string]any{
			"header": map[string]any{
				"title":    map[string]string{"tag": "plain_text", "content": title},
				"template": "blue",
			},
			"elements": elements,
		},
	}
	raw, err := postJSON(ctx, f.URL, payload)
	if err != nil {
		return fmt.Errorf("feishu: %w", err)
	}
	var resp struct {
		Code int    `json:"code"`
		Msg  string `json:"msg"`
	}
	if err := json.Unmarshal(raw, &resp); err != nil {
		return fmt.Errorf("feishu: decode response: %w", err)
	}
	if resp.Code != 0 {
		return fmt.Errorf("feishu: code %d: %s", resp.Code, resp.Msg)
	}
	return nil
}
