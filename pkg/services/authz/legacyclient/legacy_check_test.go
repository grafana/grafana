package legacyclient

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/otel/trace/noop"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"

	"github.com/grafana/grafana/pkg/services/accesscontrol"
	authzextv1 "github.com/grafana/grafana/pkg/services/authz/proto/v1"
)

func TestLegacyCheckFailureDenies(t *testing.T) {
	tests := []struct {
		name        string
		response    *authzextv1.LegacyCheckResponse
		err         error
		wantAllowed bool
		wantError   bool
	}{
		{
			name:        "allowed",
			response:    &authzextv1.LegacyCheckResponse{Allowed: true},
			wantAllowed: true,
		},
		{
			name:     "denied",
			response: &authzextv1.LegacyCheckResponse{},
		},
		{
			name:      "response error overrides allowed",
			response:  &authzextv1.LegacyCheckResponse{Allowed: true, Error: "lookup failed"},
			wantError: true,
		},
		{
			name:      "transport error",
			err:       context.Canceled,
			wantError: true,
		},
		{
			name:      "missing response",
			wantError: true,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			client := &LegacyClient{
				clientV1: legacyCheckResponseClient{response: tc.response, err: tc.err},
				tracer:   noop.Tracer{},
			}

			allowed, err := client.LegacyCheck(t.Context(), LegacyCheckRequest{Evaluator: accesscontrol.EvalPermission("annotations:read")})
			if tc.wantError {
				require.Error(t, err)
			} else {
				require.NoError(t, err)
			}

			require.Equal(t, tc.wantAllowed, allowed)
		})
	}
}

func TestClient_LegacyCheckErrorCodes(t *testing.T) {
	for _, tc := range []struct {
		name     string
		response *authzextv1.LegacyCheckResponse
		rpcErr   error
		allowed  bool
		wantErr  bool
		notFound bool
	}{
		{
			name:     "allowed",
			response: &authzextv1.LegacyCheckResponse{Allowed: true},
			allowed:  true,
		},
		{
			name:     "denied",
			response: &authzextv1.LegacyCheckResponse{},
		},
		{
			name:    "transport error",
			rpcErr:  status.Error(codes.Unavailable, "offline"),
			wantErr: true,
		},
		{
			name:     "old server error text does not establish resource absence",
			response: &authzextv1.LegacyCheckResponse{Error: "annotation not found"},
			wantErr:  true,
		},
		{
			name: "resource not found",
			response: &authzextv1.LegacyCheckResponse{
				Error:     "could not resolve annotations:id:1: annotation not found",
				ErrorCode: authzextv1.LegacyCheckErrorCode_LEGACY_CHECK_ERROR_CODE_SCOPE_RESOURCE_NOT_FOUND,
			},
			wantErr:  true,
			notFound: true,
		},
		{
			name: "error code denies even without text and with allowed set",
			response: &authzextv1.LegacyCheckResponse{
				Allowed:   true,
				ErrorCode: authzextv1.LegacyCheckErrorCode_LEGACY_CHECK_ERROR_CODE_SCOPE_RESOURCE_NOT_FOUND,
			},
			wantErr:  true,
			notFound: true,
		},
		{
			name: "unknown error code denies",
			response: &authzextv1.LegacyCheckResponse{
				Allowed:   true,
				ErrorCode: authzextv1.LegacyCheckErrorCode(99),
			},
			wantErr: true,
		},
		{
			name:     "unclassified error overrides allowed",
			response: &authzextv1.LegacyCheckResponse{Allowed: true, Error: "lookup failed"},
			wantErr:  true,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			client := &LegacyClient{clientV1: legacyCheckResponseClient{response: tc.response, err: tc.rpcErr}, tracer: noop.Tracer{}}
			allowed, err := client.LegacyCheck(t.Context(), LegacyCheckRequest{Evaluator: accesscontrol.EvalPermission("annotations:read")})
			require.Equal(t, tc.allowed, allowed)
			if tc.wantErr {
				require.Error(t, err)
			} else {
				require.NoError(t, err)
			}
			if tc.notFound {
				require.ErrorIs(t, err, accesscontrol.ErrScopeResourceNotFound)
			} else {
				require.NotErrorIs(t, err, accesscontrol.ErrScopeResourceNotFound)
			}
			if tc.rpcErr != nil {
				require.ErrorIs(t, err, tc.rpcErr)
			}
		})
	}
}

