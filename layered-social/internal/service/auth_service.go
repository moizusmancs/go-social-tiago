package service

import (
	"context"

	"layered-social/internal/apperr"
	"layered-social/internal/platform/authtoken"
	"layered-social/internal/platform/password"
	"layered-social/internal/repository"
)

// AuthService is deliberately narrow: it only knows how to turn
// credentials into a bearer token. Account creation lives in UserService —
// login and registration are different use cases with different
// dependencies, so they don't have to share a struct just because the
// original tutorial's auth.go happened to put both handlers in one file.
type AuthService interface {
	Login(ctx context.Context, email, plaintextPassword string) (token string, err error)
}

type authService struct {
	users  repository.UserRepository
	hasher password.Hasher
	tokens authtoken.Issuer
}

func NewAuthService(users repository.UserRepository, hasher password.Hasher, tokens authtoken.Issuer) AuthService {
	return &authService{users: users, hasher: hasher, tokens: tokens}
}

func (s *authService) Login(ctx context.Context, email, plaintextPassword string) (string, error) {
	user, err := s.users.GetByEmail(ctx, email)
	if err != nil {
		if apperr.Is(err, apperr.KindNotFound) {
			// Same response as a wrong password — don't tell a caller
			// which part of "email + password" was wrong.
			return "", apperr.Unauthorized("invalid credentials", err)
		}
		return "", err
	}

	if err := s.hasher.Compare(user.PasswordHash, plaintextPassword); err != nil {
		return "", apperr.Unauthorized("invalid credentials", err)
	}

	token, err := s.tokens.Issue(user.ID)
	if err != nil {
		return "", apperr.Internal(err)
	}

	return token, nil
}
