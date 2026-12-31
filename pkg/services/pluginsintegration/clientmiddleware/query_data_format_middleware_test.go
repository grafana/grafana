package clientmiddleware

import (
	"context"
	"testing"

	"github.com/grafana/grafana-plugin-sdk-go/backend"
	"github.com/grafana/grafana-plugin-sdk-go/backend/handlertest"
	"github.com/open-feature/go-sdk/openfeature"
	"github.com/open-feature/go-sdk/openfeature/memprovider"
	"github.com/stretchr/testify/require"

	"github.com/grafana/grafana/pkg/plugins/backendplugin/grpcplugin"
	"github.com/grafana/grafana/pkg/services/featuremgmt"
)

func TestQueryDataFormatMiddleware(t *testing.T) {
	tests := []struct {
		name         string
		toggle       bool
		arrowPlugins []string
		pluginID     string
		wantFormat   grpcplugin.QueryDataFormat
	}{
		{
			name:       "toggle on requests JSON",
			toggle:     true,
			pluginID:   "prometheus",
			wantFormat: grpcplugin.QueryDataFormatJSON,
		},
		{
			name:       "toggle off requests Arrow",
			toggle:     false,
			pluginID:   "prometheus",
			wantFormat: grpcplugin.QueryDataFormatArrow,
		},
		{
			name:         "listed plugin requests Arrow with the toggle on",
			toggle:       true,
			arrowPlugins: []string{"loki", "tempo"},
			pluginID:     "loki",
			wantFormat:   grpcplugin.QueryDataFormatArrow,
		},
		{
			name:         "unlisted plugin requests JSON with the toggle on",
			toggle:       true,
			arrowPlugins: []string{"loki", "tempo"},
			pluginID:     "prometheus",
			wantFormat:   grpcplugin.QueryDataFormatJSON,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if tc.toggle {
				featuremgmt.WithEnabledFlags(t, featuremgmt.FlagDatasourcesJsonQueryDataFormat)
			} else {
				featuremgmt.WithDisabledFlags(t, featuremgmt.FlagDatasourcesJsonQueryDataFormat)
			}

			cdt := handlertest.NewHandlerMiddlewareTest(t,
				handlertest.WithMiddlewares(NewQueryDataFormatMiddleware(tc.arrowPlugins)),
			)
			req := &backend.QueryDataRequest{
				PluginContext: backend.PluginContext{PluginID: tc.pluginID},
			}
			_, err := cdt.MiddlewareHandler.QueryData(t.Context(), req)
			require.NoError(t, err)

			format, ok := grpcplugin.QueryDataFormatFromContext(cdt.QueryDataCtx)
			require.True(t, ok)
			require.Equal(t, tc.wantFormat, format)
		})
	}

	t.Run("toggle is evaluated per plugin and namespace", func(t *testing.T) {
		evaluator := func(_ memprovider.InMemoryFlag, flatCtx openfeature.FlattenedContext) (any, openfeature.ProviderResolutionDetail) {
			on := flatCtx["pluginId"] == "prometheus" && flatCtx["namespace"] == "stacks-1" && flatCtx[openfeature.TargetingKey] == "stacks-1"
			return on, openfeature.ProviderResolutionDetail{Reason: openfeature.TargetingMatchReason}
		}
		provider := memprovider.NewInMemoryProvider(map[string]memprovider.InMemoryFlag{
			featuremgmt.FlagDatasourcesJsonQueryDataFormat: {
				Key:              featuremgmt.FlagDatasourcesJsonQueryDataFormat,
				State:            memprovider.Enabled,
				DefaultVariant:   "off",
				Variants:         map[string]any{"off": false},
				ContextEvaluator: &evaluator,
			},
		})
		require.NoError(t, openfeature.SetProviderAndWait(provider))
		t.Cleanup(func() { require.NoError(t, openfeature.SetProviderAndWait(openfeature.NoopProvider{})) })

		hostCtx := openfeature.ContextWithEvaluationContext(t.Context(), openfeature.NewEvaluationContext("stacks-1", map[string]any{"namespace": "stacks-1"}))

		cases := []struct {
			name       string
			ctx        context.Context
			pluginCtx  backend.PluginContext
			wantFormat grpcplugin.QueryDataFormat
		}{
			{
				name:       "targeted plugin and namespace request JSON",
				ctx:        t.Context(),
				pluginCtx:  backend.PluginContext{PluginID: "prometheus", Namespace: "stacks-1"},
				wantFormat: grpcplugin.QueryDataFormatJSON,
			},
			{
				name:       "other plugin requests Arrow",
				ctx:        t.Context(),
				pluginCtx:  backend.PluginContext{PluginID: "loki", Namespace: "stacks-1"},
				wantFormat: grpcplugin.QueryDataFormatArrow,
			},
			{
				name:       "other namespace requests Arrow",
				ctx:        t.Context(),
				pluginCtx:  backend.PluginContext{PluginID: "prometheus", Namespace: "stacks-2"},
				wantFormat: grpcplugin.QueryDataFormatArrow,
			},
			{
				name:       "namespace from the host context applies when the plugin context has none",
				ctx:        hostCtx,
				pluginCtx:  backend.PluginContext{PluginID: "prometheus"},
				wantFormat: grpcplugin.QueryDataFormatJSON,
			},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				cdt := handlertest.NewHandlerMiddlewareTest(t,
					handlertest.WithMiddlewares(NewQueryDataFormatMiddleware(nil)),
				)
				_, err := cdt.MiddlewareHandler.QueryData(tc.ctx, &backend.QueryDataRequest{PluginContext: tc.pluginCtx})
				require.NoError(t, err)

				format, ok := grpcplugin.QueryDataFormatFromContext(cdt.QueryDataCtx)
				require.True(t, ok)
				require.Equal(t, tc.wantFormat, format)
			})
		}
	})

	t.Run("chunked requests pass through untouched", func(t *testing.T) {
		featuremgmt.WithDisabledFlags(t, featuremgmt.FlagDatasourcesJsonQueryDataFormat)
		cdt := handlertest.NewHandlerMiddlewareTest(t,
			handlertest.WithMiddlewares(NewQueryDataFormatMiddleware([]string{"prometheus"})),
		)
		req := &backend.QueryChunkedDataRequest{
			PluginContext: backend.PluginContext{PluginID: "prometheus"},
			Format:        backend.DataFrameFormat_JSON,
		}
		err := cdt.MiddlewareHandler.QueryChunkedData(t.Context(), req, nopChunkedWriter{})
		require.NoError(t, err)

		_, ok := grpcplugin.QueryDataFormatFromContext(cdt.QueryChunkedDataCtx)
		require.False(t, ok)
		require.Equal(t, backend.DataFrameFormat_JSON, cdt.QueryChunkedDataReq.Format)
	})
}