type legacyCheckResponseClient struct {
	authzextv1.LegacyAuthzServiceClient
	response *authzextv1.LegacyCheckResponse
	err      error
}

func (c legacyCheckResponseClient) LegacyCheck(context.Context, *authzextv1.LegacyCheckRequest, ...grpc.CallOption) (*authzextv1.LegacyCheckResponse, error) {
	return c.response, c.err
}

func TestClient_LegacyCheckRequest(t *testing.T) {
	permission := func(action string, scopes ...string) *authzextv1.LegacyExpression {
		return &authzextv1.LegacyExpression{
			Node: &authzextv1.LegacyExpression_Permission{
				Permission: &authzextv1.LegacyPermission{Action: action, Scopes: scopes},
			},
		}
	}

	for _, tc := range []struct {
		name string
		req  LegacyCheckRequest
		want *authzextv1.LegacyCheckRequest
	}{
		{
			name: "organization action restriction",
			req:  LegacyCheckRequest{Namespace: "org-12", Subject: "user:u-1", Evaluator: accesscontrol.EvalPermission("dashboards:read"), Restriction: &LegacyActionRestriction{Actions: []string{"dashboards:read"}}},
			want: &authzextv1.LegacyCheckRequest{Namespace: "org-12", Subject: "user:u-1", Expression: permission("dashboards:read"), Restriction: &authzextv1.LegacyActionRestriction{Actions: []string{"dashboards:read"}}},
		},
		{
			name: "empty restriction survives transport",
			req:  LegacyCheckRequest{Namespace: "org-12", Subject: "user:u-1", Evaluator: accesscontrol.EvalPermission("dashboards:read"), Restriction: &LegacyActionRestriction{}},
			want: &authzextv1.LegacyCheckRequest{Namespace: "org-12", Subject: "user:u-1", Expression: permission("dashboards:read"), Restriction: &authzextv1.LegacyActionRestriction{}},
		},
		{
			name: "internal profile with concrete namespace",
			req: LegacyCheckRequest{
				Namespace: "org-12", Evaluator: accesscontrol.EvalPermission("dashboards:create"),
				InternalIdentity: &LegacyInternalIdentity{Profile: LegacyInternalIdentityService}, SkipScopeResolution: true,
			},
			want: &authzextv1.LegacyCheckRequest{
				Namespace: "org-12", Expression: permission("dashboards:create"),
				InternalIdentity: &authzextv1.LegacyInternalIdentity{Profile: "service"}, SkipScopeResolution: true,
			},
		},
		{
			name: "access policy carries token grants separately from the checked permission",
			req: LegacyCheckRequest{
				Namespace: "org-12", Evaluator: accesscontrol.EvalPermission("plugins.app:access", "plugins:id:grafana-ml-app"),
				InternalIdentity: &LegacyInternalIdentity{AccessPolicy: &LegacyAccessPolicyIdentity{
					UID: "policy-1", TokenPermissions: []string{"fixed:plugins:app:reader"},
					AllowedActions: []string{"plugins.app:access"},
				}},
			},
			want: &authzextv1.LegacyCheckRequest{
				Namespace: "org-12", Expression: permission("plugins.app:access", "plugins:id:grafana-ml-app"),
				InternalIdentity: &authzextv1.LegacyInternalIdentity{AccessPolicy: &authzextv1.LegacyAccessPolicyIdentity{
					Uid: "policy-1", TokenPermissions: []string{"fixed:plugins:app:reader"},
					AllowedActions: []string{"plugins.app:access"},
				}},
			},
		},
		{
			name: "empty internal profile remains present for server validation",
			req: LegacyCheckRequest{
				Namespace: "org-12", Evaluator: accesscontrol.EvalPermission("dashboards:create"),
				InternalIdentity: &LegacyInternalIdentity{},
			},
			want: &authzextv1.LegacyCheckRequest{
				Namespace: "org-12", Expression: permission("dashboards:create"),
				InternalIdentity: &authzextv1.LegacyInternalIdentity{},
			},
		},
		{
			name: "nested expression and request options",
			req: LegacyCheckRequest{
				Namespace: "stacks-123", Subject: "user:checked-user",
				SkipCache: true, SkipScopeResolution: true,
				Evaluator: accesscontrol.EvalAll(
					accesscontrol.EvalPermission("dashboards:read", "dashboards:uid:one", "dashboards:uid:two"),
					accesscontrol.EvalAny(
						accesscontrol.EvalPermission("users:create"),
						accesscontrol.EvalPermission("users:write", ""),
					),
				),
			},
			want: &authzextv1.LegacyCheckRequest{
				Namespace: "stacks-123", Subject: "user:checked-user",
				SkipCache: true, SkipScopeResolution: true,
				Expression: &authzextv1.LegacyExpression{
					Node: &authzextv1.LegacyExpression_All{All: &authzextv1.LegacyExpressionList{
						Expressions: []*authzextv1.LegacyExpression{
							permission("dashboards:read", "dashboards:uid:one", "dashboards:uid:two"),
							{Node: &authzextv1.LegacyExpression_Any{Any: &authzextv1.LegacyExpressionList{
								Expressions: []*authzextv1.LegacyExpression{permission("users:create"), permission("users:write", "")},
							}}},
						},
					}},
				},
			},
		},
		{
			name: "empty action is sent as a never-true any",
			req:  LegacyCheckRequest{Namespace: "org-12", Subject: "user:u-1", Evaluator: accesscontrol.EvalPermission("")},
			want: &authzextv1.LegacyCheckRequest{
				Namespace: "org-12", Subject: "user:u-1",
				Expression: &authzextv1.LegacyExpression{Node: &authzextv1.LegacyExpression_Any{Any: &authzextv1.LegacyExpressionList{}}},
			},
		},
		{
			name: "global evaluation preserves requester org",
			req: LegacyCheckRequest{
				Namespace: "default", Subject: "user:checked-user", Evaluator: accesscontrol.EvalPermission("users:read"),
				RequesterOrgID: proto.Int64(accesscontrol.GlobalOrgID),
			},
			want: &authzextv1.LegacyCheckRequest{
				Namespace: "default", Subject: "user:checked-user", Expression: permission("users:read"),
				RequesterOrgId: proto.Int64(accesscontrol.GlobalOrgID),
			},
		},
		{
			name: "NoOrgID remains distinct from organization evaluation",
			req: LegacyCheckRequest{
				Namespace: "stacks-123", Subject: "user:checked-user", Evaluator: accesscontrol.EvalPermission("users:read"),
				RequesterOrgID: proto.Int64(accesscontrol.NoOrgID),
			},
			want: &authzextv1.LegacyCheckRequest{
				Namespace: "stacks-123", Subject: "user:checked-user", Expression: permission("users:read"),
				RequesterOrgId: proto.Int64(accesscontrol.NoOrgID),
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server := &legacyCheckServer{}
			var client LegacyAccessClient = newLegacyTransportClient(t, server)

			allowed, err := client.LegacyCheck(t.Context(), tc.req)

			require.NoError(t, err)
			require.True(t, allowed)
			require.True(t, proto.Equal(tc.want, server.request), "want %v, got %v", tc.want, server.request)
		})
	}
}

