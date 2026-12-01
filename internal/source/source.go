package source

import (
	"context"
	"time"
)

// Tweet is a single post normalised across data sources.
type Tweet struct {
	ID               string
	URL              string
	Text             string
	AuthorScreenName string
	AuthorName       string
	AvatarURL        string
	CreatedAt        time.Time
	ReplyingTo       *string
	RepostedBy       *string
	Media            []string
}

// Source fetches a user's recent posts.
type Source interface {
	Fetch(ctx context.Context, screenName string, maxPages int) ([]Tweet, error)
}
