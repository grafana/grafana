package teamlbac

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/testutil"
	dto "github.com/prometheus/client_model/go"
	"github.com/stretchr/testify/require"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	k8srequest "k8s.io/apiserver/pkg/endpoints/request"
	"k8s.io/apiserver/pkg/registry/rest"
	"k8s.io/utils/ptr"

	claims "github.com/grafana/authlib/types"
	iamv0 "github.com/grafana/grafana/apps/iam/pkg/apis/iam/v0alpha1"
	"github.com/grafana/grafana/pkg/apimachinery/identity"
	grafanarest "github.com/grafana/grafana/pkg/apiserver/rest"
	"github.com/grafana/grafana/pkg/infra/tracing"
	"github.com/grafana/grafana/pkg/registry/apis/iam/common"
	"github.com/grafana/grafana/pkg/registry/apis/iam/user"
	"github.com/grafana/grafana/pkg/setting"
	"github.com/grafana/grafana/pkg/storage/legacysql/dualwrite"
)

type getterFunc func(context.Context, string, *metav1.GetOptions) (runtime.Object, error)

func (f getterFunc) Get(ctx context.Context, name string, options *metav1.GetOptions) (runtime.Object, error) {
	return f(ctx, name, options)
}

type membershipsFunc func(context.Context, user.UserTeamsQuery) (*user.UserTeamsPage, error)

func (f membershipsFunc) ListUserTeams(ctx context.Context, query user.UserTeamsQuery) (*user.UserTeamsPage, error) {
	return f(ctx, query)
}

func membershipSelector(backend user.UserTeamsBackend) *dualwrite.Selector[MembershipBackend] {
	return dualwrite.NewSelector(dualwrite.ProvideTestService(), iamv0.TeamResourceInfo.GroupResource(),
		MembershipBackend{UserTeamsBackend: backend, AllowNumericTeamKeys: true}, MembershipBackend{UserTeamsBackend: backend})
}

type testResponder struct {
	status int
	obj    runtime.Object
	err    error
}

func (r *testResponder) Object(status int, obj runtime.Object) { r.status, r.obj = status, obj }
func (r *testResponder) Error(err error)                       { r.err = err }

func serveSubject(t *testing.T, handler *RulesForSubjectREST, namespace, userUID string) *testResponder {
	t.Helper()
	responder := &testResponder{}
	h, err := handler.Connect(t.Context(), "prometheus.datasource-a", nil, responder)
	require.NoError(t, err)
	ctx := identity.WithRequester(t.Context(), &identity.StaticRequester{Namespace: namespace})
	ctx = k8srequest.WithRequestInfo(ctx, &k8srequest.RequestInfo{Parts: subjectRequestParts("user", userUID)})
	h.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/", nil).WithContext(ctx))
	return responder
}

func policyGetter(filters map[string][]string) getterFunc {
	return func(context.Context, string, *metav1.GetOptions) (runtime.Object, error) {
		return &iamv0.TeamLBACRule{Spec: iamv0.TeamLBACRuleSpec{TeamFilters: filters}}, nil
	}
}

func TestRulesForSubjectRESTGetRulesForUser(t *testing.T) {
	filters := map[string][]string{
		"team-a": {`foo="a"`}, "team-b": {`foo="b"`}, "42": {`legacy="yes"`}, "0042": {`legacy="zeros"`},
	}
	getPolicy := policyGetter(filters)
	getter := getterFunc(func(ctx context.Context, name string, opts *metav1.GetOptions) (runtime.Object, error) {
		require.Equal(t, "prometheus.datasource-a", name)
		require.Equal(t, "org-1", k8srequest.NamespaceValue(ctx))
		requester, err := identity.GetRequester(ctx)
		require.NoError(t, err)
		require.True(t, requester.IsIdentityType(claims.TypeAccessPolicy))
		require.Equal(t, "org-1", requester.GetNamespace())
		return getPolicy(ctx, name, opts)
	})
	backend := membershipsFunc(func(ctx context.Context, query user.UserTeamsQuery) (*user.UserTeamsPage, error) {
		require.Equal(t, user.UserTeamsQuery{Namespace: "org-1", UserUID: "user-a", Limit: common.MaxListLimit}, query)
		requester, err := identity.GetRequester(ctx)
		require.NoError(t, err)
		require.True(t, requester.IsIdentityType(claims.TypeAccessPolicy))
		return &user.UserTeamsPage{Items: []iamv0.GetUserTeamsUserTeam{
			{Team: "team-a"}, {Team: "unrelated-team"}, {Team: "team-old", TeamInternalId: ptr.To(int64(42))},
		}}, nil
	})
	handler := NewRulesForSubjectREST(getter, membershipSelector(backend), tracing.NewNoopTracerService(), nil)
	responder := serveSubject(t, handler, "org-1", "user-a")
	require.NoError(t, responder.err)
	require.Equal(t, http.StatusOK, responder.status)
	response := responder.obj.(*iamv0.GetTeamLBACRulesForSubjectResponse)
	require.Equal(t, map[string][]string{
		"team-a": {`foo="a"`}, "42": {`legacy="yes"`}, "0042": {`legacy="zeros"`},
	}, response.TeamFilters)
	response.TeamFilters["team-a"][0] = "changed"
	require.Equal(t, `foo="a"`, filters["team-a"][0], "returned filters must not alias stored rules")
}

