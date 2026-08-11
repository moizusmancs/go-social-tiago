// Command api is the composition root: the only place concrete types get
// constructed and wired into the interfaces every other layer depends on.
// Nothing below main() ever imports database/sql, redis, or zap directly —
// they only see repository.*, cache.Store[T], response.Logger, and so on.
package main

import (
	"context"
	"errors"
	"expvar"
	"net/http"
	"os"
	"os/signal"
	"runtime"
	"syscall"
	"time"

	"go.uber.org/zap"

	"layered-social/internal/domain"
	"layered-social/internal/handler"
	"layered-social/internal/platform/authtoken"
	"layered-social/internal/platform/cache"
	"layered-social/internal/platform/config"
	"layered-social/internal/platform/db"
	"layered-social/internal/platform/mailer"
	"layered-social/internal/platform/password"
	"layered-social/internal/platform/ratelimiter"
	"layered-social/internal/repository/postgres"
	"layered-social/internal/service"
)

const version = "1.0.0"

func main() {
	cfg := config.Load()

	logger := zap.Must(zap.NewProduction()).Sugar()
	defer logger.Sync()

	if err := cfg.RequireSecureDefaults(); err != nil {
		logger.Fatal(err)
	}

	sqlDB, err := db.New(cfg.DB.Addr, cfg.DB.MaxOpenConns, cfg.DB.MaxIdleConns, cfg.DB.MaxIdleTime)
	if err != nil {
		logger.Fatal(err)
	}
	defer sqlDB.Close()
	logger.Info("database connection pool established")

	var userCache cache.Store[domain.User] = cache.NoopStore[domain.User]{}
	if cfg.Redis.Enabled {
		rdb := cache.NewClient(cfg.Redis.Addr, cfg.Redis.Password, cfg.Redis.DB)
		defer rdb.Close()
		userCache = cache.NewRedisStore[domain.User](rdb, "user", time.Minute)
		logger.Info("redis cache enabled")
	}

	rateLimiter := ratelimiter.NewFixedWindow(cfg.RateLimit.RequestsPerWindow, cfg.RateLimit.Window)

	hasher := password.NewBcryptHasher()

	tokens := authtoken.NewJWTIssuer(cfg.Auth.TokenSecret, cfg.Auth.TokenIssuer, cfg.Auth.TokenIssuer, cfg.Auth.TokenExpiry)

	mailClient, err := mailer.NewMailtrapMailer(cfg.Mail.MailtrapAPIKey, cfg.Mail.FromEmail)
	if err != nil {
		logger.Fatal(err)
	}

	store := postgres.NewStore(sqlDB)
	userRepo := postgres.NewUserRepo(store)
	roleRepo := postgres.NewRoleRepo(store)
	postRepo := postgres.NewPostRepo(store)
	commentRepo := postgres.NewCommentRepo(store)
	followRepo := postgres.NewFollowRepo(store)

	isProd := cfg.Env == "production"

	authSvc := service.NewAuthService(userRepo, hasher, tokens)
	userSvc := service.NewUserService(userRepo, store, hasher, mailClient, userCache, service.UserServiceConfig{
		FrontendURL:       cfg.FrontendURL,
		InvitationExpiry:  cfg.Mail.InvitationExpiry,
		ExposeInviteToken: !isProd,
		MailSandbox:       !isProd,
	})
	postSvc := service.NewPostService(postRepo, roleRepo, userCache)
	commentSvc := service.NewCommentService(commentRepo, postRepo)
	followSvc := service.NewFollowService(followRepo)

	authHandler := handler.NewAuthHandler(logger, authSvc)
	userHandler := handler.NewUserHandler(logger, userSvc, followSvc)
	postHandler := handler.NewPostHandler(logger, postSvc, commentSvc)
	commentHandler := handler.NewCommentHandler(logger, commentSvc)
	healthHandler := handler.NewHealthHandler(cfg.Env, version)

	expvar.NewString("version").Set(version)
	expvar.Publish("database", expvar.Func(func() any { return sqlDB.Stats() }))
	expvar.Publish("goroutines", expvar.Func(func() any { return runtime.NumGoroutine() }))

	router := handler.NewRouter(
		handler.RouterConfig{
			CORSAllowedOrigin: cfg.CORSAllowedOrigin,
			RateLimitEnabled:  cfg.RateLimit.Enabled,
			BasicAuthUser:     cfg.Auth.BasicUser,
			BasicAuthPass:     cfg.Auth.BasicPass,
		},
		logger, tokens, rateLimiter,
		authHandler, userHandler, postHandler, commentHandler, healthHandler,
		userSvc, postSvc,
	)

	srv := &http.Server{
		Addr:         cfg.Addr,
		Handler:      router,
		WriteTimeout: 30 * time.Second,
		ReadTimeout:  10 * time.Second,
		IdleTimeout:  time.Minute,
	}

	shutdown := make(chan error)
	go func() {
		quit := make(chan os.Signal, 1)
		signal.Notify(quit, syscall.SIGINT, syscall.SIGTERM)
		s := <-quit

		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()

		logger.Infow("signal caught", "signal", s.String())
		shutdown <- srv.Shutdown(ctx)
	}()

	logger.Infow("server starting", "addr", cfg.Addr, "env", cfg.Env)

	if err := srv.ListenAndServe(); !errors.Is(err, http.ErrServerClosed) {
		logger.Fatal(err)
	}

	if err := <-shutdown; err != nil {
		logger.Fatal(err)
	}

	logger.Info("server stopped")
}
