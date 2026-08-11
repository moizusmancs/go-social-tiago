package postgres

import (
	"context"

	"layered-social/internal/apperr"
	"layered-social/internal/domain"
	"layered-social/internal/repository"
)

type CommentRepo struct {
	*Store
}

func NewCommentRepo(store *Store) *CommentRepo { return &CommentRepo{Store: store} }

var _ repository.CommentRepository = (*CommentRepo)(nil)

func (r *CommentRepo) Create(ctx context.Context, c *domain.Comment) error {
	ctx, cancel := r.withTimeout(ctx)
	defer cancel()

	query := `
		INSERT INTO comments (post_id, user_id, content)
		VALUES ($1, $2, $3)
		RETURNING id, created_at
	`
	if err := r.conn(ctx).QueryRowContext(ctx, query, c.PostID, c.UserID, c.Content).
		Scan(&c.ID, &c.CreatedAt); err != nil {
		return apperr.Internal(err)
	}
	return nil
}

func (r *CommentRepo) ListByPost(ctx context.Context, postID int64) ([]domain.Comment, error) {
	ctx, cancel := r.withTimeout(ctx)
	defer cancel()

	query := `
		SELECT c.id, c.post_id, c.user_id, c.content, c.created_at, u.username
		FROM comments c
		JOIN users u ON u.id = c.user_id
		WHERE c.post_id = $1
		ORDER BY c.created_at DESC
	`

	rows, err := r.conn(ctx).QueryContext(ctx, query, postID)
	if err != nil {
		return nil, apperr.Internal(err)
	}
	defer rows.Close()

	comments := []domain.Comment{}
	for rows.Next() {
		var c domain.Comment
		if err := rows.Scan(&c.ID, &c.PostID, &c.UserID, &c.Content, &c.CreatedAt, &c.AuthorUsername); err != nil {
			return nil, apperr.Internal(err)
		}
		comments = append(comments, c)
	}
	if err := rows.Err(); err != nil {
		return nil, apperr.Internal(err)
	}

	return comments, nil
}
