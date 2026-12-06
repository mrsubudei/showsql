// Package argstubs checks stubs for interfaces passed as arguments.
package argstubs

import (
	"context"
	"io"
	"testing"
	"time"

	sq "github.com/Masterminds/squirrel"
)

type DB interface {
	Exec(ctx context.Context, q string, args ...interface{}) (int, error)
}

type Tx interface {
	ID() string
	Commit(ctx context.Context) error
}

type TxManager interface {
	Begin(ctx context.Context) (Tx, error)
	WithTx(ctx context.Context, fn func(ctx context.Context, tx Tx) error) error
}

type Clock interface {
	Now() time.Time
	Tags(prefix string, extra ...int) ([]string, map[string]int)
}

var psql = sq.StatementBuilder.PlaceholderFormat(sq.Dollar)

type Repo struct{ db DB }

func (r *Repo) Archive(ctx context.Context, tm TxManager, c Clock, rd io.Reader, cond sq.Sqlizer) error {
	tx, err := tm.Begin(ctx)
	if err != nil {
		return err
	}

	_ = tx.ID()
	_ = tx.Commit(ctx)
	_, _ = rd.Read(make([]byte, 4))
	condSQL, condArgs, _ := cond.ToSql()
	tags, _ := c.Tags("x", 1, 2)

	return tm.WithTx(ctx, func(ctx context.Context, tx Tx) error {
		sql, args, _ := psql.Update("users").
			Set("archived_at", c.Now()).
			Set("tx", tx.ID()).
			Where(sq.Eq{"tag": tags}).
			Where(sq.Expr("("+condSQL+")", condArgs...)).
			ToSql()
		_, err := r.db.Exec(ctx, sql, args...)
		return err
	})
}

// WithTB: testing.TB cannot be stubbed, nil is passed.
func (r *Repo) WithTB(ctx context.Context, tb testing.TB, id int) error {
	sql, args, _ := psql.Delete("t").Where(sq.Eq{"id": id}).ToSql()
	_, err := r.db.Exec(ctx, sql, args...)
	return err
}