func TestRulesForSubjectRESTLargePolicy(t *testing.T) {
	const teamCount = 1873
	for _, numeric := range []bool{false, true} {
		filters := make(map[string][]string, teamCount)
		for id := 1; id <= teamCount; id++ {
			key := fmt.Sprintf("team-%d", id)
			if numeric {
				key = fmt.Sprint(id)
			}
			filters[key] = []string{`foo="bar"`}
		}
		for _, member := range []bool{false, true} {
			t.Run(fmt.Sprintf("numeric=%t/member=%t", numeric, member), func(t *testing.T) {
				calls := 0
				team := iamv0.GetUserTeamsUserTeam{User: "user-a", Team: fmt.Sprintf("team-%d", teamCount), TeamInternalId: ptr.To(int64(teamCount))}
				backend := membershipsFunc(func(_ context.Context, query user.UserTeamsQuery) (*user.UserTeamsPage, error) {
					calls++
					require.Equal(t, "user-a", query.UserUID)
					page := &user.UserTeamsPage{}
					if member {
						page.Items = []iamv0.GetUserTeamsUserTeam{team}
					}
					return page, nil
				})
				handler := NewRulesForSubjectREST(policyGetter(filters), membershipSelector(backend), tracing.NewNoopTracerService(), nil)
				responder := serveSubject(t, handler, "org-1", "user-a")
				require.NoError(t, responder.err)
				require.Equal(t, 1, calls, "a one-page membership result needs only one lookup regardless of policy size")
				want := map[string][]string{}
				if member {
					key := team.Team
					if numeric {
						key = fmt.Sprint(teamCount)
					}
					want[key] = []string{`foo="bar"`}
				}
				require.Equal(t, want, responder.obj.(*iamv0.GetTeamLBACRulesForSubjectResponse).TeamFilters)
			})
		}
	}
}

func TestRulesForSubjectRESTPaginatesMemberships(t *testing.T) {
	for _, namespace := range []string{"org-1", "stacks-27821"} {
		t.Run(namespace, func(t *testing.T) {
			filters := map[string][]string{"team-a": {`a="1"`}, "team-b": {`b="2"`}, "42": {`legacy="yes"`}}
			calls := 0
			backend := membershipsFunc(func(ctx context.Context, query user.UserTeamsQuery) (*user.UserTeamsPage, error) {
				require.Equal(t, namespace, k8srequest.NamespaceValue(ctx))
				require.Equal(t, namespace, query.Namespace)
				require.Equal(t, "user-a", query.UserUID)
				require.Equal(t, int64(common.MaxListLimit), query.Limit)
				calls++
				switch calls {
				case 1:
					require.Empty(t, query.After)
					return &user.UserTeamsPage{Next: []string{"team-a"}, Items: []iamv0.GetUserTeamsUserTeam{{User: "user-a", Team: "team-a"}}}, nil
				case 2:
					require.Equal(t, []string{"team-a"}, query.After)
					// Verification can remove every membership in a page while
					// its cursor still points to more memberships.
					return &user.UserTeamsPage{Next: []string{"team-deleted"}}, nil
				case 3:
					require.Equal(t, []string{"team-deleted"}, query.After)
					return &user.UserTeamsPage{Items: []iamv0.GetUserTeamsUserTeam{{User: "user-a", Team: "team-b", TeamInternalId: ptr.To(int64(42))}}}, nil
				default:
					t.Fatal("unexpected extra page")
					return nil, nil
				}
			})
			handler := NewRulesForSubjectREST(policyGetter(filters), membershipSelector(backend), tracing.NewNoopTracerService(), prometheus.NewRegistry())
			responder := serveSubject(t, handler, namespace, "user-a")
			require.NoError(t, responder.err)
			require.Equal(t, filters, responder.obj.(*iamv0.GetTeamLBACRulesForSubjectResponse).TeamFilters)
			require.Equal(t, 3, calls)
			metric := &dto.Metric{}
			require.NoError(t, handler.metrics.teamEvaluationDurationSeconds.WithLabelValues("prometheus").(prometheus.Metric).Write(metric))
			require.Equal(t, uint64(1), metric.GetHistogram().GetSampleCount(), "time the whole evaluation, not each page")
		})
	}
}

