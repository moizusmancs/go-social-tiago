package service

import (
	"context"

	"layered-social/internal/domain"
	"layered-social/internal/repository"
)

type CreateCommentInput struct {
	PostID   int64
	AuthorID int64
	Content  string
}

type CommentService interface {
	Create(ctx context.Context, input CreateCommentInput) (*domain.Comment, error)
	ListByPost(ctx context.Context, postID int64) ([]domain.Comment, error)
}

type commentService struct {
	comments repository.CommentRepository
	posts    repository.PostRepository
}

func NewCommentService(comments repository.CommentRepository, posts repository.PostRepository) CommentService {
	return &commentService{comments: comments, posts: posts}
}

func (s *commentService) Create(ctx context.Context, input CreateCommentInput) (*domain.Comment, error) {
	// Confirm the post exists before attaching a comment to it, so a bad
	// postID surfaces as a clean 404 instead of an opaque FK violation.
	if _, err := s.posts.GetByID(ctx, input.PostID); err != nil {
		return nil, err
	}

	comment := &domain.Comment{
		PostID:  input.PostID,
		UserID:  input.AuthorID,
		Content: input.Content,
	}
	if err := s.comments.Create(ctx, comment); err != nil {
		return nil, err
	}
	return comment, nil
}

func (s *commentService) ListByPost(ctx context.Context, postID int64) ([]domain.Comment, error) {
	return s.comments.ListByPost(ctx, postID)
}
