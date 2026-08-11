package handler

import (
	"net/http"
	"time"

	"layered-social/internal/apperr"
	"layered-social/internal/domain"
	"layered-social/internal/handler/middleware"
	"layered-social/internal/response"
	"layered-social/internal/service"
)

type CommentHandler struct {
	logger   response.Logger
	comments service.CommentService
}

func NewCommentHandler(logger response.Logger, comments service.CommentService) *CommentHandler {
	return &CommentHandler{logger: logger, comments: comments}
}

type createCommentRequest struct {
	Content string `json:"content" validate:"required,max=1000"`
}

type commentResponse struct {
	ID        int64     `json:"id"`
	PostID    int64     `json:"post_id"`
	UserID    int64     `json:"user_id"`
	Author    string    `json:"author,omitempty"`
	Content   string    `json:"content"`
	CreatedAt time.Time `json:"created_at"`
}

// toCommentResponses is used by both CommentHandler.Create and
// PostHandler.Get (assembling the "one post + its comments" response) —
// one conversion, no matter how many endpoints need comment JSON.
func toCommentResponses(comments []domain.Comment) []commentResponse {
	out := make([]commentResponse, len(comments))
	for i, c := range comments {
		out[i] = commentResponse{
			ID: c.ID, PostID: c.PostID, UserID: c.UserID,
			Author: c.AuthorUsername, Content: c.Content, CreatedAt: c.CreatedAt,
		}
	}
	return out
}

// Create godoc: POST /v1/posts/{postID}/comments
func (h *CommentHandler) Create(w http.ResponseWriter, r *http.Request) {
	var req createCommentRequest
	if err := response.DecodeJSON(w, r, &req); err != nil {
		response.WriteError(h.logger, w, r, apperr.Invalid(err.Error(), err))
		return
	}
	if err := validate.Struct(req); err != nil {
		response.WriteError(h.logger, w, r, apperr.Invalid(err.Error(), err))
		return
	}

	post := middleware.PostFromContext(r)
	actor := middleware.UserFromContext(r)

	comment, err := h.comments.Create(r.Context(), service.CreateCommentInput{
		PostID: post.ID, AuthorID: actor.ID, Content: req.Content,
	})
	if err != nil {
		response.WriteError(h.logger, w, r, err)
		return
	}

	response.WriteJSON(w, http.StatusCreated, toCommentResponses([]domain.Comment{*comment})[0])
}
