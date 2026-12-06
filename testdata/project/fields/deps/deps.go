// Package deps is another package of the module.
package deps

import "context"

type Notifier interface {
	Notify(ctx context.Context, msg string) error
}

type Service struct {
	Name   string
	N      Notifier
	secret Notifier
}

func (s *Service) Prefix() string {
	_ = s.N.Notify(context.Background(), "x")
	return s.Name
}
