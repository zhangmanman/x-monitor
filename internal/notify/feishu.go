package notify

import (
	"context"
	"encoding/json"
	"fmt"
)

// FeishuNotifier posts an interactive card to a Feishu group robot webhook.
type FeishuNotifier struct {
	URL string
}

// NewFeishu returns a notifier for url.
func NewFeishu(url string) *FeishuNotifier { return &FeishuNotifier{URL: url} }

// Name identifies the channel.
func (f *FeishuNotifier) Name() string { return "feishu" }

// Send delivers m as an interactive card.
func (f *FeishuNotifier) Send(ctx context.Context, m Message) error {
	elements := []map[string]any{
		{
			"tag":  "div",
			"text": map[string]string{"tag": "lark_md", "content": BodyText(m)},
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
				"title":    map[string]string{"tag": "plain_text", "content": "@" + m.Account + " 新推文"},
				"template": "blue",
			},
			"elements": elements,
		},
	}
	body, err := postJSON(ctx, f.URL, payload)
	if err != nil {
		return fmt.Errorf("feishu: %w", err)
	}
	var resp struct {
		Code int    `json:"code"`
		Msg  string `json:"msg"`
	}
	if err := json.Unmarshal(body, &resp); err != nil {
		return fmt.Errorf("feishu: decode response: %w", err)
	}
	if resp.Code != 0 {
		return fmt.Errorf("feishu: code %d: %s", resp.Code, resp.Msg)
	}
	return nil
}
