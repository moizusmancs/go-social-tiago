package service

import (
	"context"

	"layered-social/internal/apperr"
	"layered-social/internal/repository"
)

type FollowService interface {
	Follow(ctx context.Context, followerID, followeeID int64) error
	Unfollow(ctx context.Context, followerID, followeeID int64) error
}

type followService struct {
	follows repository.FollowRepository
}

func NewFollowService(follows repository.FollowRepository) FollowService {
	return &followService{follows: follows}
}

func (s *followService) Follow(ctx context.Context, followerID, followeeID int64) error {
	if followerID == followeeID {
		return apperr.Invalid("you can't follow yourself", nil)
	}
	return s.follows.Follow(ctx, followerID, followeeID)
}

func (s *followService) Unfollow(ctx context.Context, followerID, followeeID int64) error {
	return s.follows.Unfollow(ctx, followerID, followeeID)
}
