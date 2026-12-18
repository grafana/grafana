package datasourcecheck

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"testing"

	"github.com/grafana/grafana-app-sdk/logging"
	"github.com/grafana/grafana-plugin-sdk-go/backend"
	advisor "github.com/grafana/grafana/apps/advisor/pkg/apis/advisor/v0alpha1"
	"github.com/grafana/grafana/apps/advisor/pkg/app/checks"
	"github.com/grafana/grafana/apps/advisor/pkg/app/metrics"
	"github.com/grafana/grafana/pkg/apimachinery/identity"
	"github.com/grafana/grafana/pkg/components/simplejson"
	"github.com/grafana/grafana/pkg/plugins"
	"github.com/grafana/grafana/pkg/plugins/repo"
	"github.com/grafana/grafana/pkg/services/datasources"
	"github.com/grafana/grafana/pkg/services/pluginsintegration/pluginstore"
	"github.com/grafana/grafana/pkg/services/user"
	"github.com/prometheus/client_golang/prometheus/testutil"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// runChecks executes all steps for all items and returns the failures
func runChecks(check *check) ([]advisor.CheckReportFailure, error) {
	ctx := identity.WithRequester(context.Background(), &user.SignedInUser{})
	items, err := check.Items(ctx)
	if err != nil {
		return nil, err
	}

	failures := []advisor.CheckReportFailure{}
	err = check.Init(ctx)
	if err != nil {
		return nil, err
	}
	for _, step := range check.Steps() {
		for _, item := range items {
			stepFailures, err := step.Run(ctx, logging.DefaultLogger, &advisor.CheckSpec{}, item)
			if err != nil {
				return nil, err
			}
			if len(stepFailures) > 0 {
				failures = append(failures, stepFailures...)
			}
		}
	}

	return failures, nil
}

