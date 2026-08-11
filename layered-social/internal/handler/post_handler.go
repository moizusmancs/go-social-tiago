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

type PostHandler struct {
	logger   response.Logger
	posts    service.PostService
	comments service.CommentService
}

func NewPostHandler(logger response.Logger, posts service.PostService, comments service.CommentService) *PostHandler {
	return &PostHandler{logger: logger, posts: posts, comments: comments}
}

type createPostRequest struct {
	Title   string   `json:"title" validate:"required,max=100"`
	Content string   `json:"content" validate:"required,max=1000"`
	Tags    []string `json:"tags"`
}

type postResponse struct {
	ID        int64             `json:"id"`
	Title     string            `json:"title"`
	Content   string            `json:"content"`
	Tags      []string          `json:"tags"`
	UserID    int64             `json:"user_id"`
	Author    string            `json:"author,omitempty"`
	CreatedAt time.Time         `json:"created_at"`
	UpdatedAt time.Time         `json:"updated_at"`
	Version   int               `json:"version"`
	Comments  []commentResponse `json:"comments,omitempty"`
}

func toPostResponse(p *domain.Post) postResponse {
	return postResponse{
		ID: p.ID, Title: p.Title, Content: p.Content, Tags: p.Tags,
		UserID: p.UserID, Author: p.AuthorUsername,
		CreatedAt: p.CreatedAt, UpdatedAt: p.UpdatedAt, Version: p.Version,
	}
}

// Create godoc: POST /v1/posts
func (h *PostHandler) Create(w http.ResponseWriter, r *http.Request) {
	var req createPostRequest
	if err := response.DecodeJSON(w, r, &req); err != nil {
		response.WriteError(h.logger, w, r, apperr.Invalid(err.Error(), err))
		return
	}
	if err := validate.Struct(req); err != nil {
		response.WriteError(h.logger, w, r, apperr.Invalid(err.Error(), err))
		return
	}

	actor := middleware.UserFromContext(r)

	post, err := h.posts.Create(r.Context(), service.CreatePostInput{
		Title: req.Title, Content: req.Content, Tags: req.Tags, AuthorID: actor.ID,
	})
	if err != nil {
		response.WriteError(h.logger, w, r, err)
		return
	}

	response.WriteJSON(w, http.StatusCreated, toPostResponse(post))
}

// Get godoc: GET /v1/posts/{postID}
func (h *PostHandler) Get(w http.ResponseWriter, r *http.Request) {
	post := middleware.PostFromContext(r)

	comments, err := h.comments.ListByPost(r.Context(), post.ID)
	if err != nil {
		response.WriteError(h.logger, w, r, err)
		return
	}

	resp := toPostResponse(post)
	resp.Comments = toCommentResponses(comments)

	response.WriteJSON(w, http.StatusOK, resp)
}

type updatePostRequest struct {
	Title   *string `json:"title" validate:"omitempty,max=100"`
	Content *string `json:"content" validate:"omitempty,max=1000"`
}

// Update godoc: PATCH /v1/posts/{postID}
func (h *PostHandler) Update(w http.ResponseWriter, r *http.Request) {
	var req updatePostRequest
	if err := response.DecodeJSON(w, r, &req); err != nil {
		response.WriteError(h.logger, w, r, apperr.Invalid(err.Error(), err))
		return
	}
	if err := validate.Struct(req); err != nil {
		response.WriteError(h.logger, w, r, apperr.Invalid(err.Error(), err))
		return
	}

	actor := middleware.UserFromContext(r)
	post := middleware.PostFromContext(r)

	updated, err := h.posts.Update(r.Context(), actor, post, domain.PostUpdate{
		Title: req.Title, Content: req.Content,
	})
	if err != nil {
		response.WriteError(h.logger, w, r, err)
		return
	}

	response.WriteJSON(w, http.StatusOK, toPostResponse(updated))
}

// Delete godoc: DELETE /v1/posts/{postID}
func (h *PostHandler) Delete(w http.ResponseWriter, r *http.Request) {
	actor := middleware.UserFromContext(r)
	post := middleware.PostFromContext(r)

	if err := h.posts.Delete(r.Context(), actor, post); err != nil {
		response.WriteError(h.logger, w, r, err)
		return
	}

	w.WriteHeader(http.StatusNoContent)
}

// Feed godoc: GET /v1/users/feed
func (h *PostHandler) Feed(w http.ResponseWriter, r *http.Request) {
	q, err := parseFeedQuery(r)
	if err != nil {
		response.WriteError(h.logger, w, r, apperr.Invalid(err.Error(), err))
		return
	}

	actor := middleware.UserFromContext(r)

	feed, err := h.posts.Feed(r.Context(), actor.ID, q)
	if err != nil {
		response.WriteError(h.logger, w, r, err)
		return
	}

	response.WriteJSON(w, http.StatusOK, feed)
}
