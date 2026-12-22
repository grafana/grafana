package server

import (
	"context"

	"github.com/prometheus/client_golang/prometheus"

	"github.com/grafana/grafana/pkg/api"
	"github.com/grafana/grafana/pkg/infra/tracing"
	"github.com/grafana/grafana/pkg/router"
	"github.com/grafana/grafana/pkg/services/authz/zanzana/server/reconciler"
	"github.com/grafana/grafana/pkg/services/featuremgmt"
	"github.com/grafana/grafana/pkg/setting"
	"github.com/grafana/grafana/pkg/storage/unified/search/builders"
)

type ServerInitializer func(context.Context, *setting.Cfg, Options, api.ServerOptions) (*Server, error)

// ModuleInitializers lets each edition construct dependencies only for enabled targets.
type ModuleInitializers struct {
	Server                    ServerInitializer
	RoutesLoader              func(*setting.Cfg, router.RoutesLoaderClients) (router.RoutesLoader, error)
	CloudRoutesLoader         func(*setting.Cfg, router.RoutesLoaderClients, tracing.Tracer, featuremgmt.FeatureToggles, prometheus.Registerer) (router.RoutesLoader, error)
	RouterAdmission           func(*setting.Cfg) (router.Admission, error)
	RouterTokenAuthentication func(*setting.Cfg) (router.TokenAuthentication, error)
	ZanzanaReconcilerState    func(*setting.Cfg, featuremgmt.FeatureToggles, tracing.Tracer) (reconciler.StateStore, error)
	SearchSupport             func(*setting.Cfg, featuremgmt.FeatureToggles, tracing.Tracer, prometheus.Registerer) (SearchSupport, error)
	DashboardStats            func(*setting.Cfg, featuremgmt.FeatureToggles, tracing.Tracer, prometheus.Registerer) (builders.DashboardStats, error)
}
