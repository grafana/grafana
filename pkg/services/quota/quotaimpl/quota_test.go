package quotaimpl

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"gopkg.in/ini.v1"
	"k8s.io/apiserver/pkg/endpoints/request"

	"github.com/grafana/grafana/pkg/api/routing"
	"github.com/grafana/grafana/pkg/bus"
	"github.com/grafana/grafana/pkg/configprovider"
	"github.com/grafana/grafana/pkg/infra/db"
	"github.com/grafana/grafana/pkg/infra/httpclient"
	"github.com/grafana/grafana/pkg/infra/kvstore"
	"github.com/grafana/grafana/pkg/infra/log"
	"github.com/grafana/grafana/pkg/infra/serverlock"
	"github.com/grafana/grafana/pkg/infra/tracing"
	iamapi "github.com/grafana/grafana/pkg/registry/apis/iam"
	"github.com/grafana/grafana/pkg/services/accesscontrol/acimpl"
	"github.com/grafana/grafana/pkg/services/accesscontrol/actest"
	acmock "github.com/grafana/grafana/pkg/services/accesscontrol/mock"
	"github.com/grafana/grafana/pkg/services/annotations/annotationstest"
	"github.com/grafana/grafana/pkg/services/apikey"
	"github.com/grafana/grafana/pkg/services/apikey/apikeyimpl"
	"github.com/grafana/grafana/pkg/services/apiserver"
	"github.com/grafana/grafana/pkg/services/apiserver/client"
	"github.com/grafana/grafana/pkg/services/auth"
	"github.com/grafana/grafana/pkg/services/auth/authimpl"
	"github.com/grafana/grafana/pkg/services/dashboards"
	dashService "github.com/grafana/grafana/pkg/services/dashboards/service"
	dashclient "github.com/grafana/grafana/pkg/services/dashboards/service/client"
	"github.com/grafana/grafana/pkg/services/datasources"
	dsservice "github.com/grafana/grafana/pkg/services/datasources/service"
	"github.com/grafana/grafana/pkg/services/featuremgmt"
	"github.com/grafana/grafana/pkg/services/folder/folderimpl"
	"github.com/grafana/grafana/pkg/services/folder/foldertest"
	"github.com/grafana/grafana/pkg/services/ngalert"
	"github.com/grafana/grafana/pkg/services/ngalert/metrics"
	ngalertmodels "github.com/grafana/grafana/pkg/services/ngalert/models"
	ngalertprovisioning "github.com/grafana/grafana/pkg/services/ngalert/provisioning"
	ngrulesvc "github.com/grafana/grafana/pkg/services/ngalert/rules"
	ngstore "github.com/grafana/grafana/pkg/services/ngalert/store"
	ngprovenance "github.com/grafana/grafana/pkg/services/ngalert/store/provenance"
	ngrules "github.com/grafana/grafana/pkg/services/ngalert/store/rules"
	ngalertfakes "github.com/grafana/grafana/pkg/services/ngalert/tests/fakes"
	"github.com/grafana/grafana/pkg/services/org"
	"github.com/grafana/grafana/pkg/services/org/orgimpl"
	"github.com/grafana/grafana/pkg/services/org/orgtest"
	"github.com/grafana/grafana/pkg/services/pluginsintegration/pluginstore"
	"github.com/grafana/grafana/pkg/services/quota"
	"github.com/grafana/grafana/pkg/services/quota/quotatest"
	"github.com/grafana/grafana/pkg/services/search/sort"
	"github.com/grafana/grafana/pkg/services/secrets/fakes"
	secretskvs "github.com/grafana/grafana/pkg/services/secrets/kvstore"
	secretsmng "github.com/grafana/grafana/pkg/services/secrets/manager"
	"github.com/grafana/grafana/pkg/services/sqlstore"
	"github.com/grafana/grafana/pkg/services/supportbundles/supportbundlestest"
	"github.com/grafana/grafana/pkg/services/user"
	"github.com/grafana/grafana/pkg/services/user/userimpl"
	"github.com/grafana/grafana/pkg/services/user/usertest"
	"github.com/grafana/grafana/pkg/setting"
	"github.com/grafana/grafana/pkg/storage/legacysql"
	"github.com/grafana/grafana/pkg/storage/legacysql/dualwrite"
	"github.com/grafana/grafana/pkg/storage/unified/resource"
	resourcepb "github.com/grafana/grafana/pkg/storage/unified/resourcepb"
	"github.com/grafana/grafana/pkg/util/testutil"
)

func TestQuotaService(t *testing.T) {
	quotaStore := &quotatest.FakeQuotaStore{}
	cfg := setting.NewCfg()
	cfg.Quota.Enabled = true
	cfgProvider, err := configprovider.ProvideService(cfg)
	require.NoError(t, err)
	quotaService := service{
		store: quotaStore,
		cfg:   cfgProvider,
	}

	t.Run("delete quota", func(t *testing.T) {
		err := quotaService.DeleteQuotaForUser(t.Context(), 1)
		require.NoError(t, err)
	})
}

