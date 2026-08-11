// Package config is the single place environment variables are read.
// Every other package receives already-typed values through constructor
// parameters — nothing outside this file calls os.LookupEnv.
package config

import (
	"fmt"
	"os"
	"strconv"
	"time"

	"github.com/joho/godotenv"
)

type Config struct {
	Addr              string
	APIURL            string
	FrontendURL       string
	CORSAllowedOrigin string
	Env               string

	DB        DBConfig
	Redis     RedisConfig
	Mail      MailConfig
	Auth      AuthConfig
	RateLimit RateLimitConfig
}

type DBConfig struct {
	Addr         string
	MaxOpenConns int
	MaxIdleConns int
	MaxIdleTime  time.Duration
}

type RedisConfig struct {
	Addr     string
	Password string
	DB       int
	Enabled  bool
}

type MailConfig struct {
	FromEmail        string
	MailtrapAPIKey   string
	InvitationExpiry time.Duration
}

type AuthConfig struct {
	BasicUser   string
	BasicPass   string
	TokenSecret string
	TokenExpiry time.Duration
	TokenIssuer string
}

type RateLimitConfig struct {
	Enabled           bool
	RequestsPerWindow int
	Window            time.Duration
}

// Load reads configuration from the process environment, populated first
// from a .env file in the working directory if one is present. A missing
// .env is not an error — production deploys set real env vars instead.
func Load() Config {
	_ = godotenv.Load()

	return Config{
		Addr:              getString("ADDR", ":8080"),
		APIURL:            getString("EXTERNAL_URL", "localhost:8080"),
		FrontendURL:       getString("FRONTEND_URL", "http://localhost:5173"),
		CORSAllowedOrigin: getString("CORS_ALLOWED_ORIGIN", "http://localhost:5174"),
		Env:               getString("ENV", "development"),
		DB: DBConfig{
			Addr:         getString("DB_ADDR", "postgres://admin:adminpassword@localhost/socialnetwork?sslmode=disable"),
			MaxOpenConns: getInt("DB_MAX_OPEN_CONNS", 30),
			MaxIdleConns: getInt("DB_MAX_IDLE_CONNS", 30),
			MaxIdleTime:  getDuration("DB_MAX_IDLE_TIME", 15*time.Minute),
		},
		Redis: RedisConfig{
			Addr:     getString("REDIS_ADDR", "localhost:6379"),
			Password: getString("REDIS_PW", ""),
			DB:       getInt("REDIS_DB", 0),
			Enabled:  getBool("REDIS_ENABLED", false),
		},
		Mail: MailConfig{
			FromEmail:        getString("FROM_EMAIL", ""),
			MailtrapAPIKey:   getString("MAILTRAP_API_KEY", ""),
			InvitationExpiry: 72 * time.Hour,
		},
		Auth: AuthConfig{
			BasicUser:   getString("AUTH_BASIC_USER", "admin"),
			BasicPass:   getString("AUTH_BASIC_PASS", "admin"),
			TokenSecret: getString("AUTH_TOKEN_SECRET", "example"),
			TokenExpiry: 72 * time.Hour,
			TokenIssuer: "gophersocial",
		},
		RateLimit: RateLimitConfig{
			Enabled:           getBool("RATE_LIMITER_ENABLED", true),
			RequestsPerWindow: getInt("RATELIMITER_REQUESTS_COUNT", 20),
			Window:            5 * time.Second,
		},
	}
}

// RequireSecureDefaults fails loudly instead of silently booting with
// dev-only defaults in production — the same fail-fast posture already
// used for "no DB connection" and "no mail API key" elsewhere in main.go.
func (c Config) RequireSecureDefaults() error {
	if c.Env != "production" {
		return nil
	}
	if c.Auth.TokenSecret == "example" {
		return fmt.Errorf("AUTH_TOKEN_SECRET must be set to a non-default value in production")
	}
	if c.Auth.BasicUser == "admin" && c.Auth.BasicPass == "admin" {
		return fmt.Errorf("AUTH_BASIC_USER and AUTH_BASIC_PASS must be changed from the defaults in production")
	}
	return nil
}

func getString(key, fallback string) string {
	if v, ok := os.LookupEnv(key); ok {
		return v
	}
	return fallback
}

func getInt(key string, fallback int) int {
	v, ok := os.LookupEnv(key)
	if !ok {
		return fallback
	}
	n, err := strconv.Atoi(v)
	if err != nil {
		return fallback
	}
	return n
}

func getBool(key string, fallback bool) bool {
	v, ok := os.LookupEnv(key)
	if !ok {
		return fallback
	}
	b, err := strconv.ParseBool(v)
	if err != nil {
		return fallback
	}
	return b
}

func getDuration(key string, fallback time.Duration) time.Duration {
	v, ok := os.LookupEnv(key)
	if !ok {
		return fallback
	}
	d, err := time.ParseDuration(v)
	if err != nil {
		return fallback
	}
	return d
}
