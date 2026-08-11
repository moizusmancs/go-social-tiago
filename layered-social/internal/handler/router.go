package handler

import (
	"expvar"
	"net/http"
	"time"

	"github.com/go-chi/chi/v5"
	chimw "github.com/go-chi/chi/v5/middleware"
	"github.com/go-chi/cors"

	"layered-social/internal/handler/middleware"
	"layered-social/internal/platform/authtoken"
	"layered-social/internal/platform/ratelimiter"
	"layered-social/internal/response"
	"layered-social/internal/service"
)

type RouterConfig struct {
	CORSAllowedOrigin string
	RateLimitEnabled  bool
	BasicAuthUser     string
	BasicAuthPass     string
}

// NewRouter is the composition root's only HTTP-specific job: wire the
// global middleware chain, then mount each handler under its route.
// Route-scoped authorization (RequireAuth, LoadPost) is applied here,
// once per route group, rather than duplicated inside each handler.
func NewRouter(
	cfg RouterConfig,
	logger response.Logger,
	tokens authtoken.Issuer,
	limiter ratelimiter.Limiter,
	auth *AuthHandler,
	users *UserHandler,
	posts *PostHandler,
	comments *CommentHandler,
	health *HealthHandler,
	userSvc service.UserService,
	postSvc service.PostService,
) http.Handler {
	r := chi.NewRouter()

	r.Use(chimw.RequestID)
	r.Use(chimw.RealIP)
	r.Use(chimw.Logger)
	r.Use(chimw.Recoverer)
	r.Use(cors.Handler(cors.Options{
		AllowedOrigins:   []string{cfg.CORSAllowedOrigin},
		AllowedMethods:   []string{"GET", "POST", "PUT", "PATCH", "DELETE", "OPTIONS"},
		AllowedHeaders:   []string{"Accept", "Authorization", "Content-Type"},
		AllowCredentials: false,
		MaxAge:           300,
	}))
	if cfg.RateLimitEnabled {
		r.Use(middleware.RateLimit(limiter, logger))
	}
	r.Use(chimw.Timeout(60 * time.Second))

	requireAuth := middleware.RequireAuth(tokens, userSvc, logger)
	loadPost := middleware.LoadPost(postSvc, logger)

	r.Route("/v1", func(r chi.Router) {
		r.Get("/health", health.Health)
		r.With(middleware.RequireBasicAuth(cfg.BasicAuthUser, cfg.BasicAuthPass, logger)).
			Get("/debug/vars", expvar.Handler().ServeHTTP)

		r.Route("/authentication", func(r chi.Router) {
			r.Post("/user", users.Register)
			r.Post("/token", auth.Login)
		})

		r.Route("/users", func(r chi.Router) {
			r.Put("/activate/{token}", users.Activate)

			r.Group(func(r chi.Router) {
				r.Use(requireAuth)
				r.Get("/{userID}", users.Get)
				r.Put("/{userID}/follow", users.Follow)
				r.Put("/{userID}/unfollow", users.Unfollow)
				r.Get("/feed", posts.Feed)
			})
		})

		r.Route("/posts", func(r chi.Router) {
			r.Use(requireAuth)
			r.Post("/", posts.Create)

			r.Route("/{postID}", func(r chi.Router) {
				r.Use(loadPost)
				r.Get("/", posts.Get)
				r.Patch("/", posts.Update)
				r.Delete("/", posts.Delete)
				r.Post("/comments", comments.Create)
			})
		})
	})

	return r
}
