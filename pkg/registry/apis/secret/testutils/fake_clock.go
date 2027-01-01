package testutils

import (
	"sync"
	"time"
)

type FakeClock struct {
	mu      sync.RWMutex
	current time.Time
}

func NewFakeClock() *FakeClock {
	return &FakeClock{current: time.Now()}
}

func (c *FakeClock) Now() time.Time {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.current
}

func (c *FakeClock) AdvanceBy(duration time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.current = c.current.Add(duration)
}
