package service

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"time"

	"github.com/google/uuid"

	"layered-social/internal/apperr"
	"layered-social/internal/domain"
	"layered-social/internal/platform/cache"
	"layered-social/internal/platform/mailer"
	"layered-social/internal/platform/password"
	"layered-social/internal/repository"
)

type RegisterInput struct {
	Username string
	Email    string
	Password string
}

type RegisterResult struct {
	User *domain.User
	// Token is the plaintext invitation token. Only set outside
	// production — see UserServiceConfig.ExposeInviteToken — so a client
	// can activate without a working mail setup locally, but production
	// responses never carry it.
	Token string
}

type UserService interface {
	Register(ctx context.Context, input RegisterInput) (*RegisterResult, error)
	Activate(ctx context.Context, plaintextToken string) error
	// GetByID is cache-aside: callers never know or care whether caching
	// is enabled — see the NoopStore/RedisStore split in platform/cache.
	GetByID(ctx context.Context, id int64) (*domain.User, error)
}

type UserServiceConfig struct {
	FrontendURL       string
	InvitationExpiry  time.Duration
	ExposeInviteToken bool
	MailSandbox       bool
}

type userService struct {
	users  repository.UserRepository
	tx     repository.TxManager
	hasher password.Hasher
	mail   mailer.Mailer
	cache  cache.Store[domain.User]
	cfg    UserServiceConfig
}

func NewUserService(
	users repository.UserRepository,
	tx repository.TxManager,
	hasher password.Hasher,
	mail mailer.Mailer,
	userCache cache.Store[domain.User],
	cfg UserServiceConfig,
) UserService {
	return &userService{users: users, tx: tx, hasher: hasher, mail: mail, cache: userCache, cfg: cfg}
}

func (s *userService) Register(ctx context.Context, input RegisterInput) (*RegisterResult, error) {
	hash, err := s.hasher.Hash(input.Password)
	if err != nil {
		return nil, apperr.Internal(err)
	}

	user := &domain.User{
		Username:     input.Username,
		Email:        input.Email,
		PasswordHash: hash,
		Role:         domain.Role{Name: domain.RoleUser},
	}

	plainToken := uuid.NewString()
	tokenHash := hashToken(plainToken)

	// Create the user and their invitation atomically: never end up with
	// one row and not the other.
	err = s.tx.WithinTx(ctx, func(ctx context.Context) error {
		if err := s.users.Create(ctx, user); err != nil {
			return err
		}
		return s.users.SaveInvitation(ctx, domain.Invitation{
			TokenHash: tokenHash,
			UserID:    user.ID,
			ExpiresAt: time.Now().Add(s.cfg.InvitationExpiry),
		})
	})
	if err != nil {
		return nil, err
	}

	activationURL := fmt.Sprintf("%s/confirm/%s", s.cfg.FrontendURL, plainToken)
	vars := struct {
		Username      string
		ActivationURL string
	}{Username: user.Username, ActivationURL: activationURL}

	if err := s.mail.Send(mailer.UserInvitationTemplate, user.Username, user.Email, vars, s.cfg.MailSandbox); err != nil {
		// The transaction above already committed, so the only way back
		// is a compensating delete — best-effort: if this also fails we're
		// left with an orphaned, never-activatable account, the same
		// narrow tradeoff the original tutorial makes.
		_ = s.users.Delete(ctx, user.ID)
		return nil, apperr.Internal(fmt.Errorf("send invitation email: %w", err))
	}

	result := &RegisterResult{User: user}
	if s.cfg.ExposeInviteToken {
		result.Token = plainToken
	}
	return result, nil
}

func (s *userService) Activate(ctx context.Context, plaintextToken string) error {
	tokenHash := hashToken(plaintextToken)

	return s.tx.WithinTx(ctx, func(ctx context.Context) error {
		user, err := s.users.GetByActiveInvitationTokenHash(ctx, tokenHash, time.Now())
		if err != nil {
			return err
		}

		if err := s.users.Activate(ctx, user.ID); err != nil {
			return err
		}

		// Sweep every invitation for this user, not just the one used —
		// a token can only ever be consumed once.
		return s.users.DeleteInvitations(ctx, user.ID)
	})
}

func (s *userService) GetByID(ctx context.Context, id int64) (*domain.User, error) {
	key := userCacheKey(id)

	// A cache miss and a cache error are both treated as "go to the
	// database" — a Redis outage should degrade to slower reads, not fail
	// requests outright.
	if cached, found, err := s.cache.Get(ctx, key); err == nil && found {
		return cached, nil
	}

	user, err := s.users.GetByID(ctx, id)
	if err != nil {
		return nil, err
	}

	_ = s.cache.Set(ctx, key, user) // population failures are non-fatal

	return user, nil
}

func hashToken(plaintext string) string {
	sum := sha256.Sum256([]byte(plaintext))
	return hex.EncodeToString(sum[:])
}
