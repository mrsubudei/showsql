// Package order checks different orders of the arguments of database calls:
// ctx first, then the query, its arguments, dest, labels and options mixed.
package order

import (
	"context"

	sq "github.com/Masterminds/squirrel"
)

type Option struct{ Retry int }

// WithRetry returns no error: not a database call.
func WithRetry(n int) Option { return Option{Retry: n} }

type DB interface {
	// string query
	ExecOpt(ctx context.Context, query string, args []any, opt Option) error
	ExecDest(ctx context.Context, query string, dest any, args ...any) error
	ArgsFirst(ctx context.Context, args []any, query string) (int64, error)
	Labeled(ctx context.Context, label string, query string, args ...any) error
	OneByOne(ctx context.Context, query string, args ...any) error
	// a known name (exec group: the query is the 2nd argument), other order
	Query(ctx context.Context, dest any, query string, args ...any) error

	// Sqlizer
	FetchMid(ctx context.Context, label string, q sq.Sqlizer, dest any, opts ...Option) error
	Insert(ctx context.Context, q sq.Sqlizer, opts ...Option) (int64, error)
}

type Repo struct{ db DB }

func (r *Repo) Mixed(ctx context.Context, id int, name string) error {
	var dst []int

	// args as a slice, then an option
	sql1, args1, _ := sq.Delete("a").Where(sq.Eq{"id": id}).ToSql()
	if err := r.db.ExecOpt(ctx, sql1, args1, WithRetry(3)); err != nil {
		return err
	}

	// dest between the query and args...
	sql2, args2, _ := sq.Select("*").From("b").Where(sq.Eq{"name": name}).ToSql()
	if err := r.db.ExecDest(ctx, sql2, &dst, args2...); err != nil {
		return err
	}

	// args before the query
	sql3, args3, _ := sq.Update("c").Set("name", name).Where(sq.Eq{"id": id}).ToSql()
	if _, err := r.db.ArgsFirst(ctx, args3, sql3); err != nil {
		return err
	}

	// a label before the query
	sql4, args4, _ := sq.Select("id").From("d").Where(sq.Gt{"id": id}).ToSql()
	if err := r.db.Labeled(ctx, "d.list", sql4, args4...); err != nil {
		return err
	}

	// arguments one by one (the args of ToSql are not used)
	sql5, _, _ := sq.Update("e").Set("name", "?").Where("id = ?").ToSql()
	if err := r.db.OneByOne(ctx, sql5, name, id); err != nil {
		return err
	}

	// a known name with another order
	sql6, args6, _ := sq.Select("*").From("f").Where(sq.Eq{"id": id}).ToSql()
	if err := r.db.Query(ctx, &dst, sql6, args6...); err != nil {
		return err
	}

	// Sqlizer in the middle, options after it
	if err := r.db.FetchMid(ctx, "g.get", sq.Select("*").From("g").Where(sq.Eq{"id": id}), &dst, WithRetry(1)); err != nil {
		return err
	}

	// Sqlizer first, then options
	q := sq.Insert("h").Columns("id", "name").Values(id, name)
	_, err := r.db.Insert(ctx, q, WithRetry(1), WithRetry(2))

	return err
}