func TestCheck_Run(t *testing.T) {
	t.Run("should return no failures when all datasources are healthy", func(t *testing.T) {
		datasources := []*datasources.DataSource{
			{UID: "valid-uid-1", Type: "prometheus", Name: "Prometheus"},
			{UID: "valid-uid-2", Type: "mysql", Name: "MySQL"},
		}

		mockDatasourceSvc := &MockDatasourceSvc{dss: datasources}
		mockPluginContextProvider := &MockPluginContextProvider{pCtx: backend.PluginContext{}}
		mockPluginClient := &MockPluginClient{res: &backend.CheckHealthResult{Status: backend.HealthStatusOk}}
		mockPluginRepo := &MockPluginRepo{plugins: []repo.PluginInfo{
			{ID: 1, Slug: "prometheus", Status: "active"},
			{ID: 2, Slug: "mysql", Status: "active"},
		}}
		mockPluginStore := &MockPluginStore{exists: true}

		check := &check{
			DatasourceSvc: mockDatasourceSvc,
			PluginRepo:    mockPluginRepo,
			PluginStore:   mockPluginStore,
			healthChecker: &checks.HealthCheckerImpl{
				PluginContextProvider: mockPluginContextProvider,
				PluginClient:          mockPluginClient,
			},
		}

		failures, err := runChecks(check)
		assert.NoError(t, err)
		assert.Empty(t, failures)
	})

	t.Run("should return failures when datasource UID is invalid", func(t *testing.T) {
		datasources := []*datasources.DataSource{
			{UID: "invalid uid", Type: "prometheus", Name: "Prometheus"},
		}

		mockDatasourceSvc := &MockDatasourceSvc{dss: datasources}
		mockPluginContextProvider := &MockPluginContextProvider{pCtx: backend.PluginContext{}}
		mockPluginClient := &MockPluginClient{res: &backend.CheckHealthResult{Status: backend.HealthStatusOk}}
		mockPluginRepo := &MockPluginRepo{plugins: []repo.PluginInfo{
			{ID: 1, Slug: "prometheus", Status: "active"},
		}}
		mockPluginStore := &MockPluginStore{exists: true}

		check := &check{
			DatasourceSvc: mockDatasourceSvc,
			PluginRepo:    mockPluginRepo,
			PluginStore:   mockPluginStore,
			healthChecker: &checks.HealthCheckerImpl{
				PluginContextProvider: mockPluginContextProvider,
				PluginClient:          mockPluginClient,
			},
		}

		failures, err := runChecks(check)
		assert.NoError(t, err)
		assert.Len(t, failures, 1)
		assert.Equal(t, "uid-validation", failures[0].StepID)
	})

	t.Run("should return failures when datasource health check fails", func(t *testing.T) {
		datasources := []*datasources.DataSource{
			{UID: "valid-uid-1", Type: "prometheus", Name: "Prometheus"},
		}

		mockDatasourceSvc := &MockDatasourceSvc{dss: datasources}
		mockPluginContextProvider := &MockPluginContextProvider{pCtx: backend.PluginContext{}}
		mockPluginClient := &MockPluginClient{res: &backend.CheckHealthResult{Status: backend.HealthStatusError, Message: "test message"}}
		mockPluginRepo := &MockPluginRepo{plugins: []repo.PluginInfo{
			{ID: 1, Slug: "prometheus", Status: "active"},
		}}
		mockPluginStore := &MockPluginStore{exists: true}

		check := &check{
			DatasourceSvc: mockDatasourceSvc,
			PluginRepo:    mockPluginRepo,
			PluginStore:   mockPluginStore,
			healthChecker: &checks.HealthCheckerImpl{
				PluginContextProvider: mockPluginContextProvider,
				PluginClient:          mockPluginClient,
			},
		}

		failures, err := runChecks(check)
		assert.NoError(t, err)
		assert.Len(t, failures, 1)
		assert.Equal(t, "health-check", failures[0].StepID)
		assert.Contains(t, *failures[0].MoreInfo, "test message")
	})

	t.Run("should skip health check when datasource plugin is frontend-only", func(t *testing.T) {
		datasources := []*datasources.DataSource{
			{UID: "valid-uid-1", Type: "prometheus", Name: "Prometheus"},
		}

		mockDatasourceSvc := &MockDatasourceSvc{dss: datasources}
		mockPluginContextProvider := &MockPluginContextProvider{pCtx: backend.PluginContext{}}
		mockPluginClient := &MockPluginClient{res: &backend.CheckHealthResult{Status: backend.HealthStatusError, Message: "should not run"}}
		mockPluginRepo := &MockPluginRepo{plugins: []repo.PluginInfo{
			{ID: 1, Slug: "prometheus", Status: "active"},
		}}
		mockPluginStore := &MockPluginStore{exists: true, frontendOnly: true}

		check := &check{
			DatasourceSvc: mockDatasourceSvc,
			PluginRepo:    mockPluginRepo,
			PluginStore:   mockPluginStore,
			healthChecker: &checks.HealthCheckerImpl{
				PluginContextProvider: mockPluginContextProvider,
				PluginClient:          mockPluginClient,
			},
		}

		failures, err := runChecks(check)
		assert.NoError(t, err)
		assert.Empty(t, failures)
	})

	t.Run("should skip health check when datasource uses Forward OAuth Identity", func(t *testing.T) {
		jsonData := simplejson.New()
		jsonData.Set("oauthPassThru", true)
		datasources := []*datasources.DataSource{
			{UID: "valid-uid-1", Type: "prometheus", Name: "Prometheus", JsonData: jsonData},
		}

		mockDatasourceSvc := &MockDatasourceSvc{dss: datasources}
		mockPluginContextProvider := &MockPluginContextProvider{pCtx: backend.PluginContext{}}
		mockPluginClient := &MockPluginClient{res: &backend.CheckHealthResult{Status: backend.HealthStatusError, Message: "should not run"}}
		mockPluginRepo := &MockPluginRepo{plugins: []repo.PluginInfo{
			{ID: 1, Slug: "prometheus", Status: "active"},
		}}
		mockPluginStore := &MockPluginStore{exists: true}

		check := &check{
			DatasourceSvc: mockDatasourceSvc,
			PluginRepo:    mockPluginRepo,
			PluginStore:   mockPluginStore,
			healthChecker: &checks.HealthCheckerImpl{
				PluginContextProvider: mockPluginContextProvider,
				PluginClient:          mockPluginClient,
			},
		}

		failures, err := runChecks(check)
		assert.NoError(t, err)
		assert.Empty(t, failures)
	})

	t.Run("should skip health check when plugin does not support backend health checks", func(t *testing.T) {
		datasources := []*datasources.DataSource{
			{UID: "valid-uid-1", Type: "prometheus", Name: "Prometheus"},
		}
		mockDatasourceSvc := &MockDatasourceSvc{dss: datasources}
		mockPluginContextProvider := &MockPluginContextProvider{pCtx: backend.PluginContext{}}
		mockPluginClient := &MockPluginClient{err: plugins.ErrMethodNotImplemented}
		mockPluginRepo := &MockPluginRepo{plugins: []repo.PluginInfo{
			{ID: 1, Slug: "prometheus", Status: "active"},
		}}
		mockPluginStore := &MockPluginStore{exists: true}

		check := &check{
			DatasourceSvc: mockDatasourceSvc,
			PluginRepo:    mockPluginRepo,
			PluginStore:   mockPluginStore,
			healthChecker: &checks.HealthCheckerImpl{
				PluginContextProvider: mockPluginContextProvider,
				PluginClient:          mockPluginClient,
			},
		}

		failures, err := runChecks(check)
		assert.NoError(t, err)
		assert.Empty(t, failures)
	})

	t.Run("should not return failure when plugin is not installed", func(t *testing.T) {
		datasources := []*datasources.DataSource{
			{UID: "valid-uid-1", Type: "prometheus", Name: "Prometheus"},
		}
		mockDatasourceSvc := &MockDatasourceSvc{dss: datasources}
		mockPluginContextProvider := &MockPluginContextProvider{pCtx: backend.PluginContext{}}
		mockPluginClient := &MockPluginClient{err: plugins.ErrPluginNotRegistered}
		mockPluginRepo := &MockPluginRepo{plugins: []repo.PluginInfo{
			{ID: 1, Slug: "prometheus", Status: "active"},
		}}
		mockPluginStore := &MockPluginStore{exists: true}

		check := &check{
			DatasourceSvc: mockDatasourceSvc,
			PluginRepo:    mockPluginRepo,
			PluginStore:   mockPluginStore,
			healthChecker: &checks.HealthCheckerImpl{
				PluginContextProvider: mockPluginContextProvider,
				PluginClient:          mockPluginClient,
			},
		}

		failures, err := runChecks(check)
		assert.NoError(t, err)
		assert.Len(t, failures, 0)
	})

	t.Run("should return failure when plugin is not installed and the plugin is available in the repo", func(t *testing.T) {
		datasources := []*datasources.DataSource{
			{UID: "valid-uid-1", Type: "prometheus", Name: "Prometheus"},
		}
		mockDatasourceSvc := &MockDatasourceSvc{dss: datasources}
		mockPluginContextProvider := &MockPluginContextProvider{pCtx: backend.PluginContext{}}
		mockPluginClient := &MockPluginClient{res: &backend.CheckHealthResult{Status: backend.HealthStatusOk}}
		mockPluginRepo := &MockPluginRepo{plugins: []repo.PluginInfo{
			{ID: 1, Slug: "prometheus", Status: "active"},
		}}
		mockPluginStore := &MockPluginStore{exists: false}

		check := &check{
			DatasourceSvc: mockDatasourceSvc,
			PluginRepo:    mockPluginRepo,
			PluginStore:   mockPluginStore,
			healthChecker: &checks.HealthCheckerImpl{
				PluginContextProvider: mockPluginContextProvider,
				PluginClient:          mockPluginClient,
			},
		}

		failures, err := runChecks(check)
		assert.NoError(t, err)
		assert.Len(t, failures, 1)
		assert.Equal(t, MissingPluginStepID, failures[0].StepID)
		assert.Len(t, failures[0].Links, 2)
	})

	t.Run("should return failure when plugin is not installed and the plugin is not available in the repo", func(t *testing.T) {
		datasources := []*datasources.DataSource{
			{UID: "valid-uid-1", Type: "prometheus", Name: "Prometheus"},
		}
		mockDatasourceSvc := &MockDatasourceSvc{dss: datasources}
		mockPluginContextProvider := &MockPluginContextProvider{pCtx: backend.PluginContext{}}
		mockPluginClient := &MockPluginClient{res: &backend.CheckHealthResult{Status: backend.HealthStatusOk}}
		mockPluginRepo := &MockPluginRepo{plugins: []repo.PluginInfo{}}
		mockPluginStore := &MockPluginStore{exists: false}

		check := &check{
			DatasourceSvc: mockDatasourceSvc,
			PluginRepo:    mockPluginRepo,
			PluginStore:   mockPluginStore,
			healthChecker: &checks.HealthCheckerImpl{
				PluginContextProvider: mockPluginContextProvider,
				PluginClient:          mockPluginClient,
			},
		}

		failures, err := runChecks(check)
		assert.NoError(t, err)
		assert.Len(t, failures, 1)
		assert.Equal(t, MissingPluginStepID, failures[0].StepID)
		assert.Len(t, failures[0].Links, 1)
	})

	t.Run("should return failure when prometheus datasource uses SigV4 auth", func(t *testing.T) {
		jsonData := simplejson.New()
		jsonData.Set("sigV4Auth", true)
		datasources := []*datasources.DataSource{
			{UID: "valid-uid-1", Type: "prometheus", Name: "Prometheus", JsonData: jsonData},
		}
		mockDatasourceSvc := &MockDatasourceSvc{dss: datasources}
		mockPluginContextProvider := &MockPluginContextProvider{pCtx: backend.PluginContext{}}
		mockPluginClient := &MockPluginClient{res: &backend.CheckHealthResult{Status: backend.HealthStatusOk}}
		mockPluginRepo := &MockPluginRepo{plugins: []repo.PluginInfo{
			{ID: 1, Slug: "prometheus", Status: "active"},
			{ID: 2, Slug: "grafana-amazonprometheus-datasource", Status: "active"},
		}}
		mockPluginStore := &MockPluginStore{exists: true}

		check := &check{
			DatasourceSvc:  mockDatasourceSvc,
			PluginRepo:     mockPluginRepo,
			PluginStore:    mockPluginStore,
			GrafanaVersion: "11.0.0",
			healthChecker: &checks.HealthCheckerImpl{
				PluginContextProvider: mockPluginContextProvider,
				PluginClient:          mockPluginClient,
			},
		}

		failures, err := runChecks(check)
		assert.NoError(t, err)
		assert.Len(t, failures, 1)
		assert.Equal(t, PromDepAuthStepID, failures[0].StepID)
		assert.Contains(t, failures[0].Links, checks.NewErrorLink("view-sigv4-docs", "https://grafana.com/docs/grafana-cloud/connect-externally-hosted/data-sources/prometheus/configure/aws-authentication/"))
	})

	t.Run("should return failure when prometheus datasource uses Azure auth", func(t *testing.T) {
		jsonData := simplejson.New()
		jsonData.Set("azureCredentials", map[string]interface{}{"authType": "msi"})
		datasources := []*datasources.DataSource{
			{UID: "valid-uid-1", Type: "prometheus", Name: "Prometheus", JsonData: jsonData},
		}
		mockDatasourceSvc := &MockDatasourceSvc{dss: datasources}
		mockPluginContextProvider := &MockPluginContextProvider{pCtx: backend.PluginContext{}}
		mockPluginClient := &MockPluginClient{res: &backend.CheckHealthResult{Status: backend.HealthStatusOk}}
		mockPluginRepo := &MockPluginRepo{plugins: []repo.PluginInfo{
			{ID: 1, Slug: "prometheus", Status: "active"},
			{ID: 2, Slug: "grafana-azureprometheus-datasource", Status: "active"},
		}}
		mockPluginStore := &MockPluginStore{exists: true}

		check := &check{
			DatasourceSvc:  mockDatasourceSvc,
			PluginRepo:     mockPluginRepo,
			PluginStore:    mockPluginStore,
			GrafanaVersion: "11.0.0",
			healthChecker: &checks.HealthCheckerImpl{
				PluginContextProvider: mockPluginContextProvider,
				PluginClient:          mockPluginClient,
			},
		}

		failures, err := runChecks(check)
		assert.NoError(t, err)
		assert.Len(t, failures, 1)
		assert.Equal(t, PromDepAuthStepID, failures[0].StepID)
		assert.Contains(t, failures[0].Links, checks.NewErrorLink("view-azure-auth-docs", "https://grafana.com/docs/grafana-cloud/connect-externally-hosted/data-sources/prometheus/configure/azure-authentication/"))
	})

	t.Run("should not return failure when prometheus datasource does not use deprecated auth", func(t *testing.T) {
		jsonData := simplejson.New()
		datasources := []*datasources.DataSource{
			{UID: "valid-uid-1", Type: "prometheus", Name: "Prometheus", JsonData: jsonData},
		}
		mockDatasourceSvc := &MockDatasourceSvc{dss: datasources}
		mockPluginContextProvider := &MockPluginContextProvider{pCtx: backend.PluginContext{}}
		mockPluginClient := &MockPluginClient{res: &backend.CheckHealthResult{Status: backend.HealthStatusOk}}
		mockPluginRepo := &MockPluginRepo{plugins: []repo.PluginInfo{
			{ID: 1, Slug: "prometheus", Status: "active"},
		}}
		mockPluginStore := &MockPluginStore{exists: true}

		check := &check{
			DatasourceSvc:  mockDatasourceSvc,
			PluginRepo:     mockPluginRepo,
			PluginStore:    mockPluginStore,
			GrafanaVersion: "11.0.0",
			healthChecker: &checks.HealthCheckerImpl{
				PluginContextProvider: mockPluginContextProvider,
				PluginClient:          mockPluginClient,
			},
		}

		failures, err := runChecks(check)
		assert.NoError(t, err)
		assert.Empty(t, failures)
	})

	t.Run("should exclude deprecated plugins when IncludeDeprecated is false", func(t *testing.T) {
		datasources := []*datasources.DataSource{
			{UID: "valid-uid-1", Type: "test-plugin", Name: "Test Plugin"},
		}
		mockDatasourceSvc := &MockDatasourceSvc{dss: datasources}
		mockPluginContextProvider := &MockPluginContextProvider{pCtx: backend.PluginContext{}}
		mockPluginClient := &MockPluginClient{res: &backend.CheckHealthResult{Status: backend.HealthStatusOk}}
		mockPluginRepo := &MockPluginRepo{
			plugins: []repo.PluginInfo{
				{ID: 1, Slug: "test-plugin", Status: "deprecated"},
			},
		}
		mockPluginStore := &MockPluginStore{exists: false}

		check := &check{
			DatasourceSvc:  mockDatasourceSvc,
			PluginRepo:     mockPluginRepo,
			PluginStore:    mockPluginStore,
			GrafanaVersion: "11.0.0",
			healthChecker: &checks.HealthCheckerImpl{
				PluginContextProvider: mockPluginContextProvider,
				PluginClient:          mockPluginClient,
			},
		}

		failures, err := runChecks(check)
		assert.NoError(t, err)
		assert.Len(t, failures, 1)
		assert.Equal(t, MissingPluginStepID, failures[0].StepID)
		// Should have only 1 link (delete datasource) since deprecated plugin is excluded
		assert.Len(t, failures[0].Links, 1)
	})
}

