package nats

import (
	"context"
	"fmt"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	natsclient "github.com/nats-io/nats.go"

	"github.com/grafana/grafana/pkg/infra/log"
	"github.com/grafana/grafana/pkg/setting"
)

// tokenExchangeTimeout bounds a single access-token mint so a slow or unreachable
// signer cannot stall a (re)connect indefinitely.
const tokenExchangeTimeout = 5 * time.Second

type connRole string

const (
	rolePublisher  connRole = "publisher"
	roleSubscriber connRole = "subscriber"
)

// drainTimeout bounds how long close() waits for in-flight work to flush, so a
// broker that has gone away cannot stall shutdown for the nats.go default of 30s.
const drainTimeout = 10 * time.Second

// connection establishes and reuses a single NATS connection per role for least-privilege credentials.
type connection struct {
	log         log.Logger
	metrics     connectionMetrics
	role        connRole
	config      *Config
	credentials func() string
	closeDone   chan struct{}

	// started is closed once starting has returned, or on close if it never ran.
	started     chan struct{}
	startedOnce sync.Once

	// disconnectedAt holds the unix-nano timestamp of the last disconnect so the
	// reconnect handler can record how long the connection was down. Accessed only
	// from the NATS callback goroutine, but kept atomic to stay race-free.
	disconnectedAt atomic.Int64
	// everConnected records whether the connection has connected at least once.
	everConnected atomic.Bool

	mu       sync.Mutex
	conn     *natsclient.Conn
	closed   bool
	nextCbID int
	// reconnectCbs holds callbacks registered by subscriptions, invoked after the
	// connection re-establishes (the nats client auto-resumes the subscriptions,
	// but a caller may still want to reconcile events missed while it was down).
	reconnectCbs map[int]func()
}

func newConnection(role connRole, logger log.Logger, m connectionMetrics, config *Config, credentials func() string) *connection {
	return &connection{
		log:         logger,
		metrics:     m,
		role:        role,
		config:      config,
		credentials: credentials,
		closeDone:   make(chan struct{}),
		started:     make(chan struct{}),
	}
}

// Started is closed once the service has started, so callers built before it
// can wait instead of failing to subscribe or publish.
func (c *connection) Started() <-chan struct{} { return c.started }

func (c *connection) markStarted() { c.startedOnce.Do(func() { close(c.started) }) }

func (c *connection) Enabled() bool { return c.config.Enabled() }

// onReconnect registers fn to run after each reconnect and returns a function
// that unregisters it. fn must not block: it runs on the NATS client's reconnect
// goroutine.
func (c *connection) onReconnect(fn func()) (remove func()) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.reconnectCbs == nil {
		c.reconnectCbs = map[int]func(){}
	}
	id := c.nextCbID
	c.nextCbID++
	c.reconnectCbs[id] = fn
	return func() {
		c.mu.Lock()
		defer c.mu.Unlock()
		delete(c.reconnectCbs, id)
	}
}

// fireReconnect invokes every registered reconnect callback. It snapshots the
// callbacks under the lock and calls them outside it, so a callback can register
// or remove others without deadlocking.
func (c *connection) fireReconnect() {
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return
	}
	fns := make([]func(), 0, len(c.reconnectCbs))
	for _, fn := range c.reconnectCbs {
		fns = append(fns, fn)
	}
	c.mu.Unlock()
	for _, fn := range fns {
		fn()
	}
}

func (c *connection) starting(ctx context.Context) error {
	defer c.markStarted()
	if !c.Enabled() {
		return nil
	}
	// Embedded server and client services start concurrently. Wait until the
	// server has published its in-process URL before making the initial dial.
	if c.config.server != nil && !c.config.server.IsDisabled() {
		ticker := time.NewTicker(10 * time.Millisecond)
		defer ticker.Stop()
		for c.config.server.clientURL() == "" {
			select {
			case <-ctx.Done():
				return nil
			case <-ticker.C:
			}
		}
	}

	// Keep retrying initial broker/authentication failures without failing Grafana
	// startup. Publish rejects messages until this connection first succeeds.
	nc, err := c.connect(ctx)
	if err != nil {
		if ctx.Err() != nil {
			return nil
		}
		return err
	}
	c.mu.Lock()
	c.conn = nc
	c.mu.Unlock()
	return nil
}

func (c *connection) running(ctx context.Context) error {
	select {
	case <-ctx.Done():
		return nil
	case <-c.closeDone:
		c.mu.Lock()
		nc, closed := c.conn, c.closed
		c.mu.Unlock()
		// Owner shutdown and cancellation can race with the closed callback.
		if ctx.Err() != nil || closed {
			return nil
		}
		err := natsclient.ErrConnectionClosed
		if nc != nil {
			if lastErr := nc.LastError(); lastErr != nil {
				err = lastErr
			}
		}
		return fmt.Errorf("nats %s connection closed unexpectedly: %w", c.role, err)
	}
}

