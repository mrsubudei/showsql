package auto

import (
	"context"

	sq "github.com/Masterminds/squirrel"

	"project/dbx"
)

type userRow struct{ ID int }

// Generic: package functions with explicit type arguments.
func (r *Repo) Generic(ctx context.Context, id int) error {
	sql, args, _ := sq.Select("id").From("users").Where(sq.Eq{"id": id}).ToSql()
	_, err := dbx.QueryRows[userRow](ctx, r.db, sql, args...)

	return err
}

// GenericMap: two type arguments.
func (r *Repo) GenericMap(ctx context.Context, id int) error {
	sql, args, _ := sq.Select("id", "name").From("tags").Where(sq.Gt{"id": id}).ToSql()
	_, err := dbx.QueryMap[int, string](ctx, r.db, sql, args...)

	return err
}
