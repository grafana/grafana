package router

import (
	"context"
	"crypto/tls"
	"fmt"
	"math"
	"strconv"
	"time"

	"github.com/grafana/dskit/middleware"
	grpc_retry "github.com/grpc-ecosystem/go-grpc-middleware/retry"
	"github.com/prometheus/client_golang/prometheus"
	"go.opentelemetry.io/contrib/instrumentation/google.golang.org/grpc/otelgrpc"
	"google.golang.org/grpc"
	"google.golang.org/grpc/backoff"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/keepalive"
	"google.golang.org/grpc/metadata"

	"github.com/grafana/grafana/pkg/setting"
)

// backendGRPCSection configures the router's gRPC connections to the plugin
// deployments listed by plugins_url, core_url, the [router.core.<name>]
// sections and bridge_url.
const backendGRPCSection = "router.backend_grpc"

// pluginGRPCConfig configures the router's gRPC connections to plugin
// deployments, from the [router.backend_grpc] section.
type pluginGRPCConfig struct {
	Retry     pluginGRPCRetryConfig
	Connect   pluginGRPCConnectConfig
	Keepalive pluginGRPCKeepaliveConfig
	Message   pluginGRPCMessageConfig
	// TLS secures connections to plugin deployments; nil means plaintext.
	TLS *tls.Config
}

// pluginGRPCRetryConfig configures retries of unary plugin calls that fail
// with one of pluginGRPCRetryCodes.
type pluginGRPCRetryConfig struct {
	// Max counts every attempt, including the first, so 0 and 1 both disable
	// retries.
	Max     uint
	Backoff time.Duration
	Jitter  float64
}

// pluginGRPCConnectConfig configures how a connection to a plugin deployment
// is established, and re-established after it fails.
type pluginGRPCConnectConfig struct {
	// Timeout is the minimum time allowed for each connection attempt.
	Timeout time.Duration
	// BaseDelay and MaxDelay bound the backoff between connection attempts.
	BaseDelay time.Duration
	MaxDelay  time.Duration
}

// pluginGRPCKeepaliveConfig configures keepalive pings on connections to
// plugin deployments that have active calls.
type pluginGRPCKeepaliveConfig struct {
	// Time is the time without activity after which the client pings; 0
	// disables pings.
	Time    time.Duration
	Timeout time.Duration
}

// pluginGRPCMessageConfig limits the size of messages to and from plugin
// deployments, in bytes.
type pluginGRPCMessageConfig struct {
	MaxRecvSize int
	MaxSendSize int
}

func defaultPluginGRPCConfig() pluginGRPCConfig {
	return pluginGRPCConfig{
		Retry: pluginGRPCRetryConfig{
			Max:     3,
			Backoff: time.Second,
			Jitter:  0.1,
		},
		Connect: pluginGRPCConnectConfig{
			Timeout:   5 * time.Second,
			BaseDelay: time.Second,
			MaxDelay:  10 * time.Second,
		},
		Keepalive: pluginGRPCKeepaliveConfig{
			Time:    5 * time.Minute,
			Timeout: 10 * time.Second,
		},
		Message: pluginGRPCMessageConfig{
			MaxRecvSize: 100 << 20,
			MaxSendSize: 100 << 20,
		},
	}
}

// parsePluginGRPCConfig reads the [router.backend_grpc] section, using the
// defaults for keys that are unset.
func parsePluginGRPCConfig(cfg *setting.Cfg) (pluginGRPCConfig, error) {
	section := cfg.SectionWithEnvOverrides(backendGRPCSection)
	c, err := parsePluginGRPCSection(section)
	if err != nil {
		return c, fmt.Errorf("%s: %w", backendGRPCSection, err)
	}
	return c, nil
}

func parsePluginGRPCSection(section *setting.DynamicSection) (pluginGRPCConfig, error) {
	cfg := defaultPluginGRPCConfig()
	var err error
	if cfg.Retry.Max, err = parseUintKey(section, "retry_max", cfg.Retry.Max); err != nil {
		return cfg, err
	}
	if cfg.Retry.Backoff, err = parseDurationKey(section, "retry_backoff", cfg.Retry.Backoff); err != nil {
		return cfg, err
	}
	if cfg.Retry.Jitter, err = parseFractionKey(section, "retry_jitter", cfg.Retry.Jitter); err != nil {
		return cfg, err
	}
	if cfg.Connect.Timeout, err = parsePositiveDurationKey(section, "connect_timeout", cfg.Connect.Timeout); err != nil {
		return cfg, err
	}
	if cfg.Connect.BaseDelay, err = parsePositiveDurationKey(section, "connect_base_delay", cfg.Connect.BaseDelay); err != nil {
		return cfg, err
	}
	if cfg.Connect.MaxDelay, err = parsePositiveDurationKey(section, "connect_max_delay", cfg.Connect.MaxDelay); err != nil {
		return cfg, err
	}
	if cfg.Connect.BaseDelay > cfg.Connect.MaxDelay {
		return cfg, fmt.Errorf("connect_base_delay (%s) must not exceed connect_max_delay (%s)", cfg.Connect.BaseDelay, cfg.Connect.MaxDelay)
	}
	if cfg.Keepalive.Time, err = parseDurationKey(section, "keepalive_time", cfg.Keepalive.Time); err != nil {
		return cfg, err
	}
	if cfg.Keepalive.Timeout, err = parsePositiveDurationKey(section, "keepalive_timeout", cfg.Keepalive.Timeout); err != nil {
		return cfg, err
	}
	if cfg.Message.MaxRecvSize, err = parsePositiveIntKey(section, "max_recv_msg_size", cfg.Message.MaxRecvSize); err != nil {
		return cfg, err
	}
	if cfg.Message.MaxSendSize, err = parsePositiveIntKey(section, "max_send_msg_size", cfg.Message.MaxSendSize); err != nil {
		return cfg, err
	}
	if cfg.TLS, err = parsePluginGRPCTLS(section); err != nil {
		return cfg, err
	}
	return cfg, nil
}