func TestCheckQuotaReachedWhenDisabled(t *testing.T) {
	cfg := setting.NewCfg()
	configProvider := newQuotaConfigProvider(t, cfg, nil)
	store := &quotaStoreSpy{}
	svc := newQuotaServiceForTest(t, configProvider, store)

	tag, err := quota.NewTag("test", "global", quota.GlobalScope)
	require.NoError(t, err)
	limits := &quota.Map{}
	limits.Set(tag, 1)
	usageCalls := 0
	require.NoError(t, svc.RegisterQuotaReporter(&quota.NewUsageReporter{
		TargetSrv:     "test",
		DefaultLimits: limits,
		Reporter: func(context.Context, *quota.ScopeParameters) (*quota.Map, error) {
			usageCalls++
			return &quota.Map{}, nil
		},
	}))

	ctx := request.WithNamespace(t.Context(), "stacks-42")
	reached, err := svc.CheckQuotaReached(ctx, "test", nil)

	require.NoError(t, err)
	require.False(t, reached)
	require.Equal(t, 0, usageCalls)
	require.Equal(t, 0, store.getCalls)
	require.Equal(t, []string{"stacks-42"}, configProvider.namespaces)
	_, registered := svc.getReporter("test")
	require.True(t, registered)
	_, hasDefaultLimit := svc.defaultLimits.Get(tag)
	require.True(t, hasDefaultLimit)
}

func TestCheckQuotaReachedWhenEnabled(t *testing.T) {
	cfg := setting.NewCfg()
	cfg.Quota.Enabled = true
	configProvider := newQuotaConfigProvider(t, cfg, nil)
	store := &quotaStoreSpy{}
	svc := newQuotaServiceForTest(t, configProvider, store)

	tag, err := quota.NewTag("test", "global", quota.GlobalScope)
	require.NoError(t, err)
	limits := &quota.Map{}
	limits.Set(tag, 1)
	usage := &quota.Map{}
	usage.Set(tag, 1)
	usageCalls := 0
	require.NoError(t, svc.RegisterQuotaReporter(&quota.NewUsageReporter{
		TargetSrv:     "test",
		DefaultLimits: limits,
		Reporter: func(context.Context, *quota.ScopeParameters) (*quota.Map, error) {
			usageCalls++
			return usage, nil
		},
	}))

	ctx := request.WithNamespace(t.Context(), "stacks-42")
	reached, err := svc.CheckQuotaReached(ctx, "test", nil)

	require.NoError(t, err)
	require.True(t, reached)
	require.Equal(t, 1, usageCalls)
	require.Equal(t, 1, store.getCalls)
	require.Equal(t, []string{"stacks-42"}, configProvider.namespaces)
}

func TestCheckQuotaReachedReturnsConfigError(t *testing.T) {
	configErr := errors.New("quota settings unavailable")
	configProvider := newQuotaConfigProvider(t, nil, configErr)
	store := &quotaStoreSpy{}
	svc := newQuotaServiceForTest(t, configProvider, store)

	ctx := request.WithNamespace(t.Context(), "stacks-42")
	reached, err := svc.CheckQuotaReached(ctx, "test", nil)

	require.ErrorIs(t, err, configErr)
	require.False(t, reached)
	require.Equal(t, 0, store.getCalls)
	require.Equal(t, []string{"stacks-42"}, configProvider.namespaces)
}

func TestCheckQuotaReachedWithOSSConfigProviderPreservesDisabledBehavior(t *testing.T) {
	cfg := setting.NewCfg()
	configProvider, err := configprovider.ProvideService(cfg)
	require.NoError(t, err)
	store := &quotaStoreSpy{}
	svc := newQuotaServiceForTest(t, configProvider, store)

	reached, err := svc.CheckQuotaReached(t.Context(), "test", nil)

	require.NoError(t, err)
	require.False(t, reached)
	require.Equal(t, 0, store.getCalls)
}

func TestDisabledQuotaOperationsKeepTheirSemantics(t *testing.T) {
	cfg := setting.NewCfg()
	configProvider := newQuotaConfigProvider(t, cfg, nil)
	store := &quotaStoreSpy{}
	svc := newQuotaServiceForTest(t, configProvider, store)

	ctx := request.WithNamespace(t.Context(), "stacks-42")
	_, err := svc.GetQuotasByScope(ctx, quota.GlobalScope, 0)
	require.ErrorIs(t, err, quota.ErrDisabled)
	require.ErrorIs(t, svc.Update(ctx, &quota.UpdateQuotaCmd{Target: "global", Limit: 1}), quota.ErrDisabled)
	require.NoError(t, svc.DeleteQuotaForUser(ctx, 1))

	require.Equal(t, 0, store.getCalls)
	require.Equal(t, 0, store.updateCalls)
	require.Equal(t, 0, store.deleteCalls)
}

func TestQuotaReachedSkipsNilRequest(t *testing.T) {
	configProvider := newQuotaConfigProvider(t, nil, errors.New("settings should not be read"))
	store := &quotaStoreSpy{}
	svc := newQuotaServiceForTest(t, configProvider, store)

	reached, err := svc.QuotaReached(nil, "test")

	require.NoError(t, err)
	require.False(t, reached)
	require.Empty(t, configProvider.namespaces)
	require.Equal(t, 0, store.getCalls)
}

