package router

import (
	"context"
	"net/http"
	"sync"
	"time"

	"github.com/grafana/grafana-app-sdk/logging"
)

// destroyer is implemented by handlers that hold resources, such as a
// plugin's API server, which must be released once the handler is retired.
type destroyer interface {
	Destroy()
}

// retiredDrainWarning is how long a retired handler may keep serving requests
// before the router logs that its teardown is waiting on them.
const retiredDrainWarning = time.Minute

// handlerUse tracks requests until admission closes and the last tracked
// request exits. A nil handlerUse accepts everything without tracking it.
type handlerUse struct {
	mu       sync.Mutex
	inFlight int
	retired  bool
	drained  chan struct{}
	deadline time.Time
}

func newHandlerUse(handler http.Handler) *handlerUse {
	if _, ok := handler.(destroyer); !ok {
		return nil
	}
	return &handlerUse{}
}

// enter admits a request, or after retirement allows a continuation of
// active work. Tracked requests must call exit.
func (u *handlerUse) enter(track bool, continues func() bool) bool {
	if u == nil {
		return true
	}
	u.mu.Lock()
	defer u.mu.Unlock()
	if !u.deadline.IsZero() && !time.Now().Before(u.deadline) {
		return false
	}
	if u.retired && (u.deadline.IsZero() || u.inFlight == 0 || continues == nil || !continues()) {
		return false
	}
	if track {
		u.inFlight++
	}
	return true
}

func (u *handlerUse) exit() {
	if u == nil {
		return
	}
	u.mu.Lock()
	defer u.mu.Unlock()
	u.inFlight--
	if u.retired && u.inFlight == 0 {
		close(u.drained)
	}
}

func (u *handlerUse) setDeadline(deadline time.Time) {
	u.mu.Lock()
	defer u.mu.Unlock()
	u.deadline = deadline
}

// retire refuses new requests and returns a channel closed once the requests
// already in flight finish.
func (u *handlerUse) retire() <-chan struct{} {
	u.mu.Lock()
	defer u.mu.Unlock()
	if !u.retired {
		u.retired = true
		u.drained = make(chan struct{})
		if u.inFlight == 0 {
			close(u.drained)
		}
	}
	return u.drained
}

// destroyWhenDrained destroys a retired entry's handler once its in-flight
// requests finish. It never destroys a handler under a running request, so a
// request that never ends keeps its handler alive; that is logged. Watches
// end when their entry is retired, so they don't hold it.
func destroyWhenDrained(ctx context.Context, group string, e *handlerEntry) {
	if e.use == nil {
		return
	}
	drained := e.use.retire()
	d := e.handler.(destroyer)
	logger := logging.FromContext(ctx)
	go func() {
		warn := time.NewTimer(retiredDrainWarning)
		defer warn.Stop()
		select {
		case <-drained:
		case <-warn.C:
			logger.Warn("router: retired handler still serving requests, waiting to destroy it", "group", group)
			<-drained
		}
		d.Destroy()
	}()
}

// serve runs one request on the entry's handler through its breaker. An
// entry retired after the caller looked it up refuses the request, since its
// handler may be about to be destroyed; the client retries against the
// snapshot that replaced it.
func (e servingEntry) serve(group string, w http.ResponseWriter, req *http.Request) {
	if !e.use.enter(true, nil) {
		w.Header().Set("Retry-After", "1")
		http.Error(w, "route for group "+group+" changed, retry", http.StatusServiceUnavailable)
		return
	}
	defer e.use.exit()
	ServeThroughBreaker(e.breaker, group, e.handler, w, req)
}