func TestCheck_Steps_MongoDBVersion(t *testing.T) {
	hasMongoStep := func(c checks.Check) bool {
		return slices.ContainsFunc(c.Steps(), func(s checks.Step) bool { return s.ID() == MongoDBVersionStepID })
	}

	t.Run("omits the step when no version getter is configured", func(t *testing.T) {
		c := New(&MockDatasourceSvc{}, &MockPluginStore{}, &MockPluginRepo{}, "", &checks.HealthCheckerImpl{})
		assert.False(t, hasMongoStep(c))
	})

	t.Run("includes the step when a version getter is configured", func(t *testing.T) {
		c := New(&MockDatasourceSvc{}, &MockPluginStore{}, &MockPluginRepo{}, "", &checks.HealthCheckerImpl{},
			WithMongoDBVersionGetter(&mockMongoDBVersionGetter{}, false))
		assert.True(t, hasMongoStep(c))
	})
}

func TestMongoDBVersionStep_Run(t *testing.T) {
	mongoDS := func() *datasources.DataSource {
		return &datasources.DataSource{UID: "mongo-uid", Type: mongoDBPluginID, Name: "Mongo"}
	}
	queryErrors := func(reason string) float64 {
		return testutil.ToFloat64(metrics.MongoDBVersionQueryErrorsTotal.WithLabelValues(reason))
	}
	allQueryErrors := func() float64 {
		return queryErrors(metrics.MongoDBVersionReasonQueryFailed) +
			queryErrors(metrics.MongoDBVersionReasonUnparseable) +
			queryErrors(metrics.MongoDBVersionReasonUnsupported)
	}
	run := func(t *testing.T, step *mongoDBVersionStep, ds *datasources.DataSource) []advisor.CheckReportFailure {
		t.Helper()
		if step.pluginStore == nil {
			step.pluginStore = &MockPluginStore{exists: true}
		}
		ctx := identity.WithRequester(t.Context(), &user.SignedInUser{})
		failures, err := step.Run(ctx, logging.DefaultLogger, &advisor.CheckSpec{}, ds)
		require.NoError(t, err)
		return failures
	}
	linkURLs := func(f advisor.CheckReportFailure) []string {
		urls := make([]string, 0, len(f.Links))
		for _, l := range f.Links {
			urls = append(urls, l.Url)
		}
		return urls
	}
	editURL := "/connections/datasources/edit/mongo-uid"

	t.Run("ignores non-MongoDB data sources without querying", func(t *testing.T) {
		getter := &mockMongoDBVersionGetter{version: "5.0.0"}
		failures := run(t, &mongoDBVersionStep{versionGetter: getter}, &datasources.DataSource{UID: "p", Type: "prometheus"})
		assert.Empty(t, failures)
		assert.Zero(t, getter.calls)
	})

	t.Run("no failure and no query error when the plugin is not installed", func(t *testing.T) {
		before := allQueryErrors()
		getter := &mockMongoDBVersionGetter{err: errors.New("plugin not found")}
		failures := run(t, &mongoDBVersionStep{versionGetter: getter, pluginStore: &MockPluginStore{exists: false}}, mongoDS())
		assert.Empty(t, failures)
		assert.Zero(t, getter.calls)
		after := allQueryErrors()
		assert.Equal(t, before, after)
	})

	t.Run("warns without querying when the data source uses Forward OAuth Identity", func(t *testing.T) {
		ds := mongoDS()
		ds.JsonData = simplejson.New()
		ds.JsonData.Set("oauthPassThru", true)
		before := queryErrors(metrics.MongoDBVersionReasonUnsupported)
		getter := &mockMongoDBVersionGetter{version: "7.0.0"}
		failures := run(t, &mongoDBVersionStep{versionGetter: getter}, ds)
		require.Len(t, failures, 1)
		assert.Equal(t, advisor.CheckReportFailureSeverityHigh, failures[0].Severity)
		assert.Contains(t, *failures[0].MoreInfo, "Unable to determine the MongoDB server version")
		assert.Zero(t, getter.calls)
		assert.Equal(t, before+1, queryErrors(metrics.MongoDBVersionReasonUnsupported))
	})

	for _, version := range []string{"7.0.0", "7.0.14", "8.0.4"} {
		t.Run("no failure for supported version "+version, func(t *testing.T) {
			failures := run(t, &mongoDBVersionStep{versionGetter: &mockMongoDBVersionGetter{version: version}}, mongoDS())
			assert.Empty(t, failures)
		})
	}

	for _, version := range []string{"6.0.14", "5.0.0"} {
		t.Run("high severity failure for unsupported version "+version, func(t *testing.T) {
			before := allQueryErrors()
			failures := run(t, &mongoDBVersionStep{versionGetter: &mockMongoDBVersionGetter{version: version}}, mongoDS())
			require.Len(t, failures, 1)
			assert.Equal(t, MongoDBVersionStepID, failures[0].StepID)
			assert.Equal(t, advisor.CheckReportFailureSeverityHigh, failures[0].Severity)
			assert.Equal(t, "mongo-uid", failures[0].ItemID)
			assert.Contains(t, *failures[0].MoreInfo, version)
			after := allQueryErrors()
			assert.Equal(t, before, after, "a confirmed old version is not a query error")
		})
	}

	t.Run("warns and counts a query error when the query fails, without exposing the error", func(t *testing.T) {
		before := queryErrors(metrics.MongoDBVersionReasonQueryFailed)
		failures := run(t, &mongoDBVersionStep{versionGetter: &mockMongoDBVersionGetter{err: errors.New("dial tcp 10.0.0.1:443: connection refused")}}, mongoDS())
		require.Len(t, failures, 1)
		assert.Equal(t, advisor.CheckReportFailureSeverityHigh, failures[0].Severity)
		assert.Contains(t, *failures[0].MoreInfo, "Unable to determine the MongoDB server version")
		assert.NotContains(t, *failures[0].MoreInfo, "10.0.0.1")
		assert.Equal(t, before+1, queryErrors(metrics.MongoDBVersionReasonQueryFailed))
	})

	t.Run("warns and counts as unsupported when the getter can't query this configuration", func(t *testing.T) {
		beforeUnsupported := queryErrors(metrics.MongoDBVersionReasonUnsupported)
		beforeFailed := queryErrors(metrics.MongoDBVersionReasonQueryFailed)
		getter := &mockMongoDBVersionGetter{err: fmt.Errorf("uses LBAC: %w", checks.ErrMongoDBVersionUnverifiable)}
		failures := run(t, &mongoDBVersionStep{versionGetter: getter}, mongoDS())
		require.Len(t, failures, 1)
		assert.Equal(t, advisor.CheckReportFailureSeverityHigh, failures[0].Severity)
		assert.NotContains(t, *failures[0].MoreInfo, "LBAC")
		assert.Equal(t, beforeUnsupported+1, queryErrors(metrics.MongoDBVersionReasonUnsupported))
		assert.Equal(t, beforeFailed, queryErrors(metrics.MongoDBVersionReasonQueryFailed))
	})

	t.Run("warns and counts a query error when the version can't be parsed", func(t *testing.T) {
		before := queryErrors(metrics.MongoDBVersionReasonUnparseable)
		failures := run(t, &mongoDBVersionStep{versionGetter: &mockMongoDBVersionGetter{version: "not-a-version"}}, mongoDS())
		require.Len(t, failures, 1)
		assert.Equal(t, advisor.CheckReportFailureSeverityHigh, failures[0].Severity)
		assert.Equal(t, before+1, queryErrors(metrics.MongoDBVersionReasonUnparseable))
	})

	t.Run("no failure and no query error when the getter skips the data source", func(t *testing.T) {
		before := allQueryErrors()
		getter := &mockMongoDBVersionGetter{err: fmt.Errorf("no query route: %w", checks.ErrMongoDBVersionCheckSkipped)}
		failures := run(t, &mongoDBVersionStep{versionGetter: getter}, mongoDS())
		assert.Empty(t, failures)
		assert.Equal(t, 1, getter.calls)
		after := allQueryErrors()
		assert.Equal(t, before, after)
	})

	t.Run("self-managed links point at the data source and the docs", func(t *testing.T) {
		for _, getter := range []*mockMongoDBVersionGetter{{version: "6.0.0"}, {err: errors.New("boom")}} {
			failures := run(t, &mongoDBVersionStep{versionGetter: getter, isCloud: false}, mongoDS())
			require.Len(t, failures, 1)
			assert.ElementsMatch(t, []string{editURL, mongoDBPluginDocsURL}, linkURLs(failures[0]))
		}
	})

	t.Run("cloud links only point at the docs", func(t *testing.T) {
		for _, getter := range []*mockMongoDBVersionGetter{{version: "6.0.0"}, {err: errors.New("boom")}} {
			failures := run(t, &mongoDBVersionStep{versionGetter: getter, isCloud: true}, mongoDS())
			require.Len(t, failures, 1)
			assert.Equal(t, []string{mongoDBPluginDocsURL}, linkURLs(failures[0]))
		}
	})
}

