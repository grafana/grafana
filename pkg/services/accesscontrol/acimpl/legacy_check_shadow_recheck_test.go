package acimpl

import (
	"context"
	"errors"
	"testing"
	"testing/synctest"
	"time"

	"github.com/fullstorydev/grpchan/inprocgrpc"
	"github.com/prometheus/client_golang/prometheus/testutil"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/proto"

	"github.com/grafana/grafana/pkg/services/accesscontrol"
	"github.com/grafana/grafana/pkg/services/accesscontrol/shadow"
	authzv1 "github.com/grafana/grafana/pkg/services/authz/proto/v1"
	"github.com/grafana/grafana/pkg/services/featuremgmt"
)

func TestLegacyCheckShadowRecheck(t *testing.T) {
	const shadowTimeout = 10 * time.Second
	refill := time.Second / legacyCheckShadowChecksPerSecond
	backendErr := errors.New("permission lookup failed")
	for _, tc := range []struct {
		name           string
		localAllowed   bool
		firstAllowed   bool
		recheckAllowed bool
		firstErr       error
		recheckErr     error
		limited        bool
		firstDelay     time.Duration
		firstWait      bool
		recheckWait    bool
		advance        time.Duration
		wantCalls      int
		wantOutcome    shadow.Outcome
	}{
		{name: "matching allow needs no retry", localAllowed: true, firstAllowed: true, wantCalls: 1, wantOutcome: shadow.Match},
		{name: "matching deny needs no retry", wantCalls: 1, wantOutcome: shadow.Match},
		{name: "cached denial disappears", localAllowed: true, recheckAllowed: true, wantCalls: 2, wantOutcome: legacyCheckShadowCacheRefreshed},
		{name: "cached allowance disappears", firstAllowed: true, wantCalls: 2, wantOutcome: legacyCheckShadowCacheRefreshed},
		{name: "denial persists after refresh", localAllowed: true, wantCalls: 2, wantOutcome: shadow.Mismatch},
		{name: "allowance persists after refresh", firstAllowed: true, recheckAllowed: true, wantCalls: 2, wantOutcome: shadow.Mismatch},
		{name: "no budget leaves mismatch unconfirmed", localAllowed: true, limited: true, wantCalls: 1, wantOutcome: legacyCheckShadowUnconfirmed},
		{name: "retry spends refilled admission token", localAllowed: true, recheckAllowed: true, limited: true, firstDelay: refill, advance: refill, wantCalls: 2, wantOutcome: legacyCheckShadowCacheRefreshed},
		{name: "first lookup error is not retried", localAllowed: true, firstErr: backendErr, wantCalls: 1, wantOutcome: shadow.Failed},
		{name: "retry error is not a mismatch", localAllowed: true, recheckErr: backendErr, wantCalls: 2, wantOutcome: shadow.Failed},
		{name: "expired deadline prevents retry", localAllowed: true, firstWait: true, advance: shadowTimeout, wantCalls: 1, wantOutcome: shadow.Failed},
		{name: "retry keeps original deadline", localAllowed: true, firstDelay: refill, recheckWait: true, advance: shadowTimeout, wantCalls: 2, wantOutcome: shadow.Failed},
	} {
		t.Run(tc.name, func(t *testing.T) {
			featuremgmt.WithEnabledFlags(t, featuremgmt.FlagAuthzUseLegacyCheck, featuremgmt.FlagAuthzUseLegacyCheckShadow)
			server := &checkShadowServer{}
			var options []legacyCheckShadowOption
			if tc.limited {
				options = append(options, withLegacyCheckShadowRateLimit(legacyCheckShadowChecksPerSecond, legacyCheckShadowBurst))
			}
			ac := newCheckShadowAccessControl(t, server, options...)
			logger := &permissionShadowLogger{}
			ac.legacyCheckShadow.logger = logger
			requester := checkShadowUser()
			if !tc.localAllowed {
				requester.Permissions = nil
			}

			synctest.Test(t, func(t *testing.T) {
				var requests []*authzv1.LegacyCheckRequest
				var deadlines []time.Time
				server.check = func(ctx context.Context, req *authzv1.LegacyCheckRequest) (*authzv1.LegacyCheckResponse, error) {
					requests = append(requests, proto.Clone(req).(*authzv1.LegacyCheckRequest))
					deadline, _ := inprocgrpc.ClientContext(ctx).Deadline()
					deadlines = append(deadlines, deadline)
					if !req.SkipCache {
						time.Sleep(tc.firstDelay)
						if tc.firstWait {
							<-ctx.Done()
						}
						return &authzv1.LegacyCheckResponse{Allowed: tc.firstAllowed}, tc.firstErr
					}
					if tc.recheckWait {
						<-ctx.Done()
						return nil, ctx.Err()
					}
					return &authzv1.LegacyCheckResponse{Allowed: tc.recheckAllowed}, tc.recheckErr
				}

				started := time.Now()
				allowed, err := ac.Evaluate(t.Context(), requester, accesscontrol.EvalPermission("folders:read", "folders:uid:allowed"))
				require.NoError(t, err)
				require.Equal(t, tc.localAllowed, allowed)
				synctest.Wait()
				time.Sleep(tc.advance)
				synctest.Wait()

				require.Len(t, requests, tc.wantCalls)
				require.False(t, requests[0].SkipCache)
				for _, deadline := range deadlines {
					require.Equal(t, started.Add(shadowTimeout), deadline)
				}
				if tc.wantCalls == 2 {
					want := proto.Clone(requests[0]).(*authzv1.LegacyCheckRequest)
					want.SkipCache = true
					require.True(t, proto.Equal(want, requests[1]), "want %v, got %v", want, requests[1])
				}
				for _, outcome := range []shadow.Outcome{shadow.Match, shadow.Mismatch, shadow.Failed, legacyCheckShadowCacheRefreshed, legacyCheckShadowUnconfirmed} {
					var want float64
					if outcome == tc.wantOutcome {
						want = 1
					}
					require.Equal(t, want, testutil.ToFloat64(ac.legacyCheckShadow.results.WithLabelValues(string(outcome))), outcome)
				}
				if tc.wantOutcome == legacyCheckShadowCacheRefreshed || tc.wantOutcome == legacyCheckShadowUnconfirmed {
					require.Zero(t, logger.WarnLogs.Calls)
				}
				if tc.limited {
					// The initial check and its retry consume the same budget as new work.
					_, err := ac.Evaluate(t.Context(), requester, accesscontrol.EvalPermission("folders:read"))
					require.NoError(t, err)
					synctest.Wait()
					require.Len(t, requests, tc.wantCalls)
					require.Equal(t, float64(1), testutil.ToFloat64(ac.legacyCheckShadow.skipped.WithLabelValues(string(legacyCheckShadowRateLimit))))
				}
			})
		})
	}
}
