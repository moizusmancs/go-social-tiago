package postgres

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/lib/pq"

	"layered-social/internal/apperr"
	"layered-social/internal/domain"
	"layered-social/internal/repository"
)

type UserRepo struct {
	*Store
}

func NewUserRepo(store *Store) *UserRepo { return &UserRepo{Store: store} }

var _ repository.UserRepository = (*UserRepo)(nil)

func (r *UserRepo) Create(ctx context.Context, u *domain.User) error {
	ctx, cancel := r.withTimeout(ctx)
	defer cancel()

	roleName := u.Role.Name
	if roleName == "" {
		roleName = domain.RoleUser
	}

	query := `
		INSERT INTO users (username, password, email, role_id)
		VALUES ($1, $2, $3, (SELECT id FROM roles WHERE name = $4))
		RETURNING id, created_at
	`

	err := r.conn(ctx).QueryRowContext(ctx, query, u.Username, u.PasswordHash, u.Email, roleName).
		Scan(&u.ID, &u.CreatedAt)
		
	if err != nil {
		var pqErr *pq.Error
		if errors.As(err, &pqErr) && pqErr.Code == "23505" {
			// Constraint, not the error string, decides which — robust to
			// message-text changes across Postgres versions.
			switch pqErr.Constraint {
			case "users_email_key":
				return apperr.Conflict("a user with that email already exists", err)
			case "users_username_key":
				return apperr.Conflict("a user with that username already exists", err)
			}
		}
		return apperr.Internal(err)
	}

	return nil
}

func (r *UserRepo) GetByID(ctx context.Context, id int64) (*domain.User, error) {
	ctx, cancel := r.withTimeout(ctx)
	defer cancel()

	query := `
		SELECT u.id, u.username, u.email, u.password, u.created_at, u.is_active,
		       r.id, r.name, r.level, r.description
		FROM users u
		JOIN roles r ON r.id = u.role_id
		WHERE u.id = $1 AND u.is_active = true
	`

	u := &domain.User{}
	err := r.conn(ctx).QueryRowContext(ctx, query, id).Scan(
		&u.ID, &u.Username, &u.Email, &u.PasswordHash, &u.CreatedAt, &u.IsActive,
		&u.Role.ID, &u.Role.Name, &u.Role.Level, &u.Role.Description,
	)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, apperr.NotFound("user not found", err)
		}
		return nil, apperr.Internal(err)
	}

	return u, nil
}

func (r *UserRepo) GetByEmail(ctx context.Context, email string) (*domain.User, error) {
	ctx, cancel := r.withTimeout(ctx)
	defer cancel()

	query := `
		SELECT id, username, email, password, created_at, is_active
		FROM users
		WHERE email = $1 AND is_active = true
	`

	u := &domain.User{}
	err := r.conn(ctx).QueryRowContext(ctx, query, email).Scan(
		&u.ID, &u.Username, &u.Email, &u.PasswordHash, &u.CreatedAt, &u.IsActive,
	)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, apperr.NotFound("user not found", err)
		}
		return nil, apperr.Internal(err)
	}

	return u, nil
}

func (r *UserRepo) SaveInvitation(ctx context.Context, inv domain.Invitation) error {
	ctx, cancel := r.withTimeout(ctx)
	defer cancel()

	query := `INSERT INTO user_invitations (token, user_id, expiry) VALUES ($1, $2, $3)`
	if _, err := r.conn(ctx).ExecContext(ctx, query, inv.TokenHash, inv.UserID, inv.ExpiresAt); err != nil {
		return apperr.Internal(err)
	}
	return nil
}

func (r *UserRepo) GetByActiveInvitationTokenHash(ctx context.Context, tokenHash string, now time.Time) (*domain.User, error) {
	ctx, cancel := r.withTimeout(ctx)
	defer cancel()

	query := `
		SELECT u.id, u.username, u.email, u.created_at, u.is_active
		FROM users u
		JOIN user_invitations ui ON ui.user_id = u.id
		WHERE ui.token = $1 AND ui.expiry > $2
	`

	u := &domain.User{}
	err := r.conn(ctx).QueryRowContext(ctx, query, tokenHash, now).Scan(
		&u.ID, &u.Username, &u.Email, &u.CreatedAt, &u.IsActive,
	)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, apperr.NotFound("invitation not found or expired", err)
		}
		return nil, apperr.Internal(err)
	}

	return u, nil
}

// Activate only ever touches is_active — unlike a UPDATE that also
// rewrites username/email with their already-current values for no
// reason, this can't accidentally clobber a concurrent profile edit.
func (r *UserRepo) Activate(ctx context.Context, userID int64) error {
	ctx, cancel := r.withTimeout(ctx)
	defer cancel()

	query := `UPDATE users SET is_active = true WHERE id = $1`
	if _, err := r.conn(ctx).ExecContext(ctx, query, userID); err != nil {
		return apperr.Internal(err)
	}
	return nil
}

func (r *UserRepo) DeleteInvitations(ctx context.Context, userID int64) error {
	ctx, cancel := r.withTimeout(ctx)
	defer cancel()

	query := `DELETE FROM user_invitations WHERE user_id = $1`
	if _, err := r.conn(ctx).ExecContext(ctx, query, userID); err != nil {
		return apperr.Internal(err)
	}
	return nil
}

func (r *UserRepo) Delete(ctx context.Context, id int64) error {
	ctx, cancel := r.withTimeout(ctx)
	defer cancel()

	query := `DELETE FROM users WHERE id = $1`
	if _, err := r.conn(ctx).ExecContext(ctx, query, id); err != nil {
		return apperr.Internal(err)
	}
	return nil
}