type quotaConfigProvider struct {
	t          *testing.T
	namespace  string
	cfg        *setting.Cfg
	err        error
	namespaces []string
}

func (p *quotaConfigProvider) Get(ctx context.Context) (*setting.Cfg, error) {
	p.t.Helper()
	namespace := request.NamespaceValue(ctx)
	require.Equal(p.t, p.namespace, namespace)
	p.namespaces = append(p.namespaces, namespace)
	return p.cfg, p.err
}

func (*quotaConfigProvider) GetSections(context.Context, ...string) (*ini.File, error) {
	return ini.Empty(), nil
}

type quotaStoreSpy struct {
	getCalls    int
	updateCalls int
	deleteCalls int
}

func (s *quotaStoreSpy) Get(quota.Context, *quota.ScopeParameters) (*quota.Map, error) {
	s.getCalls++
	return &quota.Map{}, nil
}

func (s *quotaStoreSpy) Update(quota.Context, *quota.UpdateQuotaCmd) error {
	s.updateCalls++
	return nil
}

func (s *quotaStoreSpy) DeleteByUser(quota.Context, int64) error {
	s.deleteCalls++
	return nil
}

func newQuotaServiceForTest(t *testing.T, configProvider configprovider.ConfigProvider, store store) *service {
	t.Helper()

	svc, ok := ProvideService(nil, configProvider).(*service)
	require.True(t, ok)
	svc.store = store
	return svc
}

func newQuotaConfigProvider(t *testing.T, cfg *setting.Cfg, err error) *quotaConfigProvider {
	t.Helper()
	return &quotaConfigProvider{
		t:         t,
		namespace: "stacks-42",
		cfg:       cfg,
		err:       err,
	}
}

func TestIntegrationCheckQuotaReachedUsage(t *testing.T) {
	testutil.SkipIntegrationTestInShortMode(t)

	sqlStore := sqlstore.NewTestStore(t)
	cfg := setting.NewCfg()
	cfg.Quota.Enabled = true
	cfgProvider, err := configprovider.ProvideService(cfg)
	require.NoError(t, err)

	usageErr := errors.New("usage unavailable")
	tests := []struct {
		name            string
		limits          map[quota.Scope]int64
		params          *quota.ScopeParameters
		usage           int64
		usageErr        error
		missingReporter bool
		wantReached     bool
		wantCalls       int
		wantErr         error
	}{
		{name: "no limits"},
		{name: "unlimited", limits: map[quota.Scope]int64{quota.GlobalScope: -1, quota.OrgScope: -1}},
		{name: "zero limit", limits: map[quota.Scope]int64{quota.GlobalScope: 0}, wantReached: true},
		{name: "zero and positive limits", limits: map[quota.Scope]int64{quota.GlobalScope: 10, quota.OrgScope: 0}, wantReached: true},
		{name: "zero limit without scope", limits: map[quota.Scope]int64{quota.OrgScope: 0}, wantReached: true},
		{name: "org scope absent", limits: map[quota.Scope]int64{quota.OrgScope: 10}},
		{name: "user scope absent", limits: map[quota.Scope]int64{quota.UserScope: 10}, params: &quota.ScopeParameters{OrgID: 1}},
		{name: "below limit", limits: map[quota.Scope]int64{quota.GlobalScope: 10}, usage: 9, wantCalls: 1},
		{name: "at limit", limits: map[quota.Scope]int64{quota.GlobalScope: 10}, usage: 10, wantReached: true, wantCalls: 1},
		{name: "org limit", limits: map[quota.Scope]int64{quota.OrgScope: 10}, params: &quota.ScopeParameters{OrgID: 1}, usage: 10, wantReached: true, wantCalls: 1},
		{name: "multiple limits share usage", limits: map[quota.Scope]int64{quota.GlobalScope: 10, quota.OrgScope: 10, quota.UserScope: 10}, params: &quota.ScopeParameters{OrgID: 1, UserID: 1}, usage: 9, wantCalls: 1},
		{name: "usage error", limits: map[quota.Scope]int64{quota.GlobalScope: 10}, usageErr: usageErr, wantCalls: 1, wantErr: usageErr},
		{name: "missing reporter", missingReporter: true, wantErr: quota.ErrInvalidTargetSrv},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			svc := ProvideService(legacysql.NewDatabaseProvider(sqlStore), cfgProvider)
			limits := &quota.Map{}
			usage := &quota.Map{}
			for scope, limit := range tc.limits {
				tag, err := quota.NewTag("test", "test", scope)
				require.NoError(t, err)
				limits.Set(tag, limit)
				usage.Set(tag, tc.usage)
			}

			calls := 0
			if !tc.missingReporter {
				require.NoError(t, svc.RegisterQuotaReporter(&quota.NewUsageReporter{
					TargetSrv:     "test",
					DefaultLimits: limits,
					Reporter: func(context.Context, *quota.ScopeParameters) (*quota.Map, error) {
						calls++
						return usage, tc.usageErr
					},
				}))
			}

			reached, err := svc.CheckQuotaReached(t.Context(), "test", tc.params)
			require.ErrorIs(t, err, tc.wantErr)
			require.Equal(t, tc.wantReached, reached)
			require.Equal(t, tc.wantCalls, calls)
		})
	}
}

