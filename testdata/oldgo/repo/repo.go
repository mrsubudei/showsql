// Package repo is in a module with go 1.17: the generated code must not use
// generics or any.
package repo

import (
	"context"
	"time"

	sq "github.com/Masterminds/squirrel"
)

type DB interface {
	Exec(ctx context.Context, q string, args ...interface{}) (int, error)
}

type Clock interface {
	Now() time.Time
	Tags() ([]string, map[string]int)
}

type Repo struct{ db DB }

func (r *Repo) Archive(ctx context.Context, c Clock, id int) error {
	tags, _ := c.Tags()

	sql, args, _ := sq.Update("users").
		Set("archived_at", c.Now()).
		Where(sq.Eq{"id": id, "tag": tags}).
		ToSql()
	_, err := r.db.Exec(ctx, sql, args...)

	return err
}