func TestClient_LegacyCheckRejectsInvalidEvaluator(t *testing.T) {
	for _, tc := range []struct {
		name      string
		evaluator accesscontrol.Evaluator
		wantErr   string
	}{
		{name: "missing evaluator", wantErr: "legacy evaluator is required"},
		{name: "empty action with scopes", evaluator: accesscontrol.EvalPermission("", "dashboards:uid:missing"), wantErr: "legacy permission with scopes requires an action"},
		{name: "custom evaluator", evaluator: unsupportedLegacyCheckEvaluator{}, wantErr: "unsupported legacy evaluator type"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server := &legacyCheckServer{}
			client := newLegacyTransportClient(t, server)

			allowed, err := client.LegacyCheck(t.Context(), LegacyCheckRequest{Evaluator: tc.evaluator})

			require.False(t, allowed)
			require.ErrorContains(t, err, tc.wantErr)
			require.Nil(t, server.request)
		})
	}
}

func TestClient_LegacyCheckRequesterOrgID(t *testing.T) {
	for _, tc := range []struct {
		name      string
		namespace string
		orgID     *int64
	}{
		{name: "organization", namespace: "org-12", orgID: proto.Int64(12)},
		{name: "cloud organization", namespace: "stacks-123", orgID: proto.Int64(1)},
		{name: "global", namespace: "org-12", orgID: proto.Int64(accesscontrol.GlobalOrgID)},
		{name: "no membership", namespace: "org-12", orgID: proto.Int64(accesscontrol.NoOrgID)},
		{name: "missing org forwarded for server validation", namespace: "org-12"},
		{name: "invalid org forwarded for server validation", namespace: "org-12", orgID: proto.Int64(accesscontrol.NoOrgID - 1)},
		{name: "mismatched org forwarded for server validation", namespace: "org-13", orgID: proto.Int64(12)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server := &legacyCheckServer{}
			client := newLegacyTransportClient(t, server)
			request := LegacyCheckRequest{
				Namespace: tc.namespace, Subject: "user:checked-user",
				RequesterOrgID: tc.orgID,
				Evaluator:      accesscontrol.EvalPermission("users:read"),
			}

			allowed, err := client.LegacyCheck(t.Context(), request)

			require.NoError(t, err)
			require.True(t, allowed)
			expression, err := accesscontrol.ToLegacyExpression(request.Evaluator)
			require.NoError(t, err)
			want := &authzextv1.LegacyCheckRequest{
				Namespace: tc.namespace, Subject: request.Subject, Expression: expression,
				RequesterOrgId: tc.orgID,
			}
			require.True(t, proto.Equal(want, server.request), "want %v, got %v", want, server.request)
		})
	}
}

