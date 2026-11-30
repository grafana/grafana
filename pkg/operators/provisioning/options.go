package provisioning

import (
	"k8s.io/apimachinery/pkg/runtime/schema"

	"github.com/grafana/grafana/apps/provisioning/pkg/connection"
	"github.com/grafana/grafana/pkg/registry/apis/provisioning/informer"
	keysapi "github.com/grafana/grafana/pkg/services/apiserver/keys"
)

// Option hands a provisioning operator a service its host already runs, in
// place of the one the operator would build from its [operator] config. The
// standalone operators take none; the Grafana server passes the services it
// shares with the provisioning API, which the loopback clients cannot build.
type Option func(*ProvisioningRunner)

// WithConnectionFactory supplies the connection factory, so the operator does
// not dial the secrets service over gRPC to decrypt connection secrets.
func WithConnectionFactory(factory connection.Factory) Option {
	return func(r *ProvisioningRunner) { r.connectionFactory = factory }
}

// WithKeysLister supplies the informer re-list source of each kind, such as a
// lister reading unified storage directly instead of the provisioning API.
func WithKeysLister(keys func(gvr schema.GroupVersionResource) keysapi.Lister) Option {
	return func(r *ProvisioningRunner) { r.keysLister = keys }
}

// WithInformerMetrics supplies the informer metrics, which register once per
// registerer: a host whose registerer already carries them must share them.
func WithInformerMetrics(metrics *informer.ControllerMetrics) Option {
	return func(r *ProvisioningRunner) { r.informerMetrics = metrics }
}
