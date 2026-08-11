package domain

import "time"

// Role levels are seeded once in the database and compared numerically —
// higher level means more privilege. See RoleRepository.
type Role struct {
	ID          int64
	Name        string
	Level       int
	Description string
}

const (
	RoleUser      = "user"
	RoleModerator = "moderator"
	RoleAdmin     = "admin"
)

// User is the domain representation of an account. PasswordHash never
// leaves the service/repository boundary — handlers only ever see it
// indirectly, through AuthService.
type User struct {
	ID           int64
	Username     string
	Email        string
	PasswordHash []byte
	CreatedAt    time.Time
	IsActive     bool
	Role         Role
}

// Invitation is the pending-activation record created alongside a new
// User. TokenHash is the SHA-256 digest of the token emailed to the user —
// the plaintext token is never persisted.
type Invitation struct {
	TokenHash string
	UserID    int64
	ExpiresAt time.Time
}
