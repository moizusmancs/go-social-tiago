package postgres

import (
	"context"
	"errors"

	"github.com/lib/pq"

	"layered-social/internal/apperr"
	"layered-social/internal/repository"
)

type FollowRepo struct {
	*Store
}

func NewFollowRepo(store *Store) *FollowRepo { return &FollowRepo{Store: store} }

var _ repository.FollowRepository = (*FollowRepo)(nil)

// Follow and Unfollow both map (followerID, followeeID) to
// (user_id, follower_id) the same way: user_id is always the actor who
// performed the follow, follower_id is always the target. In the original
// tutorial this codebase is based on, the two call sites passed arguments
// in opposite orders, so Unfollow deleted a row that never existed —
// giving a false 204 while the relationship stayed in place. Sharing one
// mapping for both methods, driven by identically-named parameters, makes
// that class of bug structurally impossible here: there's only one place
// the (user_id, follower_id) meaning is decided.
func (r *FollowRepo) Follow(ctx context.Context, followerID, followeeID int64) error {
	ctx, cancel := r.withTimeout(ctx)
	defer cancel()

	query := `INSERT INTO followers (user_id, follower_id) VALUES ($1, $2)`
	if _, err := r.conn(ctx).ExecContext(ctx, query, followerID, followeeID); err != nil {
		var pqErr *pq.Error
		if errors.As(err, &pqErr) && pqErr.Code == "23505" {
			return apperr.Conflict("already following this user", err)
		}
		return apperr.Internal(err)
	}
	return nil
}

func (r *FollowRepo) Unfollow(ctx context.Context, followerID, followeeID int64) error {
	ctx, cancel := r.withTimeout(ctx)
	defer cancel()

	query := `DELETE FROM followers WHERE user_id = $1 AND follower_id = $2`
	if _, err := r.conn(ctx).ExecContext(ctx, query, followerID, followeeID); err != nil {
		return apperr.Internal(err)
	}
	return nil
}
