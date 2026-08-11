package domain

import "time"

// Comment is the domain representation of a comment on a post.
// AuthorUsername is populated by CommentRepository.ListByPost's join.
type Comment struct {
	ID             int64
	PostID         int64
	UserID         int64
	AuthorUsername string
	Content        string
	CreatedAt      time.Time
}
