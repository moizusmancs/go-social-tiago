package domain

import "time"

// Post is the domain representation of a post. AuthorUsername is a
// convenience field populated by read paths that join against users
// (feed, single-post fetch) — it is not written back by updates.
type Post struct {
	ID             int64
	Title          string
	Content        string
	Tags           []string
	UserID         int64
	AuthorUsername string
	CreatedAt      time.Time
	UpdatedAt      time.Time
	// Version backs optimistic concurrency: PostRepository.Update only
	// succeeds if the row's current version still matches the Version the
	// caller last read. See PostService.Update.
	Version int
}

// PostUpdate carries only the fields a client may change. A nil field
// means "leave as is" — the classic partial-PATCH pattern.
type PostUpdate struct {
	Title   *string
	Content *string
}

// FeedQuery describes one page of a user's feed: their own posts plus
// posts from everyone they follow, optionally filtered and sorted.
type FeedQuery struct {
	Limit  int
	Offset int
	Sort   string // "asc" or "desc"
	Tags   []string
	Search string
	Since  *time.Time
	Until  *time.Time
}

// PostWithCommentCount is what the feed returns — a post plus how many
// comments it has, without loading every comment.
type PostWithCommentCount struct {
	Post
	CommentCount int
}
