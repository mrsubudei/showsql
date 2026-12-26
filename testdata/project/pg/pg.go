// Package pg is like pkg/postgres of go-clean-template: the builder with the
// placeholder format is set in the constructor of another package.
package pg

import (
	sq "github.com/Masterminds/squirrel"

	"project/dbx"
)

type Postgres struct {
	Builder sq.StatementBuilderType
	Pool    *dbx.Pool
}

func New() *Postgres {
	return &Postgres{Builder: sq.StatementBuilder.PlaceholderFormat(sq.Dollar)}
}
