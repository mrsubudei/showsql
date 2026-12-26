// Package builder checks that squirrel builder methods and non-query
// arguments are not treated as db calls.
package builder

import (
	"context"
	"fmt"

	sq "github.com/Masterminds/squirrel"
)

type DB interface {
	Get(ctx context.Context, dst interface{}, q string, args ...interface{}) error
	Getx(ctx context.Context, dst interface{}, s sq.Sqlizer) error
	Exec(ctx context.Context, q string, args ...interface{}) (int, error)
}

var psql = sq.StatementBuilder.PlaceholderFormat(sq.Dollar)

type Repo struct {
	db DB
	sb sq.StatementBuilderType
}

// Load: builder variable, builder field and package builder with 3 columns.
func (r *Repo) Load(ctx context.Context, id int) error {
	var dst []int

	q1 := psql.Select("id", "name", "email").From("a").Where(sq.Eq{"id": id})
	q2 := r.sb.Select("id", "name", "email").From("b")
	q3 := sq.StatementBuilder.Select("id", "name", "email").From("c")

	if err := r.db.Getx(ctx, &dst, q1); err != nil {
		return err
	}

	if err := r.db.Getx(ctx, &dst, q2); err != nil {
		return err
	}

	sql, args, _ := q3.ToSql()

	return r.db.Get(ctx, &dst, sql, args...)
}

// Args: arguments passed one by one.
func (r *Repo) Args(ctx context.Context, id int, name string) error {
	_, err := r.db.Exec(ctx, "DELETE FROM a WHERE id = ? AND name = ?", id, name)
	return err
}

// Validate returns an error before the query for the generated arguments.
func (r *Repo) Validate(ctx context.Context, name string) (int, error) {
	if name == "str1" {
		return 0, fmt.Errorf("invalid name %s", name)
	}

	_, err := r.db.Exec(ctx, "DELETE FROM users WHERE name = ?", name)

	return 0, err
}
