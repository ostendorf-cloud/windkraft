// SPDX-License-Identifier: Elastic-2.0

package db

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/ostendorf-cloud/windkraft/internal/db/sqlcgen"
)

type beginner interface {
	Begin(context.Context) (pgx.Tx, error)
}

// InTx runs fn in one transaction. It commits when fn returns nil and rolls
// back otherwise.
func InTx(ctx context.Context, pool beginner, fn func(q *sqlcgen.Queries) error) error {
	tx, err := pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin transaction: %w", err)
	}
	// Deferred, so a panic in fn gives back the connection and its locks too.
	// After a commit it does nothing.
	defer func() { _ = tx.Rollback(context.WithoutCancel(ctx)) }()

	if err := fn(sqlcgen.New(tx)); err != nil {
		return err
	}
	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("commit transaction: %w", err)
	}
	return nil
}

// IsNoRows reports whether a query found no row.
func IsNoRows(err error) bool { return errors.Is(err, pgx.ErrNoRows) }

// IsUniqueViolation reports whether err breaks the named unique constraint.
func IsUniqueViolation(err error, constraint string) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == "23505" && pgErr.ConstraintName == constraint
}

// DataOrConstraintError returns a PostgreSQL rejection that retrying the same
// values cannot fix, or nil for any other error.
func DataOrConstraintError(err error) *pgconn.PgError {
	var pg *pgconn.PgError
	if errors.As(err, &pg) && (strings.HasPrefix(pg.Code, "22") || strings.HasPrefix(pg.Code, "23")) {
		return pg
	}
	return nil
}
