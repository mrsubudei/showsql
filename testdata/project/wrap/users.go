package wrap

import (
	"context"

	sq "github.com/Masterminds/squirrel"
)

type Users struct {
	*Store
}

func (u Users) GetByID(ctx context.Context, id int) ([]int, error) {
	var dst []int

	query := u.sb.Select("id", "name").From("users").Where(sq.Eq{"id": id})
	if err := u.get(ctx, &dst, query); err != nil {
		return nil, err
	}

	return dst, nil
}

// Archive: two calls through the interface wrapper, both are printed.
func (u Users) Archive(ctx context.Context, id int) error {
	if err := u.exec(ctx, sq.Update("users").Set("archived", true).Where(sq.Eq{"id": id})); err != nil {
		return err
	}

	return u.exec(ctx, sq.Delete("sessions").Where(sq.Eq{"user_id": id}))
}
