// Package dbx is a third-party-like helper package with package functions
// (like pgxscan).
package dbx

import "context"

func Select(ctx context.Context, db any, dst any, query string, args ...any) error {
	return nil
}
