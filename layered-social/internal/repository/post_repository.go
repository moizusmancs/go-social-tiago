package repository

import (
	"context"

	"layered-social/internal/domain"
)

type PostRepository interface {
	Create(ctx context.Context, p *domain.Post) error
	GetByID(ctx context.Context, id int64) (*domain.Post, error)
	// Update writes p.Title/p.Content and bumps the version column, but
	// only if the row's current version still equals p.Version — the
	// optimistic-concurrency check. On success it writes the new version
	// and updated_at back into p. On a mismatch it returns an
	// apperr.KindConflict error and leaves p untouched.
	Update(ctx context.Context, p *domain.Post) error
	Delete(ctx context.Context, id int64) error
	// Feed returns userID's own posts plus posts from everyone userID
	// follows, filtered/sorted/paginated per q.
	Feed(ctx context.Context, userID int64, q domain.FeedQuery) ([]domain.PostWithCommentCount, error)
}