func TestClient_LegacyCheckRequiresConfiguredClient(t *testing.T) {
	client := &LegacyClient{tracer: noop.Tracer{}}
	allowed, err := client.LegacyCheck(t.Context(), LegacyCheckRequest{Evaluator: accesscontrol.EvalPermission("users:read")})

	require.False(t, allowed)
	require.EqualError(t, err, "legacy check client is not configured")
}

type legacyCheckServer struct {
	authzextv1.UnimplementedLegacyAuthzServiceServer
	request *authzextv1.LegacyCheckRequest
}

func (s *legacyCheckServer) LegacyCheck(_ context.Context, req *authzextv1.LegacyCheckRequest) (*authzextv1.LegacyCheckResponse, error) {
	s.request = req
	return &authzextv1.LegacyCheckResponse{Allowed: true}, nil
}

type unsupportedLegacyCheckEvaluator struct {
	accesscontrol.Evaluator
}

func TestPrepareLegacyCheckSnapshotsCallerData(t *testing.T) {
	server := &legacyCheckServer{}
	client := newLegacyTransportClient(t, server)
	orgID := int64(12)
	scopes := []string{"folders:uid:allowed"}
	children := []accesscontrol.Evaluator{accesscontrol.EvalPermission("folders:read", scopes...)}
	req := LegacyCheckRequest{
		Namespace:      "org-12",
		Subject:        "user:checked-user",
		RequesterOrgID: &orgID,
		Evaluator:      accesscontrol.EvalAll(children...),
		Restriction:    &LegacyActionRestriction{Actions: []string{"folders:read"}},
		TeamIDs:        []int64{42},
	}

	call, err := client.PrepareLegacyCheck(req)
	require.NoError(t, err)
	require.Nil(t, server.request, "preparation must not issue a request")

	scopes[0] = "changed"
	children[0] = accesscontrol.EvalPermission("changed")
	req.TeamIDs[0] = 99
	req.Restriction.Actions[0] = "changed"
	orgID = 99

	allowed, err := call(t.Context())
	require.NoError(t, err)
	require.True(t, allowed)

	expression, err := accesscontrol.ToLegacyExpression(accesscontrol.EvalAll(
		accesscontrol.EvalPermission("folders:read", "folders:uid:allowed"),
	))
	require.NoError(t, err)
	want := &authzextv1.LegacyCheckRequest{
		Namespace:      "org-12",
		Subject:        "user:checked-user",
		RequesterOrgId: proto.Int64(12),
		Expression:     expression,
		Restriction:    &authzextv1.LegacyActionRestriction{Actions: []string{"folders:read"}},
		TeamIds:        &authzextv1.LegacyTeamIDs{Ids: []int64{42}},
	}
	require.True(t, proto.Equal(want, server.request), "want %v, got %v", want, server.request)
}

