package handler

import (
	"net/http"

	"layered-social/internal/apperr"
	"layered-social/internal/response"
	"layered-social/internal/service"
)

type AuthHandler struct {
	logger response.Logger
	auth   service.AuthService
}

func NewAuthHandler(logger response.Logger, auth service.AuthService) *AuthHandler {
	return &AuthHandler{logger: logger, auth: auth}
}

type loginRequest struct {
	Email    string `json:"email" validate:"required,email,max=255"`
	Password string `json:"password" validate:"required,min=3,max=72"`
}

// Login godoc: POST /v1/authentication/token
func (h *AuthHandler) Login(w http.ResponseWriter, r *http.Request) {
	var req loginRequest
	if err := response.DecodeJSON(w, r, &req); err != nil {
		response.WriteError(h.logger, w, r, apperr.Invalid(err.Error(), err))
		return
	}
	if err := validate.Struct(req); err != nil {
		response.WriteError(h.logger, w, r, apperr.Invalid(err.Error(), err))
		return
	}

	token, err := h.auth.Login(r.Context(), req.Email, req.Password)
	if err != nil {
		response.WriteError(h.logger, w, r, err)
		return
	}

	response.WriteJSON(w, http.StatusCreated, map[string]string{"token": token})
}
