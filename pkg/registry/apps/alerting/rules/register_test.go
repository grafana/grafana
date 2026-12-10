package rules

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/emicklei/go-restful/v3"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/util/sets"
	"k8s.io/apiserver/pkg/authorization/authorizer"
	genericapirequest "k8s.io/apiserver/pkg/endpoints/request"
	"k8s.io/apiserver/pkg/registry/generic"

	"github.com/grafana/authlib/types"
	alertingv1beta1 "github.com/grafana/grafana/apps/alerting/rules/pkg/apis/alerting/v1beta1"
	rulesApp "github.com/grafana/grafana/apps/alerting/rules/pkg/app"
	rulesAppConfig "github.com/grafana/grafana/apps/alerting/rules/pkg/app/config"
	"github.com/grafana/grafana/pkg/apimachinery/identity"
	appsdkapiserver "github.com/grafana/grafana/pkg/apiserver/appsdk"
	"github.com/grafana/grafana/pkg/components/simplejson"
	"github.com/grafana/grafana/pkg/registry/apps/alerting/rules/alertrule"
	"github.com/grafana/grafana/pkg/registry/apps/alerting/rules/config"
	"github.com/grafana/grafana/pkg/registry/apps/alerting/rules/recordingrule"
	"github.com/grafana/grafana/pkg/services/accesscontrol/actest"
	"github.com/grafana/grafana/pkg/services/datasources"
	dsfakes "github.com/grafana/grafana/pkg/services/datasources/fakes"
	"github.com/grafana/grafana/pkg/services/folder"
	"github.com/grafana/grafana/pkg/services/ngalert"
	"github.com/grafana/grafana/pkg/services/ngalert/api"
	"github.com/grafana/grafana/pkg/services/ngalert/rules/legacy"
	"github.com/grafana/grafana/pkg/services/user"
	"github.com/grafana/grafana/pkg/setting"
	"github.com/grafana/grafana/pkg/storage/unified/resourcepb"

	"github.com/stretchr/testify/require"
)

type hybridRouteInstaller struct {
	appsdkapiserver.AppInstaller
}

func (hybridRouteInstaller) InstallAPIs(appsdkapiserver.GenericAPIServer, generic.RESTOptionsGetter) error {
	return nil
}

type hybridRouteServer struct {
	appsdkapiserver.GenericAPIServer
	services []*restful.WebService
}

func (s hybridRouteServer) RegisteredWebServices() []*restful.WebService { return s.services }

func TestInstallHybridSearchRoute(t *testing.T) {
	ws := new(restful.WebService).Path("/apis/rules.alerting.grafana.app/v0alpha1")
	server := hybridRouteServer{services: []*restful.WebService{ws}}
	installer := &AppInstaller{
		AppInstaller: hybridRouteInstaller{},
		hybridSearch: func(w http.ResponseWriter, r *http.Request) {
			require.Equal(t, "stacks-123", genericapirequest.NamespaceValue(r.Context()))
			w.WriteHeader(http.StatusNoContent)
		},
	}
	require.NoError(t, installer.InstallAPIs(server, nil))
	container := restful.NewContainer()
	container.Add(ws)
	rec := httptest.NewRecorder()
	container.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, ws.RootPath()+"/namespaces/stacks-123/search/hybrid?query=cpu", nil))
	require.Equal(t, http.StatusNoContent, rec.Code)
}

func TestHybridSearchAuthorizer(t *testing.T) {
	factory := genericapirequest.RequestInfoFactory{APIPrefixes: sets.NewString("apis"), GrouplessAPIPrefixes: sets.NewString()}
	req := httptest.NewRequest(http.MethodGet, "/apis/rules.alerting.grafana.app/v0alpha1/namespaces/stacks-123/search/hybrid?query=cpu", nil)
	info, err := factory.NewRequestInfo(req)
	require.NoError(t, err)
	ctx := identity.WithRequester(t.Context(), &user.SignedInUser{Namespace: "stacks-123"})
	for _, allowed := range []bool{true, false} {
		installer := &AppInstaller{ng: &ngalert.AlertNG{Api: &api.API{AccessControl: actest.FakeAccessControl{ExpectedEvaluate: allowed}}}}
		decision, _, err := installer.GetAuthorizer().Authorize(ctx, authorizer.AttributesRecord{
			Verb: info.Verb, Namespace: info.Namespace, APIGroup: info.APIGroup, APIVersion: info.APIVersion,
			Resource: info.Resource, Subresource: info.Subresource, Name: info.Name, ResourceRequest: info.IsResourceRequest,
		})
		require.NoError(t, err)
		if allowed {
			require.Equal(t, authorizer.DecisionAllow, decision)
		} else {
			require.Equal(t, authorizer.DecisionDeny, decision)
		}
	}
}

