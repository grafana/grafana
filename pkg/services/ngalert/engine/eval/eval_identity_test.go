package eval

import (
	"context"
	"testing"
	"time"

	authlib "github.com/grafana/authlib/types"
	"github.com/grafana/grafana-plugin-sdk-go/backend"
	"github.com/stretchr/testify/require"

	"github.com/grafana/grafana/pkg/apimachinery/identity"
	"github.com/grafana/grafana/pkg/expr"
	"github.com/grafana/grafana/pkg/services/accesscontrol"
	"github.com/grafana/grafana/pkg/services/authn"
	"github.com/grafana/grafana/pkg/services/ngalert/models"
	"github.com/grafana/grafana/pkg/services/org"
	"github.com/grafana/grafana/pkg/services/user"
)

func TestEvaluatorPropagatesRequester(t *testing.T) {
	for name, requester := range map[string]identity.Requester{
		"scheduler": accesscontrol.BackgroundUser("scheduler", 1, org.RoleAdmin, nil),
		"preview":   &user.SignedInUser{UserID: 1, OrgID: 1, IDToken: "user-token"},
	} {
		t.Run(name, func(t *testing.T) {
			type contextKey struct{}
			ctx, cancel := context.WithCancel(context.WithValue(t.Context(), contextKey{}, "execution"))
			defer cancel()
			calls := 0
			factory := &evaluatorImpl{
				evaluationTimeout: time.Minute,
				expressionService: fakeExpressionService{
					buildHook: func(_ context.Context, req *expr.Request) (expr.DataPipeline, error) {
						require.Same(t, requester, req.User)
						return expr.DataPipeline{fakeNode{refID: "A"}}, nil
					},
					hook: func(ctx context.Context, _ time.Time, _ expr.DataPipeline) (*backend.QueryDataResponse, error) {
						calls++
						got, err := identity.GetRequester(ctx)
						require.NoError(t, err)
						require.Same(t, requester, got)
						auth, ok := authlib.AuthInfoFrom(ctx)
						require.True(t, ok)
						require.Same(t, requester, auth)
						require.Equal(t, "execution", ctx.Value(contextKey{}))
						if calls == 2 {
							require.ErrorIs(t, ctx.Err(), context.Canceled)
							return nil, ctx.Err()
						}
						return &backend.QueryDataResponse{}, nil
					},
				},
			}
			evaluator, err := factory.create(t.Context(), models.Condition{Condition: "A"}, &expr.Request{User: requester})
			require.NoError(t, err)
			_, err = evaluator.EvaluateRaw(ctx, time.Now())
			require.NoError(t, err)
			cancel()
			_, err = evaluator.EvaluateRaw(ctx, time.Now())
			require.ErrorIs(t, err, context.Canceled)
			require.Equal(t, 2, calls)
		})
	}
}

func TestEvaluatorPreservesExistingRequester(t *testing.T) {
	caller := &authn.Identity{
		ID: "1", UID: "user-1", Type: authlib.TypeUser, OrgID: 1,
		OrgRoles:    map[int64]org.RoleType{1: org.RoleViewer},
		AccessToken: "access-token", IDToken: "id-token", ExternalUID: "external-user-1",
	}
	for name, stored := range map[string]identity.Requester{
		"preview snapshot": caller.SignedInUser(),
		"no fallback":      nil,
	} {
		t.Run(name, func(t *testing.T) {
			called := false
			evaluator := conditionEvaluator{
				requester:   stored,
				evalTimeout: time.Minute,
				expressionService: fakeExpressionService{
					hook: func(ctx context.Context, _ time.Time, _ expr.DataPipeline) (*backend.QueryDataResponse, error) {
						called = true
						requester, err := identity.GetRequester(ctx)
						require.NoError(t, err)
						require.Same(t, caller, requester)
						auth, ok := authlib.AuthInfoFrom(ctx)
						require.True(t, ok)
						require.Same(t, caller, auth)
						return &backend.QueryDataResponse{}, nil
					},
				},
			}
			_, err := evaluator.EvaluateRaw(identity.WithRequester(t.Context(), caller), time.Now())
			require.NoError(t, err)
			require.True(t, called)
		})
	}
}
