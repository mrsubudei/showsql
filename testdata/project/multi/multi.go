// Package multi checks several db calls in one method.
package multi

import (
	"context"
	"database/sql"

	sq "github.com/Masterminds/squirrel"
)

type DB interface {
	Exec(ctx context.Context, q string, args ...interface{}) (int, error)
}

type XDB interface {
	Execx(ctx context.Context, s sq.Sqlizer) (int, error)
}

type TxM interface {
	WithTx(ctx context.Context, fn func(ctx context.Context) error) error
}

type Repo struct {
	db  DB
	xdb XDB
	tm  TxM
	raw *sql.DB
}

func deleteAll(ctx context.Context, db DB, table string) error {
	sql, args, _ := sq.Delete(table).ToSql()
	_, err := db.Exec(ctx, sql, args...)
	return err
}

// Sync: two sqlizers in one scope, a call inside a callback, a call after it
// and a call in a plain function.
func (r *Repo) Sync(ctx context.Context, id int64) error {
	if _, err := r.xdb.Execx(ctx, sq.Delete("a").Where(sq.Eq{"id": id})); err != nil {
		return err
	}

	q := sq.Update("b").Set("x", 1).Where(sq.Eq{"id": id})
	if _, err := r.xdb.Execx(ctx, q); err != nil {
		return err
	}

	err := r.tm.WithTx(ctx, func(ctx context.Context) error {
		sql, args, _ := sq.Insert("c").Columns("id").Values(id).ToSql()
		_, err := r.db.Exec(ctx, sql, args...)
		return err
	})
	if err != nil {
		return err
	}

	sql, args, _ := sq.Select("*").From("d").ToSql()
	if _, err = r.db.Exec(ctx, sql, args...); err != nil {
		return err
	}

	return deleteAll(ctx, r.db, "e")
}

// Raw: *sql.DB is not a stub, so only the first query is printed.
func (r *Repo) Raw(ctx context.Context, id int64) error {
	sql1, args1, _ := sq.Delete("f").Where(sq.Eq{"id": id}).ToSql()
	if _, err := r.raw.ExecContext(ctx, sql1, args1...); err != nil {
		return err
	}

	sql2, args2, _ := sq.Delete("g").ToSql()
	_, err := r.raw.ExecContext(ctx, sql2, args2...)

	return err
}

type Gen[T any] struct{ db DB }

func (g *Gen[T]) Run(ctx context.Context) error {
	_, err := g.db.Exec(ctx, "SELECT 1")
	return err
}
