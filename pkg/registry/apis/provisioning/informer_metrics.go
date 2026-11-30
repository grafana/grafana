package provisioning

import (
	"time"

	"github.com/prometheus/client_golang/prometheus"

	"k8s.io/apimachinery/pkg/runtime/schema"

	"github.com/grafana/grafana/pkg/registry/apis/provisioning/controller"
	informer "github.com/grafana/grafana/pkg/registry/apis/provisioning/informer"
	keysapi "github.com/grafana/grafana/pkg/services/apiserver/keys"
	"github.com/grafana/grafana/pkg/setting"
	"github.com/grafana/grafana/pkg/storage/unified/resource"
)

// InformerMetrics are shared with the provisioning operators, which run the
// same controllers outside Grafana.
type InformerMetrics struct {
	*informer.ControllerMetrics
}

func ProvideInformerMetrics(reg prometheus.Registerer) *InformerMetrics {
	return &InformerMetrics{informer.NewControllerMetrics(reg)}
}

// controllerInformer is how the in-process resource controllers configure their
// delta sources. The re-list interval is [provisioning] resync_interval.
type controllerInformer struct {
	unified resource.ResourceClient
	metrics *InformerMetrics
	resync  time.Duration
}

func newControllerInformer(cfg *setting.Cfg, unified resource.ResourceClient, metrics *InformerMetrics) controllerInformer {
	resync := cfg.ProvisioningControllerResyncInterval
	if resync <= 0 {
		resync = setting.ProvisioningControllerResyncIntervalDefault
	}
	return controllerInformer{unified: unified, metrics: metrics, resync: resync}
}

func (c controllerInformer) forResource(gvr schema.GroupVersionResource) controller.Informer {
	relist, freshness := c.metrics.Get()
	return controller.Informer{
		Keys:             keysapi.NewGRPCLister(c.unified, gvr),
		RelistMetrics:    relist,
		FreshnessMetrics: freshness,
		ResyncInterval:   c.resync,
		DrainTimeout:     30 * time.Second,
	}
}
