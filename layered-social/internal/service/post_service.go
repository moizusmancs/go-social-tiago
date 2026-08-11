package service

import (
	"context"

	"layered-social/internal/apperr"
	"layered-social/internal/domain"
	"layered-social/internal/platform/cache"
	"layered-social/internal/repository"
)

type CreatePostInput struct {
	Title    string
	Content  string
	Tags     []string
	AuthorID int64
}

type PostService interface {
	Create(ctx context.Context, input CreatePostInput) (*domain.Post, error)
	GetByID(ctx context.Context, postID int64) (*domain.Post, error)
	// Update and Delete take an already-loaded post (typically loaded once
	// by middleware.LoadPost) rather than a postID, so a single request
	// never fetches the same post twice.
	Update(ctx context.Context, actor *domain.User, post *domain.Post, update domain.PostUpdate) (*domain.Post, error)
	Delete(ctx context.Context, actor *domain.User, post *domain.Post) error
	Feed(ctx context.Context, userID int64, q domain.FeedQuery) ([]domain.PostWithCommentCount, error)
}

type postService struct {
	posts     repository.PostRepository
	roles     repository.RoleRepository
	userCache cache.Store[domain.User]
}

func NewPostService(posts repository.PostRepository, roles repository.RoleRepository, userCache cache.Store[domain.User]) PostService {
	return &postService{posts: posts, roles: roles, userCache: userCache}
}

func (s *postService) Create(ctx context.Context, input CreatePostInput) (*domain.Post, error) {
	post := &domain.Post{
		Title:   input.Title,
		Content: input.Content,
		Tags:    input.Tags,
		UserID:  input.AuthorID,
	}
	if err := s.posts.Create(ctx, post); err != nil {
		return nil, err
	}
	return post, nil
}

func (s *postService) GetByID(ctx context.Context, postID int64) (*domain.Post, error) {
	return s.posts.GetByID(ctx, postID)
}

func (s *postService) Update(ctx context.Context, actor *domain.User, post *domain.Post, update domain.PostUpdate) (*domain.Post, error) {
	if err := s.authorize(ctx, actor, post, domain.RoleModerator); err != nil {
		return nil, err
	}

	if update.Title != nil {
		post.Title = *update.Title
	}
	if update.Content != nil {
		post.Content = *update.Content
	}

	if err := s.posts.Update(ctx, post); err != nil {
		return nil, err
	}

	// The cached copy of the author's user record is now stale in the
	// sense that "their most recent activity changed" — matches the
	// original's invalidation trigger, even though the user record itself
	// didn't change.
	_ = s.userCache.Delete(ctx, userCacheKey(post.UserID))

	return post, nil
}

func (s *postService) Delete(ctx context.Context, actor *domain.User, post *domain.Post) error {
	if err := s.authorize(ctx, actor, post, domain.RoleAdmin); err != nil {
		return err
	}
	return s.posts.Delete(ctx, post.ID)
}

func (s *postService) Feed(ctx context.Context, userID int64, q domain.FeedQuery) ([]domain.PostWithCommentCount, error) {
	return s.posts.Feed(ctx, userID, q)
}

// authorize is the one place "who may act on someone else's post" is
// decided: the owner always may; anyone else needs a role whose level is
// at least requiredRole's. Both Update and Delete call this instead of
// each re-deciding it — see cmd/api's checkPostOwnership middleware in
// the original codebase for the HTTP-layer version of the same rule.
func (s *postService) authorize(ctx context.Context, actor *domain.User, post *domain.Post, requiredRole string) error {
	if post.UserID == actor.ID {
		return nil
	}

	role, err := s.roles.GetByName(ctx, requiredRole)
	if err != nil {
		return err
	}

	if actor.Role.Level < role.Level {
		return apperr.Forbidden("you don't have permission to do this", nil)
	}

	return nil
}
