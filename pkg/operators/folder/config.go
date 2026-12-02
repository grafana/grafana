package folder

import (
	"fmt"
	"strings"
	"time"

	"github.com/grafana/authlib/types"
	"github.com/grafana/grafana-app-sdk/logging"
	"github.com/prometheus/client_golang/prometheus"
	"go.opentelemetry.io/otel/trace"
	"k8s.io/apimachinery/pkg/util/sets"

	"github.com/grafana/grafana/pkg/setting"
	"github.com/grafana/grafana/pkg/storage/unified"
	"github.com/grafana/grafana/pkg/storage/unified/resource"
)

func legacyPanelGuardNamespaces(cfg *setting.Cfg) (sets.Set[string], error) {
	value := cfg.SectionWithEnvOverrides("operator").Key("legacy_panel_guard_namespaces").String()
	if strings.TrimSpace(value) == "" {
		return nil, nil
	}
	namespaces := sets.New[string]()
	for _, entry := range strings.Split(value, ",") {
		ns := strings.TrimSpace(entry)
		info, err := types.ParseNamespace(ns)
		if err != nil || info.StackID <= 0 || types.CloudNamespaceFormatter(info.StackID) != ns {
			return nil, fmt.Errorf("invalid [operator] legacy_panel_guard_namespaces entry %q: expected a canonical stack namespace", ns)
		}
		namespaces.Insert(ns)
	}
	return namespaces, nil
}

// buildSearchClient connects straight to unified storage, since finding a folder's children needs
// the search index and there is no global search endpoint yet.
//
// [unified_storage]
// allow_insecure =
// audiences =
// [grpc_client_authentication]
// token =
// token_exchange_url =
// token_namespace =
func buildSearchClient(cfg *setting.Cfg, logger logging.Logger, tracer trace.Tracer, registry prometheus.Registerer) (resource.ResourceClient, func(), error) {
	target := searchTarget(cfg, logger)
	if target.Address == "" {
		return nil, nil, fmt.Errorf("address is required in the [grafana-apiserver] section")
	}

	sec := cfg.SectionWithEnvOverrides("unified_storage")
	audiences := sec.Key("audiences").Strings("|")
	if len(audiences) == 0 {
		audiences = []string{"resourceStore"}
	}
	gRPCAuth := cfg.SectionWithEnvOverrides("grpc_client_authentication")
	return unified.NewRemoteResourceClient(target, tracer,
		prometheus.WrapRegistererWith(prometheus.Labels{"component": "storage"}, registry),
		prometheus.WrapRegistererWith(prometheus.Labels{"component": "index"}, registry),
		resource.RemoteResourceClientConfig{
			Token:            gRPCAuth.Key("token").String(),
			TokenExchangeURL: gRPCAuth.Key("token_exchange_url").String(),
			Namespace:        gRPCAuth.Key("token_namespace").String(),
			AllowInsecure:    sec.Key("allow_insecure").MustBool(false),
			Audiences:        audiences,
		})
}

// searchTarget reads the storage and search addresses from [grafana-apiserver] like the rest of
// Grafana. The operator's older [unified_storage] keys still win whenever they're set, so upgrading
// never moves an operator that set them to another server.
//
// [grafana-apiserver]
// address =
// search_server_address =
// grpc_client_keepalive_time =
// [unified_storage]
// grpc_address = (deprecated: overrides [grafana-apiserver] address)
// grpc_index_address = (deprecated: overrides [grafana-apiserver] search_server_address)
func searchTarget(cfg *setting.Cfg, logger logging.Logger) unified.RemoteResourceTarget {
	target := unified.RemoteResourceTargetFromConfig(cfg)
	sec := cfg.SectionWithEnvOverrides("unified_storage")
	legacy := func(key, replacement string) string {
		value := sec.Key(key).String()
		if value != "" {
			logger.Warn("[unified_storage] "+key+" is deprecated; use [grafana-apiserver] "+replacement, "value", value)
		}
		return value
	}
	if address := legacy("grpc_address", "address"); address != "" {
		// Without grpc_index_address, search used to share the grpc_address connection; an
		// inherited search_server_address must not redirect it.
		target.Address, target.SearchAddress = address, ""
	}
	if address := legacy("grpc_index_address", "search_server_address"); address != "" {
		target.SearchAddress = address
	}
	return target
}

// legacyDBTimeouts bounds how long a legacy-database call may run, so a shard that accepts queries
// but never answers cannot hold a cascade worker. A pass lists before it deletes, so the list
// budget catches an unresponsive shard first. Deleting is unbounded by default because a folder's
// rules go in one transaction, and a deadline shorter than that would retry forever.
//
// These do not bound waiting for a free connection: sqlstore begins the transaction before it
// attaches this context, so a saturated pool is governed by [legacy_databases] max_open_conn
// instead. Nor do they bound dialling, which is the driver's own timeout in the connection string.
//
// [operator]
// legacy_db_list_timeout =
// legacy_db_delete_timeout = (0 disables)
func legacyDBTimeouts(cfg *setting.Cfg) (list, del time.Duration) {
	sec := cfg.SectionWithEnvOverrides("operator")
	return sec.Key("legacy_db_list_timeout").MustDuration(10 * time.Second),
		sec.Key("legacy_db_delete_timeout").MustDuration(0)
}