// parsePluginGRPCTLS reads the tls_* keys, returning nil unless tls_enabled
// is set. The other keys are rejected without it, so a config that expects
// TLS can't silently fall back to plaintext.
func parsePluginGRPCTLS(section *setting.DynamicSection) (*tls.Config, error) {
	caFile := section.Key("tls_ca_file").MustString("")
	insecureSkipVerify := section.Key("tls_insecure").MustBool(false)
	serverName := section.Key("tls_server_name").MustString("")
	if !section.Key("tls_enabled").MustBool(false) {
		if caFile != "" || insecureSkipVerify || serverName != "" {
			return nil, fmt.Errorf("tls_ca_file, tls_insecure and tls_server_name require tls_enabled")
		}
		return nil, nil
	}
	tlsCfg, err := buildAggregateTLSConfig(caFile, insecureSkipVerify)
	if err != nil {
		return nil, fmt.Errorf("tls_ca_file: %w", err)
	}
	tlsCfg.ServerName = serverName
	return tlsCfg, nil
}

// dialOptions returns the options for a connection to a plugin deployment.
// requestDuration and requestRetries must already be curried with the plugin
// ID.
func (c pluginGRPCConfig) dialOptions(requestDuration *prometheus.HistogramVec, requestRetries *prometheus.CounterVec) []grpc.DialOption {
	// Plugin deployments expose plaintext gRPC on the internal cluster network,
	// unless TLS is configured.
	transportCredentials := insecure.NewCredentials()
	if c.TLS != nil {
		transportCredentials = credentials.NewTLS(c.TLS)
	}
	opts := []grpc.DialOption{
		grpc.WithTransportCredentials(transportCredentials),
		grpc.WithStatsHandler(otelgrpc.NewClientHandler()),
		// Instrumentation wraps the retries, so each call is recorded once,
		// with the outcome of its last attempt.
		grpc.WithChainUnaryInterceptor(
			middleware.UnaryClientInstrumentInterceptor(requestDuration, middleware.ReportGRPCStatusOption),
			c.Retry.unaryInterceptor(),
			countRetries(requestRetries),
		),
		grpc.WithChainStreamInterceptor(middleware.StreamClientInstrumentInterceptor(requestDuration, middleware.ReportGRPCStatusOption)),
		// Spread calls over every address the host resolves to, rather than
		// pinning the first one.
		grpc.WithDefaultServiceConfig(`{"loadBalancingPolicy":"round_robin"}`),
		// Don't look up service config in DNS TXT records; the default above
		// still applies.
		grpc.WithDisableServiceConfig(),
		grpc.WithConnectParams(grpc.ConnectParams{
			Backoff: backoff.Config{
				BaseDelay:  c.Connect.BaseDelay,
				Multiplier: backoff.DefaultConfig.Multiplier,
				Jitter:     backoff.DefaultConfig.Jitter,
				MaxDelay:   c.Connect.MaxDelay,
			},
			MinConnectTimeout: c.Connect.Timeout,
		}),
	}
	opts = append(opts, grpc.WithDefaultCallOptions(
		grpc.MaxCallRecvMsgSize(c.Message.MaxRecvSize),
		grpc.MaxCallSendMsgSize(c.Message.MaxSendSize),
	))
	if c.Keepalive.Time > 0 {
		// A gRPC server's default policy allows one ping every 5 minutes on a
		// connection with active calls, and one every 2 hours without any, and
		// closes connections that ping more often (too_many_pings). So ping
		// only during calls, and no more often than the server allows; a dead
		// idle connection is found when the next call fails and is retried.
		opts = append(opts, grpc.WithKeepaliveParams(keepalive.ClientParameters{
			Time:                c.Keepalive.Time,
			Timeout:             c.Keepalive.Timeout,
			PermitWithoutStream: false,
		}))
	}
	return opts
}

