package folder

import (
	"fmt"

	"github.com/prometheus/client_golang/prometheus"
	"go.opentelemetry.io/otel/trace"

	"github.com/grafana/grafana/pkg/setting"
	"github.com/grafana/grafana/pkg/storage/unified"
	"github.com/grafana/grafana/pkg/storage/unified/resource"
)

// buildSearchClient connects straight to unified storage, since finding a folder's children needs
// the search index and there is no global search endpoint yet. It reads the storage and search
// addresses from [grafana-apiserver] like the rest of Grafana, falling back to the operator's
// older [unified_storage] keys so existing deployments keep working.
//
// [grafana-apiserver]
// address =
// search_server_address =
// grpc_client_keepalive_time =
// [unified_storage]
// grpc_address = (used when [grafana-apiserver] address is unset)
// grpc_index_address = (used when [grafana-apiserver] address is unset)
// allow_insecure =
// audiences =
// [grpc_client_authentication]
// token =
// token_exchange_url =
// token_namespace =
func buildSearchClient(cfg *setting.Cfg, tracer trace.Tracer, registry prometheus.Registerer) (resource.ResourceClient, func(), error) {
	sec := cfg.SectionWithEnvOverrides("unified_storage")
	target := unified.RemoteResourceTargetFromConfig(cfg)
	if target.Address == "" {
		target.Address = sec.Key("grpc_address").String()
		target.SearchAddress = sec.Key("grpc_index_address").String()
	}
	if target.Address == "" {
		return nil, nil, fmt.Errorf("address is required in the [grafana-apiserver] section")
	}

	audiences := sec.Key("audiences").Strings("|")
	if len(audiences) == 0 {
		audiences = []string{"resourceStore"}
	}
	gRPCAuth := cfg.SectionWithEnvOverrides("grpc_client_authentication")
	return unified.NewRemoteResourceClient(target, tracer, registry, resource.RemoteResourceClientConfig{
		Token:            gRPCAuth.Key("token").String(),
		TokenExchangeURL: gRPCAuth.Key("token_exchange_url").String(),
		Namespace:        gRPCAuth.Key("token_namespace").String(),
		AllowInsecure:    sec.Key("allow_insecure").MustBool(false),
		Audiences:        audiences,
	})
}
