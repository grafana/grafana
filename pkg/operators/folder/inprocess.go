package folder

import (
	"github.com/prometheus/client_golang/prometheus"

	"github.com/grafana/grafana/pkg/infra/nats"
	"github.com/grafana/grafana/pkg/infra/tracing"
	"github.com/grafana/grafana/pkg/operators/inprocess"
	"github.com/grafana/grafana/pkg/services/apiserver"
	"github.com/grafana/grafana/pkg/setting"
	"github.com/grafana/grafana/pkg/storage/unified/resource"
)

// InProcessService runs the folder operator inside the Grafana server when
// [folder] cascade_delete_in_process is set.
type InProcessService struct {
	*inprocess.Service
}

// ProvideInProcessService is called by Wire.
func ProvideInProcessService(
	cfg *setting.Cfg,
	restConfig apiserver.RestConfigProvider,
	unified resource.ResourceClient,
	registerer prometheus.Registerer,
	tracer tracing.Tracer,
	subscriber nats.Subscriber,
) *InProcessService {
	return &InProcessService{Service: inprocess.New(NewOperator(Server{Search: unified}), inprocess.Deps{
		Cfg:           cfg,
		Registerer:    registerer,
		Tracer:        tracer,
		Subscriber:    subscriber,
		Disabled:      !cfg.FolderCascadeDeleteInProcess,
		AwaitLoopback: restConfig.GetRestConfig,
	})}
}
