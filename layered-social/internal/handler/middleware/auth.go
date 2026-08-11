// Package middleware holds cross-cutting HTTP concerns: bearer-token
// auth, loading a post into request context, basic auth, and rate
// limiting. Each depends only on interfaces (service.UserService,
// authtoken.Issuer, ratelimiter.Limiter) so none of it needs a real
// database or JWT secret to unit test.
package middleware

import (
	"context"
	"net/http"
	"strings"

	"layered-social/internal/apperr"
	"layered-social/internal/domain"
	"layered-social/internal/platform/authtoken"
	"layered-social/internal/response"
	"layered-social/internal/service"
)

type userCtxKey struct{}

// RequireAuth validates the bearer token, loads the user it belongs to
// (via UserService, so this benefits from the same cache-aside path every
// other lookup does), and stores that user in the request context.
// UserService.GetByID only ever returns active users, so an unconfirmed
// account is rejected here the same way an invalid token would be.
func RequireAuth(tokens authtoken.Issuer, users service.UserService, logger response.Logger) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			header := r.Header.Get("Authorization")
			parts := strings.SplitN(header, " ", 2)
			if len(parts) != 2 || parts[0] != "Bearer" {
				response.WriteError(logger, w, r, apperr.Unauthorized("missing or malformed authorization header", nil))
				return
			}

			claims, err := tokens.Verify(parts[1])
			if err != nil {
				response.WriteError(logger, w, r, apperr.Unauthorized("invalid token", err))
				return
			}

			user, err := users.GetByID(r.Context(), claims.UserID)
			if err != nil {
				response.WriteError(logger, w, r, apperr.Unauthorized("invalid token", err))
				return
			}

			ctx := context.WithValue(r.Context(), userCtxKey{}, user)
			next.ServeHTTP(w, r.WithContext(ctx))
		})
	}
}

func UserFromContext(r *http.Request) *domain.User {
	user, _ := r.Context().Value(userCtxKey{}).(*domain.User)
	return user
}
