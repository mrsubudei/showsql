// Package row checks QueryRow methods that return a row with a Scan method
// instead of an error (pgx.Row, *sql.Row).
package row

import (
	"context"

	sq "github.com/Masterminds/squirrel"

	"project/dbx"
)

type Row interface {
	Scan(dest ...any) error
}

// DB is an interface: QueryRow returns a stub row, so all queries are printed.
type DB interface {
	QueryRow(ctx context.Context, sql string, args ...any) Row
}

// Logger returns a value without Scan: not a database call.
type Logger interface {
	With(msg string, args ...any) Logger
}

type Repo struct {
	db   DB
	pool *dbx.Pool // a concrete type like *pgxpool.Pool
	log  Logger
}

func (r *Repo) Get(ctx context.Context, id int) (string, error) {
	var name string

	sql, args, _ := sq.Select("name").From("users").Where(sq.Eq{"id": id}).ToSql()
	_ = r.log.With(sql, args...)

	if err := r.db.QueryRow(ctx, sql, args...).
		Scan(&name); err != nil {
		return "", err
	}

	sql2, args2, _ := sq.Select("count(*)").From("orders").Where(sq.Eq{"user_id": id}).ToSql()
	var n int
	err := r.db.QueryRow(ctx, sql2, args2...).Scan(&n)

	return name, err
}

func (r *Repo) GetFromPool(ctx context.Context, id int) (string, error) {
	var name string

	sql, args, _ := sq.Select("name").From("users").Where(sq.Eq{"id": id}).ToSql()
	err := r.pool.QueryRow(ctx, sql, args...).Scan(&name)

	return name, err
}
