// Package runwith checks squirrel builders that run the query themselves
// with the runner set by RunWith, and the sq.*With functions.
package runwith

import (
	"context"
	"database/sql"

	sq "github.com/Masterminds/squirrel"
)

type Repo struct {
	db *sql.DB
	sb sq.StatementBuilderType
}

func New(db *sql.DB) *Repo {
	return &Repo{db: db, sb: sq.StatementBuilder.PlaceholderFormat(sq.Dollar).RunWith(db)}
}

// List: a multi-line chain ending with QueryContext.
func (r *Repo) List(ctx context.Context, limit uint64) (*sql.Rows, error) {
	return r.sb.
		Select("id", "name").
		From("users").
		Limit(limit).
		QueryContext(ctx)
}

// Get: QueryRowContext(ctx).Scan(...) on a builder variable.
func (r *Repo) Get(ctx context.Context, id int) (string, error) {
	var name string

	q := r.sb.Select("name").From("users").Where(sq.Eq{"id": id})
	err := q.QueryRowContext(ctx).Scan(&name)

	return name, err
}

// Delete: a chain starting with the package name, Exec without arguments.
func (r *Repo) Delete(ctx context.Context, id int) error {
	_, err := sq.Delete("users").Where(sq.Eq{"id": id}).RunWith(r.db).Exec()

	return err
}

// Update: sq.ExecContextWith(ctx, db, q).
func (r *Repo) Update(ctx context.Context, id int, name string) error {
	q := sq.Update("users").Set("name", name).Where(sq.Eq{"id": id})
	_, err := sq.ExecContextWith(ctx, r.db, q)

	return err
}
