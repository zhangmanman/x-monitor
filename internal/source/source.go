package source

import (
	"context"
	"time"
)

// ReplyContext identifies the post a reply is answering. Text is filled in
// lazily: the timeline payload only carries the parent's author and id.
type ReplyContext struct {
	ScreenName string
	AuthorName string
	StatusID   string
	Text       string
}

// Tweet is a single post normalised across data sources.
type Tweet struct {
	ID               string
	URL              string
	Text             string
	AuthorScreenName string
	AuthorName       string
	AvatarURL        string
	CreatedAt        time.Time
	ReplyTo          *ReplyContext
	RepostedBy       *string
	Media            []string
}

// Source fetches a user's recent posts.
type Source interface {
	Fetch(ctx context.Context, screenName string, maxPages int) ([]Tweet, error)
}

// SingleFetcher is implemented by sources that can look up one post by id,
// which is how a reply's parent text is retrieved.
type SingleFetcher interface {
	FetchStatus(ctx context.Context, id string) (Tweet, error)
}