func TestRuleSearchListAttributes(t *testing.T) {
	request := func(resource string) authorizer.AttributesRecord {
		return authorizer.AttributesRecord{
			Verb:            "create",
			Namespace:       "default",
			APIGroup:        alertrule.ResourceInfo.GroupResource().Group,
			Resource:        resource,
			ResourceRequest: true,
		}
	}

	t.Run("a search is a list of the kind it searches", func(t *testing.T) {
		for route, kind := range map[string]string{
			rulesApp.SearchAlertRulesResource:     alertrule.ResourceInfo.GroupResource().Resource,
			rulesApp.SearchRecordingRulesResource: recordingrule.ResourceInfo.GroupResource().Resource,
		} {
			got := ruleSearchListAttributes(request(route))
			require.Equal(t, "list", got.GetVerb(), route)
			require.Equal(t, kind, got.GetResource(), route)
			require.Equal(t, "default", got.GetNamespace(), route)
		}
	})

	t.Run("a rule create is unchanged", func(t *testing.T) {
		got := ruleSearchListAttributes(request(alertrule.ResourceInfo.GroupResource().Resource))
		require.Equal(t, "create", got.GetVerb())
	})

	t.Run("a non-resource request is unchanged", func(t *testing.T) {
		attr := request(rulesApp.SearchAlertRulesResource)
		attr.ResourceRequest = false
		got := ruleSearchListAttributes(attr)
		require.Equal(t, "create", got.GetVerb())
		require.Equal(t, rulesApp.SearchAlertRulesResource, got.GetResource())
	})
}

// A search route is parsed as a create on a resource named after it, which the
// rules authorizer must answer with the rule kind's list permission.
func TestRuleSearchAuthorizer(t *testing.T) {
	factory := genericapirequest.RequestInfoFactory{APIPrefixes: sets.NewString("apis"), GrouplessAPIPrefixes: sets.NewString()}
	ctx := identity.WithRequester(t.Context(), &user.SignedInUser{Namespace: "default"})
	for _, route := range []string{rulesApp.SearchAlertRulesResource, rulesApp.SearchRecordingRulesResource} {
		req := httptest.NewRequest(http.MethodPost, "/apis/rules.alerting.grafana.app/v0alpha1/namespaces/default/"+route, nil)
		info, err := factory.NewRequestInfo(req)
		require.NoError(t, err)
		require.Equal(t, "create", info.Verb)
		require.Equal(t, route, info.Resource)

		for _, allowed := range []bool{true, false} {
			installer := &AppInstaller{ng: &ngalert.AlertNG{Api: &api.API{AccessControl: actest.FakeAccessControl{ExpectedEvaluate: allowed}}}}
			decision, _, err := installer.GetAuthorizer().Authorize(ctx, authorizer.AttributesRecord{
				Verb: info.Verb, Namespace: info.Namespace, APIGroup: info.APIGroup, APIVersion: info.APIVersion,
				Resource: info.Resource, Subresource: info.Subresource, Name: info.Name, ResourceRequest: info.IsResourceRequest,
			})
			require.NoError(t, err, route)
			if allowed {
				require.Equal(t, authorizer.DecisionAllow, decision, route)
			} else {
				require.Equal(t, authorizer.DecisionDeny, decision, route)
			}
		}
	}
}

func TestNewFolderValidatorRejectsRootFolder(t *testing.T) {
	validate := newFolderValidator(&ngalert.AlertNG{})

	for _, uid := range []string{folder.LegacyRootFolderUID, folder.GeneralFolderUID} { //nolint:staticcheck
		valid, err := validate(t.Context(), uid)
		require.NoError(t, err)
		require.False(t, valid)
	}
}

func TestWatchNamespace(t *testing.T) {
	tests := []struct {
		name string
		cfg  *setting.Cfg
		want string
	}{
		{name: "nil cfg watches all namespaces", cfg: nil, want: ""},
		{name: "no stack id watches all namespaces", cfg: &setting.Cfg{}, want: ""},
		{name: "stack id scopes to the stack namespace", cfg: &setting.Cfg{StackID: "42"}, want: "stacks-42"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			require.Equal(t, tt.want, watchNamespace(tt.cfg))
		})
	}
}

