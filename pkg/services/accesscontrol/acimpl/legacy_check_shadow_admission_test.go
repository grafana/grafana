package acimpl

import (
	"context"
	"testing"
	"testing/synctest"
	"time"

	"github.com/grafana/authlib/types"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/testutil"
	"github.com/stretchr/testify/require"

	"github.com/grafana/grafana/pkg/services/accesscontrol"
	"github.com/grafana/grafana/pkg/services/accesscontrol/shadow"
	"github.com/grafana/grafana/pkg/services/authz/legacyclient"
	"github.com/grafana/grafana/pkg/services/featuremgmt"
	"github.com/grafana/grafana/pkg/services/sqlstore"
)

type admissionCheckClient struct {
	prepared int
	called   int
}

func (c *admissionCheckClient) PrepareLegacyCheck(legacyclient.LegacyCheckRequest) (func(context.Context) (bool, error), error) {
	c.prepared++
	return func(ctx context.Context) (bool, error) {
		return c.LegacyCheck(ctx, legacyclient.LegacyCheckRequest{})
	}, nil
}

func (c *admissionCheckClient) LegacyCheck(context.Context, legacyclient.LegacyCheckRequest) (bool, error) {
	c.called++
	return false, nil
}

func TestLegacyCheckShadowSampling(t *testing.T) {
	for _, tc := range []struct {
		name      string
		bucket    int
		wantCalls int
	}{
		{name: "first bucket selected", bucket: 0, wantCalls: 1},
		{name: "second bucket skipped", bucket: 1},
		{name: "last bucket skipped", bucket: 99},
	} {
		t.Run(tc.name, func(t *testing.T) {
			featuremgmt.WithEnabledFlags(t, featuremgmt.FlagAuthzUseLegacyCheck, featuremgmt.FlagAuthzUseLegacyCheckShadow)

			for _, allowedLocally := range []bool{false, true} {
				ac := ProvideAccessControlTest()
				synctest.Test(t, func(t *testing.T) {
					client := &admissionCheckClient{}
					require.NoError(t, ac.SetLegacyCheckClient(client, types.OrgNamespaceFormatter, prometheus.NewRegistry()))
					ac.legacyCheckShadow.sampleBucket = func() int { return tc.bucket }
					scope := "folders:uid:denied"
					if allowedLocally {
						scope = "folders:uid:allowed"
					}

					allowed, err := ac.Evaluate(t.Context(), checkShadowUser(), accesscontrol.EvalPermission("folders:read", scope))
					require.NoError(t, err)
					require.Equal(t, allowedLocally, allowed)
					synctest.Wait()
					require.Equal(t, tc.wantCalls, client.prepared)
					require.Equal(t, tc.wantCalls, client.called)
					require.Equal(t, float64(1-tc.wantCalls), testutil.ToFloat64(ac.legacyCheckShadow.skipped.WithLabelValues(string(legacyCheckShadowSampling))))
				})
			}
		})
	}
}

func TestLegacyCheckShadowRateLimit(t *testing.T) {
	featuremgmt.WithEnabledFlags(t, featuremgmt.FlagAuthzUseLegacyCheck, featuremgmt.FlagAuthzUseLegacyCheckShadow)
	ac := ProvideAccessControlTest()
	client := &admissionCheckClient{}
	require.NoError(t, ac.SetLegacyCheckClient(client, types.OrgNamespaceFormatter, prometheus.NewRegistry()))
	withoutResolvers := ac.WithoutResolvers()

	synctest.Test(t, func(t *testing.T) {
		bucket := 0
		ac.legacyCheckShadow.sampleBucket = func() int { return bucket }
		transactionCtx := context.WithValue(t.Context(), sqlstore.ContextSessionKey{}, &sqlstore.DBSession{})
		refill := time.Second / legacyCheckShadowChecksPerSecond

		for _, step := range []struct {
			name      string
			ctx       context.Context
			bucket    int
			advance   time.Duration
			wantCalls int
		}{
			{name: "transaction does not spend budget", ctx: transactionCtx},
			{name: "unsampled does not spend budget", bucket: 1},
			{name: "initial token", wantCalls: 1},
			{name: "immediate burst skipped", wantCalls: 1},
			{name: "refilled token", advance: refill, wantCalls: 2},
			{name: "refilled token spent", wantCalls: 2},
		} {
			bucket = step.bucket
			time.Sleep(step.advance)
			ctx := step.ctx
			if ctx == nil {
				ctx = t.Context()
			}
			// WithoutResolvers must share the same budget as the original evaluator.
			allowed, err := withoutResolvers.Evaluate(ctx, checkShadowUser(), accesscontrol.EvalPermission("folders:read"))
			require.NoError(t, err, step.name)
			require.True(t, allowed, step.name)
			synctest.Wait()
			require.Equal(t, step.wantCalls, client.prepared, step.name)
			require.Equal(t, step.wantCalls, client.called, step.name)
		}
		require.Equal(t, float64(2), testutil.ToFloat64(ac.legacyCheckShadow.skipped.WithLabelValues(string(legacyCheckShadowRateLimit))))
		require.Equal(t, float64(1), testutil.ToFloat64(ac.legacyCheckShadow.skipped.WithLabelValues(string(legacyCheckShadowSampling))))
		require.Equal(t, float64(1), testutil.ToFloat64(ac.legacyCheckShadow.skipped.WithLabelValues(string(shadow.Transaction))))
	})
}
