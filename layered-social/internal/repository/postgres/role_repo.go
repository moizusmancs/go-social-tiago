package postgres

import (
	"context"
	"database/sql"
	"errors"

	"layered-social/internal/apperr"
	"layered-social/internal/domain"
	"layered-social/internal/repository"
)

type RoleRepo struct {
	*Store
}

func NewRoleRepo(store *Store) *RoleRepo { return &RoleRepo{Store: store} }

var _ repository.RoleRepository = (*RoleRepo)(nil)

func (r *RoleRepo) GetByName(ctx context.Context, name string) (*domain.Role, error) {
	ctx, cancel := r.withTimeout(ctx)
	defer cancel()

	query := `SELECT id, name, level, description FROM roles WHERE name = $1`

	role := &domain.Role{}
	err := r.conn(ctx).QueryRowContext(ctx, query, name).
		Scan(&role.ID, &role.Name, &role.Level, &role.Description)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, apperr.NotFound("role not found", err)
		}
		return nil, apperr.Internal(err)
	}

	return role, nil
}
