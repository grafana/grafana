package datasource

import (
	"context"
	"testing"

	"github.com/open-feature/go-sdk/openfeature"
	"github.com/open-feature/go-sdk/openfeature/memprovider"
	"github.com/stretchr/testify/require"

	"github.com/grafana/grafana-plugin-sdk-go/backend"
)

func setQueryJSONTypesFlag(t *testing.T, variant any) {
	t.Helper()

	provider := memprovider.NewInMemoryProvider(map[string]memprovider.InMemoryFlag{
		queryJSONTypesFlag: {
			Key:            queryJSONTypesFlag,
			State:          memprovider.Enabled,
			DefaultVariant: "default",
			Variants:       map[string]any{"default": variant},
		},
	})
	require.NoError(t, openfeature.SetProviderAndWait(provider))
	t.Cleanup(func() { require.NoError(t, openfeature.SetProviderAndWait(openfeature.NoopProvider{})) })
}

func TestQueryDataFrameFormat(t *testing.T) {
	ctx := context.Background()

	t.Run("requests json only for plugins in the flag", func(t *testing.T) {
		setQueryJSONTypesFlag(t, map[string]any{"types": []any{"prometheus", "grafana-oracle-datasource"}})

		require.Equal(t, backend.DataFrameFormat_JSON, queryDataFrameFormat(ctx, "prometheus", "stacks-1"))
		require.Equal(t, backend.DataFrameFormat_JSON, queryDataFrameFormat(ctx, "grafana-oracle-datasource", ""))
		require.Equal(t, backend.DataFrameFormat_ARROW, queryDataFrameFormat(ctx, "loki", "stacks-1"))
	})

	t.Run("defaults to arrow when the list is empty", func(t *testing.T) {
		setQueryJSONTypesFlag(t, map[string]any{"types": []any{}})

		require.Equal(t, backend.DataFrameFormat_ARROW, queryDataFrameFormat(ctx, "prometheus", "stacks-1"))
	})

	t.Run("defaults to arrow when the flag is not defined", func(t *testing.T) {
		require.NoError(t, openfeature.SetProviderAndWait(openfeature.NoopProvider{}))

		require.Equal(t, backend.DataFrameFormat_ARROW, queryDataFrameFormat(ctx, "prometheus", "stacks-1"))
	})

	t.Run("defaults to arrow when the flag value is malformed", func(t *testing.T) {
		setQueryJSONTypesFlag(t, map[string]any{"types": "prometheus"})

		require.Equal(t, backend.DataFrameFormat_ARROW, queryDataFrameFormat(ctx, "prometheus", "stacks-1"))
	})
}
