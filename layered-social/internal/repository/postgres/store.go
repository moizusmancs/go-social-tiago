// Package postgres implements every repository.*Repository interface
// against a real Postgres database via database/sql + lib/pq.
package postgres

import (
	"context"
	"database/sql"
	"time"
)

const queryTimeout = 5 * time.Second

type txKey struct{}

// querier is satisfied by both *sql.DB and *sql.Tx, so every repository
// method is written once and works identically whether or not it's
// running inside a Store.WithinTx block.
type querier interface {
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

// Store holds the connection pool and the handful of helpers every
// concrete *Repo embeds by value (via `*Store`): timeout handling,
// transaction-aware querying, and running a block of repository calls
// atomically. Embedding it is what lets UserRepo, PostRepo, CommentRepo
// and FollowRepo all share this without repeating it.
type Store struct {
	db *sql.DB
}

func NewStore(db *sql.DB) *Store {
	return &Store{db: db}
}

// conn returns the transaction attached to ctx by WithinTx, if any,
// otherwise the plain pooled connection.
func (s *Store) conn(ctx context.Context) querier {
	if tx, ok := ctx.Value(txKey{}).(*sql.Tx); ok {
		return tx
	}
	return s.db
}

func (s *Store) withTimeout(ctx context.Context) (context.Context, context.CancelFunc) {
	return context.WithTimeout(ctx, queryTimeout)
}

// WithinTx runs fn with a transaction attached to ctx. Every repository
// call made with that ctx (through conn) participates in the same
// transaction; if fn returns an error the transaction is rolled back,
// otherwise it's committed. A call already inside a WithinTx block joins
// the existing transaction instead of starting a nested one, so services
// can compose freely.
func (s *Store) WithinTx(ctx context.Context, fn func(ctx context.Context) error) error {
	if _, alreadyInTx := ctx.Value(txKey{}).(*sql.Tx); alreadyInTx {
		return fn(ctx)
	}

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}

	if err := fn(context.WithValue(ctx, txKey{}, tx)); err != nil {
		_ = tx.Rollback()
		return err
	}

	return tx.Commit()
}
