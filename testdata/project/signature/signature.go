// Package signature checks grouped, unnamed and named params and results.
package signature

import (
	"context"

	sq "github.com/Masterminds/squirrel"
)

type DB interface {
	Exec(ctx context.Context, q string, args ...interface{}) (int, error)
}

type Repo struct{ db DB }

func (r *Repo) Count(ctx context.Context, name string) (x, y int, err error) {
	sql, args, _ := sq.Select("count(*)").From("t").Where(sq.Eq{"name": name}).ToSql()
	_, err = r.db.Exec(ctx, sql, args...)
	return
}

func (r *Repo) Unnamed(context.Context, int) error {
	sql, args, _ := sq.Delete("u").ToSql()
	_, err := r.db.Exec(context.Background(), sql, args...)
	return err
}

// Grouped: two closures on the same level with different results.
func (r *Repo) Grouped(ctx context.Context, a, b string, f func(x, y int) (p, q string)) (s1, s2 string, err error) {
	first := func() (r1, r2 int, e error) {
		sql, args, _ := sq.Select("*").From("g").Where(sq.Eq{"a": a, "b": b}).ToSql()
		_, e = r.db.Exec(ctx, sql, args...)
		return
	}
	second := func() (string, bool, error) {
		sql, args, _ := sq.Delete("h").ToSql()
		_, e := r.db.Exec(ctx, sql, args...)
		return "", false, e
	}

	_, _, err = first()
	_, _, err = second()
	p, q := f(1, 2)

	return p, q, err
}

func (r *Repo) Sync_all(ctx context.Context) error {
	_, err := r.db.Exec(ctx, "SELECT 1")
	return err
}

type Status string

type ID int64

type Filter struct {
	Status *Status
	IDs    []*ID
	ByName map[string]*Status
	Limit  uint64
}

// List: pointers to named primitive types in a struct argument.
func (r *Repo) List(ctx context.Context, f Filter) error {
	q := sq.Select("*").From("tasks").Limit(f.Limit)
	if f.Status != nil {
		q = q.Where(sq.Eq{"status": *f.Status})
	}

	for _, id := range f.IDs {
		q = q.Where(sq.NotEq{"id": *id})
	}

	for name, s := range f.ByName {
		q = q.Where(sq.Eq{"name": name, "name_status": *s})
	}

	sql, args, _ := q.ToSql()
	_, err := r.db.Exec(ctx, sql, args...)

	return err
}
