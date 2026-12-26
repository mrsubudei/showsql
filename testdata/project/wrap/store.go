// Package wrap checks wrappers declared in another file of the package: the
// methods in users.go call r.get and r.exec from this file.
package wrap

import (
	"context"

	sq "github.com/Masterminds/squirrel"

	"project/dbx"
)

type DB interface {
	Exec(ctx context.Context, q string, args ...any) (int, error)
}

type Store struct {
	db DB
	sb sq.StatementBuilderType
}

// get runs the query with a package function (like sqlx.GetContext).
func (s *Store) get(ctx context.Context, dest any, query sq.Sqlizer) error {
	sql, args, err := query.ToSql()
	if err != nil {
		return err
	}

	return dbx.Select(ctx, s.db, dest, sql, args...)
}

// exec runs the query on the interface.
func (s *Store) exec(ctx context.Context, query sq.Sqlizer) error {
	sql, args, err := query.ToSql()
	if err != nil {
		return err
	}

	_, err = s.db.Exec(ctx, sql, args...)

	return err
}
