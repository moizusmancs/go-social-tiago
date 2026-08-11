package repository

import (
	"context"

	"layered-social/internal/domain"
)

type RoleRepository interface {
	GetByName(ctx context.Context, name string) (*domain.Role, error)
}
