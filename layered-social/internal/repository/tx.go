package repository

import "context"

// TxManager lets a service run several repository calls atomically
// without knowing anything about *sql.Tx. The service only sees a
// function it can compose repository calls inside of; the concrete
// implementation (postgres.Store) decides how the transaction actually
// works.
type TxManager interface {
	WithinTx(ctx context.Context, fn func(ctx context.Context) error) error
}