func TestRulesForSubjectRESTMembershipErrorsReturnNoPartialPolicy(t *testing.T) {
	wantErr := apierrors.NewServiceUnavailable("membership lookup failed")
	for _, tt := range []struct {
		name string
		page *user.UserTeamsPage
		err  error
		want string
	}{
		{name: "later page error", err: wantErr, want: "membership lookup failed"},
		{name: "nil page", want: "nil user membership page"},
		{name: "repeated cursor", page: &user.UserTeamsPage{Next: []string{"next"}}, want: "repeated continue token"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			calls := 0
			backend := membershipsFunc(func(context.Context, user.UserTeamsQuery) (*user.UserTeamsPage, error) {
				calls++
				if calls == 1 {
					return &user.UserTeamsPage{Next: []string{"next"}, Items: []iamv0.GetUserTeamsUserTeam{{User: "user-a", Team: "team-a"}}}, nil
				}
				return tt.page, tt.err
			})
			handler := NewRulesForSubjectREST(policyGetter(map[string][]string{"team-a": {`foo="bar"`}}), membershipSelector(backend), tracing.NewNoopTracerService(), nil)
			responder := serveSubject(t, handler, "org-1", "user-a")
			require.ErrorContains(t, responder.err, tt.want)
			if tt.err != nil {
				require.ErrorIs(t, responder.err, wantErr)
			}
			require.Nil(t, responder.obj)
			require.Equal(t, 2, calls)
		})
	}
}

func TestRulesForSubjectRESTRejectsNumericKeysForUnifiedMemberships(t *testing.T) {
	backend := membershipsFunc(func(context.Context, user.UserTeamsQuery) (*user.UserTeamsPage, error) {
		t.Fatal("must reject numeric policies before reading Unified memberships")
		return nil, nil
	})
	selector := dualwrite.NewSelector[MembershipBackend](
		subjectModeFunc(func(context.Context, schema.GroupResource) (bool, error) { return true, nil }),
		iamv0.TeamResourceInfo.GroupResource(),
		MembershipBackend{UserTeamsBackend: backend, AllowNumericTeamKeys: true},
		MembershipBackend{UserTeamsBackend: backend},
	)
	handler := NewRulesForSubjectREST(policyGetter(map[string][]string{
		"team-a": {`foo="uid"`}, "0042": {`foo="numeric"`},
	}), selector, tracing.NewNoopTracerService(), nil)
	responder := serveSubject(t, handler, "org-1", "user-a")
	require.ErrorContains(t, responder.err, "numeric Team keys must be normalized to UIDs")
	require.Nil(t, responder.obj)
}

func TestRulesForSubjectRESTNumericKeysUseLegacyID(t *testing.T) {
	for _, tt := range []struct {
		name, key string
		id        *int64
		want      bool
	}{
		{name: "numeric ID", key: "42", id: ptr.To(int64(42)), want: true},
		{name: "leading zeros", key: "0042", id: ptr.To(int64(42)), want: true},
		{name: "missing ID", key: "42"},
		{name: "zero", key: "0", id: ptr.To(int64(0))},
		{name: "negative", key: "-42", id: ptr.To(int64(-42))},
		{name: "different ID", key: "42", id: ptr.To(int64(43))},
	} {
		t.Run(tt.name, func(t *testing.T) {
			backend := membershipsFunc(func(context.Context, user.UserTeamsQuery) (*user.UserTeamsPage, error) {
				// A numeric-looking UID must not match a numeric legacy rule key.
				return &user.UserTeamsPage{Items: []iamv0.GetUserTeamsUserTeam{{Team: tt.key, TeamInternalId: tt.id}}}, nil
			})
			handler := NewRulesForSubjectREST(policyGetter(map[string][]string{tt.key: {`foo="bar"`}}), membershipSelector(backend), tracing.NewNoopTracerService(), nil)
			responder := serveSubject(t, handler, "org-1", "user-a")
			require.NoError(t, responder.err)
			filters := responder.obj.(*iamv0.GetTeamLBACRulesForSubjectResponse).TeamFilters
			if tt.want {
				require.Equal(t, map[string][]string{tt.key: {`foo="bar"`}}, filters)
			} else {
				require.Empty(t, filters)
			}
		})
	}
}