// pluginGRPCRetryCodes are the codes a plugin call is retried on. Unlike the
// unified storage client, ResourceExhausted is excluded: the client also
// reports it for a response over its receive limit, so a retry would re-run
// the plugin request only to fail the same way.
var pluginGRPCRetryCodes = []codes.Code{codes.Unavailable}

func (c pluginGRPCRetryConfig) unaryInterceptor() grpc.UnaryClientInterceptor {
	return grpc_retry.UnaryClientInterceptor(
		grpc_retry.WithMax(c.Max),
		grpc_retry.WithBackoff(grpc_retry.BackoffExponentialWithJitter(c.Backoff, c.Jitter)),
		grpc_retry.WithCodes(pluginGRPCRetryCodes...),
	)
}

// countRetries counts the retry attempts of unary calls. It must run inside
// the retry interceptor, which marks each retry with its attempt header.
func countRetries(requestRetries *prometheus.CounterVec) grpc.UnaryClientInterceptor {
	return func(ctx context.Context, method string, req, reply any, cc *grpc.ClientConn, invoker grpc.UnaryInvoker, opts ...grpc.CallOption) error {
		if md, ok := metadata.FromOutgoingContext(ctx); ok && len(md.Get(grpc_retry.AttemptMetadataKey)) > 0 {
			requestRetries.WithLabelValues(method).Inc()
		}
		return invoker(ctx, method, req, reply, cc, opts...)
	}
}

func parseUintKey(section *setting.DynamicSection, key string, def uint) (uint, error) {
	value := section.Key(key).String()
	if value == "" {
		return def, nil
	}
	n, err := strconv.ParseUint(value, 10, 0)
	if err != nil {
		return 0, fmt.Errorf("%s must be a non-negative integer, got %q", key, value)
	}
	return uint(n), nil
}

func parsePositiveIntKey(section *setting.DynamicSection, key string, def int) (int, error) {
	value := section.Key(key).String()
	if value == "" {
		return def, nil
	}
	n, err := strconv.Atoi(value)
	if err != nil || n <= 0 {
		return 0, fmt.Errorf("%s must be a positive integer, got %q", key, value)
	}
	return n, nil
}

func parseDurationKey(section *setting.DynamicSection, key string, def time.Duration) (time.Duration, error) {
	value := section.Key(key).String()
	if value == "" {
		return def, nil
	}
	d, err := time.ParseDuration(value)
	if err != nil || d < 0 {
		return 0, fmt.Errorf("%s must be a non-negative duration, got %q", key, value)
	}
	return d, nil
}

func parsePositiveDurationKey(section *setting.DynamicSection, key string, def time.Duration) (time.Duration, error) {
	value := section.Key(key).String()
	if value == "" {
		return def, nil
	}
	d, err := time.ParseDuration(value)
	if err != nil || d <= 0 {
		return 0, fmt.Errorf("%s must be a positive duration, got %q", key, value)
	}
	return d, nil
}

// minPollInterval is the shortest poll_interval accepted. A source polls its
// target for the life of the process, so a sub-second value would only be a
// typo or a hot loop that hammers the target.
const minPollInterval = time.Second

// parsePollIntervalKey reads a poll_interval-style key of at least
// minPollInterval.
func parsePollIntervalKey(section *setting.DynamicSection, key string, def time.Duration) (time.Duration, error) {
	d, err := parsePositiveDurationKey(section, key, def)
	if err != nil {
		return 0, err
	}
	if d < minPollInterval {
		return 0, fmt.Errorf("%s must be a positive duration of at least %s, got %q", key, minPollInterval, section.Key(key).String())
	}
	return d, nil
}

// parseNonNegativeIntKey reads an integer key. Unlike MustInt, which falls
// back to the default on a value it can't parse, a typo is an error.
func parseNonNegativeIntKey(section *setting.DynamicSection, key string, def int) (int, error) {
	value := section.Key(key).String()
	if value == "" {
		return def, nil
	}
	n, err := strconv.Atoi(value)
	if err != nil || n < 0 {
		return 0, fmt.Errorf("%s must be a non-negative integer, got %q", key, value)
	}
	return n, nil
}

// parseNonNegativeFloatKey is parseNonNegativeIntKey for a number.
func parseNonNegativeFloatKey(section *setting.DynamicSection, key string, def float64) (float64, error) {
	value := section.Key(key).String()
	if value == "" {
		return def, nil
	}
	f, err := strconv.ParseFloat(value, 64)
	if err != nil || f < 0 || math.IsNaN(f) || math.IsInf(f, 0) {
		return 0, fmt.Errorf("%s must be a non-negative number, got %q", key, value)
	}
	return f, nil
}

func parseFractionKey(section *setting.DynamicSection, key string, def float64) (float64, error) {
	value := section.Key(key).String()
	if value == "" {
		return def, nil
	}
	f, err := strconv.ParseFloat(value, 64)
	if err != nil || f < 0 || f > 1 {
		return 0, fmt.Errorf("%s must be a number from 0 to 1, got %q", key, value)
	}
	return f, nil
}
