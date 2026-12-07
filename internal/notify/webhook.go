package notify

import (
	"context"
	"fmt"
	"time"
)

// GenericNotifier POSTs a stable JSON document to any URL. The schema is part
// of the public contract (documented in README).
type GenericNotifier struct {
	URL string
}

// NewGeneric returns a notifier for url.
func NewGeneric(url string) *GenericNotifier { return &GenericNotifier{URL: url} }

// Name identifies the channel.
func (g *GenericNotifier) Name() string { return "generic" }

// Payload is the JSON body sent to a generic webhook.
type Payload struct {
	Source     string    `json:"source"`
	Account    string    `json:"account"`
	AuthorName string    `json:"author_name"`
	ID         string    `json:"id"`
	URL        string    `json:"url"`
	Text       string    `json:"text"`
	ReplyTo    *ReplyRef `json:"reply_to"`
	CreatedAt  string    `json:"created_at"`
	Media      []string  `json:"media"`
}

// ReplyRef is the post a message answers, when it is a reply.
type ReplyRef struct {
	Author string `json:"author"`
	Handle string `json:"handle"`
	Text   string `json:"text"`
}

// Send delivers the raw tweet as JSON.
func (g *GenericNotifier) Send(ctx context.Context, m Message) error {
	media := m.Media
	if media == nil {
		media = []string{}
	}
	created := ""
	if !m.CreatedAt.IsZero() {
		created = m.CreatedAt.UTC().Format(time.RFC3339)
	}
	p := Payload{
		Source:     "x-monitor",
		Account:    m.Account,
		AuthorName: m.AuthorName,
		ID:         m.ID,
		URL:        m.URL,
		Text:       m.Text,
		ReplyTo:    replyRef(m),
		CreatedAt:  created,
		Media:      media,
	}
	if _, err := postJSON(ctx, g.URL, p); err != nil {
		return fmt.Errorf("generic: %w", err)
	}
	return nil
}

func replyRef(m Message) *ReplyRef {
	if m.ReplyTo == nil {
		return nil
	}
	return &ReplyRef{
		Author: m.ReplyTo.Author,
		Handle: m.ReplyTo.Handle,
		Text:   m.ReplyTo.Text,
	}
}