func TestRulesForSubjectRESTMetrics(t *testing.T) {
	ruleReadErr := errors.New("rule read failed")
	for _, tt := range []struct {
		name, outcome, errorClass string
		getter                    getterFunc
		page                      *user.UserTeamsPage
		err                       error
		evaluations               uint64
	}{
		{name: "no stored rule", outcome: "no_rules", errorClass: "none", getter: func(context.Context, string, *metav1.GetOptions) (runtime.Object, error) {
			return nil, apierrors.NewNotFound(iamv0.TeamLBACRuleInfo.GroupResource(), "prometheus.datasource-a")
		}},
		{name: "empty stored rule", outcome: "empty_rule", errorClass: "none", getter: policyGetter(nil)},
		{name: "filters returned", outcome: "filters_returned", errorClass: "none", evaluations: 1, page: &user.UserTeamsPage{Items: []iamv0.GetUserTeamsUserTeam{{User: "user-a", Team: "team-a"}}}},
		{name: "no memberships", outcome: "no_team_membership", errorClass: "none", evaluations: 1, page: &user.UserTeamsPage{}},
		{name: "unrelated membership", outcome: "no_team_membership", errorClass: "none", evaluations: 1, page: &user.UserTeamsPage{Items: []iamv0.GetUserTeamsUserTeam{{User: "user-a", Team: "unrelated-team"}}}},
		{name: "empty applicable filters", outcome: "no_applicable_filters", errorClass: "none", evaluations: 1, getter: policyGetter(map[string][]string{"team-a": {}}), page: &user.UserTeamsPage{Items: []iamv0.GetUserTeamsUserTeam{{User: "user-a", Team: "team-a"}}}},
		{name: "membership unavailable", outcome: "error", errorClass: "unavailable", evaluations: 1, err: apierrors.NewServiceUnavailable("unavailable")},
		{name: "membership canceled", outcome: "error", errorClass: "canceled", evaluations: 1, err: context.Canceled},
		{name: "rule unavailable", outcome: "error", errorClass: "unavailable", getter: func(context.Context, string, *metav1.GetOptions) (runtime.Object, error) {
			return nil, apierrors.NewServiceUnavailable("unavailable")
		}},
		{name: "rule read error", outcome: "error", errorClass: "internal", err: ruleReadErr, getter: func(context.Context, string, *metav1.GetOptions) (runtime.Object, error) {
			return nil, ruleReadErr
		}},
		{name: "invalid rule object", outcome: "error", errorClass: "internal", getter: func(context.Context, string, *metav1.GetOptions) (runtime.Object, error) { return &iamv0.User{}, nil }},
	} {
		t.Run(tt.name, func(t *testing.T) {
			getter := tt.getter
			if getter == nil {
				getter = policyGetter(map[string][]string{"team-a": {`foo="bar"`}})
			}
			backend := membershipsFunc(func(context.Context, user.UserTeamsQuery) (*user.UserTeamsPage, error) {
				require.NotZero(t, tt.evaluations, "no-rule requests must not read memberships")
				return tt.page, tt.err
			})
			handler := NewRulesForSubjectREST(getter, membershipSelector(backend), tracing.NewNoopTracerService(), prometheus.NewRegistry())
			responder := serveSubject(t, handler, "org-1", "user-a")
			if tt.outcome == "error" {
				require.Error(t, responder.err)
				if tt.err != nil {
					require.ErrorIs(t, responder.err, tt.err)
				}
				require.Nil(t, responder.obj)
			} else {
				require.NoError(t, responder.err)
				require.Equal(t, http.StatusOK, responder.status)
				if tt.outcome == "no_rules" || tt.outcome == "empty_rule" {
					response, ok := responder.obj.(*iamv0.GetTeamLBACRulesForSubjectResponse)
					require.True(t, ok)
					require.Empty(t, response.TeamFilters)
				}
			}
			requireSubjectRequestMetrics(t, handler.metrics, tt.outcome, tt.errorClass, 1)
			metric := &dto.Metric{}
			require.NoError(t, handler.metrics.teamEvaluationDurationSeconds.WithLabelValues("prometheus").(prometheus.Metric).Write(metric))
			require.Equal(t, tt.evaluations, metric.GetHistogram().GetSampleCount())
		})
	}
}

func requireSubjectRequestMetrics(t *testing.T, metrics *forSubjectMetrics, outcome, errorClass string, count uint64) {
	t.Helper()
	require.Equal(t, float64(count), testutil.ToFloat64(metrics.requestsTotal.WithLabelValues(outcome, errorClass, "prometheus")))
	metric := &dto.Metric{}
	require.NoError(t, metrics.durationSeconds.WithLabelValues(outcome, errorClass, "prometheus").(prometheus.Metric).Write(metric))
	require.Equal(t, count, metric.GetHistogram().GetSampleCount())
}