func TestRegisterAppInstaller_UnifiedAlertingEnabled(t *testing.T) {
	tests := []struct {
		name            string
		enabled         bool
		expectInstaller bool
	}{
		{name: "unified_alerting disabled returns nil installer", enabled: false, expectInstaller: false},
		{name: "unified_alerting enabled returns installer", enabled: true, expectInstaller: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			enabled := tt.enabled
			cfg := &setting.Cfg{UnifiedAlerting: setting.UnifiedAlertingSettings{Enabled: &enabled}}
			ng := &ngalert.AlertNG{Cfg: cfg, Api: &api.API{LegacyRuleService: &legacy.Service{}}}

			inst, err := RegisterAppInstaller(cfg, ng, nil, nil, nil)
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if tt.expectInstaller {
				require.NotNil(t, inst)
			} else {
				require.Nil(t, inst)
			}
		})
	}
}

func TestGetStorageOptions(t *testing.T) {
	a := &AppInstaller{}

	got := a.GetStorageOptions(config.ResourceInfo.GroupResource())
	require.False(t, got.EnableFolderSupport, "the Config singleton is a per-org object with no folder concept")

	got = a.GetStorageOptions(alertrule.ResourceInfo.GroupResource())
	require.True(t, got.EnableFolderSupport, "other rules-app kinds still live in folders")
}

func TestNewExternalRulerSyncDatasourceChecker(t *testing.T) {
	promDS := &datasources.DataSource{UID: "ds1", OrgID: 1, Type: datasources.DS_PROMETHEUS}
	vanillaDS := &datasources.DataSource{UID: "ds2", OrgID: 1, Type: datasources.DS_PROMETHEUS}
	vanillaDS.JsonData = simplejson.NewFromAny(map[string]any{"prometheusType": "Prometheus"})
	lokiDS := &datasources.DataSource{UID: "ds3", OrgID: 1, Type: "loki"}

	ctxFor := func(uid string) context.Context {
		ctx := genericapirequest.WithNamespace(t.Context(), "default")
		ctx = identity.WithRequester(ctx, &user.SignedInUser{OrgID: 1, UserID: 1})
		return ctx
	}

	enabledCfg := &setting.Cfg{}

	t.Run("operator ini override rejects writes", func(t *testing.T) {
		cfg := &setting.Cfg{UnifiedAlerting: setting.UnifiedAlertingSettings{ExternalRulerUID: "operator-ds"}}
		ds := &dsfakes.FakeDataSourceService{DataSources: []*datasources.DataSource{promDS}}
		check := newExternalRulerSyncDatasourceChecker(cfg, ds, actest.FakeAccessControl{ExpectedEvaluate: true})
		require.Error(t, check(ctxFor("ds1"), "ds1"))
	})

	t.Run("access denied is reported the same as not found", func(t *testing.T) {
		ds := &dsfakes.FakeDataSourceService{DataSources: []*datasources.DataSource{promDS}}
		denied := newExternalRulerSyncDatasourceChecker(enabledCfg, ds, actest.FakeAccessControl{ExpectedEvaluate: false})
		errDenied := denied(ctxFor("ds1"), "ds1")
		require.Error(t, errDenied)

		notFound := newExternalRulerSyncDatasourceChecker(enabledCfg, ds, actest.FakeAccessControl{ExpectedEvaluate: true})
		errNotFound := notFound(ctxFor("missing"), "missing")
		require.Error(t, errNotFound)

		require.Equal(t, errNotFound.Error(), errDenied.Error(), "access-denied must not be distinguishable from not-found, else the UID can be used as an existence probe")
	})

	t.Run("rejects a non-prometheus datasource", func(t *testing.T) {
		ds := &dsfakes.FakeDataSourceService{DataSources: []*datasources.DataSource{lokiDS}}
		check := newExternalRulerSyncDatasourceChecker(enabledCfg, ds, actest.FakeAccessControl{ExpectedEvaluate: true})
		require.Error(t, check(ctxFor("ds3"), "ds3"))
	})

	t.Run("rejects vanilla prometheus", func(t *testing.T) {
		ds := &dsfakes.FakeDataSourceService{DataSources: []*datasources.DataSource{vanillaDS}}
		check := newExternalRulerSyncDatasourceChecker(enabledCfg, ds, actest.FakeAccessControl{ExpectedEvaluate: true})
		require.Error(t, check(ctxFor("ds2"), "ds2"))
	})

	t.Run("accepts a mimir-compatible prometheus datasource without probing it", func(t *testing.T) {
		ds := &dsfakes.FakeDataSourceService{DataSources: []*datasources.DataSource{promDS}}
		check := newExternalRulerSyncDatasourceChecker(enabledCfg, ds, actest.FakeAccessControl{ExpectedEvaluate: true})
		require.NoError(t, check(ctxFor("ds1"), "ds1"))
	})
}

