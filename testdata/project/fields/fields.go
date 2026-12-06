// Package fields checks populating fields of the receiver.
package fields

import (
	"context"
	"database/sql"
	"io"
	"testing"
	"time"

	sq "github.com/Masterminds/squirrel"

	"example.com/project/fields/deps"
)

type DB interface {
	Exec(ctx context.Context, q string, args ...interface{}) (int, error)
	Builder() sq.StatementBuilderType
	Stats() (open int, err error)
}

type Tx interface{ Rollback() error }

type TxManager interface {
	WithTx(ctx context.Context, fn func(ctx context.Context, tx Tx) error) error
}

type Logger interface {
	Infof(format string, args ...any)
}

type Store interface {
	Get(key string) ([]byte, bool)
}

type Cache struct {
	store Store
	ttl   time.Duration
}

func (c *Cache) Has(k string) bool {
	_, ok := c.store.Get(k)
	return ok
}

type Node struct {
	Next *Node
	Val  Store
}

type Hook func(ctx context.Context, done func(err error)) error

type Repo struct {
	Logger
	db       DB
	tm       TxManager
	sb       sq.StatementBuilderType
	cache    *Cache
	settings struct{ Lim Store }
	value    Cache
	node     *Node
	svc      *deps.Service
	raw      *sql.DB
	w        io.Writer
	tb       testing.TB
	now      func() time.Time
	hook     Hook
	table    string
	limit    uint64
}

func NewRepo(db DB) *Repo {
	return &Repo{db: db, sb: sq.StatementBuilder.PlaceholderFormat(sq.Dollar), table: "users"}
}

func (r *Repo) Archive(ctx context.Context, id int) error {
	r.Infof("archive %d", id)
	_, _ = r.db.Stats()
	_ = r.db.Builder()
	_ = r.cache.Has("k")
	_ = r.value.Has("k")
	_, _ = r.node.Next.Val.Get("x")
	_, _ = r.settings.Lim.Get("y")
	_, _ = r.w.Write([]byte("hi"))
	prefix := r.svc.Prefix()

	_ = r.hook(ctx, func(err error) {})

	return r.tm.WithTx(ctx, func(ctx context.Context, tx Tx) error {
		defer tx.Rollback()

		sql, args, err := r.sb.Update(r.table).
			Set("archived_at", r.now()).
			Set("by", prefix).
			Where(sq.Eq{"id": id}).
			Limit(r.limit).
			ToSql()
		if err != nil {
			return err
		}

		_, err = r.db.Exec(ctx, sql, args...)

		return err
	})
}
