// Package dbtx centralizes transaction lifecycle handling so callers do
// not repeat begin/rollback-on-error/commit boilerplate. It is a leaf
// package (depends only on pgx) so any domain package can use it.
package dbtx

import (
	"context"

	"github.com/jackc/pgx/v5"
)

// Beginner is satisfied by *pgxpool.Pool (and pgx.Conn).
type Beginner interface {
	Begin(ctx context.Context) (pgx.Tx, error)
}

// InTx runs fn inside a transaction: it commits when fn returns nil,
// rolls back when fn returns an error, and rolls back then re-panics if
// fn panics. The transaction's value result is only returned on commit.
func InTx[T any](ctx context.Context, db Beginner, fn func(tx pgx.Tx) (T, error)) (T, error) {
	var zero T

	tx, err := db.Begin(ctx)
	if err != nil {
		return zero, err
	}

	committed := false
	defer func() {
		if !committed {
			_ = tx.Rollback(ctx)
		}
	}()

	result, err := fn(tx)
	if err != nil {
		return zero, err
	}

	if err := tx.Commit(ctx); err != nil {
		return zero, err
	}
	committed = true
	return result, nil
}

// WithTx is InTx for operations that produce no value.
func WithTx(ctx context.Context, db Beginner, fn func(tx pgx.Tx) error) error {
	_, err := InTx(ctx, db, func(tx pgx.Tx) (struct{}, error) {
		return struct{}{}, fn(tx)
	})
	return err
}
