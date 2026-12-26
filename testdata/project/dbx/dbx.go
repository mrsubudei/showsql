// Package dbx is a third-party-like helper package with package functions
// (like pgxscan).
package dbx

import "context"

func Select(ctx context.Context, db any, dst any, query string, args ...any) error {
	return nil
}

// Pool is a concrete type like *pgxpool.Pool.
type Pool struct{}

type Row struct{}

func (Row) Scan(dest ...any) error { return nil }

// QueryRow returns a row instead of an error, like pgx and database/sql.
func (p *Pool) QueryRow(ctx context.Context, sql string, args ...any) *Row { return nil }