func TestLegacyCheckTeamIDsPresence(t *testing.T) {
	for _, tc := range []struct {
		name string
		ids  []int64
		want *authzextv1.LegacyTeamIDs
	}{
		{name: "unavailable"},
		{name: "empty", ids: []int64{}, want: &authzextv1.LegacyTeamIDs{}},
		{name: "populated", ids: []int64{42}, want: &authzextv1.LegacyTeamIDs{Ids: []int64{42}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server := &legacyCheckServer{}
			client := newLegacyTransportClient(t, server)
			allowed, err := client.LegacyCheck(t.Context(), LegacyCheckRequest{
				Namespace: "org-12", Subject: "user:checked-user", TeamIDs: tc.ids,
				Evaluator: accesscontrol.EvalPermission("dashboards:read"),
			})
			require.NoError(t, err)
			require.True(t, allowed)

			data, err := proto.Marshal(server.request)
			require.NoError(t, err)
			var decoded authzextv1.LegacyCheckRequest
			require.NoError(t, proto.Unmarshal(data, &decoded))
			require.True(t, proto.Equal(tc.want, decoded.TeamIds), "want %v, got %v", tc.want, decoded.TeamIds)
		})
	}
}

func TestPrepareLegacyCheckSnapshotsBackgroundPermissions(t *testing.T) {
	server := &legacyCheckServer{}
	client := newLegacyTransportClient(t, server)
	background := &LegacyBackgroundIdentity{
		Name:        "provisioner",
		OrgRole:     "Admin",
		Permissions: map[string][]string{"folders:read": {"folders:uid:allowed"}},
	}

	call, err := client.PrepareLegacyCheck(LegacyCheckRequest{
		Namespace:        "org-12",
		InternalIdentity: &LegacyInternalIdentity{Background: background},
		Evaluator:        accesscontrol.EvalPermission("folders:read"),
	})
	require.NoError(t, err)

	background.Name = "changed"
	background.Permissions["folders:read"][0] = "changed"
	background.Permissions["users:delete"] = []string{"*"}

	allowed, err := call(t.Context())
	require.NoError(t, err)
	require.True(t, allowed)

	want := &authzextv1.LegacyBackgroundIdentity{
		Name:    "provisioner",
		OrgRole: "Admin",
		Permissions: map[string]*authzextv1.LegacyPermissionScopes{
			"folders:read": {Scopes: []string{"folders:uid:allowed"}},
		},
	}
	require.True(t, proto.Equal(want, server.request.GetInternalIdentity().GetBackground()))
}

func TestPrepareLegacyCheckSnapshotsAccessPolicyGrants(t *testing.T) {
	server := &legacyCheckServer{}
	client := newLegacyTransportClient(t, server)
	policy := &LegacyAccessPolicyIdentity{
		UID:              "policy-1",
		TokenPermissions: []string{"folders:read"},
		AllowedActions:   []string{"folders:read"},
	}
	call, err := client.PrepareLegacyCheck(LegacyCheckRequest{
		Namespace:        "org-12",
		InternalIdentity: &LegacyInternalIdentity{AccessPolicy: policy},
		Evaluator:        accesscontrol.EvalPermission("folders:read"),
	})
	require.NoError(t, err)

	policy.UID = "policy-2"
	policy.TokenPermissions[0] = "folders:write"
	policy.AllowedActions[0] = "folders:write"

	_, err = call(t.Context())
	require.NoError(t, err)
	want := &authzextv1.LegacyAccessPolicyIdentity{
		Uid: "policy-1", TokenPermissions: []string{"folders:read"}, AllowedActions: []string{"folders:read"},
	}
	require.True(t, proto.Equal(want, server.request.GetInternalIdentity().GetAccessPolicy()))
}
