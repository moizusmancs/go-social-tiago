package repository

import "context"

// FollowRepository has exactly one shape for both directions: Follow and
// Unfollow take (followerID, followeeID) in the same order, always meaning
// "followerID acts on followeeID." Keeping that symmetry at the interface
// level is what stops the two operations from silently drifting apart —
// see the postgres implementation's doc comment for the concrete bug this
// mirrors in the original codebase.
type FollowRepository interface {
	Follow(ctx context.Context, followerID, followeeID int64) error
	Unfollow(ctx context.Context, followerID, followeeID int64) error
}
