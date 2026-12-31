package serverready

import (
	"context"
	"sync"
)

// Service records when the local HTTP server first becomes healthy.
type Service struct {
	once  sync.Once
	ready chan struct{}
}

func ProvideService() *Service {
	return &Service{ready: make(chan struct{})}
}

func (s *Service) SetReady() {
	s.once.Do(func() { close(s.ready) })
}

func (s *Service) Wait(ctx context.Context) error {
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-s.ready:
		return ctx.Err()
	}
}
