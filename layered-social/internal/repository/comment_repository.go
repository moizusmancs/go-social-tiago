package repository

import (
	"context"

	"layered-social/internal/domain"
)

type CommentRepository interface {
	Create(ctx context.Context, c *domain.Comment) error
	ListByPost(ctx context.Context, postID int64) ([]domain.Comment, error)
}
