package router

import (
	"crypto/tls"
	"fmt"
	"net/http"
	"time"

	authnlib "github.com/grafana/authlib/authn"
	"github.com/prometheus/client_golang/prometheus"
	"go.opentelemetry.io/otel/trace"

	"github.com/grafana/grafana/pkg/services/apiserver/options"
	"github.com/grafana/grafana/pkg/services/authn/grpcutils"
	"github.com/grafana/grafana/pkg/setting"
	"github.com/grafana/grafana/pkg/storage/unified"
	"github.com/grafana/grafana/pkg/storage/unified/resource"
)

// UsesRemoteStorage reports whether the standalone router connects to Unified Storage over gRPC.
func UsesRemoteStorage(cfg *setting.Cfg) bool {
	section := cfg.SectionWithEnvOverrides("grafana-apiserver")
	return section.Key("storage_type").MustString(string(options.StorageTypeUnified)) == string(options.StorageTypeUnifiedGrpc)
}

func supportsClusterHybridSearch(cfg *setting.Cfg) bool {
	// The service token must cover the empty namespace used by cluster resources.
	return standaloneRouter(cfg) && UsesRemoteStorage(cfg) && grpcutils.ReadGrpcClientConfig(cfg).TokenNamespace == "*"
}

// NewRemoteResourceClient carries the caller's access token to remote storage
// through OBO exchange, including callers without an ID token.
func NewRemoteResourceClient(cfg *setting.Cfg, tracer trace.Tracer, reg prometheus.Registerer) (resource.ResourceClient, error) {
	clientCfg := grpcutils.ReadGrpcClientConfig(cfg)
	allowInsecure := cfg.Env == setting.Dev
	var exchangeOpts []authnlib.ExchangeClientOpts
	if allowInsecure {
		// Keep connection timeouts and pooling when overriding certificate verification.
		transport := http.DefaultTransport.(*http.Transport).Clone()
		transport.TLSClientConfig = &tls.Config{
			MinVersion:         tls.VersionTLS13,
			InsecureSkipVerify: true, // #nosec G402 -- development mode only.
		}
		exchangeOpts = append(exchangeOpts, authnlib.WithHTTPClient(
			&http.Client{Transport: transport, Timeout: 5 * time.Second},
		))
	}
	baseExchanger, err := authnlib.NewTokenExchangeClient(authnlib.TokenExchangeConfig{
		Token:            clientCfg.Token,
		TokenExchangeURL: clientCfg.TokenExchangeURL,
	}, exchangeOpts...)
	if err != nil {
		return nil, fmt.Errorf("error creating token exchange client: %w", err)
	}

	return unified.NewStandaloneRemoteResourceClientWithAuth(cfg, tracer, reg, resource.RemoteResourceClientConfig{
		AllowInsecure:  allowInsecure,
		Namespace:      clientCfg.TokenNamespace,
		Audiences:      []string{"resourceStore"},
		TokenExchanger: baseExchanger,
	})
}