func TestIntegrationQuotaCommandsAndQueries(t *testing.T) {
	testutil.SkipIntegrationTestInShortMode(t)

	sqlStore, cfg := db.InitTestDBWithCfg(t) //nolint:staticcheck // legacy shared-DB test setup; migrate to NewTestStore
	cfg.Quota = setting.QuotaSettings{
		Enabled: true,

		Org: setting.OrgQuota{
			User:       2,
			Dashboard:  3,
			DataSource: 4,
			ApiKey:     5,
			AlertRule:  6,
		},
		User: setting.UserQuota{
			Org: 7,
		},
		Global: setting.GlobalQuota{
			Org:        8,
			User:       9,
			Dashboard:  10,
			DataSource: 11,
			ApiKey:     12,
			Session:    13,
			AlertRule:  14,
			File:       15,
		},
	}

	b := bus.ProvideBus(tracing.InitializeTracerForTest())
	cfgProvider, err := configprovider.ProvideService(cfg)
	require.NoError(t, err)
	quotaService := ProvideService(legacysql.NewDatabaseProvider(sqlStore), cfgProvider)
	orgService, err := orgimpl.ProvideService(legacysql.NewDatabaseProvider(sqlStore), cfg, quotaService)
	require.NoError(t, err)
	userService, err := userimpl.ProvideService(
		legacysql.NewDatabaseProvider(sqlStore), orgService, cfg, nil, nil, tracing.InitializeTracerForTest(),
		quotaService, supportbundlestest.NewFakeBundleService(), nil,
	)
	require.NoError(t, err)
	setupEnv(t, sqlStore, cfg, b, quotaService)

	u, err := userService.Create(t.Context(), &user.CreateUserCommand{
		Name:         "TestUser",
		Login:        "TestUser",
		SkipOrgSetup: true,
	})
	require.NoError(t, err)

	o, err := orgService.CreateWithMember(t.Context(), &org.CreateOrgCommand{
		Name:   "TestOrg",
		UserID: u.ID,
	})
	require.NoError(t, err)

	// fetch global default limit/usage
	defaultGlobalLimits := make(map[quota.Tag]int64)
	existingGlobalUsage := make(map[quota.Tag]int64)
	scope := quota.GlobalScope
	result, err := quotaService.GetQuotasByScope(t.Context(), scope, 0)
	require.NoError(t, err)
	for _, r := range result {
		tag, err := r.Tag()
		require.NoError(t, err)
		defaultGlobalLimits[tag] = r.Limit
		existingGlobalUsage[tag] = r.Used
	}
	tag, err := quota.NewTag(quota.TargetSrv(org.QuotaTargetSrv), quota.Target(org.OrgQuotaTarget), scope)
	require.NoError(t, err)
	require.Equal(t, cfg.Quota.Global.Org, defaultGlobalLimits[tag])
	tag, err = quota.NewTag(quota.TargetSrv(user.QuotaTargetSrv), quota.Target(user.QuotaTarget), scope)
	require.NoError(t, err)
	require.Equal(t, cfg.Quota.Global.User, defaultGlobalLimits[tag])
	tag, err = quota.NewTag(dashboards.QuotaTargetSrv, dashboards.QuotaTarget, scope)
	require.NoError(t, err)
	require.Equal(t, cfg.Quota.Global.Dashboard, defaultGlobalLimits[tag])
	tag, err = quota.NewTag(datasources.QuotaTargetSrv, datasources.QuotaTarget, scope)
	require.NoError(t, err)
	require.Equal(t, cfg.Quota.Global.DataSource, defaultGlobalLimits[tag])
	tag, err = quota.NewTag(apikey.QuotaTargetSrv, apikey.QuotaTarget, scope)
	require.NoError(t, err)
	require.Equal(t, cfg.Quota.Global.ApiKey, defaultGlobalLimits[tag])
	tag, err = quota.NewTag(auth.QuotaTargetSrv, auth.QuotaTarget, scope)
	require.NoError(t, err)
	require.Equal(t, cfg.Quota.Global.Session, defaultGlobalLimits[tag])
	tag, err = quota.NewTag(ngalertmodels.QuotaTargetSrv, ngalertmodels.QuotaTarget, scope)
	require.NoError(t, err)
	require.Equal(t, cfg.Quota.Global.AlertRule, defaultGlobalLimits[tag])

	// fetch default limit/usage for org
	defaultOrgLimits := make(map[quota.Tag]int64)
	existingOrgUsage := make(map[quota.Tag]int64)
	scope = quota.OrgScope
	result, err = quotaService.GetQuotasByScope(t.Context(), scope, o.ID)
	require.NoError(t, err)
	for _, r := range result {
		tag, err := r.Tag()
		require.NoError(t, err)
		defaultOrgLimits[tag] = r.Limit
		existingOrgUsage[tag] = r.Used
	}
	tag, err = quota.NewTag(quota.TargetSrv(org.QuotaTargetSrv), quota.Target(org.OrgUserQuotaTarget), scope)
	require.NoError(t, err)
	require.Equal(t, cfg.Quota.Org.User, defaultOrgLimits[tag])
	tag, err = quota.NewTag(dashboards.QuotaTargetSrv, dashboards.QuotaTarget, scope)
	require.NoError(t, err)
	require.Equal(t, cfg.Quota.Org.Dashboard, defaultOrgLimits[tag])
	tag, err = quota.NewTag(datasources.QuotaTargetSrv, datasources.QuotaTarget, scope)
	require.NoError(t, err)
	require.Equal(t, cfg.Quota.Org.DataSource, defaultOrgLimits[tag])
	tag, err = quota.NewTag(apikey.QuotaTargetSrv, apikey.QuotaTarget, scope)
	require.NoError(t, err)
	require.Equal(t, cfg.Quota.Org.ApiKey, defaultOrgLimits[tag])
	tag, err = quota.NewTag(ngalertmodels.QuotaTargetSrv, ngalertmodels.QuotaTarget, scope)
	require.NoError(t, err)
	require.Equal(t, cfg.Quota.Org.AlertRule, defaultOrgLimits[tag])

	// fetch default limit/usage for user
	defaultUserLimits := make(map[quota.Tag]int64)
	existingUserUsage := make(map[quota.Tag]int64)
	scope = quota.UserScope
	result, err = quotaService.GetQuotasByScope(t.Context(), scope, u.ID)
	require.NoError(t, err)
	for _, r := range result {
		tag, err := r.Tag()
		require.NoError(t, err)
		defaultUserLimits[tag] = r.Limit
		existingUserUsage[tag] = r.Used
	}
	tag, err = quota.NewTag(quota.TargetSrv(org.QuotaTargetSrv), quota.Target(org.OrgUserQuotaTarget), scope)
	require.NoError(t, err)
	require.Equal(t, cfg.Quota.User.Org, defaultUserLimits[tag])

	t.Run("Given saved org quota for users", func(t *testing.T) {
		// update quota for the created org and limit users to 1
		var customOrgUserLimit int64 = 1
		orgCmd := quota.UpdateQuotaCmd{
			OrgID:  o.ID,
			Target: org.OrgUserQuotaTarget,
			Limit:  customOrgUserLimit,
		}
		err := quotaService.Update(t.Context(), &orgCmd)
		require.NoError(t, err)

		t.Run("Should be able to get saved limit/usage for org users", func(t *testing.T) {
			q, err := getQuotaBySrvTargetScope(t, quotaService, quota.TargetSrv(org.QuotaTargetSrv), quota.Target(org.OrgUserQuotaTarget), quota.OrgScope, &quota.ScopeParameters{OrgID: o.ID})
			require.NoError(t, err)

			require.Equal(t, customOrgUserLimit, q.Limit)
			require.Equal(t, int64(1), q.Used)
		})

		t.Run("Should be able to get default org users limit/usage for unknown org", func(t *testing.T) {
			unknownOrgID := -1
			q, err := getQuotaBySrvTargetScope(t, quotaService, quota.TargetSrv(org.QuotaTargetSrv), quota.Target(org.OrgUserQuotaTarget), quota.OrgScope, &quota.ScopeParameters{OrgID: int64(unknownOrgID)})
			require.NoError(t, err)

			tag, err := q.Tag()
			require.NoError(t, err)
			require.Equal(t, defaultOrgLimits[tag], q.Limit)
			require.Equal(t, int64(0), q.Used)
		})

		t.Run("Should be able to get zero used org alert quota when table does not exist (ngalert is not enabled - default case)", func(t *testing.T) {
			// disable Grafana Alerting
			alertingCfg := cfg.UnifiedAlerting
			defer func() {
				cfg.UnifiedAlerting = alertingCfg
			}()
			cfg.UnifiedAlerting = setting.UnifiedAlertingSettings{Enabled: new(false)}

			cfgProvider, err := configprovider.ProvideService(cfg)
			require.NoError(t, err)
			quotaSrv := ProvideService(legacysql.NewDatabaseProvider(sqlStore), cfgProvider)
			q, err := getQuotaBySrvTargetScope(t, quotaSrv, ngalertmodels.QuotaTargetSrv, ngalertmodels.QuotaTarget, quota.OrgScope, &quota.ScopeParameters{OrgID: o.ID})

			require.NoError(t, err)
			require.Equal(t, int64(0), q.Limit)
		})

		t.Run("Should be able to quota list for org", func(t *testing.T) {
			result, err := quotaService.GetQuotasByScope(t.Context(), quota.OrgScope, o.ID)
			require.NoError(t, err)
			require.Len(t, result, 5)

			require.NoError(t, err)
			for _, res := range result {
				tag, err := res.Tag()
				require.NoError(t, err)
				limit := defaultOrgLimits[tag]
				used := existingOrgUsage[tag]
				if res.Target == org.OrgUserQuotaTarget {
					limit = customOrgUserLimit
					used = 1 // one user in the created org
				}
				require.Equal(t, limit, res.Limit)
				require.Equal(t, used, res.Used)
			}
		})
	})

	t.Run("Given saved org quota for dashboards", func(t *testing.T) {
		// update quota for the created org and limit dashboards to 1
		var customOrgDashboardLimit int64 = 1
		orgCmd := quota.UpdateQuotaCmd{
			OrgID:  o.ID,
			Target: string(dashboards.QuotaTarget),
			Limit:  customOrgDashboardLimit,
		}
		err := quotaService.Update(t.Context(), &orgCmd)
		require.NoError(t, err)

		t.Run("Should be able to get saved quota by org id and target", func(t *testing.T) {
			q, err := getQuotaBySrvTargetScope(t, quotaService, dashboards.QuotaTargetSrv, dashboards.QuotaTarget, quota.OrgScope, &quota.ScopeParameters{OrgID: o.ID})
			require.NoError(t, err)

			tag, err := q.Tag()
			require.NoError(t, err)
			require.Equal(t, customOrgDashboardLimit, q.Limit)
			require.Equal(t, existingOrgUsage[tag], q.Used)
		})
	})

	t.Run("Given saved user quota for org", func(t *testing.T) {
		// update quota for the created user and limit orgs to 1
		var customUserOrgsLimit int64 = 1
		userQuotaCmd := quota.UpdateQuotaCmd{
			UserID: u.ID,
			Target: org.OrgUserQuotaTarget,
			Limit:  customUserOrgsLimit,
		}
		err := quotaService.Update(t.Context(), &userQuotaCmd)
		require.NoError(t, err)

		t.Run("Should be able to get saved limit/usage for user orgs", func(t *testing.T) {
			q, err := getQuotaBySrvTargetScope(t, quotaService, quota.TargetSrv(org.QuotaTargetSrv), quota.Target(org.OrgUserQuotaTarget), quota.UserScope, &quota.ScopeParameters{UserID: u.ID})
			require.NoError(t, err)

			require.Equal(t, customUserOrgsLimit, q.Limit)
			require.Equal(t, int64(1), q.Used)
		})

		t.Run("Should be able to get default user orgs limit/usage for unknown user", func(t *testing.T) {
			var unknownUserID int64 = -1
			q, err := getQuotaBySrvTargetScope(t, quotaService, quota.TargetSrv(org.QuotaTargetSrv), quota.Target(org.OrgUserQuotaTarget), quota.UserScope, &quota.ScopeParameters{UserID: unknownUserID})
			require.NoError(t, err)

			tag, err := q.Tag()
			require.NoError(t, err)
			require.Equal(t, defaultUserLimits[tag], q.Limit)
			require.Equal(t, int64(0), q.Used)
		})

		t.Run("Should be able to quota list for user", func(t *testing.T) {
			result, err = quotaService.GetQuotasByScope(t.Context(), quota.UserScope, u.ID)
			require.NoError(t, err)
			require.Len(t, result, 1)
			for _, res := range result {
				tag, err := res.Tag()
				require.NoError(t, err)
				limit := defaultUserLimits[tag]
				used := existingUserUsage[tag]
				if res.Target == org.OrgUserQuotaTarget {
					limit = customUserOrgsLimit // customized quota limit.
					used = 1                    // one user in the created org
				}
				require.Equal(t, limit, res.Limit)
				require.Equal(t, used, res.Used)
			}
		})
	})

	t.Run("Should be able to global user quota", func(t *testing.T) {
		q, err := getQuotaBySrvTargetScope(t, quotaService, quota.TargetSrv(user.QuotaTargetSrv), quota.Target(user.QuotaTarget), quota.GlobalScope, &quota.ScopeParameters{})
		require.NoError(t, err)

		tag, err := q.Tag()
		require.NoError(t, err)
		require.Equal(t, defaultGlobalLimits[tag], q.Limit)
		require.Equal(t, int64(1), q.Used)
	})

	t.Run("Should be able to global org quota", func(t *testing.T) {
		q, err := getQuotaBySrvTargetScope(t, quotaService, quota.TargetSrv(org.QuotaTargetSrv), quota.Target(org.OrgQuotaTarget), quota.GlobalScope, &quota.ScopeParameters{})
		require.NoError(t, err)

		tag, err := q.Tag()
		require.NoError(t, err)
		require.Equal(t, defaultGlobalLimits[tag], q.Limit)
		require.Equal(t, int64(1), q.Used)
	})

	t.Run("Should be able to get zero used global alert quota when table does not exist (ngalert is not enabled - default case)", func(t *testing.T) {
		q, err := getQuotaBySrvTargetScope(t, quotaService, ngalertmodels.QuotaTargetSrv, ngalertmodels.QuotaTarget, quota.GlobalScope, &quota.ScopeParameters{})
		require.NoError(t, err)

		tag, err := q.Tag()
		require.NoError(t, err)
		require.Equal(t, defaultGlobalLimits[tag], q.Limit)
		require.Equal(t, int64(0), q.Used)
	})

	t.Run("Should be able to global dashboard quota", func(t *testing.T) {
		q, err := getQuotaBySrvTargetScope(t, quotaService, dashboards.QuotaTargetSrv, dashboards.QuotaTarget, quota.GlobalScope, &quota.ScopeParameters{})
		require.NoError(t, err)

		tag, err := q.Tag()
		require.NoError(t, err)
		require.Equal(t, defaultGlobalLimits[tag], q.Limit)
		require.Equal(t, int64(0), q.Used)
	})

	// related: https://github.com/grafana/grafana/issues/14342
	t.Run("Should org quota updating is successful even if it called multiple time", func(t *testing.T) {
		// update quota for the created org and limit users to 1
		var customOrgUserLimit int64 = 1
		orgCmd := quota.UpdateQuotaCmd{
			OrgID:  o.ID,
			Target: org.OrgUserQuotaTarget,
			Limit:  customOrgUserLimit,
		}
		err := quotaService.Update(t.Context(), &orgCmd)
		require.NoError(t, err)

		query, err := getQuotaBySrvTargetScope(t, quotaService, quota.TargetSrv(org.QuotaTargetSrv), quota.Target(org.OrgUserQuotaTarget), quota.OrgScope, &quota.ScopeParameters{OrgID: o.ID})
		require.NoError(t, err)
		require.Equal(t, customOrgUserLimit, query.Limit)

		// XXX: resolution of `Updated` column is 1sec, so this makes delay
		time.Sleep(1 * time.Second)

		customOrgUserLimit = 2
		orgCmd = quota.UpdateQuotaCmd{
			OrgID:  o.ID,
			Target: org.OrgUserQuotaTarget,
			Limit:  customOrgUserLimit,
		}
		err = quotaService.Update(t.Context(), &orgCmd)
		require.NoError(t, err)

		query, err = getQuotaBySrvTargetScope(t, quotaService, quota.TargetSrv(org.QuotaTargetSrv), quota.Target(org.OrgUserQuotaTarget), quota.OrgScope, &quota.ScopeParameters{OrgID: o.ID})
		require.NoError(t, err)
		require.Equal(t, customOrgUserLimit, query.Limit)
	})

	// related: https://github.com/grafana/grafana/issues/14342
	t.Run("Should user quota updating is successful even if it called multiple time", func(t *testing.T) {
		// update quota for the created org and limit users to 1
		var customUserOrgLimit int64 = 1
		userQuotaCmd := quota.UpdateQuotaCmd{
			UserID: u.ID,
			Target: org.OrgUserQuotaTarget,
			Limit:  customUserOrgLimit,
		}
		err := quotaService.Update(t.Context(), &userQuotaCmd)
		require.NoError(t, err)

		query, err := getQuotaBySrvTargetScope(t, quotaService, quota.TargetSrv(org.QuotaTargetSrv), quota.Target(org.OrgUserQuotaTarget), quota.UserScope, &quota.ScopeParameters{UserID: u.ID})
		require.NoError(t, err)
		require.Equal(t, customUserOrgLimit, query.Limit)

		// XXX: resolution of `Updated` column is 1sec, so this makes delay
		time.Sleep(1 * time.Second)

		customUserOrgLimit = 10
		userQuotaCmd = quota.UpdateQuotaCmd{
			UserID: u.ID,
			Target: org.OrgUserQuotaTarget,
			Limit:  customUserOrgLimit,
		}
		err = quotaService.Update(t.Context(), &userQuotaCmd)
		require.NoError(t, err)

		query, err = getQuotaBySrvTargetScope(t, quotaService, quota.TargetSrv(org.QuotaTargetSrv), quota.Target(org.OrgUserQuotaTarget), quota.UserScope, &quota.ScopeParameters{UserID: u.ID})
		require.NoError(t, err)
		require.Equal(t, customUserOrgLimit, query.Limit)
	})

	// TODO data_source, file
}

