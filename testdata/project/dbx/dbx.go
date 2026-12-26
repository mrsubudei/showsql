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

// QueryRows is a generic helper called with explicit type arguments:
// dbx.QueryRows[T](ctx, db, sql, args...).
func QueryRows[T any](ctx context.Context, db any, sql string, args ...any) ([]T, error) {
	return nil, nil
}

// QueryMap has two type parameters: dbx.QueryMap[K, V](...).
func QueryMap[K comparable, V any](ctx context.Context, db any, sql string, args ...any) (map[K]V, error) {
	return nil, nil
}
