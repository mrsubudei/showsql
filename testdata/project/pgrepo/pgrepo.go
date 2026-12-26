// Package pgrepo uses the builder of package pg, embedded in the repository.
package pgrepo

import (
	"context"

	sq "github.com/Masterminds/squirrel"

	"project/pg"
)

type Repo struct {
	*pg.Postgres
}

func (r *Repo) GetByID(ctx context.Context, id int) (string, error) {
	var name string

	sql, args, _ := r.Builder.Select("name").From("users").Where(sq.Eq{"id": id}).ToSql()
	err := r.Pool.QueryRow(ctx, sql, args...).Scan(&name)

	return name, err
}