type mockMongoDBVersionGetter struct {
	version string
	err     error
	calls   int
}

func (m *mockMongoDBVersionGetter) GetMongoDBVersion(context.Context, *datasources.DataSource) (string, error) {
	m.calls++
	return m.version, m.err
}

func TestCanBeInstalled_CacheConsistency(t *testing.T) {
	t.Run("cached result should match initial result when plugin is available in repo", func(t *testing.T) {
		mockPluginStore := &MockPluginStore{exists: false}
		mockPluginRepo := &MockPluginRepo{plugins: []repo.PluginInfo{
			{ID: 1, Slug: "my-plugin", Status: "active"},
		}}

		c := &check{
			PluginStore:               mockPluginStore,
			PluginRepo:                mockPluginRepo,
			GrafanaVersion:            "11.0.0",
			pluginCanBeInstalledCache: make(map[string]bool),
		}

		ctx := t.Context()

		first, err := c.canBeInstalled(ctx, "my-plugin")
		assert.NoError(t, err)
		assert.True(t, first, "first call: plugin available in repo should return true")

		second, err := c.canBeInstalled(ctx, "my-plugin")
		assert.NoError(t, err)
		assert.True(t, second, "second (cached) call should also return true")
	})
}

func TestCheck_Item(t *testing.T) {
	t.Run("should return nil when datasource is not found", func(t *testing.T) {
		mockDatasourceSvc := &MockDatasourceSvc{dss: []*datasources.DataSource{}}
		check := &check{
			DatasourceSvc: mockDatasourceSvc,
		}
		ctx := identity.WithRequester(t.Context(), &user.SignedInUser{})
		item, err := check.Item(ctx, "invalid-uid")
		assert.NoError(t, err)
		assert.Nil(t, item)
	})
}

