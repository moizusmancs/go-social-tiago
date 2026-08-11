package middleware

import (
	"context"
	"net/http"
	"strconv"

	"github.com/go-chi/chi/v5"

	"layered-social/internal/apperr"
	"layered-social/internal/domain"
	"layered-social/internal/response"
	"layered-social/internal/service"
)

type postCtxKey struct{}

// LoadPost fetches the post named by the {postID} URL param once and
// stashes it in context, so Get/Update/Delete — and the authorization
// check inside PostService.Update/Delete — never re-fetch it.
func LoadPost(posts service.PostService, logger response.Logger) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			id, err := strconv.ParseInt(chi.URLParam(r, "postID"), 10, 64)
			if err != nil {
				response.WriteError(logger, w, r, apperr.Invalid("invalid post id", err))
				return
			}

			post, err := posts.GetByID(r.Context(), id)
			if err != nil {
				response.WriteError(logger, w, r, err)
				return
			}

			ctx := context.WithValue(r.Context(), postCtxKey{}, post)
			next.ServeHTTP(w, r.WithContext(ctx))
		})
	}
}

func PostFromContext(r *http.Request) *domain.Post {
	post, _ := r.Context().Value(postCtxKey{}).(*domain.Post)
	return post
}
