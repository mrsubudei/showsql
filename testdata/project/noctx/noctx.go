// Package noctx checks database calls without a context.
package noctx

import (
	"context"

	sq "github.com/Masterminds/squirrel"
)

// DB is like sqlx without context methods.
type DB interface {
	Exec(query string, args ...any) (int64, error)
	Select(dest any, query string, args ...any) error
	Getx(q sq.Sqlizer, dest any) error
}

type Repo struct{ db DB }

func (r *Repo) Load(ctx context.Context, id int, name string) error {
	var dst []int

	sql1, args1, _ := sq.Delete("a").Where(sq.Eq{"id": id}).ToSql()
	if _, err := r.db.Exec(sql1, args1...); err != nil {
		return err
	}

	sql2, args2, _ := sq.Select("*").From("b").Where(sq.Eq{"name": name}).ToSql()
	if err := r.db.Select(&dst, sql2, args2...); err != nil {
		return err
	}

	return r.db.Getx(sq.Select("*").From("c").Where(sq.Eq{"id": id}), &dst)
}

// Literal: a string literal with SQL as the first argument.
func (r *Repo) Literal(ctx context.Context, name string) error {
	_, err := r.db.Exec("UPDATE users SET x = 1 WHERE name = ?", name)

	return err
}

const updateNameQuery = "UPDATE users SET name = ? WHERE id = ?"

// Const: a constant with SQL instead of a literal.
func (r *Repo) Const(ctx context.Context, id int, name string) error {
	_, err := r.db.Exec(updateNameQuery, name, id)

	return err
}

// LiteralAfterDest: a literal that is not the first argument (or the first
// after the context) is not detected.
func (r *Repo) LiteralAfterDest(ctx context.Context, name string) error {
	var dst []int

	return r.db.Select(&dst, "SELECT * FROM users WHERE name = ?", name)
}
