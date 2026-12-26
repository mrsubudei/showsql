// Package shadow checks parameters and results that shadow the package of
// the result type: the zero values of the early return must still compile.
package shadow

import (
	"context"

	sq "github.com/Masterminds/squirrel"

	"project/shadow/group"
)

type DB interface {
	Exec(ctx context.Context, q string, args ...any) (int, error)
}

type Repo struct{ db DB }

// Create: the parameter group shadows the package group.
func (r *Repo) Create(ctx context.Context, group *group.Group) (*group.Group, error) {
	sql, args, _ := sq.Insert("groups").Columns("id", "name").Values(group.ID, group.Name).ToSql()
	if _, err := r.db.Exec(ctx, sql, args...); err != nil {
		return nil, err
	}

	return group, nil
}

// Write: the named result group shadows the package of its own type.
func (r *Repo) Write(ctx context.Context, id int) (group group.Token, err error) {
	sql, args, _ := sq.Update("groups").Set("token", "x").Where(sq.Eq{"id": id}).ToSql()
	_, err = r.db.Exec(ctx, sql, args...)
	group = "x"

	return group, err
}

// Local: a closure returns a type declared in the method and a generic
// function returns its type parameter: they stay declared in the body.
func (r *Repo) Local(ctx context.Context, id int) error {
	type row struct{ n int }

	load := func() (row, error) {
		sql, args, _ := sq.Select("n").From("t").Where(sq.Eq{"id": id}).ToSql()
		_, err := r.db.Exec(ctx, sql, args...)

		return row{}, err
	}

	if _, err := load(); err != nil {
		return err
	}

	_, err := first[int](ctx, r.db, id)

	return err
}

func first[T any](ctx context.Context, db DB, id int) (T, error) {
	var zero T

	sql, args, _ := sq.Select("*").From("g").Where(sq.Eq{"id": id}).ToSql()
	_, err := db.Exec(ctx, sql, args...)

	return zero, err
}