func TestNotificationSettingsValidatorChecksSettingsWithoutOrg(t *testing.T) {
	// Without an org in the context the receivers can't be resolved, but the settings themselves are still checked.
	validate := newNotificationSettingsValidator(nil)
	settings := func(groupInterval string) alertingv1beta1.AlertRuleNotificationSettings {
		interval := alertingv1beta1.AlertRulePromDuration(groupInterval)
		return alertingv1beta1.AlertRuleNotificationSettings{SimplifiedRouting: &alertingv1beta1.AlertRuleSimplifiedRouting{
			Type:          alertingv1beta1.AlertRuleNotificationSettingsTypeSimplifiedRouting,
			Receiver:      "receiver",
			GroupInterval: &interval,
		}}
	}
	require.NoError(t, validate(t.Context(), settings("1m")))
	err := validate(t.Context(), settings("0s"))
	require.ErrorContains(t, err, "group interval must be greater than zero")
	require.True(t, apierrors.IsBadRequest(err), "the legacy store rejects these with a BadRequest: %v", err)
}

type fakeSequenceIndex struct {
	resourcepb.ResourceIndexClient
	reqs      []*resourcepb.ResourceSearchRequest
	ctx       context.Context
	rows      map[string][]string            // sequence name -> member UIDs
	byField   map[string]map[string][]string // rows per searched field, overriding rows
	totalHits int64                          // defaults to len(rows)
	err       error
}

func (f *fakeSequenceIndex) Search(ctx context.Context, req *resourcepb.ResourceSearchRequest, _ ...grpc.CallOption) (*resourcepb.ResourceSearchResponse, error) {
	f.reqs = append(f.reqs, req)
	f.ctx = ctx
	if f.err != nil {
		return nil, f.err
	}
	resp := &resourcepb.ResourceSearchResponse{
		Fields: []*resourcepb.ResourceSearchField{{Name: req.Fields[0], Type: resourcepb.ResourceSearchField_STRING, IsArray: true}},
	}
	rows := f.rows
	if f.byField != nil {
		rows = f.byField[req.Fields[0]]
	}
	for name, members := range rows {
		resp.Rows = append(resp.Rows, &resourcepb.ResourceSearchRow{
			Key:    &resourcepb.ResourceKey{Name: name},
			Values: []*resourcepb.ResourceSearchValue{{FieldIndex: 0, StringValues: members}},
		})
	}
	resp.TotalHits = int64(len(resp.Rows))
	if f.totalHits > 0 {
		resp.TotalHits = f.totalHits
	}
	return resp, nil
}

