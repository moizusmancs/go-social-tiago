package postgres

import (
	"context"
	"database/sql"
	"errors"

	"github.com/lib/pq"

	"layered-social/internal/apperr"
	"layered-social/internal/domain"
	"layered-social/internal/repository"
)

type PostRepo struct {
	*Store
}

func NewPostRepo(store *Store) *PostRepo { return &PostRepo{Store: store} }

var _ repository.PostRepository = (*PostRepo)(nil)

func (r *PostRepo) Create(ctx context.Context, p *domain.Post) error {
	ctx, cancel := r.withTimeout(ctx)
	defer cancel()

	query := `
		INSERT INTO posts (title, content, user_id, tags)
		VALUES ($1, $2, $3, $4)
		RETURNING id, created_at, updated_at, version
	`

	err := r.conn(ctx).QueryRowContext(ctx, query, p.Title, p.Content, p.UserID, pq.Array(p.Tags)).
		Scan(&p.ID, &p.CreatedAt, &p.UpdatedAt, &p.Version)
	if err != nil {
		return apperr.Internal(err)
	}
	return nil
}

func (r *PostRepo) GetByID(ctx context.Context, id int64) (*domain.Post, error) {
	ctx, cancel := r.withTimeout(ctx)
	defer cancel()

	query := `
		SELECT p.id, p.title, p.content, p.user_id, p.tags, p.created_at, p.updated_at, p.version, u.username
		FROM posts p
		JOIN users u ON u.id = p.user_id
		WHERE p.id = $1
	`

	p := &domain.Post{}
	err := r.conn(ctx).QueryRowContext(ctx, query, id).Scan(
		&p.ID, &p.Title, &p.Content, &p.UserID, pq.Array(&p.Tags), &p.CreatedAt, &p.UpdatedAt, &p.Version,
		&p.AuthorUsername,
	)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, apperr.NotFound("post not found", err)
		}
		return nil, apperr.Internal(err)
	}
	return p, nil
}

// Update is the optimistic-concurrency check-and-write: it succeeds only
// if version still equals p.Version, in one atomic statement — no
// explicit transaction needed, because the check and the write can't be
// interleaved with another writer's UPDATE within a single SQL statement.
func (r *PostRepo) Update(ctx context.Context, p *domain.Post) error {
	ctx, cancel := r.withTimeout(ctx)
	defer cancel()

	query := `
		UPDATE posts
		SET title = $1, content = $2, version = version + 1
		WHERE id = $3 AND version = $4
		RETURNING version, updated_at
	`

	err := r.conn(ctx).QueryRowContext(ctx, query, p.Title, p.Content, p.ID, p.Version).
		Scan(&p.Version, &p.UpdatedAt)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return apperr.Conflict("post was modified since you last read it, refetch and try again", err)
		}
		return apperr.Internal(err)
	}
	return nil
}

func (r *PostRepo) Delete(ctx context.Context, id int64) error {
	ctx, cancel := r.withTimeout(ctx)
	defer cancel()

	res, err := r.conn(ctx).ExecContext(ctx, `DELETE FROM posts WHERE id = $1`, id)
	if err != nil {
		return apperr.Internal(err)
	}

	rows, err := res.RowsAffected()
	if err != nil {
		return apperr.Internal(err)
	}
	if rows == 0 {
		return apperr.NotFound("post not found", nil)
	}
	return nil
}

// Feed matches userID's own posts OR posts by anyone userID follows via a
// subquery, not an inner join — so a user who follows nobody still sees
// their own posts. followers.user_id is always the actor (the follower);
// see repository.FollowRepository's doc comment.
func (r *PostRepo) Feed(ctx context.Context, userID int64, q domain.FeedQuery) ([]domain.PostWithCommentCount, error) {
	ctx, cancel := r.withTimeout(ctx)
	defer cancel()

	sortDir := "DESC"
	if q.Sort == "asc" {
		sortDir = "ASC"
	}

	query := `
		SELECT
			p.id, p.user_id, p.title, p.content, p.created_at, p.updated_at, p.version, p.tags,
			u.username,
			COUNT(c.id) AS comment_count
		FROM posts p
		LEFT JOIN comments c ON c.post_id = p.id
		LEFT JOIN users u ON u.id = p.user_id
		WHERE
			(p.user_id = $1 OR p.user_id IN (SELECT follower_id FROM followers WHERE user_id = $1))
			AND (p.title ILIKE '%' || $4 || '%' OR p.content ILIKE '%' || $4 || '%')
			AND (p.tags @> $5 OR $5 = '{}')
			AND p.created_at >= COALESCE($6::timestamptz, '-infinity')
			AND p.created_at <= COALESCE($7::timestamptz, 'infinity')
		GROUP BY p.id, u.username
		ORDER BY p.created_at ` + sortDir + `
		LIMIT $2 OFFSET $3
	`

	rows, err := r.conn(ctx).QueryContext(ctx, query,
		userID, q.Limit, q.Offset, q.Search, pq.Array(q.Tags), q.Since, q.Until,
	)
	if err != nil {
		return nil, apperr.Internal(err)
	}
	defer rows.Close()

	var feed []domain.PostWithCommentCount
	for rows.Next() {
		var p domain.PostWithCommentCount
		if err := rows.Scan(
			&p.ID, &p.UserID, &p.Title, &p.Content, &p.CreatedAt, &p.UpdatedAt, &p.Version, pq.Array(&p.Tags),
			&p.AuthorUsername, &p.CommentCount,
		); err != nil {
			return nil, apperr.Internal(err)
		}
		feed = append(feed, p)
	}
	if err := rows.Err(); err != nil {
		return nil, apperr.Internal(err)
	}

	return feed, nil
}
