package handler

import (
	"context"
	"net/http"
	"strconv"

	"github.com/go-chi/chi/v5"

	"layered-social/internal/apperr"
	"layered-social/internal/domain"
	"layered-social/internal/handler/middleware"
	"layered-social/internal/response"
	"layered-social/internal/service"
)

type UserHandler struct {
	logger  response.Logger
	users   service.UserService
	follows service.FollowService
}

func NewUserHandler(logger response.Logger, users service.UserService, follows service.FollowService) *UserHandler {
	return &UserHandler{logger: logger, users: users, follows: follows}
}

type registerRequest struct {
	Username string `json:"username" validate:"required,max=100"`
	Email    string `json:"email" validate:"required,email,max=255"`
	Password string `json:"password" validate:"required,min=3,max=72"`
}

type registerResponse struct {
	ID       int64  `json:"id"`
	Username string `json:"username"`
	Email    string `json:"email"`
	Token    string `json:"token,omitempty"`
}

// Register godoc: POST /v1/authentication/user
func (h *UserHandler) Register(w http.ResponseWriter, r *http.Request) {
	var req registerRequest
	if err := response.DecodeJSON(w, r, &req); err != nil {
		response.WriteError(h.logger, w, r, apperr.Invalid(err.Error(), err))
		return
	}
	if err := validate.Struct(req); err != nil {
		response.WriteError(h.logger, w, r, apperr.Invalid(err.Error(), err))
		return
	}

	result, err := h.users.Register(r.Context(), service.RegisterInput{
		Username: req.Username,
		Email:    req.Email,
		Password: req.Password,
	})
	if err != nil {
		response.WriteError(h.logger, w, r, err)
		return
	}

	response.WriteJSON(w, http.StatusCreated, registerResponse{
		ID:       result.User.ID,
		Username: result.User.Username,
		Email:    result.User.Email,
		Token:    result.Token,
	})
}

// Activate godoc: PUT /v1/users/activate/{token}
func (h *UserHandler) Activate(w http.ResponseWriter, r *http.Request) {
	token := chi.URLParam(r, "token")

	if err := h.users.Activate(r.Context(), token); err != nil {
		response.WriteError(h.logger, w, r, err)
		return
	}

	w.WriteHeader(http.StatusNoContent)
}

type userResponse struct {
	ID       int64  `json:"id"`
	Username string `json:"username"`
	Email    string `json:"email"`
	IsActive bool   `json:"is_active"`
	Role     string `json:"role"`
}

func toUserResponse(u *domain.User) userResponse {
	return userResponse{ID: u.ID, Username: u.Username, Email: u.Email, IsActive: u.IsActive, Role: u.Role.Name}
}

// Get godoc: GET /v1/users/{userID}
func (h *UserHandler) Get(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(chi.URLParam(r, "userID"), 10, 64)
	if err != nil {
		response.WriteError(h.logger, w, r, apperr.Invalid("invalid user id", err))
		return
	}

	user, err := h.users.GetByID(r.Context(), id)
	if err != nil {
		response.WriteError(h.logger, w, r, err)
		return
	}

	response.WriteJSON(w, http.StatusOK, toUserResponse(user))
}

// Follow godoc: PUT /v1/users/{userID}/follow
func (h *UserHandler) Follow(w http.ResponseWriter, r *http.Request) {
	h.followAction(w, r, h.follows.Follow)
}

// Unfollow godoc: PUT /v1/users/{userID}/unfollow
func (h *UserHandler) Unfollow(w http.ResponseWriter, r *http.Request) {
	h.followAction(w, r, h.follows.Unfollow)
}

// followAction is the plumbing Follow and Unfollow share: parse the
// target id, get the logged-in actor, call whichever service method was
// handed in, respond 204. Because both handlers funnel through the same
// code with the actor always first and the target always second, there's
// no way for the two to independently pass arguments in different orders
// the way the original tutorial's handlers did.
func (h *UserHandler) followAction(w http.ResponseWriter, r *http.Request, action func(ctx context.Context, followerID, followeeID int64) error) {
	targetID, err := strconv.ParseInt(chi.URLParam(r, "userID"), 10, 64)
	if err != nil {
		response.WriteError(h.logger, w, r, apperr.Invalid("invalid user id", err))
		return
	}

	actor := middleware.UserFromContext(r)

	if err := action(r.Context(), actor.ID, targetID); err != nil {
		response.WriteError(h.logger, w, r, err)
		return
	}

	w.WriteHeader(http.StatusNoContent)
}
