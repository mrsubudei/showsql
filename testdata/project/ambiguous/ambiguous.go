// Package ambiguous checks a method name declared on several types.
package ambiguous

import "context"

type DB interface {
	Exec(ctx context.Context, q string, args ...interface{}) (int, error)
}

type user_repo struct{ db DB }

type order_repo struct{ db DB }

func (r *user_repo) Save(ctx context.Context, id int) error {
	_, err := r.db.Exec(ctx, "UPDATE users SET x = 1 WHERE id = ?", id)
	return err
}

func (r *order_repo) Save(ctx context.Context, id int) error {
	_, err := r.db.Exec(ctx, "UPDATE orders SET x = 1 WHERE id = ?", id)
	return err
}
