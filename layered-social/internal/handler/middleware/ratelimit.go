package middleware

import (
	"net/http"

	"layered-social/internal/apperr"
	"layered-social/internal/platform/ratelimiter"
	"layered-social/internal/response"
)

func RateLimit(limiter ratelimiter.Limiter, logger response.Logger) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			allowed, retryAfter := limiter.Allow(r.RemoteAddr)
			if !allowed {
				w.Header().Set("Retry-After", retryAfter.String())
				response.WriteError(logger, w, r, apperr.RateLimited("rate limit exceeded, retry after: "+retryAfter.String(), nil))
				return
			}
			next.ServeHTTP(w, r)
		})
	}
}
