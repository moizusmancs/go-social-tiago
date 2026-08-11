// Package repository declares the storage contracts the service layer
// depends on. Nothing in this package touches SQL — that lives in the
// postgres subpackage, which implements these interfaces. Services accept
// repository.UserRepository etc., never postgres.UserRepo directly, so a
// different backend is a new implementation, not a rewrite of every
// service.
package repository

import (
	"context"
	"time"

	"layered-social/internal/domain"
)

// UserRepository is storage only: no password hashing, no email sending,
// no authorization decisions — those are UserService's job.
type UserRepository interface {
	Create(ctx context.Context, u *domain.User) error
	GetByID(ctx context.Context, id int64) (*domain.User, error)
	GetByEmail(ctx context.Context, email string) (*domain.User, error)
	Activate(ctx context.Context, userID int64) error
	Delete(ctx context.Context, id int64) error

	SaveInvitation(ctx context.Context, inv domain.Invitation) error
	// GetByActiveInvitationTokenHash looks up the user whose invitation
	// token hash matches, provided the invitation hasn't expired as of
	// now. An expired invitation and a token that never existed are
	// indistinguishable here on purpose — see UserService.Activate.
	GetByActiveInvitationTokenHash(ctx context.Context, tokenHash string, now time.Time) (*domain.User, error)
	DeleteInvitations(ctx context.Context, userID int64) error
}
