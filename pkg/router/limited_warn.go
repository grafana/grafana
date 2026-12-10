package router

import (
	"context"
	"sync"
	"time"

	"github.com/grafana/grafana-app-sdk/logging"
)

// limitedWarnInterval is how often a limitedWarn logs.
const limitedWarnInterval = 30 * time.Second

// limitedWarn logs a warning at most once per limitedWarnInterval, and says
// how many it left out since the last. It is for a failure that repeats for
// every group of every request, such as a namespace filter that is down, where
// a line each would write hundreds per request.
type limitedWarn struct {
	mu         sync.Mutex
	last       time.Time
	suppressed int
}

func (l *limitedWarn) warn(ctx context.Context, msg string, args ...any) {
	l.mu.Lock()
	now := time.Now()
	if !l.last.IsZero() && now.Sub(l.last) < limitedWarnInterval {
		l.suppressed++
		l.mu.Unlock()
		return
	}
	l.last = now
	suppressed := l.suppressed
	l.suppressed = 0
	l.mu.Unlock()
	if suppressed > 0 {
		args = append(args, "suppressed", suppressed)
	}
	logging.FromContext(ctx).Warn(msg, args...)
}
