// Package auto checks detecting database calls by their arguments, without
// known method names.
package auto

import (
	"context"
	"fmt"
	"io"
	"strings"

	sq "github.com/Masterminds/squirrel"

	"project/dbx"
)

type DB interface {
	Fetch(ctx context.Context, dst any, q sq.Sqlizer) error
	Run(ctx context.Context, label string, query string, args ...any) (int64, error)
	// the name is known (getx group: Sqlizer is the 3rd argument), but here
	// the Sqlizer goes before dest: the position is found by the type
	Getx(ctx context.Context, sqlizer sq.Sqlizer, dest interface{}) error
}

type Logger interface {
	Info(msg string, args ...any)
}

type Repo struct {
	db  DB
	log Logger
}

// applyFilter returns a builder, not an error: not a database call.
func applyFilter(q sq.SelectBuilder, id int) sq.SelectBuilder {
	return q.Where(sq.Eq{"id": id})
}

// count is a wrapper in the package: the call inside it is detected.
func (r *Repo) count(ctx context.Context, q sq.SelectBuilder) (int, error) {
	var n int
	err := r.db.Fetch(ctx, &n, q.Column("count(*)"))

	return n, err
}

func (r *Repo) Load(ctx context.Context, id int) error {
	var dst []int

	q := applyFilter(sq.Select("*").From("users"), id)

	sql, args, _ := sq.Delete("logs").Where(sq.Lt{"id": id}).ToSql()

	// not database calls: standard library, no error result
	var sb strings.Builder
	_, _ = sb.WriteString(sql)
	_, _ = fmt.Fprintln(io.Discard, sql)
	r.log.Info(sql, args...)

	if err := r.db.Fetch(ctx, &dst, q); err != nil {
		return err
	}

	if _, err := r.db.Run(ctx, "logs.delete", sql, args...); err != nil {
		return err
	}

	if _, err := r.count(ctx, sq.Select().From("orders").Where(sq.Eq{"user_id": id})); err != nil {
		return err
	}

	// package function: called on a package, not a stub, so it is the last
	// printed query
	sql2, args2, _ := sq.Select("name").From("tags").Where(sq.Eq{"user_id": id}).ToSql()

	return dbx.Select(ctx, r.db, &dst, sql2, args2...)
}

func (r *Repo) First(ctx context.Context, id int) error {
	var dst []int

	return r.db.Getx(ctx, sq.Select("*").From("users").Where(sq.Eq{"id": id}).Limit(1), &dst)
}