func TestSequenceMembershipResolver(t *testing.T) {
	t.Run("searches each member field for its own UIDs", func(t *testing.T) {
		idx := &fakeSequenceIndex{}

		_, _, err := newSequenceMembershipResolver(idx)(t.Context(), "stacks-1", []string{"r"}, []string{"a", "b"})
		require.NoError(t, err)

		require.Len(t, idx.reqs, 2)
		for i, want := range []struct {
			field string
			uids  []string
		}{
			{"recordingRuleUIDs", []string{"r"}},
			{"alertRuleUIDs", []string{"a", "b"}},
		} {
			req := idx.reqs[i]
			require.Equal(t, &resourcepb.ResourceKey{Namespace: "stacks-1", Group: "rules.alerting.grafana.app", Resource: "rulesequences"}, req.Options.Key)
			require.Equal(t, []*resourcepb.Requirement{{Key: want.field, Operator: "in", Values: want.uids}}, req.Options.Fields)
			require.Equal(t, []string{want.field}, req.Fields)
			require.Equal(t, resourcepb.ResourceSearchRequest_FIELD_VALUES, req.ResultFormat)
		}
	})

	t.Run("skips the search for a kind with no UIDs", func(t *testing.T) {
		idx := &fakeSequenceIndex{}

		_, _, err := newSequenceMembershipResolver(idx)(t.Context(), "stacks-1", nil, []string{"a"})
		require.NoError(t, err)

		require.Len(t, idx.reqs, 1)
		require.Equal(t, "alertRuleUIDs", idx.reqs[0].Options.Fields[0].Key)
	})

	t.Run("maps each requested UID to the sequence that contains it", func(t *testing.T) {
		idx := &fakeSequenceIndex{rows: map[string][]string{
			"seq-1": {"a", "unrequested"},
			"seq-2": {"b"},
		}}

		_, got, err := newSequenceMembershipResolver(idx)(t.Context(), "stacks-1", nil, []string{"a", "b", "c"})
		require.NoError(t, err)

		require.Equal(t, map[string]rulesAppConfig.RuleSequenceMembership{
			"a": {SequenceUID: "seq-1", Found: true},
			"b": {SequenceUID: "seq-2", Found: true},
		}, got)
	})

	t.Run("keeps a recording rule and an alert rule with the same name apart", func(t *testing.T) {
		idx := &fakeSequenceIndex{byField: map[string]map[string][]string{
			"recordingRuleUIDs": {"seq-rec": {"x"}},
			"alertRuleUIDs":     {"seq-alert": {"x"}},
		}}

		recording, alerting, err := newSequenceMembershipResolver(idx)(t.Context(), "stacks-1", []string{"x"}, []string{"x"})
		require.NoError(t, err)

		require.Equal(t, map[string]rulesAppConfig.RuleSequenceMembership{"x": {SequenceUID: "seq-rec", Found: true}}, recording)
		require.Equal(t, map[string]rulesAppConfig.RuleSequenceMembership{"x": {SequenceUID: "seq-alert", Found: true}}, alerting)
	})

	t.Run("fails when the search returns fewer rows than it matched", func(t *testing.T) {
		idx := &fakeSequenceIndex{rows: map[string][]string{"seq-1": {"a"}}, totalHits: 2}

		_, _, err := newSequenceMembershipResolver(idx)(t.Context(), "stacks-1", nil, []string{"a"})
		require.ErrorContains(t, err, "more than expected")
	})

	t.Run("fails when a rule belongs to more than one sequence", func(t *testing.T) {
		idx := &fakeSequenceIndex{rows: map[string][]string{
			"seq-1": {"a", "b"},
			"seq-2": {"a"},
		}}

		_, _, err := newSequenceMembershipResolver(idx)(t.Context(), "stacks-1", nil, []string{"a", "b"})
		require.ErrorContains(t, err, `rule "a" belongs to more than one rule sequence`)
	})

	t.Run("searches as the service so sequences the caller cannot read still count", func(t *testing.T) {
		idx := &fakeSequenceIndex{}
		ctx := identity.WithRequester(t.Context(), &identity.StaticRequester{Type: types.TypeUser, UserUID: "viewer", OrgID: 1, Namespace: "stacks-1"})

		_, _, err := newSequenceMembershipResolver(idx)(ctx, "stacks-1", nil, []string{"a"})
		require.NoError(t, err)

		require.True(t, identity.IsServiceIdentity(idx.ctx))
		requester, err := identity.GetRequester(idx.ctx)
		require.NoError(t, err)
		require.Equal(t, "stacks-1", requester.GetNamespace())
	})

	t.Run("does not search when there are no UIDs", func(t *testing.T) {
		idx := &fakeSequenceIndex{}

		recording, alerting, err := newSequenceMembershipResolver(idx)(t.Context(), "stacks-1", nil, nil)
		require.NoError(t, err)

		require.Empty(t, recording)
		require.Empty(t, alerting)
		require.Empty(t, idx.reqs)
	})

	t.Run("returns search errors", func(t *testing.T) {
		idx := &fakeSequenceIndex{err: status.Error(codes.Unavailable, "index unavailable")}

		_, _, err := newSequenceMembershipResolver(idx)(t.Context(), "stacks-1", nil, []string{"a"})
		require.True(t, apierrors.IsServiceUnavailable(err), "gRPC status should map to an API status error: %v", err)
	})
}
