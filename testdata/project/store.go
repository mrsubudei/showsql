// Package project checks a file in the module root.
package project

import (
	"context"

	sq "github.com/Masterminds/squirrel"
)

type DB interface {
	Exec(ctx context.Context, q string, args ...interface{}) (int, error)
}

type Store struct{ db DB }

func (s *Store) Drop(ctx context.Context, id int) error {
	sql, args, _ := sq.Delete("t").Where(sq.Eq{"id": id}).ToSql()
	_, err := s.db.Exec(ctx, sql, args...)
	return err
}