type MockDatasourceSvc struct {
	datasources.DataSourceService

	dss []*datasources.DataSource
}

func (m *MockDatasourceSvc) GetDataSources(context.Context, *datasources.GetDataSourcesQuery) ([]*datasources.DataSource, error) {
	return m.dss, nil
}

func (m *MockDatasourceSvc) GetDataSource(context.Context, *datasources.GetDataSourceQuery) (*datasources.DataSource, error) {
	if len(m.dss) == 0 {
		return nil, datasources.ErrDataSourceNotFound
	}
	return m.dss[0], nil
}

type MockPluginContextProvider struct {
	pCtx backend.PluginContext
}

func (m *MockPluginContextProvider) GetWithDataSource(context.Context, string, identity.Requester, *datasources.DataSource) (backend.PluginContext, error) {
	return m.pCtx, nil
}

type MockPluginClient struct {
	plugins.Client

	res *backend.CheckHealthResult
	err error
}

func (m *MockPluginClient) CheckHealth(context.Context, *backend.CheckHealthRequest) (*backend.CheckHealthResult, error) {
	return m.res, m.err
}

type MockPluginStore struct {
	pluginstore.Store

	exists       bool
	frontendOnly bool
}

func (m *MockPluginStore) Plugin(context.Context, string) (pluginstore.Plugin, bool) {
	if !m.exists {
		return pluginstore.Plugin{}, false
	}

	return pluginstore.Plugin{
		JSONData: plugins.JSONData{
			Backend: !m.frontendOnly,
		},
	}, true
}

type MockPluginRepo struct {
	repo.Service

	plugins []repo.PluginInfo
}

func (m *MockPluginRepo) GetPluginsInfo(_ context.Context, options repo.GetPluginsInfoOptions, _ repo.CompatOpts) ([]repo.PluginInfo, error) {
	plugins := slices.Collect(func(yield func(repo.PluginInfo) bool) {
		for _, plugin := range m.plugins {
			// Filter out deprecated plugins if IncludeDeprecated is false
			if !options.IncludeDeprecated && plugin.Status == "deprecated" {
				continue
			}
			if !yield(plugin) {
				return
			}
		}
	})
	return plugins, nil
}
