package foldercontroller_test

import (
	"context"
	"testing"

	"github.com/open-feature/go-sdk/openfeature"
	"github.com/open-feature/go-sdk/openfeature/memprovider"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/stretchr/testify/require"
	clientrest "k8s.io/client-go/rest"

	"github.com/grafana/grafana/pkg/infra/tracing"
	"github.com/grafana/grafana/pkg/registry/apis/folders"
	"github.com/grafana/grafana/pkg/registry/apis/folders/foldercontroller"
	"github.com/grafana/grafana/pkg/services/apiserver"
	"github.com/grafana/grafana/pkg/services/featuremgmt"
	"github.com/grafana/grafana/pkg/setting"
)

func TestProvideService_IsDisabled(t *testing.T) {
	restConfig := apiserver.RestConfigProviderFunc(func(context.Context) (*clientrest.Config, error) {
		return &clientrest.Config{}, nil
	})

	for _, tc := range []struct {
		name               string
		asyncCascadeDelete bool
		disableControllers bool
		restConfig         apiserver.RestConfigProvider
		wantDisabled       bool
	}{
		{name: "toggle on", asyncCascadeDelete: true, restConfig: restConfig},
		{name: "toggle off", restConfig: restConfig, wantDisabled: true},
		{name: "disable_controllers", asyncCascadeDelete: true, disableControllers: true, restConfig: restConfig, wantDisabled: true},
		{name: "no apiserver", asyncCascadeDelete: true, wantDisabled: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			provider, err := featuremgmt.CreateStaticProviderWithStandardFlags(map[string]memprovider.InMemoryFlag{
				featuremgmt.FlagFolderAsyncCascadeDeleteThroughController: {
					Key:            featuremgmt.FlagFolderAsyncCascadeDeleteThroughController,
					DefaultVariant: "default",
					Variants:       map[string]any{"default": tc.asyncCascadeDelete},
				},
			})
			require.NoError(t, err)
			require.NoError(t, openfeature.SetProviderAndWait(provider))
			t.Cleanup(func() { _ = openfeature.SetProviderAndWait(openfeature.NoopProvider{}) })

			cfg := setting.NewCfg()
			cfg.DisableControllers = tc.disableControllers
			folderAPI := folders.NewAPIService(nil, nil, featuremgmt.WithFeatures(), nil, nil, nil, nil, 4, nil)
			svc := foldercontroller.ProvideService(cfg, folderAPI, tc.restConfig, nil, prometheus.NewRegistry(), tracing.NewNoopTracerService(), nil, nil, nil)

			require.Equal(t, tc.wantDisabled, svc.IsDisabled())
		})
	}
}