func getQuotaBySrvTargetScope(t *testing.T, quotaService quota.Service, srv quota.TargetSrv, target quota.Target, scope quota.Scope, scopeParams *quota.ScopeParameters) (quota.QuotaDTO, error) {
	t.Helper()

	var id int64
	switch scope {
	case quota.GlobalScope:
		id = 0
	case quota.OrgScope:
		id = scopeParams.OrgID
	case quota.UserScope:
		id = scopeParams.UserID
	}

	result, err := quotaService.GetQuotasByScope(t.Context(), scope, id)
	require.NoError(t, err)
	for _, r := range result {
		if r.Target != string(target) {
			continue
		}

		if r.Service != string(srv) {
			continue
		}

		if r.Scope != string(scope) {
			continue
		}

		require.Equal(t, r.OrgId, scopeParams.OrgID)
		require.Equal(t, r.UserId, scopeParams.UserID)
		return r, nil
	}
	return quota.QuotaDTO{}, err
}

func setupEnv(t *testing.T, sqlStore *sqlstore.SQLStore, cfg *setting.Cfg, b bus.Bus, quotaService quota.Service) {
	cfgProvider, err := configprovider.ProvideService(cfg)
	require.NoError(t, err)
	tracer := tracing.InitializeTracerForTest()
	_, err = apikeyimpl.ProvideService(legacysql.NewDatabaseProvider(sqlStore), cfg, quotaService)
	require.NoError(t, err)
	_, err = authimpl.ProvideUserAuthTokenService(t.Context(), legacysql.NewDatabaseProvider(sqlStore), nil, quotaService, fakes.NewFakeSecretsService(), cfgProvider, tracing.InitializeTracerForTest(), featuremgmt.WithFeatures())
	require.NoError(t, err)
	ac := acimpl.ProvideAccessControl(featuremgmt.WithFeatures())
	emptySearchResponse := &resourcepb.ResourceSearchResponse{TotalHits: 0}
	emptyStatsResponse := &resourcepb.ResourceStatsResponse{
		Stats: []*resourcepb.ResourceStatsResponse_Stats{{Count: 0}},
	}
	folderSearchMock := resource.NewMockResourceClient(t)
	folderSearchMock.On("Search", mock.Anything, mock.Anything, mock.Anything).Return(emptySearchResponse, nil).Maybe()
	folderSearchMock.On("GetStats", mock.Anything, mock.Anything, mock.Anything).Return(emptyStatsResponse, nil).Maybe()
	folderSvc := folderimpl.ProvideService(acmock.New(),
		nil, featuremgmt.WithFeatures(), supportbundlestest.NewFakeBundleService(), nil, cfg, nil, tracing.InitializeTracerForTest(), folderSearchMock, sort.ProvideService(), apiserver.WithoutRestConfig)
	orgService, err := orgimpl.ProvideService(legacysql.NewDatabaseProvider(sqlStore), cfg, quotaService)
	require.NoError(t, err)
	dashSearchMock := resource.NewMockResourceClient(t)
	dashSearchMock.On("Search", mock.Anything, mock.Anything, mock.Anything).Return(emptySearchResponse, nil).Maybe()
	dashSearchMock.On("GetStats", mock.Anything, mock.Anything, mock.Anything).Return(emptyStatsResponse, nil).Maybe()
	dashService, err := dashService.ProvideDashboardServiceImpl(
		cfg,
		sqlStore,
		iamapi.Features{},
		acmock.NewMockedPermissionsService(),
		ac,
		actest.FakeService{},
		folderSvc,
		nil,
		quotaService,
		orgService,
		nil,
		dualwrite.ProvideTestService(),
		serverlock.ProvideService(legacysql.NewDatabaseProvider(sqlStore), tracing.InitializeTracerForTest()),
		kvstore.NewFakeKVStore(),
		dashclient.NewK8sClientWithFallback(
			cfg,
			client.MockTestRestConfig{},
			nil,
			dashSearchMock,
			sort.ProvideService(),
			dualwrite.ProvideTestService(),
			nil,
			featuremgmt.WithFeatures(),
		),
	)
	require.NoError(t, err)
	dashService.RegisterDashboardPermissions(acmock.NewMockedPermissionsService())
	secretsService := secretsmng.SetupTestService(t, fakes.NewFakeSecretsStore())
	secretsStore := secretskvs.NewSQLSecretsKVStore(legacysql.NewDatabaseProvider(sqlStore), secretsService, log.New("test.logger"))
	dsRetriever := dsservice.ProvideDataSourceRetriever(sqlStore, featuremgmt.WithFeatures())
	_, err = dsservice.ProvideService(sqlStore, secretsService, secretsStore, cfg, featuremgmt.WithFeatures(), acmock.New(), acmock.NewMockedPermissionsService(),
		quotaService, &pluginstore.FakePluginStore{}, dsRetriever, nil)
	require.NoError(t, err)
	m := metrics.NewNGAlert(prometheus.NewRegistry())

	alertingStore, err := ngstore.ProvideDBStore(sqlStore)
	require.NoError(t, err)
	provenanceStore := ngprovenance.ProvideProvenanceStore(featuremgmt.WithFeatures(), sqlStore)
	ruleStore, err := ngrules.ProvideRuleStore(cfg, featuremgmt.WithFeatures(), sqlStore, &foldertest.FakeService{}, ac, provenanceStore)
	require.NoError(t, err)
	ruleService, err := ngrulesvc.ProvideService(ruleStore, &foldertest.FakeService{})
	require.NoError(t, err)
	cfg.UnifiedAlerting.InitializationTimeout = 30 * time.Second
	_, err = ngalert.ProvideService(
		cfg, featuremgmt.WithFeatures(), nil, nil, routing.NewRouteRegister(), sqlStore, ngalertfakes.NewFakeKVStore(t), nil, nil, ngalertprovisioning.NoopRuleMutationValidator{}, quotaService,
		secretsService, nil, m, &foldertest.FakeService{}, &acmock.Mock{}, &dashboards.FakeDashboardService{}, nil, b, &acmock.Mock{},
		annotationstest.NewFakeAnnotationsRepo(), &pluginstore.FakePluginStore{}, tracer, alertingStore, ruleService, ruleStore, provenanceStore, httpclient.NewProvider(), nil, ngalertfakes.NewFakeReceiverPermissionsService(), ngalertfakes.NewFakeRoutePermissionsService(), ngalertfakes.NewFakeFolderPermissionsService(), usertest.NewUserServiceFake(), orgtest.NewOrgServiceFake(),
		nil, // clientGenerator
		nil, // cfgProvider
	)
	require.NoError(t, err)
}
