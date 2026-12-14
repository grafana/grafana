package teamlbac

import (
	"context"
	"fmt"
	"net/http"
	"testing"

	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	k8srequest "k8s.io/apiserver/pkg/endpoints/request"

	claims "github.com/grafana/authlib/types"
	iamv0 "github.com/grafana/grafana/apps/iam/pkg/apis/iam/v0alpha1"
	"github.com/grafana/grafana/pkg/apimachinery/identity"
	"github.com/grafana/grafana/pkg/infra/tracing"
	"github.com/grafana/grafana/pkg/registry/apis/iam/legacy"
	"github.com/grafana/grafana/pkg/registry/apis/iam/user"
	"github.com/grafana/grafana/pkg/storage/legacysql/dualwrite"
	"github.com/grafana/grafana/pkg/storage/unified/resource"
	"github.com/grafana/grafana/pkg/storage/unified/resourcepb"
	"github.com/grafana/grafana/pkg/storage/unified/search/builders"
)

// Exercise the actual membership backend with a caller that has no Team API
// permissions. LBAC must see the user's complete memberships through an internal
// identity, without fetching the namespace's Teams or their member rosters.
func TestRulesForSubjectRESTDoesNotListNamespaceTeams(t *testing.T) {
	for _, namespace := range []string{"org-2", "stacks-123"} {
		t.Run(namespace, func(t *testing.T) {
			tracer := tracing.NewNoopTracerService()
			store := &subjectUserTeamsStore{t: t, namespace: namespace}
			backend := user.NewLegacyUserTeamsBackend(store, tracer)
			handler := NewRulesForSubjectREST(policyGetter(map[string][]string{
				"team-a": {`foo="a"`}, "team-b": {`foo="b"`}, "42": {`legacy="yes"`},
			}), membershipSelector(backend), tracer, nil)
			responder := serveSubject(t, handler, namespace, "user-a")
			require.NoError(t, responder.err)
			require.Equal(t, http.StatusOK, responder.status)
			require.Equal(t, map[string][]string{"team-a": {`foo="a"`}, "42": {`legacy="yes"`}}, responder.obj.(*iamv0.GetTeamLBACRulesForSubjectResponse).TeamFilters)
		})
	}
}

func unifiedMembershipSelector(backend user.UserTeamsBackend) *dualwrite.Selector[MembershipBackend] {
	return dualwrite.NewSelector(subjectModeFunc(func(context.Context, schema.GroupResource) (bool, error) { return true, nil }),
		iamv0.TeamResourceInfo.GroupResource(), MembershipBackend{}, MembershipBackend{UserTeamsBackend: backend})
}

func TestRulesForSubjectRESTUnifiedMembershipsVerifyCurrentRoster(t *testing.T) {
	for _, namespace := range []string{"org-2", "stacks-123"} {
		t.Run(namespace, func(t *testing.T) {
			index := resource.NewMockResourceClient(t)
			index.On("Search", mock.Anything, mock.MatchedBy(func(req *resourcepb.ResourceSearchRequest) bool {
				return req.Options.Key.Namespace == namespace &&
					len(req.Options.Fields) == 1 && req.Options.Fields[0].Key == builders.TEAM_SEARCH_MEMBERS &&
					len(req.Options.Fields[0].Values) == 1 && req.Options.Fields[0].Values[0] == "user-a"
			})).Return(&resourcepb.ResourceSearchResponse{
				ResultFormat: resourcepb.ResourceSearchRequest_FIELD_VALUES,
				Rows: []*resourcepb.ResourceSearchRow{
					{Key: &resourcepb.ResourceKey{Name: "team-a"}},
					{Key: &resourcepb.ResourceKey{Name: "removed-membership"}},
				},
			}, nil).Once()
			getter := getterFunc(func(ctx context.Context, name string, _ *metav1.GetOptions) (runtime.Object, error) {
				if k8srequest.NamespaceValue(ctx) != namespace {
					return nil, fmt.Errorf("membership read lost its namespace")
				}
				requester, err := identity.GetRequester(ctx)
				if err != nil || !requester.IsIdentityType(claims.TypeAccessPolicy) {
					return nil, fmt.Errorf("membership read lost its internal identity")
				}
				switch name {
				case "team-a":
					return &iamv0.Team{Spec: iamv0.TeamSpec{Members: []iamv0.TeamTeamMember{{Name: "user-a"}}}}, nil
				case "removed-membership":
					return &iamv0.Team{Spec: iamv0.TeamSpec{Members: []iamv0.TeamTeamMember{{Name: "other-user"}}}}, nil
				default:
					return nil, fmt.Errorf("must not fetch unrelated Team %q", name)
				}
			})
			backend := user.NewUnifiedUserTeamsBackend(index, getter)
			handler := NewRulesForSubjectREST(policyGetter(map[string][]string{
				"team-a": {`foo="a"`}, "removed-membership": {`foo="removed"`}, "unrelated-team": {`foo="unrelated"`},
			}), unifiedMembershipSelector(backend), tracing.NewNoopTracerService(), nil)
			responder := serveSubject(t, handler, namespace, "user-a")
			require.NoError(t, responder.err)
			require.Equal(t, map[string][]string{"team-a": {`foo="a"`}}, responder.obj.(*iamv0.GetTeamLBACRulesForSubjectResponse).TeamFilters)
		})
	}
}

type subjectUserTeamsStore struct {
	legacy.LegacyIdentityStore
	t         *testing.T
	namespace string
}

func (*subjectUserTeamsStore) ListTeams(context.Context, claims.NamespaceInfo, legacy.ListTeamQuery) (*legacy.ListTeamResult, error) {
	return nil, apierrors.NewServiceUnavailable("namespace-wide Team listing is too expensive")
}

func (s *subjectUserTeamsStore) ListUserTeams(ctx context.Context, ns claims.NamespaceInfo, query legacy.ListUserTeamsQuery) (*legacy.ListUserTeamsResult, error) {
	s.t.Helper()
	require.Equal(s.t, s.namespace, ns.Value)
	require.Equal(s.t, "user-a", query.UserUID)
	requester, err := identity.GetRequester(ctx)
	require.NoError(s.t, err)
	require.True(s.t, requester.IsIdentityType(claims.TypeAccessPolicy))
	require.Equal(s.t, s.namespace, requester.GetNamespace())
	return &legacy.ListUserTeamsResult{Items: []legacy.UserTeam{{UID: "team-a", ID: 42}}}, nil
}