func (c *connection) get(ctx context.Context) (*natsclient.Conn, error) {
	if !c.Enabled() {
		return nil, ErrDisabled
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed {
		return nil, ErrClosed
	}
	if c.conn == nil || c.conn.IsClosed() {
		return nil, fmt.Errorf("nats %s connection is not established: %w", c.role, natsclient.ErrConnectionClosed)
	}
	return c.conn, nil
}

func (c *connection) connect(ctx context.Context) (*natsclient.Conn, error) {
	urls := c.config.URLs()
	if len(urls) == 0 {
		return nil, fmt.Errorf("no nats client urls configured")
	}

	options, err := c.connectOptions()
	if err != nil {
		return nil, err
	}
	options = append(options, c.config.DialOptions()...)

	// nats.Connect blocks on the initial dial; honour ctx cancellation.
	type result struct {
		conn *natsclient.Conn
		err  error
	}
	ch := make(chan result, 1)
	go func() {
		nc, err := natsclient.Connect(strings.Join(urls, ","), options...)
		ch <- result{conn: nc, err: err}
	}()

	select {
	case <-ctx.Done():
		// The dial goroutine may still be in flight. Drain its result and close
		// any connection it produces, otherwise it is orphaned and would reconnect
		// forever in the background (MaxReconnects(-1)).
		go func() {
			if res := <-ch; res.conn != nil {
				res.conn.Close()
			}
		}()
		return nil, ctx.Err()
	case res := <-ch:
		if res.err != nil {
			c.metrics.connectionErrors.Inc()
			return nil, fmt.Errorf("connect nats %s: %w", c.role, res.err)
		}
		if res.conn.IsConnected() {
			c.everConnected.Store(true)
		} else {
			c.metrics.connectionErrors.Inc()
			c.log.Warn("nats initial connect did not complete; retrying in the background",
				"role", c.role,
				"urls", redactURLs(urls),
				"status", res.conn.Status(),
				"err", res.conn.LastError())
		}
		return res.conn, nil
	}
}

const publisherReconnectBufferSize = 8 * 1024 * 1024

func reconnectBufferSize(role connRole) int {
	if role != rolePublisher {
		return -1
	}
	return publisherReconnectBufferSize
}

func (c *connection) connectOptions() ([]natsclient.Option, error) {
	roleStr := string(c.role)
	options := []natsclient.Option{
		natsclient.Name("grafana-nats-" + roleStr),
		natsclient.Timeout(5 * time.Second),
		natsclient.RetryOnFailedConnect(true),
		natsclient.MaxReconnects(-1),
		// Repeated auth rejection otherwise aborts even unlimited reconnects.
		natsclient.IgnoreAuthErrorAbort(),
		natsclient.ReconnectWait(2 * time.Second),
		natsclient.ReconnectJitter(100*time.Millisecond, time.Second),
		natsclient.PingInterval(20 * time.Second),
		natsclient.MaxPingsOutstanding(3),
		natsclient.DrainTimeout(drainTimeout),
		// Publishers use a bounded 8 MiB client-side buffer; subscribers remain
		// fail-fast. The buffer is not durable and cannot recover a process crash.
		natsclient.ReconnectBufSize(reconnectBufferSize(c.role)),
		natsclient.ConnectHandler(func(nc *natsclient.Conn) {
			c.everConnected.Store(true)
			c.metrics.connectionStatus.Set(1)
			c.log.Info("nats connected", "role", roleStr, "url", redactURL(nc.ConnectedUrl()))
		}),
		natsclient.DisconnectErrHandler(func(_ *natsclient.Conn, err error) {
			c.metrics.connectionStatus.Set(0)
			c.metrics.disconnects.Inc()
			c.disconnectedAt.Store(time.Now().UnixNano())
			if err != nil {
				c.log.Warn("nats disconnected", "role", roleStr, "err", err)
			}
		}),
		natsclient.ReconnectHandler(func(nc *natsclient.Conn) {
			c.metrics.connectionStatus.Set(1)
			c.metrics.reconnects.Inc()
			if down := c.disconnectedAt.Swap(0); down != 0 {
				c.metrics.disconnectedSeconds.Observe(time.Since(time.Unix(0, down)).Seconds())
			}
			c.log.Info("nats reconnected", "role", roleStr, "url", redactURL(nc.ConnectedUrl()))
			c.fireReconnect()
		}),
		natsclient.ReconnectErrHandler(func(_ *natsclient.Conn, err error) {
			if err == nil {
				return
			}
			c.metrics.connectionErrors.Inc()
			c.log.Warn("nats (re)connect attempt failed", "role", roleStr, "err", err)
		}),
		natsclient.ClosedHandler(func(nc *natsclient.Conn) {
			c.metrics.connectionStatus.Set(0)
			c.log.Info("nats connection closed", "role", roleStr, "last_err", nc.LastError())
			close(c.closeDone)
		}),
		natsclient.ErrorHandler(func(_ *natsclient.Conn, sub *natsclient.Subscription, err error) {
			c.log.Warn("nats async error", "role", roleStr, "subject", asyncErrorSubject(sub, err), "reason", asyncErrorReason(err), "err", err)
			c.metrics.recordAsyncError(sub, err)
		}),
	}

	if c.role == roleSubscriber {
		// The SDK checks synchronous subscriptions for broker permission errors.
		options = append(options, natsclient.PermissionErrOnSubscribe(true))
	}

	// The in-process connection has no transport to secure; requesting TLS on it
	// fails every connect with ErrSecureConnWanted.
	if tls := c.config.TLS(); tls.Enabled && !c.config.inProcess() {
		tc, err := buildTLSConfig(tls)
		if err != nil {
			return nil, err
		}
		options = append(options, natsclient.Secure(tc))
	}

	// The auth mechanism is selected explicitly by mode, not inferred from which
	// fields are populated. For token exchange, TokenHandler is invoked on every
	// (re)connect so the minted token is always fresh; the authlib client caches
	// it under the hood.
	switch c.config.AuthMode() {
	case setting.NATSAuthModeCredentials:
		options = append(options, natsclient.UserCredentials(c.credentials()))
	case setting.NATSAuthModeTokenExchange:
		options = append(options, natsclient.TokenHandler(c.tokenHandler))
	case setting.NATSAuthModeToken:
		options = append(options, natsclient.Token(c.config.Token()))
	case setting.NATSAuthModeNone:
	}

	return options, nil
}

// tokenHandler mints a fresh access token for this connection. It satisfies
// nats.TokenHandler, which cannot return an error: on failure it logs and
// returns an empty token, letting the server reject the connect so the client
// retries rather than silently proceeding unauthenticated.
func (c *connection) tokenHandler() string {
	ctx, cancel := context.WithTimeout(context.Background(), tokenExchangeTimeout)
	defer cancel()
	token, err := c.config.exchangeAccessToken(ctx)
	if err != nil {
		c.log.Error("nats access-token exchange failed", "role", c.role, "err", err)
		return ""
	}
	return token
}

// healthy reports whether the connection is usable. It must be initialized and
// actually connected, independently of service startup readiness.
func (c *connection) healthy() error {
	if !c.Enabled() {
		return ErrDisabled
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed {
		return ErrClosed
	}
	if c.conn == nil {
		return fmt.Errorf("nats %s connection is not initialized", c.role)
	}
	if !c.conn.IsConnected() {
		return fmt.Errorf("nats %s connection is not connected (status=%s)", c.role, c.conn.Status())
	}
	return nil
}

func (c *connection) publishConn() (*natsclient.Conn, error) {
	nc, err := c.get(context.Background())
	if err != nil {
		return nil, err
	}
	if !c.everConnected.Load() {
		return nil, fmt.Errorf("nats %s connection has not connected successfully (status=%s): %w", c.role, nc.Status(), natsclient.ErrConnectionReconnecting)
	}
	return nc, nil
}

// close drains the connection and waits for the drain to complete so it does not
// outlive the caller. Terminal: once closed, get() refuses to reopen. The
// connection is marked closed before draining, so a concurrent get()/Publish
// observes ErrClosed immediately rather than blocking for the drain.
func (c *connection) close() {
	// Drain outside the lock: waiting for it can take up to drainTimeout, and
	// holding c.mu that long would stall a concurrent Health().
	c.mu.Lock()
	nc := c.conn
	c.conn = nil
	c.closed = true
	c.mu.Unlock()
	c.markStarted()

	if nc == nil || nc.IsClosed() {
		return
	}

	// A reconnecting client has nothing to flush: Drain would return
	// ErrConnectionReconnecting and discard the reconnect queue anyway, so close
	// directly and skip the misleading drain-failure warning below.
	if !nc.IsConnected() {
		nc.Close()
		return
	}

	// Drain closes the connection on a background goroutine; wait for it below.
	if err := nc.Drain(); err != nil {
		c.log.Warn("failed to drain nats connection", "role", c.role, "err", err)
		nc.Close()
		return
	}

	// Bound shutdown even if the asynchronous closed callback is delayed.
	timer := time.NewTimer(drainTimeout + time.Second)
	defer timer.Stop()
	select {
	case <-c.closeDone:
	case <-timer.C:
		c.log.Warn("nats connection did not close within drain timeout; forcing close", "role", c.role)
		nc.Close()
	}
}

func redactURL(raw string) string {
	if raw == "" {
		return ""
	}
	u, err := url.Parse(raw)
	if err != nil {
		return "<invalid url>"
	}
	if u.User == nil {
		return raw
	}
	u.User = nil
	return u.String()
}

func redactURLs(urls []string) string {
	redacted := make([]string, 0, len(urls))
	for _, raw := range urls {
		redacted = append(redacted, redactURL(raw))
	}
	return strings.Join(redacted, ",")
}
