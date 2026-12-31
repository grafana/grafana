package runner

import (
	"github.com/grafana/grafana-app-sdk/operator"
	"github.com/grafana/grafana-app-sdk/simple"
	"k8s.io/client-go/rest"
)

// NewSDKAppConfig builds an operator's app configuration from its authenticated
// apiserver config. Pass informer mechanisms in preference order. Kinds that
// none of them can serve fall back to the standard apiserver watch.
func NewSDKAppConfig(config rest.Config, mechanisms ...operator.InformerMechanism) simple.AppConfig {
	config.APIPath = "/apis"
	return simple.AppConfig{
		KubeConfig: config,
		InformerConfig: simple.AppInformerConfig{
			InformerSupplier: operator.NewSelectingInformerSupplier(simple.DefaultInformerSupplier, mechanisms...),
		},
	}
}
