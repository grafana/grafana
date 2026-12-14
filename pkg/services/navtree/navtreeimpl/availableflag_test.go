package navtreeimpl

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/open-feature/go-sdk/openfeature"
	"github.com/stretchr/testify/require"

	"github.com/grafana/grafana/pkg/plugins"
)

func mustFlagExpr(t *testing.T, jsonValue string) *plugins.FlagExpr {
	t.Helper()
	var f plugins.FlagExpr
	require.NoError(t, json.Unmarshal([]byte(jsonValue), &f))
	return &f
}

func TestEvaluateAvailable(t *testing.T) {
	ctx := context.Background()

	t.Run("nil expr (field omitted) is always available", func(t *testing.T) {
		require.True(t, evaluateAvailable(ctx, openfeature.NewDefaultClient(), nil))
	})

	t.Run("static override", func(t *testing.T) {
		client := openfeature.NewDefaultClient()
		require.True(t, evaluateAvailable(ctx, client, mustFlagExpr(t, `true`)))
		require.False(t, evaluateAvailable(ctx, client, mustFlagExpr(t, `false`)))
	})

	t.Run("bare flag key resolves against a real registered flag", func(t *testing.T) {
		setupOpenFeatureFlag(t, "test.availableFlag", true)
		require.True(t, evaluateAvailable(ctx, openfeature.NewDefaultClient(), mustFlagExpr(t, `"test.availableFlag"`)))
	})

	t.Run("bare flag key fails closed when the flag can't be resolved", func(t *testing.T) {
		setupOpenFeatureFlag(t, "test.someOtherFlag", true)
		require.False(t, evaluateAvailable(ctx, openfeature.NewDefaultClient(), mustFlagExpr(t, `"test.unregisteredFlag"`)))
	})

	t.Run("explicit object form can choose to fail open instead", func(t *testing.T) {
		setupOpenFeatureFlag(t, "test.someOtherFlag", true)
		expr := mustFlagExpr(t, `{"flag": "test.unregisteredFlag", "fallback": true}`)
		require.True(t, evaluateAvailable(ctx, openfeature.NewDefaultClient(), expr))
	})

}