func TestRulesForSubjectRESTValidatesSubject(t *testing.T) {
	getter := getterFunc(func(context.Context, string, *metav1.GetOptions) (runtime.Object, error) {
		t.Fatal("invalid request must not read storage")
		return nil, nil
	})
	handler := NewRulesForSubjectREST(getter, nil, tracing.NewNoopTracerService(), prometheus.NewRegistry())
	for i, parts := range [][]string{
		{"teamlbacrules", "prometheus.datasource-a", "for-subject"}, subjectRequestParts("service-account", "sa-a"), subjectRequestParts("user", ""),
	} {
		responder := &testResponder{}
		h, err := handler.Connect(t.Context(), "prometheus.datasource-a", nil, responder)
		require.NoError(t, err)
		ctx := k8srequest.WithRequestInfo(t.Context(), &k8srequest.RequestInfo{Parts: parts})
		h.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/", nil).WithContext(ctx))
		require.True(t, apierrors.IsBadRequest(responder.err))
		require.Nil(t, responder.obj)
		requireSubjectRequestMetrics(t, handler.metrics, "rejected", "bad_request", uint64(i+1))
	}
}

func TestRulesForSubjectRESTMembershipModeChanges(t *testing.T) {
	gr := iamv0.TeamResourceInfo.GroupResource()
	cfg := &setting.Cfg{UnifiedStorage: map[string]setting.UnifiedStorageConfig{}}
	backend := func(team string) membershipsFunc {
		return func(context.Context, user.UserTeamsQuery) (*user.UserTeamsPage, error) {
			return &user.UserTeamsPage{Items: []iamv0.GetUserTeamsUserTeam{{User: "user-a", Team: team}}}, nil
		}
	}
	selector := dualwrite.NewSelector(dualwrite.ProvideServiceForTests(cfg), gr,
		MembershipBackend{UserTeamsBackend: backend("legacy"), AllowNumericTeamKeys: true},
		MembershipBackend{UserTeamsBackend: backend("unified")})
	filters := map[string][]string{"legacy": {`store="legacy"`}, "unified": {`store="unified"`}}
	handler := NewRulesForSubjectREST(policyGetter(filters), selector, tracing.NewNoopTracerService(), nil)
	for _, mode := range []grafanarest.DualWriterMode{grafanarest.Mode0, grafanarest.Mode1, grafanarest.Mode2, grafanarest.Mode3, grafanarest.Mode4, grafanarest.Mode5, grafanarest.Mode0} {
		cfg.UnifiedStorage[gr.String()] = setting.UnifiedStorageConfig{DualWriterMode: mode}
		responder := serveSubject(t, handler, "org-1", "user-a")
		require.NoError(t, responder.err)
		want := "legacy"
		if mode >= grafanarest.Mode4 {
			want = "unified"
		}
		require.Equal(t, map[string][]string{want: filters[want]}, responder.obj.(*iamv0.GetTeamLBACRulesForSubjectResponse).TeamFilters)
	}
}

func TestRulesForSubjectRESTModeErrorDoesNotFallback(t *testing.T) {
	wantErr := errors.New("mode lookup unavailable")
	backend := membershipsFunc(func(context.Context, user.UserTeamsQuery) (*user.UserTeamsPage, error) {
		t.Fatal("a failed mode lookup must not select either backend")
		return nil, nil
	})
	selector := dualwrite.NewSelector(subjectModeFunc(func(context.Context, schema.GroupResource) (bool, error) { return false, wantErr }),
		iamv0.TeamResourceInfo.GroupResource(), MembershipBackend{UserTeamsBackend: backend}, MembershipBackend{UserTeamsBackend: backend})
	handler := NewRulesForSubjectREST(policyGetter(map[string][]string{"team-a": {`foo="bar"`}}), selector, tracing.NewNoopTracerService(), nil)
	responder := serveSubject(t, handler, "org-1", "user-a")
	require.ErrorIs(t, responder.err, wantErr)
	require.Nil(t, responder.obj)
}

type subjectModeFunc func(context.Context, schema.GroupResource) (bool, error)

func (f subjectModeFunc) ReadFromUnified(ctx context.Context, gr schema.GroupResource) (bool, error) {
	return f(ctx, gr)
}

func subjectRequestParts(subjectType, subjectUID string) []string {
	return []string{"teamlbacrules", "prometheus.datasource-a", "for-subject", subjectType, subjectUID}
}

var _ rest.Responder = (*testResponder)(nil)
