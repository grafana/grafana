package acimpl

import (
	"context"
	"errors"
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
	legacyclient.LegacyUserPermissionsClient
	prepared int
	called   int
	allowed  bool
}

func (c *admissionCheckClient) PrepareLegacyCheck(legacyclient.LegacyCheckRequest) (func(context.Context) (bool, error), error) {
	c.prepared++
	return func(ctx context.Context) (bool, error) {
		return c.LegacyCheck(ctx, legacyclient.LegacyCheckRequest{})
	}, nil
}

func (c *admissionCheckClient) LegacyCheck(context.Context, legacyclient.LegacyCheckRequest) (bool, error) {
	c.called++
	return c.allowed, nil
}

func TestLegacyCheckShadowSampling(t *testing.T) {
	for _, tc := range []struct {
		name      string
		bucket    int
		err       error
		wantCalls int
		wantSkip  shadow.SkipReason
	}{
		{name: "first bucket selected", bucket: 0, wantCalls: 1},
		{name: "second bucket skipped", bucket: 1, wantSkip: legacyCheckShadowSampling},
		{name: "last bucket skipped", bucket: 99, wantSkip: legacyCheckShadowSampling},
		{name: "randomness failure skips comparison", err: errors.New("randomness unavailable"), wantSkip: legacyCheckShadowSamplingError},
	} {
		t.Run(tc.name, func(t *testing.T) {
			featuremgmt.WithEnabledFlags(t, featuremgmt.FlagAuthzUseLegacyCheck, featuremgmt.FlagAuthzUseLegacyCheckShadow)

			for _, allowedLocally := range []bool{false, true} {
				ac := ProvideAccessControlTest(withLegacyCheckShadowSampler(func() (int, error) { return tc.bucket, tc.err }))
				synctest.Test(t, func(t *testing.T) {
					client := &admissionCheckClient{allowed: allowedLocally}
					require.NoError(t, ac.SetLegacyCheckClient(client, types.OrgNamespaceFormatter, prometheus.NewRegistry()))
					scope := "folders:uid:denied"
					if allowedLocally {
						scope = "folders:uid:allowed"
					}

					allowed, err := ac.Evaluate(t.Context(), checkShadowUser(), accesscontrol.EvalPermission("folders:read", scope))
					require.NoError(t, err)
					require.Equal(t, allowedLocally, allowed)
					synctest.Wait()
					require.Equal(t, 2*tc.wantCalls, client.prepared)
					require.Equal(t, tc.wantCalls, client.called)
					if tc.wantSkip != "" {
						require.Equal(t, float64(1), testutil.ToFloat64(ac.legacyCheckShadow.skipped.WithLabelValues(string(tc.wantSkip))))
					} else {
						require.Zero(t, testutil.CollectAndCount(ac.legacyCheckShadow.skipped))
					}
				})
			}
		})
	}
}

func TestLegacyCheckShadowRateLimit(t *testing.T) {
	featuremgmt.WithEnabledFlags(t, featuremgmt.FlagAuthzUseLegacyCheck, featuremgmt.FlagAuthzUseLegacyCheckShadow)
	bucket := 0
	var sampleErr error
	ac := ProvideAccessControlTest(
		withLegacyCheckShadowSampler(func() (int, error) { return bucket, sampleErr }),
		withLegacyCheckShadowRateLimit(legacyCheckShadowChecksPerSecond, legacyCheckShadowBurst),
	)
	client := &admissionCheckClient{allowed: true}
	require.NoError(t, ac.SetLegacyCheckClient(client, types.OrgNamespaceFormatter, prometheus.NewRegistry()))
	withoutResolvers := ac.WithoutResolvers()

	synctest.Test(t, func(t *testing.T) {
		transactionCtx := context.WithValue(t.Context(), sqlstore.ContextSessionKey{}, &sqlstore.DBSession{})
		refill := time.Second / legacyCheckShadowChecksPerSecond

		for _, step := range []struct {
			name      string
			ctx       context.Context
			bucket    int
			err       error
			advance   time.Duration
			wantCalls int
		}{
			{name: "transaction does not spend budget", ctx: transactionCtx},
			{name: "unsampled does not spend budget", bucket: 1},
			{name: "randomness failure does not spend budget", err: errors.New("randomness unavailable")},
			{name: "initial token", wantCalls: 1},
			{name: "immediate burst skipped", wantCalls: 1},
			{name: "refilled token", advance: refill, wantCalls: 2},
			{name: "refilled token spent", wantCalls: 2},
		} {
			bucket = step.bucket
			sampleErr = step.err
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
			require.Equal(t, 2*step.wantCalls, client.prepared, step.name)
			require.Equal(t, step.wantCalls, client.called, step.name)
		}
		require.Equal(t, float64(2), testutil.ToFloat64(ac.legacyCheckShadow.skipped.WithLabelValues(string(legacyCheckShadowRateLimit))))
		require.Equal(t, float64(1), testutil.ToFloat64(ac.legacyCheckShadow.skipped.WithLabelValues(string(legacyCheckShadowSampling))))
		require.Equal(t, float64(1), testutil.ToFloat64(ac.legacyCheckShadow.skipped.WithLabelValues(string(shadow.Transaction))))
		require.Equal(t, float64(1), testutil.ToFloat64(ac.legacyCheckShadow.skipped.WithLabelValues(string(legacyCheckShadowSamplingError))))
	})
}
