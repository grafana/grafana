package provisioning

import (
	"context"
	"iter"
	"testing"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/stretchr/testify/require"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/rest"

	apisprovisioning "github.com/grafana/grafana/apps/provisioning/pkg/apis/provisioning/v0alpha1"
	"github.com/grafana/grafana/apps/provisioning/pkg/connection"
	"github.com/grafana/grafana/pkg/infra/tracing"
	"github.com/grafana/grafana/pkg/operators/runner"
	"github.com/grafana/grafana/pkg/registry/apis/provisioning/informer"
	keysapi "github.com/grafana/grafana/pkg/services/apiserver/keys"
	"github.com/grafana/grafana/pkg/setting"
)

func loopbackRuntime() *runner.Runtime {
	return &runner.Runtime{
		Cfg:        setting.NewCfg(),
		Registerer: prometheus.NewRegistry(),
		Tracer:     tracing.NewNoopTracerService(),
		Clients:    runner.NewLoopbackClients(&rest.Config{Host: "https://loopback"}),
	}
}

func TestOptionsSupplyWhatLoopbackClientsCannotBuild(t *testing.T) {
	connectionGVR := apisprovisioning.ConnectionResourceInfo.GroupVersionResource()

	t.Run("without options the connection factory needs remote clients", func(t *testing.T) {
		r, err := newProvisioningRunner(loopbackRuntime())
		require.NoError(t, err)

		_, err = r.ConnectionFactory()
		require.ErrorIs(t, err, runner.ErrNotRemote)
	})

	t.Run("the supplied connection factory is used as is", func(t *testing.T) {
		factory := connection.NewMockFactory(t)
		r, err := newProvisioningRunner(loopbackRuntime(), WithConnectionFactory(factory))
		require.NoError(t, err)

		got, err := r.ConnectionFactory()
		require.NoError(t, err)
		require.Same(t, factory, got)
	})

	t.Run("the informer re-lists through the supplied keys lister and metrics", func(t *testing.T) {
		lister := &stubKeysLister{}
		var listedFor schema.GroupVersionResource
		metrics := informer.NewControllerMetrics(prometheus.NewRegistry())
		r, err := newProvisioningRunner(loopbackRuntime(),
			WithKeysLister(func(gvr schema.GroupVersionResource) keysapi.Lister {
				listedFor = gvr
				return lister
			}),
			WithInformerMetrics(metrics),
		)
		require.NoError(t, err)

		got, err := r.ControllerInformer(connectionGVR)
		require.NoError(t, err)
		require.Equal(t, connectionGVR, listedFor)
		require.Same(t, lister, got.Keys)
		relist, freshness := metrics.Get()
		require.Same(t, relist, got.RelistMetrics)
		require.Same(t, freshness, got.FreshnessMetrics)
	})

	t.Run("supplied informer metrics are not registered again", func(t *testing.T) {
		rt := loopbackRuntime()
		metrics := informer.NewControllerMetrics(rt.Registerer)
		metrics.Get()

		r, err := newProvisioningRunner(rt, WithInformerMetrics(metrics), WithKeysLister(func(gvr schema.GroupVersionResource) keysapi.Lister {
			return keysapi.NewHTTPLister(nil, gvr)
		}))
		require.NoError(t, err)
		require.NotPanics(t, func() {
			_, err = r.ControllerInformer(connectionGVR)
		})
		require.NoError(t, err)
	})
}

type stubKeysLister struct{}

func (*stubKeysLister) ListKeys(context.Context) (int64, iter.Seq2[keysapi.Key, error]) {
	return 0, func(func(keysapi.Key, error) bool) {}
}
