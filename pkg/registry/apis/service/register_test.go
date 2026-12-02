package service

import (
	"testing"

	"github.com/stretchr/testify/require"

	appsdkapiserver "github.com/grafana/grafana/pkg/apiserver/appsdk"
	"github.com/grafana/grafana/pkg/services/apiserver/builder"
	"github.com/grafana/grafana/pkg/services/featuremgmt"
	"github.com/grafana/grafana/pkg/setting"
)

type recordingRegistrar struct {
	registered []builder.APIGroupBuilder
}

func (r *recordingRegistrar) RegisterAPI(b builder.APIGroupBuilder) {
	r.registered = append(r.registered, b)
}

func (r *recordingRegistrar) RegisterAppInstaller(appsdkapiserver.AppInstaller) {}

func TestRegisterAPIService(t *testing.T) {
	tests := []struct {
		name       string
		aggregator bool
		features   featuremgmt.FeatureToggles
		registered bool
	}{
		{name: "aggregator disabled", features: featuremgmt.WithFeatures()},
		{name: "aggregator enabled", aggregator: true, features: featuremgmt.WithFeatures(), registered: true},
		{
			name:       "aggregator enabled but the router middleware replaces it",
			aggregator: true,
			features:   featuremgmt.WithFeatures(featuremgmt.FlagGrafanaUseRouterMiddleware),
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg := setting.NewCfg()
			cfg.EnableKubernetesAggregator = tt.aggregator
			registrar := &recordingRegistrar{}

			b := RegisterAPIService(cfg, tt.features, registrar, nil)

			if tt.registered {
				require.NotNil(t, b)
				require.Len(t, registrar.registered, 1)
			} else {
				require.Nil(t, b)
				require.Empty(t, registrar.registered)
			}
		})
	}
}
