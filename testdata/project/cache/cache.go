// Package cache checks that bool results of stubs are false.
package cache

import (
	"context"

	sq "github.com/Masterminds/squirrel"
)

type DB interface {
	Exec(ctx context.Context, q string, args ...interface{}) (int, error)
}

type KV interface {
	Get(ctx context.Context, key string, dst interface{}) bool
}

type Repo struct {
	db    DB
	cache KV
}

func (r *Repo) Load(ctx context.Context, id int) error {
	var dst []int
	if r.cache.Get(ctx, "k", &dst) {
		return nil
	}

	sql, args, _ := sq.Select("*").From("t").Where(sq.Eq{"id": id}).ToSql()
	_, err := r.db.Exec(ctx, sql, args...)

	return err
}
