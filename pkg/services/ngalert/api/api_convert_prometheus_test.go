package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/grafana/grafana-app-sdk/resource"
	"github.com/open-feature/go-sdk/openfeature"
	"github.com/open-feature/go-sdk/openfeature/memprovider"
	"github.com/prometheus/client_golang/prometheus"
	prommodel "github.com/prometheus/common/model"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.yaml.in/yaml/v3"

	"github.com/grafana/grafana/apps/alerting/rules/pkg/apis/alerting/v1beta1"
	"github.com/grafana/grafana/pkg/api/response"
	"github.com/grafana/grafana/pkg/apimachinery/errutil"
	"github.com/grafana/grafana/pkg/apimachinery/identity"
	"github.com/grafana/grafana/pkg/apimachinery/utils"
	"github.com/grafana/grafana/pkg/expr"
	"github.com/grafana/grafana/pkg/infra/log"
	ac "github.com/grafana/grafana/pkg/services/accesscontrol"
	contextmodel "github.com/grafana/grafana/pkg/services/contexthandler/model"
	"github.com/grafana/grafana/pkg/services/datasources"
	dsfakes "github.com/grafana/grafana/pkg/services/datasources/fakes"
	"github.com/grafana/grafana/pkg/services/featuremgmt"
	"github.com/grafana/grafana/pkg/services/folder"
	"github.com/grafana/grafana/pkg/services/folder/foldertest"
	acfakes "github.com/grafana/grafana/pkg/services/ngalert/accesscontrol/fakes"
	apimodels "github.com/grafana/grafana/pkg/services/ngalert/api/tooling/definitions"
	"github.com/grafana/grafana/pkg/services/ngalert/metrics"
	"github.com/grafana/grafana/pkg/services/ngalert/models"
	"github.com/grafana/grafana/pkg/services/ngalert/notifier"
	v1 "github.com/grafana/grafana/pkg/services/ngalert/notifier/legacy_storage/v1"
	"github.com/grafana/grafana/pkg/services/ngalert/notifier/merge"
	"github.com/grafana/grafana/pkg/services/ngalert/prom/groupwriter"
	"github.com/grafana/grafana/pkg/services/ngalert/prom/groupwriter/groupwritertest"
	"github.com/grafana/grafana/pkg/services/ngalert/provisioning"
	ngrulesvc "github.com/grafana/grafana/pkg/services/ngalert/rules"
	"github.com/grafana/grafana/pkg/services/ngalert/rules/legacy"
	"github.com/grafana/grafana/pkg/services/ngalert/tests/fakes"
	"github.com/grafana/grafana/pkg/services/user"
	"github.com/grafana/grafana/pkg/setting"
	"github.com/grafana/grafana/pkg/util"
	"github.com/grafana/grafana/pkg/web"
)

const (
	existingDSUID = "test-ds"
)

func TestRouteConvertPrometheusPostRuleGroups_ExternalRulerSyncGate(t *testing.T) {
	group := apimodels.PrometheusRuleGroup{
		Name:  "g",
		Rules: []apimodels.PrometheusRule{{Alert: "A", Expr: "up == 0"}},
	}

	const managedFolderUID = "managed-folder"

	// postToFolder issues an import whose working folder is folderUID (via the
	// folder header), so the folder-scoped gate can be exercised per case.
	postToFolder := func(srv *ConvertPrometheusSrv, folderUID string) response.Response {
		rc := createRequestCtx()
		rc.Req.Header.Set(folderUIDHeader, folderUID)
		return srv.RouteConvertPrometheusPostRuleGroup(rc, "test", group)
	}

	t.Run("allows when ruler sync is not configured", func(t *testing.T) {
		srv, _, _ := createConvertPrometheusSrv(t, withRulerSync(fakeRulerSyncChecker{
			configured:     false,
			managedFolders: map[string]bool{managedFolderUID: true},
		}))
		resp := postToFolder(srv, managedFolderUID)
		require.Equal(t, http.StatusAccepted, resp.Status())
	})

	t.Run("allows when configured but import targets a non-managed folder", func(t *testing.T) {
		srv, _, _ := createConvertPrometheusSrv(t, withRulerSync(fakeRulerSyncChecker{
			configured:     true,
			managedFolders: map[string]bool{managedFolderUID: true},
		}))
		resp := postToFolder(srv, "some-other-folder")
		require.Equal(t, http.StatusAccepted, resp.Status())
	})

	t.Run("rejects with 409 when configured and import targets the managed folder", func(t *testing.T) {
		srv, _, _ := createConvertPrometheusSrv(t, withRulerSync(fakeRulerSyncChecker{
			configured:     true,
			managedFolders: map[string]bool{managedFolderUID: true},
		}))
		resp := postToFolder(srv, managedFolderUID)
		require.Equal(t, http.StatusConflict, resp.Status())
		require.Contains(t, string(resp.Body()), "external ruler sync")
	})
}

func TestRouteConvertPrometheusDelete_ExternalRulerSyncGate(t *testing.T) {
	const managedFolderUID = "managed-folder"
	sync := withRulerSync(fakeRulerSyncChecker{
		configured:     true,
		managedFolders: map[string]bool{managedFolderUID: true},
	})

	t.Run("DeleteNamespace rejects with 409 in the managed folder", func(t *testing.T) {
		srv, _, _ := createConvertPrometheusSrv(t, sync)
		rc := createRequestCtx()
		rc.Req.Header.Set(folderUIDHeader, managedFolderUID)
		resp := srv.RouteConvertPrometheusDeleteNamespace(rc, "test-ns")
		require.Equal(t, http.StatusConflict, resp.Status())
		require.Contains(t, string(resp.Body()), "external ruler sync")
	})

	t.Run("DeleteRuleGroup rejects with 409 in the managed folder", func(t *testing.T) {
		srv, _, _ := createConvertPrometheusSrv(t, sync)
		rc := createRequestCtx()
		rc.Req.Header.Set(folderUIDHeader, managedFolderUID)
		resp := srv.RouteConvertPrometheusDeleteRuleGroup(rc, "test-ns", "test-group")
		require.Equal(t, http.StatusConflict, resp.Status())
		require.Contains(t, string(resp.Body()), "external ruler sync")
	})
}

func TestRouteConvertPrometheus_ExternalRulerSyncGate_ResolvedFolder(t *testing.T) {
	group := apimodels.PrometheusRuleGroup{
		Name:  "g",
		Rules: []apimodels.PrometheusRule{{Alert: "A", Expr: "up == 0"}},
	}
	// A namespace set to the sync root's own title, imported/deleted with no folder
	// header, resolves straight to the top-level managed folder — the gate must catch
	// that even though the working (root) folder isn't itself managed.
	const syncRootTitle = "[Alerting] External Ruler Sync (test-ds)"
	const managedUID = "sync-root-uid"

	setup := func(t *testing.T) *ConvertPrometheusSrv {
		srv, _, ruleStore := createConvertPrometheusSrv(t, withRulerSync(fakeRulerSyncChecker{
			configured:     true,
			managedFolders: map[string]bool{managedUID: true},
		}))
		ruleStore.Folders[1] = append(ruleStore.Folders[1], &folder.Folder{
			UID:       managedUID,
			Title:     syncRootTitle,
			ParentUID: folder.LegacyRootFolderUID, //nolint:staticcheck
		})
		return srv
	}

	t.Run("POST resolving to the managed folder by namespace title is rejected", func(t *testing.T) {
		srv := setup(t)
		resp := srv.RouteConvertPrometheusPostRuleGroup(createRequestCtx(), syncRootTitle, group)
		require.Equal(t, http.StatusConflict, resp.Status())
		require.Contains(t, string(resp.Body()), "external ruler sync")
	})

	t.Run("DELETE resolving to the managed folder by namespace title is rejected", func(t *testing.T) {
		srv := setup(t)
		resp := srv.RouteConvertPrometheusDeleteNamespace(createRequestCtx(), syncRootTitle)
		require.Equal(t, http.StatusConflict, resp.Status())
		require.Contains(t, string(resp.Body()), "external ruler sync")
	})
}

func TestRouteConvertPrometheusPostRuleGroup(t *testing.T) {
	simpleGroup := apimodels.PrometheusRuleGroup{
		Name:     "Test Group",
		Interval: prommodel.Duration(1 * time.Minute),
		Rules: []apimodels.PrometheusRule{
			{
				Alert: "TestAlert",
				Expr:  "up == 0",
				For:   new(prommodel.Duration(5 * time.Minute)),
				Labels: map[string]string{
					"severity": "critical",
				},
			},
			{
				Record: "recorded-metric",
				Expr:   "vector(1)",
				Labels: map[string]string{
					"severity": "warning",
				},
			},
		},
	}

	t.Run("without datasource UID header should return 400", func(t *testing.T) {
		srv, _, _ := createConvertPrometheusSrv(t)
		rc := createRequestCtx()
		rc.Req.Header.Set(datasourceUIDHeader, "")

		response := srv.RouteConvertPrometheusPostRuleGroup(rc, "test", apimodels.PrometheusRuleGroup{})

		require.Equal(t, http.StatusBadRequest, response.Status())
		require.Contains(t, string(response.Body()), "Missing datasource UID header")
	})

	t.Run("without datasource UID header but with config default should succeed", func(t *testing.T) {
		srv, _, ruleStore := createConvertPrometheusSrv(t)
		// Set the config default
		srv.cfg.PrometheusConversion.DefaultDatasourceUID = existingDSUID

		rc := createRequestCtx()
		rc.Req.Header.Set(datasourceUIDHeader, "")

		response := srv.RouteConvertPrometheusPostRuleGroup(rc, "test", simpleGroup)

		require.Equal(t, http.StatusAccepted, response.Status())

		// Verify that the config default datasource was used
		assertRulesUseDatasource(t, ruleStore, existingDSUID, 2)
	})

	t.Run("header should take precedence over config default", func(t *testing.T) {
		srv, dsCache, ruleStore := createConvertPrometheusSrv(t)
		// Add another datasource
		anotherDS := &datasources.DataSource{
			UID:  "another-ds",
			Type: datasources.DS_PROMETHEUS,
		}
		dsCache.DataSources = append(dsCache.DataSources, anotherDS)

		// Set the config default to one DS
		srv.cfg.PrometheusConversion.DefaultDatasourceUID = "another-ds"

		// But use the header to specify a different one
		rc := createRequestCtx()
		rc.Req.Header.Set(datasourceUIDHeader, existingDSUID)

		response := srv.RouteConvertPrometheusPostRuleGroup(rc, "test", simpleGroup)

		require.Equal(t, http.StatusAccepted, response.Status())

		// Verify that the header datasource was used, not the config default
		assertRulesUseDatasource(t, ruleStore, existingDSUID, 2)
	})

	t.Run("with invalid datasource should return error", func(t *testing.T) {
		srv, _, _ := createConvertPrometheusSrv(t)
		rc := createRequestCtx()
		rc.Req.Header.Set(datasourceUIDHeader, "non-existing-ds")

		response := srv.RouteConvertPrometheusPostRuleGroup(rc, "test", apimodels.PrometheusRuleGroup{})

		require.Equal(t, http.StatusNotFound, response.Status())
	})

	t.Run("with rule group without evaluation interval should return 202", func(t *testing.T) {
		srv, _, _ := createConvertPrometheusSrv(t)
		rc := createRequestCtx()

		response := srv.RouteConvertPrometheusPostRuleGroup(rc, "test", simpleGroup)
		require.Equal(t, http.StatusAccepted, response.Status())
	})

	t.Run("should replace an existing rule group", func(t *testing.T) {
		provenanceStore := fakes.NewFakeProvisioningStore()
		folderService := foldertest.NewFakeService()
		srv, _, ruleStore := createConvertPrometheusSrv(t, withProvenanceStore(provenanceStore), withFolderService(folderService))

		// Create a folder in the root
		fldr := randFolder()
		fldr.ParentUID = ""
		folderService.ExpectedFolder = fldr
		folderService.ExpectedFolders = []*folder.Folder{fldr}
		ruleStore.Folders[1] = append(ruleStore.Folders[1], fldr)

		// And a rule
		rule := models.RuleGen.
			With(models.RuleGen.WithNamespaceUID(fldr.UID)).
			With(models.RuleGen.WithGroupName(simpleGroup.Name)).
			With(models.RuleGen.WithOrgID(1)).
			With(models.RuleGen.WithPrometheusOriginalRuleDefinition("123")).
			With(withConsistentCondition).GenerateRef()
		ruleStore.PutRule(t.Context(), rule)

		rc := createRequestCtx()
		response := srv.RouteConvertPrometheusPostRuleGroup(rc, fldr.Title, simpleGroup)
		require.Equal(t, http.StatusAccepted, response.Status())

		// Get the rules
		remaining, err := ruleStore.ListAlertRules(t.Context(), &models.ListAlertRulesQuery{
			OrgID: 1,
		})
		require.NoError(t, err)
		require.Len(t, remaining, 2)

		// Create a map of rule titles to their expected definitions
		expectedRules := make(map[string]string)
		for _, rule := range simpleGroup.Rules {
			if rule.Alert != "" {
				promRuleYAML, err := yaml.Marshal(rule)
				require.NoError(t, err)
				expectedRules[rule.Alert] = string(promRuleYAML)
			} else if rule.Record != "" {
				promRuleYAML, err := yaml.Marshal(rule)
				require.NoError(t, err)
				expectedRules[rule.Record] = string(promRuleYAML)
			}
		}

		// Verify each rule matches its expected definition
		for _, r := range remaining {
			require.Equal(t, simpleGroup.Name, r.RuleGroup)
			expectedDef, exists := expectedRules[r.Title]
			require.True(t, exists, "unexpected rule title: %s", r.Title)

			promDefinition, err := r.PrometheusRuleDefinition()
			require.NoError(t, err)
			require.Equal(t, expectedDef, promDefinition)

			// Verify provenance was set to ProvenanceConvertedPrometheus
			prov, err := provenanceStore.GetProvenance(t.Context(), r, 1)
			require.NoError(t, err)
			require.Equal(t, models.ProvenanceConvertedPrometheus, prov)
		}
	})

	t.Run("should fail to replace a provisioned rule group", func(t *testing.T) {
		provenanceStore := fakes.NewFakeProvisioningStore()
		folderService := foldertest.NewFakeService()
		srv, _, ruleStore := createConvertPrometheusSrv(t, withProvenanceStore(provenanceStore), withFolderService(folderService))

		// Create a folder in the root
		fldr := randFolder()
		fldr.ParentUID = ""
		folderService.ExpectedFolder = fldr
		folderService.ExpectedFolders = []*folder.Folder{fldr}
		ruleStore.Folders[1] = append(ruleStore.Folders[1], fldr)

		rule := models.RuleGen.
			With(models.RuleGen.WithNamespaceUID(fldr.UID)).
			With(models.RuleGen.WithGroupName(simpleGroup.Name)).
			With(models.RuleGen.WithOrgID(1)).
			With(models.RuleGen.WithPrometheusOriginalRuleDefinition("123")).
			With(withConsistentCondition).GenerateRef()
		ruleStore.PutRule(t.Context(), rule)
		// mark the rule as provisioned
		err := provenanceStore.SetProvenance(t.Context(), rule, 1, models.ProvenanceAPI)
		require.NoError(t, err)

		rc := createRequestCtx()
		response := srv.RouteConvertPrometheusPostRuleGroup(rc, fldr.Title, simpleGroup)
		require.Equal(t, http.StatusConflict, response.Status())

		// Verify the rule is still present
		remaining, err := ruleStore.GetAlertRuleByUID(t.Context(), &models.GetAlertRuleByUIDQuery{
			UID:   rule.UID,
			OrgID: rule.OrgID,
		})
		require.NoError(t, err)
		require.NotNil(t, remaining)
	})

	t.Run("with no access to the datasource should return 403", func(t *testing.T) {
		acFake := &acfakes.FakeRuleService{}
		srv, _, _ := createConvertPrometheusSrv(t, withFakeAccessControlRuleService(acFake))

		acFake.AuthorizeRuleChangesFunc = func(context.Context, identity.Requester, *ngrulesvc.GroupDelta) error {
			return datasources.ErrDataSourceAccessDenied
		}

		rc := createRequestCtx()
		response := srv.RouteConvertPrometheusPostRuleGroup(rc, "folder", simpleGroup)
		require.Equal(t, http.StatusForbidden, response.Status())
		require.Contains(t, string(response.Body()), "data source access denied")
	})

	t.Run("when alert rule quota limit exceeded", func(t *testing.T) {
		quotas := &provisioning.MockQuotaChecker{}
		quotas.EXPECT().LimitExceeded()

		srv, _, _ := createConvertPrometheusSrv(t, withQuotaChecker(quotas))

		rc := createRequestCtx()
		response := srv.RouteConvertPrometheusPostRuleGroup(rc, "folder", simpleGroup)
		require.Equal(t, http.StatusForbidden, response.Status())
		require.Contains(t, string(response.Body()), "quota has been exceeded")
	})

	t.Run("with valid pause header values should return 202", func(t *testing.T) {
		testCases := []struct {
			name        string
			headerName  string
			headerValue string
		}{
			{
				name:        "true recording rules pause value",
				headerName:  recordingRulesPausedHeader,
				headerValue: "true",
			},
			{
				name:        "false recording rules pause value",
				headerName:  recordingRulesPausedHeader,
				headerValue: "false",
			},
			{
				name:        "true alert rules pause value",
				headerName:  alertRulesPausedHeader,
				headerValue: "true",
			},
			{
				name:        "false alert rules pause value",
				headerName:  alertRulesPausedHeader,
				headerValue: "false",
			},
		}

		for _, tc := range testCases {
			t.Run(tc.name, func(t *testing.T) {
				srv, _, _ := createConvertPrometheusSrv(t)
				rc := createRequestCtx()
				rc.Req.Header.Set(tc.headerName, tc.headerValue)

				response := srv.RouteConvertPrometheusPostRuleGroup(rc, "test", simpleGroup)
				require.Equal(t, http.StatusAccepted, response.Status())
			})
		}
	})

	t.Run("with invalid pause header values should return 400", func(t *testing.T) {
		testCases := []struct {
			name          string
			headerName    string
			headerValue   string
			expectedError string
		}{
			{
				name:          "invalid recording rules pause value",
				headerName:    recordingRulesPausedHeader,
				headerValue:   "invalid",
				expectedError: "Invalid value for header X-Grafana-Alerting-Recording-Rules-Paused: must be 'true' or 'false'",
			},
			{
				name:          "invalid alert rules pause value",
				headerName:    alertRulesPausedHeader,
				headerValue:   "invalid",
				expectedError: "Invalid value for header X-Grafana-Alerting-Alert-Rules-Paused: must be 'true' or 'false'",
			},
		}

		for _, tc := range testCases {
			t.Run(tc.name, func(t *testing.T) {
				srv, _, _ := createConvertPrometheusSrv(t)
				rc := createRequestCtx()
				rc.Req.Header.Set(tc.headerName, tc.headerValue)

				response := srv.RouteConvertPrometheusPostRuleGroup(rc, "test", simpleGroup)
				require.Equal(t, http.StatusBadRequest, response.Status())
				require.Contains(t, string(response.Body()), tc.expectedError)
			})
		}
	})

	t.Run("with extra labels header should apply labels only to alert rules", func(t *testing.T) {
		srv, _, ruleStore := createConvertPrometheusSrv(t)
		rc := createRequestCtx()
		rc.Req.Header.Set(extraLabelsHeader, "environment=production,team=alerting")

		response := srv.RouteConvertPrometheusPostRuleGroup(rc, "test", simpleGroup)
		require.Equal(t, http.StatusAccepted, response.Status())

		rules, err := ruleStore.ListAlertRules(t.Context(), &models.ListAlertRulesQuery{
			OrgID: 1,
		})
		require.NoError(t, err)
		require.Len(t, rules, 2)

		var alertRule, recordingRule *models.AlertRule
		for i := range rules {
			switch rules[i].Title {
			case "TestAlert":
				alertRule = rules[i]
			case "recorded-metric":
				recordingRule = rules[i]
			}
		}

		require.NotNil(t, alertRule, "Alert rule should be present")
		require.NotNil(t, recordingRule, "Recording rule should be present")

		// Alert rule should have extra labels
		require.Equal(t, "production", alertRule.Labels["environment"])
		require.Equal(t, "alerting", alertRule.Labels["team"])
		require.Equal(t, "critical", alertRule.Labels["severity"])

		// Recording rule should not have extra labels
		require.NotContains(t, recordingRule.Labels, "environment")
		require.NotContains(t, recordingRule.Labels, "team")
		require.Equal(t, "warning", recordingRule.Labels["severity"])
	})

	t.Run("with extra labels that conflict with rule labels", func(t *testing.T) {
		srv, _, ruleStore := createConvertPrometheusSrv(t)
		rc := createRequestCtx()
		// rules in the simpleGroup already have a severity label, so
		// it should not be overwritten by the label from the header
		rc.Req.Header.Set(extraLabelsHeader, "environment=production,severity=low")

		response := srv.RouteConvertPrometheusPostRuleGroup(rc, "test", simpleGroup)
		require.Equal(t, http.StatusAccepted, response.Status())

		rules, err := ruleStore.ListAlertRules(t.Context(), &models.ListAlertRulesQuery{
			OrgID: 1,
		})
		require.NoError(t, err)
		require.Len(t, rules, 2)

		var alertRule, recordingRule *models.AlertRule
		for i := range rules {
			switch rules[i].Title {
			case "TestAlert":
				alertRule = rules[i]
			case "recorded-metric":
				recordingRule = rules[i]
			}
		}

		require.NotNil(t, alertRule, "Alert rule should be present")
		require.NotNil(t, recordingRule, "Recording rule should be present")

		// Alert rule should have extra labels where they don't conflict
		require.Equal(t, "production", alertRule.Labels["environment"])
		// Rule label should take precedence over extra label
		require.Equal(t, "critical", alertRule.Labels["severity"])
		require.NotEqual(t, "low", alertRule.Labels["severity"])

		// Recording rule should not have extra labels
		require.NotContains(t, recordingRule.Labels, "environment")
		require.Equal(t, "warning", recordingRule.Labels["severity"])
	})

	t.Run("with invalid extra labels header should return 400", func(t *testing.T) {
		testCases := []struct {
			name          string
			headerValue   string
			expectedError string
		}{
			{
				name:          "missing equals sign",
				headerValue:   "environment,team=platform",
				expectedError: "Invalid value for header X-Grafana-Alerting-Extra-Labels: format should be 'key=value,key2=value2'",
			},
			{
				name:          "empty key",
				headerValue:   "=production,team=platform",
				expectedError: "Invalid value for header X-Grafana-Alerting-Extra-Labels: keys and values cannot be empty",
			},
			{
				name:          "empty value",
				headerValue:   "environment=,team=platform",
				expectedError: "Invalid value for header X-Grafana-Alerting-Extra-Labels: keys and values cannot be empty",
			},
		}

		for _, tc := range testCases {
			t.Run(tc.name, func(t *testing.T) {
				srv, _, _ := createConvertPrometheusSrv(t)
				rc := createRequestCtx()
				rc.Req.Header.Set(extraLabelsHeader, tc.headerValue)

				response := srv.RouteConvertPrometheusPostRuleGroup(rc, "test", simpleGroup)
				require.Equal(t, http.StatusBadRequest, response.Status())
				require.Contains(t, string(response.Body()), tc.expectedError)
			})
		}
	})

	t.Run("exec err state header", func(t *testing.T) {
		errStatesByTitle := func(t *testing.T, ruleStore *fakes.RuleStore) map[string]models.ExecutionErrorState {
			t.Helper()
			rules, err := ruleStore.ListAlertRules(t.Context(), &models.ListAlertRulesQuery{OrgID: 1})
			require.NoError(t, err)
			result := make(map[string]models.ExecutionErrorState, len(rules))
			for _, r := range rules {
				result[r.Title] = r.ExecErrState
			}
			return result
		}

		t.Run("without the header alert rules keep OK", func(t *testing.T) {
			srv, _, ruleStore := createConvertPrometheusSrv(t)
			rc := createRequestCtx()

			response := srv.RouteConvertPrometheusPostRuleGroup(rc, "test", simpleGroup)
			require.Equal(t, http.StatusAccepted, response.Status())

			states := errStatesByTitle(t, ruleStore)
			require.Equal(t, models.OkErrState, states["TestAlert"])
		})

		for _, state := range []models.ExecutionErrorState{models.OkErrState, models.AlertingErrState, models.ErrorErrState, models.KeepLastErrState} {
			t.Run("sets "+string(state)+" on alert rules and not on recording rules", func(t *testing.T) {
				srv, _, ruleStore := createConvertPrometheusSrv(t)
				rc := createRequestCtx()
				rc.Req.Header.Set(execErrStateHeader, string(state))

				response := srv.RouteConvertPrometheusPostRuleGroup(rc, "test", simpleGroup)
				require.Equal(t, http.StatusAccepted, response.Status())

				states := errStatesByTitle(t, ruleStore)
				require.Equal(t, state, states["TestAlert"])
				// A recording rule has no error state.
				require.Empty(t, states["recorded-metric"])
			})
		}

		t.Run("applies to every alert rule of a multi-group request", func(t *testing.T) {
			srv, _, ruleStore := createConvertPrometheusSrv(t)
			rc := createRequestCtx()
			rc.Req.Header.Set(execErrStateHeader, string(models.KeepLastErrState))

			second := simpleGroup
			second.Name = "Second Group"
			second.Rules = []apimodels.PrometheusRule{{Alert: "SecondAlert", Expr: "up == 1"}}

			response := srv.RouteConvertPrometheusPostRuleGroups(rc, map[string][]apimodels.PrometheusRuleGroup{"test": {simpleGroup, second}})
			require.Equal(t, http.StatusAccepted, response.Status())

			states := errStatesByTitle(t, ruleStore)
			require.Equal(t, models.KeepLastErrState, states["TestAlert"])
			require.Equal(t, models.KeepLastErrState, states["SecondAlert"])
		})

		t.Run("re-import with a different value updates the stored rule", func(t *testing.T) {
			srv, _, ruleStore := createConvertPrometheusSrv(t)

			rc := createRequestCtx()
			response := srv.RouteConvertPrometheusPostRuleGroup(rc, "test", simpleGroup)
			require.Equal(t, http.StatusAccepted, response.Status())
			require.Equal(t, models.OkErrState, errStatesByTitle(t, ruleStore)["TestAlert"])

			rc = createRequestCtx()
			rc.Req.Header.Set(execErrStateHeader, string(models.KeepLastErrState))
			response = srv.RouteConvertPrometheusPostRuleGroup(rc, "test", simpleGroup)
			require.Equal(t, http.StatusAccepted, response.Status())

			var updated *models.AlertRule
			for _, op := range ruleStore.RecordedOps {
				if updates, ok := op.([]models.UpdateRule); ok {
					for _, u := range updates {
						if u.New.Title == "TestAlert" {
							require.Equal(t, models.OkErrState, u.Existing.ExecErrState)
							updated = &u.New
						}
					}
				}
			}
			require.NotNil(t, updated, "the alert rule should be updated by the second import")
			require.Equal(t, models.KeepLastErrState, updated.ExecErrState)
		})

		t.Run("invalid values return 400 and store nothing", func(t *testing.T) {
			for _, value := range []string{"keeplast", "KEEPLAST", "Normal", "NoData"} {
				t.Run(value, func(t *testing.T) {
					srv, _, ruleStore := createConvertPrometheusSrv(t)
					rc := createRequestCtx()
					rc.Req.Header.Set(execErrStateHeader, value)

					response := srv.RouteConvertPrometheusPostRuleGroup(rc, "test", simpleGroup)
					require.Equal(t, http.StatusBadRequest, response.Status())
					require.Contains(t, string(response.Body()), "Invalid value for header X-Grafana-Alerting-Exec-Err-State")
					require.Empty(t, errStatesByTitle(t, ruleStore))
				})
			}
		})
	})

	t.Run("with empty rule group name should return 400", func(t *testing.T) {
		srv, _, _ := createConvertPrometheusSrv(t)
		rc := createRequestCtx()

		emptyNameGroup := apimodels.PrometheusRuleGroup{
			Name:     "",
			Interval: prommodel.Duration(1 * time.Minute),
			Rules: []apimodels.PrometheusRule{
				{
					Alert: "TestAlert",
					Expr:  "up == 0",
					For:   new(prommodel.Duration(5 * time.Minute)),
					Labels: map[string]string{
						"severity": "critical",
					},
				},
			},
		}

		response := srv.RouteConvertPrometheusPostRuleGroup(rc, "test", emptyNameGroup)
		require.Equal(t, http.StatusBadRequest, response.Status())
		require.Contains(t, string(response.Body()), "rule group name must not be empty")
	})

	t.Run("with valid request should return 202", func(t *testing.T) {
		srv, _, _ := createConvertPrometheusSrv(t)
		rc := createRequestCtx()

		response := srv.RouteConvertPrometheusPostRuleGroup(rc, "test", simpleGroup)
		require.Equal(t, http.StatusAccepted, response.Status())
	})

	t.Run("with disabled recording rules", func(t *testing.T) {
		testCases := []struct {
			name           string
			recordingRules bool
			expectedStatus int
		}{
			{
				name:           "when recording rules are enabled",
				recordingRules: true,
				expectedStatus: http.StatusAccepted,
			},
			{
				name:           "when recording rules are disabled",
				recordingRules: false,
				expectedStatus: http.StatusBadRequest,
			},
		}

		for _, tc := range testCases {
			t.Run(tc.name, func(t *testing.T) {
				features := featuremgmt.WithFeatures()

				srv, _, _ := createConvertPrometheusSrv(t, withFeatureToggles(features))
				srv.cfg.RecordingRules.Enabled = tc.recordingRules
				rc := createRequestCtx()

				response := srv.RouteConvertPrometheusPostRuleGroup(rc, "test", simpleGroup)
				require.Equal(t, tc.expectedStatus, response.Status())
			})
		}
	})

	t.Run("with disable provenance header should use ProvenanceNone", func(t *testing.T) {
		provenanceStore := fakes.NewFakeProvisioningStore()
		folderService := foldertest.NewFakeService()
		srv, _, ruleStore := createConvertPrometheusSrv(t, withProvenanceStore(provenanceStore), withFolderService(folderService))

		// Create a folder in the root
		fldr := randFolder()
		fldr.ParentUID = ""
		folderService.ExpectedFolder = fldr
		folderService.ExpectedFolders = []*folder.Folder{fldr}
		ruleStore.Folders[1] = append(ruleStore.Folders[1], fldr)

		// Create request with the X-Disable-Provenance header
		rc := createRequestCtx()
		rc.Req.Header.Set("X-Disable-Provenance", "true")

		response := srv.RouteConvertPrometheusPostRuleGroup(rc, fldr.Title, simpleGroup)
		require.Equal(t, http.StatusAccepted, response.Status())

		// Get the created rules
		rules, err := ruleStore.ListAlertRules(t.Context(), &models.ListAlertRulesQuery{
			OrgID: 1,
		})
		require.NoError(t, err)
		require.Len(t, rules, 2)

		// Verify provenance was set to ProvenanceNone
		for _, r := range rules {
			prov, err := provenanceStore.GetProvenance(t.Context(), r, 1)
			require.NoError(t, err)
			require.Equal(t, models.ProvenanceNone, prov, "Provenance should be ProvenanceNone when X-Disable-Provenance header is set")
			// Prometheus rule definition should not be saved when provenance is disabled
			require.Nil(t, r.Metadata.PrometheusStyleRule)
		}
	})

	t.Run("with version message header should pass message to rule store", func(t *testing.T) {
		provenanceStore := fakes.NewFakeProvisioningStore()
		folderService := foldertest.NewFakeService()
		srv, _, ruleStore := createConvertPrometheusSrv(t, withProvenanceStore(provenanceStore), withFolderService(folderService))

		// Create a folder in the root
		fldr := randFolder()
		fldr.ParentUID = ""
		folderService.ExpectedFolder = fldr
		folderService.ExpectedFolders = []*folder.Folder{fldr}
		ruleStore.Folders[1] = append(ruleStore.Folders[1], fldr)

		makeGroup := func(alertname string) apimodels.PrometheusRuleGroup {
			return apimodels.PrometheusRuleGroup{
				Name:     "Test Group",
				Interval: prommodel.Duration(1 * time.Minute),
				Rules: []apimodels.PrometheusRule{
					{
						Alert: alertname,
						Expr:  "up == 0",
						For:   new(prommodel.Duration(5 * time.Minute)),
						Labels: map[string]string{
							"severity": "critical",
						},
					},
				},
			}
		}

		// Create a rule with the X-Grafana-Alerting-Version-Message to check it's passed to InsertRule.

		rc1 := createRequestCtx()
		rc1.Req.Header.Set("X-Grafana-Alerting-Version-Message", "version #1")
		response1 := srv.RouteConvertPrometheusPostRuleGroup(rc1, fldr.Title, makeGroup("AlertV1"))
		require.Equal(t, http.StatusAccepted, response1.Status())

		inserts := ruleStore.GetRecordedCommands(func(cmd any) (any, bool) {
			a, ok := cmd.([]models.InsertRule)
			return a, ok
		})
		require.Len(t, inserts, 1)
		cmd1 := inserts[0].([]models.InsertRule)
		require.Len(t, cmd1, 1)
		require.Equal(t, "version #1", cmd1[0].Message)

		// Now update the rule to check it gets passed to UpdateRule.

		rc2 := createRequestCtx()
		rc2.Req.Header.Set("X-Grafana-Alerting-Version-Message", "version #2")
		response2 := srv.RouteConvertPrometheusPostRuleGroup(rc2, fldr.Title, makeGroup("AlertV2"))
		require.Equal(t, http.StatusAccepted, response2.Status())

		updates := ruleStore.GetRecordedCommands(func(cmd any) (any, bool) {
			a, ok := cmd.([]models.UpdateRule)
			return a, ok
		})
		require.Len(t, updates, 1)
		cmd2 := updates[0].([]models.UpdateRule)
		require.Len(t, cmd2, 1)
		require.Equal(t, "version #2", cmd2[0].Message)
	})

	t.Run("returns error when target datasource does not exist", func(t *testing.T) {
		srv, _, _ := createConvertPrometheusSrv(t)
		rc := createRequestCtx()
		rc.Req.Header.Set(targetDatasourceUIDHeader, "some-data-source")

		response := srv.RouteConvertPrometheusPostRuleGroup(rc, "test", simpleGroup)
		require.Equal(t, http.StatusNotFound, response.Status())
		require.Contains(t, string(response.Body()), "failed to get recording rules target datasource")
	})

	t.Run("uses target datasource for recording rules", func(t *testing.T) {
		srv, dsCache, ruleStore := createConvertPrometheusSrv(t)
		rc := createRequestCtx()
		targetDSUID := util.GenerateShortUID()
		ds := &datasources.DataSource{
			UID:  targetDSUID,
			Type: datasources.DS_PROMETHEUS,
		}
		dsCache.DataSources = append(dsCache.DataSources, ds)
		rc.Req.Header.Set(targetDatasourceUIDHeader, targetDSUID)

		simpleGroup := apimodels.PrometheusRuleGroup{
			Name:     "Test Group",
			Interval: prommodel.Duration(1 * time.Minute),
			Rules: []apimodels.PrometheusRule{
				{
					Record: "recorded-metric",
					Expr:   "vector(1)",
					Labels: map[string]string{
						"severity": "warning",
					},
				},
			},
		}

		response := srv.RouteConvertPrometheusPostRuleGroup(rc, "test", simpleGroup)
		require.Equal(t, http.StatusAccepted, response.Status())

		remaining, err := ruleStore.ListAlertRules(t.Context(), &models.ListAlertRulesQuery{
			OrgID: 1,
		})
		require.NoError(t, err)
		require.Len(t, remaining, 1)
		require.NotNil(t, remaining[0].Record)
		require.Equal(t, targetDSUID, remaining[0].Record.TargetDatasourceUID)
	})

	t.Run("notification settings", func(t *testing.T) {
		mustMarshal := func(v interface{}) string {
			b, err := json.Marshal(v)
			require.NoError(t, err)
			return string(b)
		}
		testCases := []struct {
			name                         string
			headerValue                  string
			expectedStatus               int
			expectedBody                 string
			expectedNotificationSettings *models.NotificationSettings
		}{
			{
				name: "sets ContactPointRouting for rules if specified",
				headerValue: mustMarshal(apimodels.AlertRuleNotificationSettings{
					Receiver: "test-receiver",
					GroupBy:  []string{"cluster", "pod"},
				}),
				expectedStatus: http.StatusAccepted,
				expectedNotificationSettings: new(models.NotificationSettingsFromContact(models.ContactPointRouting{
					Receiver: "test-receiver",
					GroupBy:  []string{"cluster", "pod"},
				})),
			},
			{
				name:           "returns error when notification settings header contains malformed JSON",
				headerValue:    "{invalid json",
				expectedStatus: http.StatusBadRequest,
				expectedBody:   "Invalid value for header X-Grafana-Alerting-Notification-Settings",
			},
			{
				name: "returns error when ContactPointRouting are invalid",
				headerValue: func() string {
					settings := apimodels.AlertRuleNotificationSettings{
						Receiver: "", // empty receiver is invalid
					}
					settingsJSON, _ := json.Marshal(settings)
					return string(settingsJSON)
				}(),
				expectedStatus: http.StatusBadRequest,
				expectedBody:   "Invalid value for header X-Grafana-Alerting-Notification-Settings",
			},
			{
				name: "sets PolicyRouting for rules if specified",
				headerValue: func() string {
					settings := apimodels.AlertRuleNotificationSettings{
						Policy: new("policy-a"),
					}
					settingsJSON, _ := json.Marshal(settings)
					return string(settingsJSON)
				}(),
				expectedStatus:               http.StatusAccepted,
				expectedNotificationSettings: new(models.NotificationSettingsFromPolicy("policy-a")),
			},
			{
				name: "returns policy missing error when policy is empty",
				headerValue: mustMarshal(apimodels.AlertRuleNotificationSettings{
					Policy: new(""),
				}),
				expectedStatus: http.StatusBadRequest,
				expectedBody:   "policy must be specified",
			},
			{
				name: "returns error when receiver and policy are not specified",
				headerValue: mustMarshal(apimodels.AlertRuleNotificationSettings{
					Policy:   nil,
					Receiver: "",
				}),
				expectedStatus: http.StatusBadRequest,
				expectedBody:   "notification policy or receiver must be specified",
			},
			{
				name: "returns error when both receiver and policy are specified",
				headerValue: mustMarshal(apimodels.AlertRuleNotificationSettings{
					Policy:   new("policy-a"),
					Receiver: "test-receiver",
				}),
				expectedStatus: http.StatusBadRequest,
				expectedBody:   "only one of policy routing or contact point routing can be specified",
			},
		}

		for _, tc := range testCases {
			t.Run(tc.name, func(t *testing.T) {
				srv, _, ruleStore := createConvertPrometheusSrv(t)
				rc := createRequestCtx()
				rc.Req.Header.Set(notificationSettingsHeader, tc.headerValue)

				simpleGroup := apimodels.PrometheusRuleGroup{
					Name:     "Test Group",
					Interval: prommodel.Duration(1 * time.Minute),
					Rules: []apimodels.PrometheusRule{
						{
							Alert: "TestAlert",
							Expr:  "up == 0",
							For:   new(prommodel.Duration(5 * time.Minute)),
							Labels: map[string]string{
								"severity": "critical",
							},
						},
					},
				}

				response := srv.RouteConvertPrometheusPostRuleGroup(rc, "test", simpleGroup)
				require.Equalf(t, tc.expectedStatus, response.Status(), "unexpected response: %s", response.Body())

				if tc.expectedBody != "" {
					require.Contains(t, string(response.Body()), tc.expectedBody)
				}

				if tc.expectedNotificationSettings != nil {
					createdRules, err := ruleStore.ListAlertRules(t.Context(), &models.ListAlertRulesQuery{
						OrgID: 1,
					})
					require.NoError(t, err)
					require.Len(t, createdRules, 1)
					require.NotNil(t, createdRules[0].NotificationSettings)
					require.Equal(t, tc.expectedNotificationSettings, createdRules[0].NotificationSettings)
				}
			})
		}
	})
}

func TestRouteConvertPrometheusGetRuleGroup(t *testing.T) {
	promRule := apimodels.PrometheusRule{
		Alert: "test alert",
		Expr:  "vector(1) > 0",
		For:   new(prommodel.Duration(5 * time.Minute)),
		Labels: map[string]string{
			"severity": "critical",
		},
		Annotations: map[string]string{
			"summary": "test alert",
		},
	}
	promRuleYAML, err := yaml.Marshal(promRule)
	require.NoError(t, err)

	t.Run("with non-existent folder should return 404", func(t *testing.T) {
		srv, _, _ := createConvertPrometheusSrv(t)
		rc := createRequestCtx()

		response := srv.RouteConvertPrometheusGetRuleGroup(rc, "non-existent", "test")
		require.Equal(t, http.StatusNotFound, response.Status(), string(response.Body()))
	})

	t.Run("with non-existent group should return 404", func(t *testing.T) {
		srv, _, _ := createConvertPrometheusSrv(t)
		rc := createRequestCtx()

		response := srv.RouteConvertPrometheusGetRuleGroup(rc, "test", "non-existent")
		require.Equal(t, http.StatusNotFound, response.Status(), string(response.Body()))
	})

	t.Run("with valid request should return 200", func(t *testing.T) {
		folderService := foldertest.NewFakeService()
		srv, _, ruleStore := createConvertPrometheusSrv(t, withFolderService(folderService))
		rc := createRequestCtx()

		// Create two folders in the root folder
		fldr := randFolder()
		fldr.ParentUID = ""
		folderService.ExpectedFolder = fldr
		folderService.ExpectedFolders = []*folder.Folder{fldr}
		folderService.AddFolder(fldr)
		ruleStore.Folders[1] = append(ruleStore.Folders[1], fldr)

		// Create rules in both folders
		groupKey := models.GenerateGroupKey(rc.OrgID)
		groupKey.NamespaceUID = fldr.UID
		groupKey.RuleGroup = "test-group"
		rule := models.RuleGen.
			With(models.RuleGen.WithGroupKey(groupKey)).
			With(models.RuleGen.WithTitle("TestAlert")).
			With(models.RuleGen.WithIntervalSeconds(60)).
			With(models.RuleGen.WithPrometheusOriginalRuleDefinition(string(promRuleYAML))).
			With(withConsistentCondition).GenerateRef()
		ruleStore.PutRule(t.Context(), rule)

		// Create a rule in another group
		groupKeyNotFromProm := models.GenerateGroupKey(rc.OrgID)
		groupKeyNotFromProm.NamespaceUID = fldr.UID
		groupKeyNotFromProm.RuleGroup = "test-group-2"
		ruleInOtherFolder := models.RuleGen.
			With(models.RuleGen.WithGroupKey(groupKeyNotFromProm)).
			With(models.RuleGen.WithTitle("in another group")).
			With(models.RuleGen.WithIntervalSeconds(60)).
			With(withConsistentCondition).GenerateRef()
		ruleStore.PutRule(t.Context(), ruleInOtherFolder)

		t.Run("YAML response", func(t *testing.T) {
			getResp := srv.RouteConvertPrometheusGetRuleGroup(rc, fldr.Title, groupKey.RuleGroup)
			require.Equal(t, http.StatusOK, getResp.Status())

			var respGroup apimodels.PrometheusRuleGroup
			err := yaml.Unmarshal(getResp.Body(), &respGroup)
			require.NoError(t, err)

			require.Equal(t, groupKey.RuleGroup, respGroup.Name)
			require.Equal(t, prommodel.Duration(time.Duration(rule.IntervalSeconds)*time.Second), respGroup.Interval)
			require.Len(t, respGroup.Rules, 1)
			require.Equal(t, promRule.Alert, respGroup.Rules[0].Alert)
		})

		t.Run("JSON response", func(t *testing.T) {
			rc.Req.Header.Set("Accept", "application/json")
			getResp := srv.RouteConvertPrometheusGetRuleGroup(rc, fldr.Title, groupKey.RuleGroup)
			require.Equal(t, http.StatusOK, getResp.Status())

			var jsonGroup apimodels.PrometheusRuleGroup
			err := json.Unmarshal(getResp.Body(), &jsonGroup)
			require.NoError(t, err)

			require.Equal(t, groupKey.RuleGroup, jsonGroup.Name)
			require.Equal(t, prommodel.Duration(time.Duration(rule.IntervalSeconds)*time.Second), jsonGroup.Interval)
			require.Len(t, jsonGroup.Rules, 1)
			require.Equal(t, promRule.Alert, jsonGroup.Rules[0].Alert)
		})
	})
}

func TestRouteConvertPrometheusGetNamespace(t *testing.T) {
	promRule1 := apimodels.PrometheusRule{
		Alert: "test alert",
		Expr:  "vector(1) > 0",
		For:   new(prommodel.Duration(5 * time.Minute)),
		Labels: map[string]string{
			"severity": "critical",
		},
		Annotations: map[string]string{
			"summary": "test alert",
		},
	}

	promRule2 := apimodels.PrometheusRule{
		Alert: "test alert 2",
		Expr:  "vector(1) > 0",
		For:   new(prommodel.Duration(5 * time.Minute)),
		Labels: map[string]string{
			"severity": "also critical",
		},
		Annotations: map[string]string{
			"summary": "test alert 2",
		},
	}

	promGroup1 := apimodels.PrometheusRuleGroup{
		Name:     "Test Group",
		Interval: prommodel.Duration(1 * time.Minute),
		Rules: []apimodels.PrometheusRule{
			promRule1,
		},
	}
	promGroup2 := apimodels.PrometheusRuleGroup{
		Name:     "Test Group 2",
		Interval: prommodel.Duration(1 * time.Minute),
		Rules: []apimodels.PrometheusRule{
			promRule2,
		},
	}

	t.Run("with non-existent folder should return 404", func(t *testing.T) {
		srv, _, _ := createConvertPrometheusSrv(t)
		rc := createRequestCtx()

		response := srv.RouteConvertPrometheusGetNamespace(rc, "non-existent")
		require.Equal(t, http.StatusNotFound, response.Status())
	})

	t.Run("with valid request should return 200", func(t *testing.T) {
		folderService := foldertest.NewFakeService()
		srv, _, ruleStore := createConvertPrometheusSrv(t, withFolderService(folderService))
		rc := createRequestCtx()

		// Create two folders in the root folder
		fldr := randFolder()
		fldr.ParentUID = ""
		fldr2 := randFolder()
		fldr2.ParentUID = ""
		folderService.ExpectedFolders = []*folder.Folder{fldr, fldr2}
		folderService.AddFolder(fldr)
		folderService.AddFolder(fldr2)
		ruleStore.Folders[1] = append(ruleStore.Folders[1], fldr, fldr2)

		// Create a Grafana rule for each Prometheus rule
		for _, promGroup := range []apimodels.PrometheusRuleGroup{promGroup1, promGroup2} {
			groupKey := models.GenerateGroupKey(rc.OrgID)
			groupKey.NamespaceUID = fldr.UID
			groupKey.RuleGroup = promGroup.Name
			promRuleYAML, err := yaml.Marshal(promGroup.Rules[0])
			require.NoError(t, err)
			rule := models.RuleGen.
				With(models.RuleGen.WithGroupKey(groupKey)).
				With(models.RuleGen.WithTitle(promGroup.Rules[0].Alert)).
				With(models.RuleGen.WithIntervalSeconds(60)).
				With(models.RuleGen.WithPrometheusOriginalRuleDefinition(string(promRuleYAML))).
				With(withConsistentCondition).GenerateRef()
			ruleStore.PutRule(t.Context(), rule)
		}

		t.Run("YAML response", func(t *testing.T) {
			response := srv.RouteConvertPrometheusGetNamespace(rc, fldr.Title)
			require.Equal(t, http.StatusOK, response.Status())

			var respNamespaces map[string][]apimodels.PrometheusRuleGroup
			err := yaml.Unmarshal(response.Body(), &respNamespaces)
			require.NoError(t, err)

			require.Len(t, respNamespaces, 1)
			require.Contains(t, respNamespaces, fldr.Title)
			require.ElementsMatch(t, respNamespaces[fldr.Title], []apimodels.PrometheusRuleGroup{promGroup1, promGroup2})
		})

		t.Run("JSON response", func(t *testing.T) {
			rc.Req.Header.Set("Accept", "application/json")
			response := srv.RouteConvertPrometheusGetNamespace(rc, fldr.Title)
			require.Equal(t, http.StatusOK, response.Status())

			var jsonNamespaces map[string][]apimodels.PrometheusRuleGroup
			err := json.Unmarshal(response.Body(), &jsonNamespaces)
			require.NoError(t, err)

			require.Len(t, jsonNamespaces, 1)
			require.Contains(t, jsonNamespaces, fldr.Title)
			require.ElementsMatch(t, jsonNamespaces[fldr.Title], []apimodels.PrometheusRuleGroup{promGroup1, promGroup2})
		})
	})
}

func TestRouteConvertPrometheusGetRules(t *testing.T) {
	promRule1 := apimodels.PrometheusRule{
		Alert: "test alert",
		Expr:  "vector(1) > 0",
		For:   new(prommodel.Duration(5 * time.Minute)),
		Labels: map[string]string{
			"severity": "critical",
		},
		Annotations: map[string]string{
			"summary": "test alert",
		},
	}

	promRule2 := apimodels.PrometheusRule{
		Alert: "test alert 2",
		Expr:  "vector(1) > 0",
		For:   new(prommodel.Duration(5 * time.Minute)),
		Labels: map[string]string{
			"severity": "also critical",
		},
		Annotations: map[string]string{
			"summary": "test alert 2",
		},
	}

	promGroup1 := apimodels.PrometheusRuleGroup{
		Name:     "Test Group",
		Interval: prommodel.Duration(1 * time.Minute),
		Rules: []apimodels.PrometheusRule{
			promRule1,
		},
	}
	promGroup2 := apimodels.PrometheusRuleGroup{
		Name:     "Test Group 2",
		Interval: prommodel.Duration(1 * time.Minute),
		Rules: []apimodels.PrometheusRule{
			promRule2,
		},
	}

	assertEmptyResponse := func(t *testing.T, srv *ConvertPrometheusSrv, reqCtx *contextmodel.ReqContext) {
		t.Helper()

		response := srv.RouteConvertPrometheusGetRules(reqCtx)
		require.Equal(t, http.StatusOK, response.Status())

		var respNamespaces map[string][]apimodels.PrometheusRuleGroup
		err := yaml.Unmarshal(response.Body(), &respNamespaces)
		require.NoError(t, err)
		require.Empty(t, respNamespaces)
	}

	// testForEmptyResponses tests that RouteConvertPrometheusGetRules returns an empty response
	// when there are no rules in the folder or the folder does not exist.
	testForEmptyResponses := func(t *testing.T, withCustomFolderHeader bool) {
		rc := createRequestCtx()
		unknownFolderUID := "some unknown folder"
		rootFolderUID := ""
		if withCustomFolderHeader {
			rootFolderUID = unknownFolderUID
			rc.Req.Header.Set(folderUIDHeader, unknownFolderUID)
		}

		t.Run("for non-existent folder should return empty response", func(t *testing.T) {
			srv, _, _ := createConvertPrometheusSrv(t)
			assertEmptyResponse(t, srv, rc)
		})

		t.Run("for existing folder with no children should return empty response", func(t *testing.T) {
			folderService := foldertest.NewFakeService()
			srv, _, ruleStore := createConvertPrometheusSrv(t, withFolderService(folderService))

			fldr := randFolder()
			fldr.UID = unknownFolderUID
			fldr.ParentUID = rootFolderUID
			folderService.ExpectedFolders = []*folder.Folder{fldr}
			ruleStore.Folders[1] = append(ruleStore.Folders[1], fldr)

			assertEmptyResponse(t, srv, rc)
		})
	}

	t.Run("without custom root folder", func(t *testing.T) {
		testForEmptyResponses(t, false)
	})

	t.Run("with custom root folder", func(t *testing.T) {
		testForEmptyResponses(t, true)
	})

	t.Run("with rules should return 200 with rules", func(t *testing.T) {
		folderService := foldertest.NewFakeService()
		srv, _, ruleStore := createConvertPrometheusSrv(t, withFolderService(folderService))
		rc := createRequestCtx()

		// Create a folder in the root
		fldr := randFolder()
		fldr.ParentUID = ""
		folderService.AddFolder(fldr)
		folderService.ExpectedFolders = []*folder.Folder{fldr}
		ruleStore.Folders[1] = append(ruleStore.Folders[1], fldr)

		// Create a Grafana rule for each Prometheus rule
		for _, promGroup := range []apimodels.PrometheusRuleGroup{promGroup1, promGroup2} {
			groupKey := models.GenerateGroupKey(rc.OrgID)
			groupKey.NamespaceUID = fldr.UID
			groupKey.RuleGroup = promGroup.Name
			promRuleYAML, err := yaml.Marshal(promGroup.Rules[0])
			require.NoError(t, err)
			rule := models.RuleGen.
				With(models.RuleGen.WithGroupKey(groupKey)).
				With(models.RuleGen.WithTitle(promGroup.Rules[0].Alert)).
				With(models.RuleGen.WithIntervalSeconds(60)).
				With(models.RuleGen.WithPrometheusOriginalRuleDefinition(string(promRuleYAML))).
				With(withConsistentCondition).GenerateRef()
			ruleStore.PutRule(t.Context(), rule)
		}

		t.Run("YAML response", func(t *testing.T) {
			response := srv.RouteConvertPrometheusGetRules(rc)
			require.Equal(t, http.StatusOK, response.Status())

			var respNamespaces map[string][]apimodels.PrometheusRuleGroup
			err := yaml.Unmarshal(response.Body(), &respNamespaces)
			require.NoError(t, err)

			require.Len(t, respNamespaces, 1)
			require.Contains(t, respNamespaces, fldr.Title)
			require.ElementsMatch(t, respNamespaces[fldr.Title], []apimodels.PrometheusRuleGroup{promGroup1, promGroup2})
		})

		t.Run("JSON response", func(t *testing.T) {
			rc.Req.Header.Set("Accept", "application/json")
			response := srv.RouteConvertPrometheusGetRules(rc)
			require.Equal(t, http.StatusOK, response.Status())

			var jsonNamespaces map[string][]apimodels.PrometheusRuleGroup
			err := json.Unmarshal(response.Body(), &jsonNamespaces)
			require.NoError(t, err)

			require.Len(t, jsonNamespaces, 1)
			require.Contains(t, jsonNamespaces, fldr.Title)
			require.ElementsMatch(t, jsonNamespaces[fldr.Title], []apimodels.PrometheusRuleGroup{promGroup1, promGroup2})
		})
	})
}

func TestConvertPrometheusResponse(t *testing.T) {
	testData := map[string][]apimodels.PrometheusRuleGroup{
		"test": {
			{
				Name: "test-group",
				Rules: []apimodels.PrometheusRule{
					{
						Alert: "TestAlert",
						Expr:  "up == 0",
					},
				},
			},
		},
	}

	testCases := []struct {
		name          string
		acceptHeader  string
		expectedType  string
		checkResponse func(t *testing.T, body []byte)
	}{
		{
			name:         "by default returns YAML",
			expectedType: "text/yaml",
			checkResponse: func(t *testing.T, body []byte) {
				require.True(t, strings.Contains(string(body), "test-group"))
				require.True(t, strings.Contains(string(body), "TestAlert"))
				var result map[string][]apimodels.PrometheusRuleGroup
				err := yaml.Unmarshal(body, &result)
				require.NoError(t, err)
			},
		},
		{
			name:         "with application/json Accept header returns JSON",
			acceptHeader: "application/json",
			expectedType: "application/json",
			checkResponse: func(t *testing.T, body []byte) {
				require.True(t, strings.Contains(string(body), "test-group"))
				require.True(t, strings.Contains(string(body), "TestAlert"))
				var result map[string][]apimodels.PrometheusRuleGroup
				err := json.Unmarshal(body, &result)
				require.NoError(t, err)
			},
		},
		{
			name:         "with application/yaml accept header returns YAML",
			acceptHeader: "application/yaml",
			expectedType: "text/yaml",
			checkResponse: func(t *testing.T, body []byte) {
				require.True(t, strings.Contains(string(body), "test-group"))
				require.True(t, strings.Contains(string(body), "TestAlert"))
				var result map[string][]apimodels.PrometheusRuleGroup
				err := yaml.Unmarshal(body, &result)
				require.NoError(t, err)
			},
		},
		{
			name:         "with a header with both json and yaml returns JSON",
			acceptHeader: "application/yaml, application/json",
			expectedType: "application/json",
			checkResponse: func(t *testing.T, body []byte) {
				require.True(t, strings.Contains(string(body), "test-group"))
				require.True(t, strings.Contains(string(body), "TestAlert"))
				var result map[string][]apimodels.PrometheusRuleGroup
				err := json.Unmarshal(body, &result)
				require.NoError(t, err)
			},
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			rc := createRequestCtx()
			if tc.acceptHeader != "" {
				rc.Req.Header.Set("Accept", tc.acceptHeader)
			}

			response := convertPrometheusResponse(rc, http.StatusOK, testData)

			require.Equal(t, http.StatusOK, response.Status())
			tc.checkResponse(t, response.Body())
		})
	}
}

func TestRouteConvertPrometheusDeleteNamespace(t *testing.T) {
	t.Run("for non-existent folder should return 404", func(t *testing.T) {
		srv, _, _ := createConvertPrometheusSrv(t)
		rc := createRequestCtx()

		response := srv.RouteConvertPrometheusDeleteNamespace(rc, "non-existent")
		require.Equal(t, http.StatusNotFound, response.Status())
	})

	t.Run("for existing folder with no groups should return 404", func(t *testing.T) {
		folderService := foldertest.NewFakeService()
		srv, _, ruleStore := createConvertPrometheusSrv(t, withFolderService(folderService))
		rc := createRequestCtx()

		fldr := randFolder()
		fldr.ParentUID = ""
		folderService.ExpectedFolder = fldr
		folderService.ExpectedFolders = []*folder.Folder{fldr}
		ruleStore.Folders[1] = append(ruleStore.Folders[1], fldr)

		response := srv.RouteConvertPrometheusDeleteNamespace(rc, "non-existent")
		require.Equal(t, http.StatusNotFound, response.Status())
	})

	t.Run("valid request should delete rules", func(t *testing.T) {
		initNamespace := func(promDefinition string, opts ...convertPrometheusSrvOptionsFunc) (*ConvertPrometheusSrv, *fakes.RuleStore, *folder.Folder, *models.AlertRule) {
			folderService := foldertest.NewFakeService()
			srv, _, ruleStore := createConvertPrometheusSrv(t, append(opts, withFolderService(folderService))...)

			// Create a folder in the root
			fldr := randFolder()
			fldr.ParentUID = ""
			folderService.ExpectedFolder = fldr
			folderService.ExpectedFolders = []*folder.Folder{fldr}
			ruleStore.Folders[1] = append(ruleStore.Folders[1], fldr)

			rule := models.RuleGen.
				With(models.RuleGen.WithNamespaceUID(fldr.UID)).
				With(models.RuleGen.WithOrgID(1)).
				With(models.RuleGen.WithPrometheusOriginalRuleDefinition(promDefinition)).
				With(withConsistentCondition).GenerateRef()
			ruleStore.PutRule(t.Context(), rule)

			return srv, ruleStore, fldr, rule
		}

		t.Run("valid request should delete rules", func(t *testing.T) {
			srv, ruleStore, fldr, rule := initNamespace("prometheus definition")

			// Create another rule group in a different namespace that should not be deleted
			otherGroupName := "other-group"
			otherRule := models.RuleGen.
				With(models.RuleGen.WithOrgID(1)).
				With(models.RuleGen.WithGroupName(otherGroupName)).
				With(models.RuleGen.WithPrometheusOriginalRuleDefinition("other prometheus definition")).
				With(withConsistentCondition).GenerateRef()
			ruleStore.PutRule(t.Context(), otherRule)

			rc := createRequestCtx()

			response := srv.RouteConvertPrometheusDeleteNamespace(rc, fldr.Title)
			require.Equal(t, http.StatusAccepted, response.Status())

			// Verify the rule in the specified group was deleted
			remaining, err := ruleStore.GetAlertRuleByUID(t.Context(), &models.GetAlertRuleByUIDQuery{
				UID:   rule.UID,
				OrgID: rule.OrgID,
			})
			require.Error(t, err)
			require.Nil(t, remaining)

			// Verify the rule in the other group still exists
			remainingOther, err := ruleStore.GetAlertRuleByUID(t.Context(), &models.GetAlertRuleByUIDQuery{
				UID:   otherRule.UID,
				OrgID: otherRule.OrgID,
			})
			require.NoError(t, err)
			require.NotNil(t, remainingOther)
		})

		t.Run("fails to delete rules when they are provisioned", func(t *testing.T) {
			provenanceStore := fakes.NewFakeProvisioningStore()
			srv, ruleStore, fldr, rule := initNamespace("", withProvenanceStore(provenanceStore))
			rc := createRequestCtx()

			// Create a provisioned rule
			rule2 := models.RuleGen.
				With(models.RuleGen.WithNamespaceUID(fldr.UID)).
				With(models.RuleGen.WithOrgID(1)).
				With(models.RuleGen.WithPrometheusOriginalRuleDefinition("prometheus definition")).
				With(withConsistentCondition).GenerateRef()
			ruleStore.PutRule(t.Context(), rule2)
			err := provenanceStore.SetProvenance(t.Context(), rule2, 1, models.ProvenanceAPI)
			require.NoError(t, err)

			response := srv.RouteConvertPrometheusDeleteNamespace(rc, fldr.Title)
			require.Equal(t, http.StatusConflict, response.Status())

			// Verify the rule is still present
			remaining, err := ruleStore.GetAlertRuleByUID(t.Context(), &models.GetAlertRuleByUIDQuery{
				UID:   rule.UID,
				OrgID: rule.OrgID,
			})
			require.NoError(t, err)
			require.NotNil(t, remaining)
		})

		t.Run("with disable provenance header should still be able to delete rules", func(t *testing.T) {
			provenanceStore := fakes.NewFakeProvisioningStore()
			srv, ruleStore, fldr, rule := initNamespace("prometheus definition", withProvenanceStore(provenanceStore))

			// Mark the rule as provisioned with API provenance
			err := provenanceStore.SetProvenance(t.Context(), rule, 1, models.ProvenanceConvertedPrometheus)
			require.NoError(t, err)

			rc := createRequestCtx()
			rc.Req.Header.Set("X-Disable-Provenance", "true")

			response := srv.RouteConvertPrometheusDeleteNamespace(rc, fldr.Title)
			require.Equal(t, http.StatusAccepted, response.Status())

			// Verify the rule was deleted
			remaining, err := ruleStore.GetAlertRuleByUID(t.Context(), &models.GetAlertRuleByUIDQuery{
				UID:   rule.UID,
				OrgID: rule.OrgID,
			})
			require.Error(t, err)
			require.Nil(t, remaining)
		})
	})
}

func TestRouteConvertPrometheusDeleteRuleGroup(t *testing.T) {
	t.Run("for non-existent folder should return 404", func(t *testing.T) {
		srv, _, _ := createConvertPrometheusSrv(t)
		rc := createRequestCtx()

		response := srv.RouteConvertPrometheusDeleteRuleGroup(rc, "non-existent", "test-group")
		require.Equal(t, http.StatusNotFound, response.Status())
	})

	t.Run("for existing folder with no group should return 404", func(t *testing.T) {
		folderService := foldertest.NewFakeService()
		srv, _, ruleStore := createConvertPrometheusSrv(t, withFolderService(folderService))
		rc := createRequestCtx()

		fldr := randFolder()
		fldr.ParentUID = ""
		folderService.ExpectedFolder = fldr
		folderService.ExpectedFolders = []*folder.Folder{fldr}
		ruleStore.Folders[1] = append(ruleStore.Folders[1], fldr)

		response := srv.RouteConvertPrometheusDeleteRuleGroup(rc, fldr.Title, "test-group")
		require.Equal(t, http.StatusNotFound, response.Status())
	})

	const groupName = "test-group"

	t.Run("valid request should delete rules", func(t *testing.T) {
		initGroup := func(promDefinition string, groupName string, opts ...convertPrometheusSrvOptionsFunc) (*ConvertPrometheusSrv, *fakes.RuleStore, *folder.Folder, *models.AlertRule) {
			folderService := foldertest.NewFakeService()
			srv, _, ruleStore := createConvertPrometheusSrv(t, append(opts, withFolderService(folderService))...)

			// Create a folder in the root
			fldr := randFolder()
			fldr.ParentUID = ""
			folderService.ExpectedFolder = fldr
			folderService.ExpectedFolders = []*folder.Folder{fldr}
			ruleStore.Folders[1] = append(ruleStore.Folders[1], fldr)

			rule := models.RuleGen.
				With(models.RuleGen.WithNamespaceUID(fldr.UID)).
				With(models.RuleGen.WithOrgID(1)).
				With(models.RuleGen.WithGroupName(groupName)).
				With(models.RuleGen.WithPrometheusOriginalRuleDefinition(promDefinition)).
				With(withConsistentCondition).GenerateRef()
			ruleStore.PutRule(t.Context(), rule)

			return srv, ruleStore, fldr, rule
		}

		t.Run("valid request should delete rules", func(t *testing.T) {
			srv, ruleStore, fldr, rule := initGroup("prometheus definition", groupName)
			rc := createRequestCtx()

			// Create another rule in a different group that should not be deleted
			otherGroupName := "other-group"
			otherRule := models.RuleGen.
				With(models.RuleGen.WithNamespaceUID(fldr.UID)).
				With(models.RuleGen.WithOrgID(1)).
				With(models.RuleGen.WithGroupName(otherGroupName)).
				With(models.RuleGen.WithPrometheusOriginalRuleDefinition("other prometheus definition")).
				With(withConsistentCondition).GenerateRef()
			ruleStore.PutRule(t.Context(), otherRule)

			response := srv.RouteConvertPrometheusDeleteRuleGroup(rc, fldr.Title, groupName)
			require.Equal(t, http.StatusAccepted, response.Status())

			// Verify the rule was deleted
			remaining, err := ruleStore.GetAlertRuleByUID(t.Context(), &models.GetAlertRuleByUIDQuery{
				UID:   rule.UID,
				OrgID: rule.OrgID,
			})
			require.Error(t, err)
			require.Nil(t, remaining)

			// Verify the otherRule from the "other-group" is still present
			otherRuleRefreshed, err := ruleStore.GetAlertRuleByUID(t.Context(), &models.GetAlertRuleByUIDQuery{
				UID:   otherRule.UID,
				OrgID: otherRule.OrgID,
			})
			require.NoError(t, err)
			require.NotNil(t, otherRuleRefreshed)
		})

		t.Run("fails to delete rules when they are provisioned", func(t *testing.T) {
			provenanceStore := fakes.NewFakeProvisioningStore()
			srv, ruleStore, fldr, rule := initGroup("", groupName, withProvenanceStore(provenanceStore))
			rc := createRequestCtx()

			// Create a provisioned rule
			rule2 := models.RuleGen.
				With(models.RuleGen.WithNamespaceUID(fldr.UID)).
				With(models.RuleGen.WithOrgID(1)).
				With(models.RuleGen.WithGroupName(groupName)).
				With(models.RuleGen.WithPrometheusOriginalRuleDefinition("prometheus definition")).
				With(withConsistentCondition).GenerateRef()
			ruleStore.PutRule(t.Context(), rule2)
			err := provenanceStore.SetProvenance(t.Context(), rule2, 1, models.ProvenanceAPI)
			require.NoError(t, err)

			response := srv.RouteConvertPrometheusDeleteRuleGroup(rc, fldr.Title, groupName)
			require.Equal(t, http.StatusConflict, response.Status())

			// Verify the rule is still present
			remaining, err := ruleStore.GetAlertRuleByUID(t.Context(), &models.GetAlertRuleByUIDQuery{
				UID:   rule.UID,
				OrgID: rule.OrgID,
			})
			require.NoError(t, err)
			require.NotNil(t, remaining)
		})

		t.Run("with disable provenance header should still be able to delete rules", func(t *testing.T) {
			provenanceStore := fakes.NewFakeProvisioningStore()
			srv, ruleStore, fldr, rule := initGroup("prometheus definition", groupName, withProvenanceStore(provenanceStore))

			// Mark the rule as provisioned with API provenance
			err := provenanceStore.SetProvenance(t.Context(), rule, 1, models.ProvenanceConvertedPrometheus)
			require.NoError(t, err)

			rc := createRequestCtx()
			rc.Req.Header.Set("X-Disable-Provenance", "true")

			response := srv.RouteConvertPrometheusDeleteRuleGroup(rc, fldr.Title, groupName)
			require.Equal(t, http.StatusAccepted, response.Status())

			// Verify the rule was deleted
			remaining, err := ruleStore.GetAlertRuleByUID(t.Context(), &models.GetAlertRuleByUIDQuery{
				UID:   rule.UID,
				OrgID: rule.OrgID,
			})
			require.Error(t, err)
			require.Nil(t, remaining)
		})
	})

	t.Run("should not delete non-imported rule groups", func(t *testing.T) {
		folderService := foldertest.NewFakeService()
		srv, _, ruleStore := createConvertPrometheusSrv(t, withFolderService(folderService))
		rc := createRequestCtx()

		fldr := randFolder()
		fldr.ParentUID = ""
		folderService.ExpectedFolder = fldr
		folderService.ExpectedFolders = []*folder.Folder{fldr}
		ruleStore.Folders[1] = append(ruleStore.Folders[1], fldr)

		rule := models.RuleGen.
			With(models.RuleGen.WithNamespaceUID(fldr.UID)).
			With(models.RuleGen.WithOrgID(1)).
			With(models.RuleGen.WithGroupName(groupName)).
			With(withConsistentCondition).GenerateRef()
		ruleStore.PutRule(t.Context(), rule)

		// Attempt to delete via convert endpoint should return 404
		response := srv.RouteConvertPrometheusDeleteRuleGroup(rc, fldr.Title, groupName)
		require.Equal(t, http.StatusNotFound, response.Status())

		// Verify the rule is still present
		remaining, err := ruleStore.GetAlertRuleByUID(t.Context(), &models.GetAlertRuleByUIDQuery{
			UID:   rule.UID,
			OrgID: rule.OrgID,
		})
		require.NoError(t, err)
		require.NotNil(t, remaining)
	})
}

func TestRouteConvertPrometheusPostRuleGroups(t *testing.T) {
	folderService := foldertest.NewFakeService()
	srv, _, ruleStore := createConvertPrometheusSrv(t, withFolderService(folderService))

	req := createRequestCtx()
	req.Req.Header.Set(datasourceUIDHeader, existingDSUID)

	// Create test prometheus rules
	promAlertRule := apimodels.PrometheusRule{
		Alert: "TestAlert",
		Expr:  "up == 0",
		For:   new(prommodel.Duration(5 * time.Minute)),
		Labels: map[string]string{
			"severity": "critical",
		},
	}

	promRecordingRule := apimodels.PrometheusRule{
		Record: "TestRecordingRule",
		Expr:   "up == 0",
	}

	promGroup1 := apimodels.PrometheusRuleGroup{
		Name:     "TestGroup1",
		Interval: prommodel.Duration(1 * time.Minute),
		Rules:    []apimodels.PrometheusRule{promAlertRule},
		Labels: map[string]string{
			"group_label": "group_value",
		},
	}

	queryOffset := prommodel.Duration(5 * time.Minute)
	promGroup2 := apimodels.PrometheusRuleGroup{
		Name:        "TestGroup2",
		Interval:    prommodel.Duration(1 * time.Minute),
		Rules:       []apimodels.PrometheusRule{promAlertRule},
		QueryOffset: &queryOffset,
	}

	promGroup3 := apimodels.PrometheusRuleGroup{
		Name:     "TestGroup3",
		Interval: prommodel.Duration(1 * time.Minute),
		Rules:    []apimodels.PrometheusRule{promAlertRule, promRecordingRule},
	}

	promGroups := map[string][]apimodels.PrometheusRuleGroup{
		"namespace1": {promGroup1, promGroup2},
		"namespace2": {promGroup3},
	}

	t.Run("should convert prometheus rules to Grafana rules", func(t *testing.T) {
		// Call the endpoint
		response := srv.RouteConvertPrometheusPostRuleGroups(req, promGroups)
		require.Equal(t, http.StatusAccepted, response.Status())

		// Verify the rules were created
		rules, err := ruleStore.ListAlertRules(req.Req.Context(), &models.ListAlertRulesQuery{
			OrgID: req.GetOrgID(),
		})
		require.NoError(t, err)
		require.Len(t, rules, 4)

		// Verify rule content
		for _, rule := range rules {
			require.Equal(t, int64(60), rule.IntervalSeconds) // 1 minute interval

			// Check that the rule matches one of our original prometheus rules
			switch rule.RuleGroup {
			case "TestGroup1":
				require.Equal(t, "TestAlert", rule.Title)
				require.Equal(t, "critical", rule.Labels["severity"])
				require.Equal(t, 5*time.Minute, rule.For)
				require.Equal(t, "group_value", rule.Labels["group_label"])
			case "TestGroup2":
				require.Equal(t, "TestAlert", rule.Title)
				require.Equal(t, "critical", rule.Labels["severity"])
				require.Equal(t, 5*time.Minute, rule.For)
				for _, q := range rule.Data {
					if !expr.IsDataSource(q.DatasourceUID) {
						require.Equal(t, models.Duration(queryOffset), q.RelativeTimeRange.To)
					}
				}
			case "TestGroup3":
				switch rule.Title {
				case "TestAlert":
					require.Equal(t, "critical", rule.Labels["severity"])
					require.Equal(t, 5*time.Minute, rule.For)
				case "TestRecordingRule":
					require.Equal(t, "TestRecordingRule", rule.Record.Metric)
				default:
					t.Fatalf("unexpected rule title: %s", rule.Title)
				}
			default:
				t.Fatalf("unexpected rule group: %s", rule.RuleGroup)
			}
		}
	})

	t.Run("should convert Prometheus rules to Grafana rules but pause recording rules", func(t *testing.T) {
		clear(ruleStore.Rules)

		req.Req.Header.Set(alertRulesPausedHeader, "false")
		req.Req.Header.Set(recordingRulesPausedHeader, "true")

		// Call the endpoint
		response := srv.RouteConvertPrometheusPostRuleGroups(req, promGroups)
		require.Equal(t, http.StatusAccepted, response.Status())

		// Verify the rules were created
		rules, err := ruleStore.ListAlertRules(req.Req.Context(), &models.ListAlertRulesQuery{
			OrgID: req.GetOrgID(),
		})
		require.NoError(t, err)
		require.Len(t, rules, 4)

		// Verify the recording rule is paused
		for _, rule := range rules {
			if rule.Record != nil {
				require.True(t, rule.IsPaused)
			}
		}
	})

	t.Run("should convert Prometheus rules to Grafana rules but pause alert rules", func(t *testing.T) {
		clear(ruleStore.Rules)

		req.Req.Header.Set(alertRulesPausedHeader, "true")
		req.Req.Header.Set(recordingRulesPausedHeader, "false")

		// Call the endpoint
		response := srv.RouteConvertPrometheusPostRuleGroups(req, promGroups)
		require.Equal(t, http.StatusAccepted, response.Status())

		// Verify the rules were created
		rules, err := ruleStore.ListAlertRules(req.Req.Context(), &models.ListAlertRulesQuery{
			OrgID: req.GetOrgID(),
		})
		require.NoError(t, err)
		require.Len(t, rules, 4)

		// Verify the alert rule is paused
		for _, rule := range rules {
			if rule.Record == nil {
				require.True(t, rule.IsPaused)
			}
		}
	})

	t.Run("should convert Prometheus rules to Grafana rules but pause both alert and recording rules", func(t *testing.T) {
		clear(ruleStore.Rules)

		req.Req.Header.Set(recordingRulesPausedHeader, "true")
		req.Req.Header.Set(alertRulesPausedHeader, "true")

		// Call the endpoint
		response := srv.RouteConvertPrometheusPostRuleGroups(req, promGroups)
		require.Equal(t, http.StatusAccepted, response.Status())

		// Verify the rules were created
		rules, err := ruleStore.ListAlertRules(req.Req.Context(), &models.ListAlertRulesQuery{
			OrgID: req.GetOrgID(),
		})
		require.NoError(t, err)
		require.Len(t, rules, 4)

		// Verify the alert rule is paused
		for _, rule := range rules {
			require.True(t, rule.IsPaused)
		}
	})

	t.Run("convert Prometheus rules to Grafana rules into a specified target folder", func(t *testing.T) {
		clear(ruleStore.Rules)

		// Create a target folder to move the rules into
		fldr := randFolder()
		fldr.ParentUID = ""
		folderService.ExpectedFolder = fldr
		folderService.ExpectedFolders = []*folder.Folder{fldr}
		ruleStore.Folders[1] = append(ruleStore.Folders[1], fldr)

		req.Req.Header.Del(recordingRulesPausedHeader)
		req.Req.Header.Del(alertRulesPausedHeader)
		req.Req.Header.Set(folderUIDHeader, fldr.UID)

		// Call the endpoint
		response := srv.RouteConvertPrometheusPostRuleGroups(req, promGroups)
		require.Equal(t, http.StatusAccepted, response.Status())

		// Verify the rules were created
		rules, err := ruleStore.ListAlertRules(req.Req.Context(), &models.ListAlertRulesQuery{
			OrgID: req.GetOrgID(),
		})

		require.NoError(t, err)
		require.Len(t, rules, 4)

		for _, rule := range rules {
			parentFolders, err := folderService.GetParents(t.Context(), folder.GetParentsQuery{UID: rule.NamespaceUID, OrgID: 1})
			require.NoError(t, err)
			require.Len(t, parentFolders, 1)
			require.Equal(t, fldr.UID, parentFolders[0].UID)
		}
	})
}

type convertPrometheusSrvOptions struct {
	provenanceStore              provisioning.ProvisioningStore
	fakeAccessControlRuleService *acfakes.FakeRuleService
	quotaChecker                 *provisioning.MockQuotaChecker
	featureToggles               featuremgmt.FeatureToggles
	alertmanager                 Alertmanager
	folderService                folder.Service
	rulerSync                    externalRulerSyncChecker
	groupClients                 **groupwritertest.Clients
	withoutRuleSequences         bool
	requests                     *prometheus.CounterVec
	ruleValidator                provisioning.RuleMutationValidator
}

// withGroupClients sets clients to the rules API that the server writes converted groups to.
func withGroupClients(clients **groupwritertest.Clients) convertPrometheusSrvOptionsFunc {
	return func(opts *convertPrometheusSrvOptions) {
		opts.groupClients = clients
	}
}

type convertPrometheusSrvOptionsFunc func(*convertPrometheusSrvOptions)

// withoutRuleSequences turns off writing converted groups through the rules API.
func withoutRuleSequences() convertPrometheusSrvOptionsFunc {
	return func(opts *convertPrometheusSrvOptions) {
		opts.withoutRuleSequences = true
	}
}

func withProvenanceStore(store provisioning.ProvisioningStore) convertPrometheusSrvOptionsFunc {
	return func(opts *convertPrometheusSrvOptions) {
		opts.provenanceStore = store
	}
}

func withFakeAccessControlRuleService(service *acfakes.FakeRuleService) convertPrometheusSrvOptionsFunc {
	return func(opts *convertPrometheusSrvOptions) {
		opts.fakeAccessControlRuleService = service
	}
}

func withQuotaChecker(checker *provisioning.MockQuotaChecker) convertPrometheusSrvOptionsFunc {
	return func(opts *convertPrometheusSrvOptions) {
		opts.quotaChecker = checker
	}
}

func withFeatureToggles(toggles featuremgmt.FeatureToggles) convertPrometheusSrvOptionsFunc {
	return func(opts *convertPrometheusSrvOptions) {
		opts.featureToggles = toggles
	}
}

func withAlertmanager(am Alertmanager) convertPrometheusSrvOptionsFunc {
	return func(opts *convertPrometheusSrvOptions) {
		opts.alertmanager = am
	}
}

func withRulerSync(checker externalRulerSyncChecker) convertPrometheusSrvOptionsFunc {
	return func(opts *convertPrometheusSrvOptions) {
		opts.rulerSync = checker
	}
}

type fakeRulerSyncChecker struct {
	configured     bool
	err            error
	managedFolders map[string]bool
}

func (f fakeRulerSyncChecker) IsConfiguredForOrg(context.Context, int64) (bool, error) {
	return f.configured, f.err
}

func (f fakeRulerSyncChecker) IsManagedFolder(_ context.Context, _ int64, folderUID string) (bool, error) {
	if f.err != nil {
		return false, f.err
	}
	return f.managedFolders[folderUID], nil
}

func withFolderService(f folder.Service) convertPrometheusSrvOptionsFunc {
	return func(opts *convertPrometheusSrvOptions) {
		opts.folderService = f
	}
}

func createConvertPrometheusSrv(t *testing.T, opts ...convertPrometheusSrvOptionsFunc) (*ConvertPrometheusSrv, *dsfakes.FakeCacheService, *fakes.RuleStore) {
	t.Helper()

	// By default the quota checker will allow the operation
	quotas := &provisioning.MockQuotaChecker{}
	quotas.EXPECT().LimitOK()

	options := convertPrometheusSrvOptions{
		provenanceStore: fakes.NewFakeProvisioningStore(),
		// Writes through the rules API read the group's rules first, so the user can read them.
		fakeAccessControlRuleService: &acfakes.FakeRuleService{HasAccessFunc: func(context.Context, identity.Requester, ac.Evaluator) (bool, error) { return true, nil }},
		quotaChecker:                 quotas,
		folderService:                foldertest.NewFakeService(),
		rulerSync:                    fakeRulerSyncChecker{},
		requests:                     metrics.NewAPIMetrics(nil).ConvertRequests,
		ruleValidator:                provisioning.NoopRuleMutationValidator{},
	}

	for _, opt := range opts {
		opt(&options)
	}
	err := openfeature.SetProviderAndWait(memprovider.NewInMemoryProvider(map[string]memprovider.InMemoryFlag{
		featuremgmt.FlagAlertingPrometheusConversionRuleSequences: {
			Key:      featuremgmt.FlagAlertingPrometheusConversionRuleSequences,
			Variants: map[string]any{"": !options.withoutRuleSequences},
		},
	}))
	require.NoError(t, err)
	t.Cleanup(func() { _ = openfeature.SetProviderAndWait(openfeature.NoopProvider{}) })

	ruleStore := fakes.NewRuleStore(t)
	folder := randFolder()
	ruleStore.Folders[1] = append(ruleStore.Folders[1], folder)

	dsCache := &dsfakes.FakeCacheService{}
	ds := &datasources.DataSource{
		UID:  existingDSUID,
		Type: datasources.DS_PROMETHEUS,
	}
	dsCache.DataSources = append(dsCache.DataSources, ds)

	alertRuleService := provisioning.NewAlertRuleService(
		ruleStore,
		options.provenanceStore,
		options.folderService,
		options.quotaChecker,
		&provisioning.NopTransactionManager{},
		60,
		10,
		100,
		log.New("test"),
		&provisioning.NotificationSettingsValidatorProviderFake{},
		options.fakeAccessControlRuleService,
		options.ruleValidator,
	)

	cfg := &setting.UnifiedAlertingSettings{
		DefaultRuleEvaluationInterval: 1 * time.Minute,
		RecordingRules: setting.RecordingRuleSettings{
			Enabled: true,
		},
	}

	// Converted groups are written through the rules API, which writes them to the same store.
	groupwritertest.PersistUpdates(ruleStore)
	legacyService := legacy.New(
		ruleStore,
		options.provenanceStore,
		options.folderService,
		options.quotaChecker,
		&provisioning.NopTransactionManager{},
		60,
		log.New("test"),
		&provisioning.NotificationSettingsValidatorProviderFake{},
		options.fakeAccessControlRuleService,
		options.ruleValidator,
		func(int64) string { return "default" },
	)
	clients := groupwritertest.NewClientsWithRules(legacyService, &user.SignedInUser{OrgID: 1})
	if options.groupClients != nil {
		*options.groupClients = clients
	}
	groups := groupwriter.NewWriter(clients, func(int64) string { return "default" })

	srv := NewConvertPrometheusSrv(cfg, log.NewNopLogger(), ruleStore, dsCache, alertRuleService, options.featureToggles, options.alertmanager, nil, options.rulerSync, groups, options.requests)

	return srv, dsCache, ruleStore
}

func createRequestCtx() *contextmodel.ReqContext {
	req := httptest.NewRequest("GET", "http://localhost", nil)
	req.Header.Set(datasourceUIDHeader, existingDSUID)

	return &contextmodel.ReqContext{
		Context: &web.Context{
			Req:  req,
			Resp: web.NewResponseWriter("GET", httptest.NewRecorder()),
		},
		SignedInUser: &user.SignedInUser{OrgID: 1},
	}
}

// assertRulesUseDatasource retrieves all alert rules from the store and verifies they use the expected datasource
func assertRulesUseDatasource(t *testing.T, ruleStore *fakes.RuleStore, expectedDatasourceUID string, expectedRuleCount int) {
	t.Helper()

	rules, err := ruleStore.ListAlertRules(t.Context(), &models.ListAlertRulesQuery{
		OrgID: 1,
	})
	require.NoError(t, err)
	require.Len(t, rules, expectedRuleCount)

	for _, rule := range rules {
		if rule.Record == nil {
			// The rules API keeps queries by refID, so the datasource query isn't necessarily first.
			var datasourceUIDs []string
			for _, q := range rule.Data {
				if !expr.IsDataSource(q.DatasourceUID) {
					datasourceUIDs = append(datasourceUIDs, q.DatasourceUID)
				}
			}
			require.Equal(t, []string{expectedDatasourceUID}, datasourceUIDs, rule.Title)
		} else {
			require.Equal(t, expectedDatasourceUID, rule.Record.TargetDatasourceUID)
		}
	}
}

// Test parseBooleanHeader function which handles boolean header values
func TestParseBooleanHeader(t *testing.T) {
	headerName := "X-Test-Header"

	t.Run("should return false when header is not present", func(t *testing.T) {
		result, err := parseBooleanHeader("", headerName)
		require.NoError(t, err)
		require.False(t, result)
	})

	t.Run("should return true when header is 'true'", func(t *testing.T) {
		result, err := parseBooleanHeader("true", headerName)
		require.NoError(t, err)
		require.True(t, result)
	})

	t.Run("should return false when header is 'false'", func(t *testing.T) {
		result, err := parseBooleanHeader("false", headerName)
		require.NoError(t, err)
		require.False(t, result)
	})

	t.Run("should return true when header is 'TRUE' (case insensitive)", func(t *testing.T) {
		result, err := parseBooleanHeader("TRUE", headerName)
		require.NoError(t, err)
		require.True(t, result)
	})

	t.Run("should return error when header has invalid value", func(t *testing.T) {
		_, err := parseBooleanHeader("invalid", headerName)
		require.Error(t, err)
		require.ErrorContains(t, err, "Invalid value for header")
	})

	t.Run("should return error when header is numeric but not 0/1", func(t *testing.T) {
		_, err := parseBooleanHeader("2", headerName)
		require.Error(t, err)
	})
}

func TestGetWorkingFolderUID(t *testing.T) {
	t.Run("should return root folder UID when header is not present", func(t *testing.T) {
		rc := createRequestCtx()
		rc.Req.Header.Del(folderUIDHeader)

		folderUID := getWorkingFolderUID(rc)
		require.Equal(t, folder.LegacyRootFolderUID, folderUID) //nolint:staticcheck
	})

	t.Run("should return specified folder UID when header is present", func(t *testing.T) {
		rc := createRequestCtx()
		specifiedFolderUID := "specified-folder-uid"
		rc.Req.Header.Set(folderUIDHeader, specifiedFolderUID)

		folderUID := getWorkingFolderUID(rc)
		require.Equal(t, specifiedFolderUID, folderUID)
	})

	t.Run("should return root folder UID when header is empty", func(t *testing.T) {
		rc := createRequestCtx()
		rc.Req.Header.Set(folderUIDHeader, "")

		folderUID := getWorkingFolderUID(rc)
		require.Equal(t, folder.LegacyRootFolderUID, folderUID) //nolint:staticcheck
	})

	t.Run("should trim whitespace from header value", func(t *testing.T) {
		rc := createRequestCtx()
		specifiedFolderUID := "specified-folder-uid"
		rc.Req.Header.Set(folderUIDHeader, "  "+specifiedFolderUID+"  ")

		folderUID := getWorkingFolderUID(rc)
		require.Equal(t, specifiedFolderUID, folderUID)
	})
}

func TestGetManagerProperties(t *testing.T) {
	t.Run("should return ManagerKindClassicConvertedPrometheus when header is not present", func(t *testing.T) {
		rc := createRequestCtx()
		rc.Req.Header.Del(disableProvenanceHeaderName)

		mp := getManagerProperties(rc)
		require.Equal(t, utils.ManagerKindClassicConvertedPrometheus, mp.Kind) //nolint:staticcheck
	})

	t.Run("should return empty manager when header is present", func(t *testing.T) {
		rc := createRequestCtx()
		rc.Req.Header.Set(disableProvenanceHeaderName, "true")

		mp := getManagerProperties(rc)
		require.Equal(t, utils.ManagerKindUnknown, mp.Kind)
	})

	t.Run("should return empty manager when header is present with any value", func(t *testing.T) {
		rc := createRequestCtx()
		rc.Req.Header.Set(disableProvenanceHeaderName, "")

		mp := getManagerProperties(rc)
		require.Equal(t, utils.ManagerKindUnknown, mp.Kind)
	})
}

type mockAlertmanager struct {
	mock.Mock
}

func (m *mockAlertmanager) SaveAndApplyExtraConfiguration(ctx context.Context, org int64, user identity.Requester, authz notifier.ExtraConfigAuthz, extraConfig v1.ExtraConfiguration, replace, dryRun, promote bool) (merge.MergeResult, error) {
	args := m.Called(ctx, org, user, authz, extraConfig, replace, dryRun, promote)
	return args.Get(0).(merge.MergeResult), args.Error(1)
}

func (m *mockAlertmanager) GetAlertmanagerConfiguration(ctx context.Context, org int64, withAutogen bool) (apimodels.GettableUserConfig, error) {
	args := m.Called(ctx, org, withAutogen)
	return args.Get(0).(apimodels.GettableUserConfig), args.Error(1)
}

func (m *mockAlertmanager) DeleteExtraConfiguration(ctx context.Context, org int64, user identity.Requester, authz notifier.ExtraConfigAuthz, identifier string) error {
	args := m.Called(ctx, org, user, authz, identifier)
	return args.Error(0)
}

func (m *mockAlertmanager) PromoteExtraConfiguration(ctx context.Context, org int64, user identity.Requester, authz notifier.ExtraConfigAuthz, identifier string) (merge.MergeResult, error) {
	args := m.Called(ctx, org, user, authz, identifier)
	return args.Get(0).(merge.MergeResult), args.Error(1)
}

func (m *mockAlertmanager) IsExternalAMSyncConfiguredForOrg(ctx context.Context, orgID int64) (bool, error) {
	args := m.Called(ctx, orgID)
	return args.Bool(0), args.Error(1)
}

func TestRouteConvertPrometheusPostAlertmanagerConfig(t *testing.T) {
	const identifier = "test-config"
	mockAM := &mockAlertmanager{}
	mockAM.On("IsExternalAMSyncConfiguredForOrg", mock.Anything, int64(1)).Return(false, nil).Maybe()

	ft := featuremgmt.WithFeatures(featuremgmt.FlagAlertingImportAlertmanagerAPI)
	srv, _, _ := createConvertPrometheusSrv(t, withAlertmanager(mockAM), withFeatureToggles(ft))

	for _, tc := range []struct {
		name   string
		header string
	}{
		{name: "import"},
		{name: "dry run", header: dryRunHeader},
		{name: "promote", header: promoteHeader},
	} {
		t.Run("rejects unknown fields on "+tc.name, func(t *testing.T) {
			rc := createRequestCtx()
			if tc.header != "" {
				rc.Req.Header.Set(tc.header, "true")
			}
			response := srv.RouteConvertPrometheusPostAlertmanagerConfig(rc, apimodels.AlertmanagerUserConfig{
				AlertmanagerConfig: "route: {receiver: default}\nreceivers:\n  - name: default\n    foo_configs: [{}]",
			})
			require.Equal(t, http.StatusBadRequest, response.Status())
		})
	}

	t.Run("returns bad request when the identifier already exists", func(t *testing.T) {
		const reservedIdentifier = "default"

		mockAM := &mockAlertmanager{}
		mockAM.On("IsExternalAMSyncConfiguredForOrg", mock.Anything, int64(1)).Return(false, nil).Once()
		identifierExists := notifier.ErrIdentifierAlreadyExists.Build(errutil.TemplateData{
			Public: map[string]interface{}{"Identifier": reservedIdentifier},
		})
		mockAM.On("SaveAndApplyExtraConfiguration", mock.Anything, int64(1), mock.Anything, mock.Anything,
			mock.MatchedBy(func(extraConfig v1.ExtraConfiguration) bool { return extraConfig.Identifier == reservedIdentifier }),
			false, false, false).Return(merge.MergeResult{}, identifierExists).Once()

		srv, _, _ := createConvertPrometheusSrv(t, withAlertmanager(mockAM), withFeatureToggles(ft))
		rc := createRequestCtx()
		rc.Req = rc.Req.WithContext(t.Context())
		rc.Req.Header.Set(configIdentifierHeader, reservedIdentifier)

		response := srv.RouteConvertPrometheusPostAlertmanagerConfig(rc, apimodels.AlertmanagerUserConfig{
			AlertmanagerConfig: `{"route":{"receiver":"default"},"receivers":[{"name":"default"}]}`,
		})

		require.Equal(t, http.StatusBadRequest, response.Status())
		var body struct {
			Message   string `json:"message"`
			MessageID string `json:"messageId"`
		}
		require.NoError(t, json.Unmarshal(response.Body(), &body))
		require.Equal(t, "Identifier [default] is already used by existing managed routes. Use another identifier or delete the existing route.", body.Message)
		require.Equal(t, "alerting.notifications.alertmanager.identifierAlreadyExists", body.MessageID)
		mockAM.AssertExpectations(t)
	})

	t.Run("should parse headers and call SaveAndApplyExtraConfiguration", func(t *testing.T) {
		mockAM.On("SaveAndApplyExtraConfiguration", mock.Anything, int64(1), mock.Anything, mock.Anything, mock.MatchedBy(func(extraConfig v1.ExtraConfiguration) bool {
			return extraConfig.Identifier == identifier &&
				len(extraConfig.TemplateFiles) == 1 &&
				extraConfig.TemplateFiles["test.tmpl"] == "{{ define \"test\" }}Hello{{ end }}"
		}), false, false, false).Return(merge.MergeResult{}, nil).Once()

		rc := createRequestCtx()
		rc.Req.Header.Set(configIdentifierHeader, identifier)

		amCfg := apimodels.AlertmanagerUserConfig{
			AlertmanagerConfig: `{
				"route": {
					"receiver": "default"
				},
				"receivers": [
					{
						"name": "default"
					}
				]
			}`,
			TemplateFiles: map[string]string{
				"test.tmpl": "{{ define \"test\" }}Hello{{ end }}",
			},
		}

		response := srv.RouteConvertPrometheusPostAlertmanagerConfig(rc, amCfg)

		require.Equal(t, http.StatusAccepted, response.Status())
		mockAM.AssertExpectations(t)
	})

	t.Run("should use default identifier when header is missing", func(t *testing.T) {
		rc := createRequestCtx()
		mockAM := &mockAlertmanager{}
		mockAM.On("IsExternalAMSyncConfiguredForOrg", mock.Anything, int64(1)).Return(false, nil).Maybe()
		mockAM.On("SaveAndApplyExtraConfiguration", mock.Anything, int64(1), mock.Anything, mock.Anything, mock.MatchedBy(func(extraConfig v1.ExtraConfiguration) bool {
			return extraConfig.Identifier == defaultConfigIdentifier
		}), false, false, false).Return(merge.MergeResult{}, nil)

		ft := featuremgmt.WithFeatures(featuremgmt.FlagAlertingImportAlertmanagerAPI)
		srv, _, _ := createConvertPrometheusSrv(t, withAlertmanager(mockAM), withFeatureToggles(ft))

		amCfg := apimodels.AlertmanagerUserConfig{
			AlertmanagerConfig: `{
				"route": {
					"receiver": "default"
				},
				"receivers": [
					{
						"name": "default"
					}
				]
			}`,
		}
		response := srv.RouteConvertPrometheusPostAlertmanagerConfig(rc, amCfg)

		require.Equal(t, http.StatusAccepted, response.Status())
		mockAM.AssertExpectations(t)
	})

	t.Run("should call SaveAndApplyExtraConfiguration with replace=true if header is specified", func(t *testing.T) {
		rc := createRequestCtx()
		rc.Req.Header.Set(configForceReplaceHeader, "true")
		mockAM := &mockAlertmanager{}
		mockAM.On("IsExternalAMSyncConfiguredForOrg", mock.Anything, int64(1)).Return(false, nil).Maybe()
		mockAM.On("SaveAndApplyExtraConfiguration", mock.Anything, int64(1), mock.Anything, mock.Anything, mock.MatchedBy(func(extraConfig v1.ExtraConfiguration) bool {
			return extraConfig.Identifier == defaultConfigIdentifier
		}), true, false, false).Return(merge.MergeResult{}, nil)

		ft := featuremgmt.WithFeatures(featuremgmt.FlagAlertingImportAlertmanagerAPI)
		srv, _, _ := createConvertPrometheusSrv(t, withAlertmanager(mockAM), withFeatureToggles(ft))

		amCfg := apimodels.AlertmanagerUserConfig{
			AlertmanagerConfig: `{
				"route": {
					"receiver": "default"
				},
				"receivers": [
					{
						"name": "default"
					}
				]
			}`,
		}
		response := srv.RouteConvertPrometheusPostAlertmanagerConfig(rc, amCfg)

		require.Equal(t, http.StatusAccepted, response.Status())
		mockAM.AssertExpectations(t)
	})

	t.Run("should call SaveAndApplyExtraConfiguration with dryRun=true if header is specified", func(t *testing.T) {
		rc := createRequestCtx()
		rc.Req.Header.Set(dryRunHeader, "true")
		mockAM := &mockAlertmanager{}
		mockAM.On("IsExternalAMSyncConfiguredForOrg", mock.Anything, int64(1)).Return(false, nil).Maybe()
		mockAM.On("SaveAndApplyExtraConfiguration", mock.Anything, int64(1), mock.Anything, mock.Anything, mock.MatchedBy(func(extraConfig v1.ExtraConfiguration) bool {
			return extraConfig.Identifier == defaultConfigIdentifier
		}), false, true, false).Return(merge.MergeResult{}, nil)

		ft := featuremgmt.WithFeatures(featuremgmt.FlagAlertingImportAlertmanagerAPI)
		srv, _, _ := createConvertPrometheusSrv(t, withAlertmanager(mockAM), withFeatureToggles(ft))

		amCfg := apimodels.AlertmanagerUserConfig{
			AlertmanagerConfig: `{
				"route": {
					"receiver": "default"
				},
				"receivers": [
					{
						"name": "default"
					}
				]
			}`,
		}
		response := srv.RouteConvertPrometheusPostAlertmanagerConfig(rc, amCfg)

		require.Equal(t, http.StatusOK, response.Status(), "dry run should return 200 OK")
		mockAM.AssertExpectations(t)
	})

	t.Run("should return rename and stats information about the merge", func(t *testing.T) {
		rc := createRequestCtx()
		rc.Req.Header.Set(configIdentifierHeader, identifier)
		mockAM := &mockAlertmanager{}
		mockAM.On("IsExternalAMSyncConfiguredForOrg", mock.Anything, int64(1)).Return(false, nil).Maybe()

		expectedResult := merge.MergeResult{
			RenameResources: merge.RenameResources{
				Receivers: map[string]string{
					"default": "default-test-config",
				},
				TimeIntervals: map[string]string{
					"weekdays": "weekdays-test-config",
				},
			},
			AddedRoute:           identifier,
			AddedReceivers:       []string{"default-test-config"},
			AddedTimeIntervals:   []string{"weekdays-test-config"},
			AddedTemplates:       []string{"test.tmpl"},
			AddedInhibitionRules: []string{"rule-1"},
		}

		mockAM.On("SaveAndApplyExtraConfiguration", mock.Anything, int64(1), mock.Anything, mock.Anything, mock.MatchedBy(func(extraConfig v1.ExtraConfiguration) bool {
			return extraConfig.Identifier == identifier
		}), false, false, false).Return(expectedResult, nil)

		ft := featuremgmt.WithFeatures(featuremgmt.FlagAlertingImportAlertmanagerAPI)
		srv, _, _ := createConvertPrometheusSrv(t, withAlertmanager(mockAM), withFeatureToggles(ft))

		amCfg := apimodels.AlertmanagerUserConfig{
			AlertmanagerConfig: `{"route": {"receiver": "default"}, "receivers": [{"name": "default"}]}`,
		}
		response := srv.RouteConvertPrometheusPostAlertmanagerConfig(rc, amCfg)

		require.Equal(t, http.StatusAccepted, response.Status())

		// Parse response body
		var resp apimodels.ConvertAlertmanagerResponse
		err := json.Unmarshal(response.Body(), &resp)
		require.NoError(t, err)
		require.Equal(t, "success", resp.Status)

		require.NotNil(t, resp.RenameResources)
		require.Equal(t, "default-test-config", resp.RenameResources.Receivers["default"])
		require.Equal(t, "weekdays-test-config", resp.RenameResources.TimeIntervals["weekdays"])

		require.NotNil(t, resp.Stats)
		require.Equal(t, identifier, resp.Stats.AddedRoute)
		require.Equal(t, []string{"default-test-config"}, resp.Stats.AddedReceivers)
		require.Equal(t, []string{"weekdays-test-config"}, resp.Stats.AddedTimeIntervals)
		require.Equal(t, []string{"test.tmpl"}, resp.Stats.AddedTemplates)
		require.Equal(t, []string{"rule-1"}, resp.Stats.AddedInhibitionRules)

		mockAM.AssertExpectations(t)
	})

	t.Run("should return error when alertmanager config has empty route", func(t *testing.T) {
		rc := createRequestCtx()
		rc.Req.Header.Set(configIdentifierHeader, identifier)

		amCfg := apimodels.AlertmanagerUserConfig{
			AlertmanagerConfig: `{
				"receivers": [
					{
						"name": "default"
					}
				]
			}`,
		}
		response := srv.RouteConvertPrometheusPostAlertmanagerConfig(rc, amCfg)

		require.Equal(t, http.StatusBadRequest, response.Status())
		require.Contains(t, string(response.Body()), "failed to parse alertmanager config")
	})

	t.Run("should return 409 when external alertmanager sync is configured for the org", func(t *testing.T) {
		ft := featuremgmt.WithFeatures(featuremgmt.FlagAlertingImportAlertmanagerAPI)
		mockAM := &mockAlertmanager{}
		mockAM.On("IsExternalAMSyncConfiguredForOrg", mock.Anything, int64(1)).Return(true, nil).Once()

		srv, _, _ := createConvertPrometheusSrv(t,
			withAlertmanager(mockAM),
			withFeatureToggles(ft),
		)

		rc := createRequestCtx()
		rc.Req.Header.Set(configIdentifierHeader, identifier)
		rc.Req.Header.Set(configForceReplaceHeader, "true")

		amCfg := apimodels.AlertmanagerUserConfig{
			AlertmanagerConfig: `{"route":{"receiver":"default"},"receivers":[{"name":"default"}]}`,
		}
		response := srv.RouteConvertPrometheusPostAlertmanagerConfig(rc, amCfg)

		require.Equal(t, http.StatusConflict, response.Status())
		require.Contains(t, string(response.Body()), "external alertmanager sync is configured")
		mockAM.AssertNotCalled(t, "SaveAndApplyExtraConfiguration", mock.Anything, mock.Anything, mock.Anything, mock.Anything, mock.Anything)
	})

	t.Run("promote=true saves then promotes", func(t *testing.T) {
		mockAM := &mockAlertmanager{}
		mockAM.On("IsExternalAMSyncConfiguredForOrg", mock.Anything, int64(1)).Return(false, nil)
		mockAM.On("SaveAndApplyExtraConfiguration", mock.Anything, int64(1), mock.Anything, mock.Anything,
			mock.MatchedBy(func(ec v1.ExtraConfiguration) bool { return ec.Identifier == identifier }),
			false, false, true).Return(merge.MergeResult{RenameResources: merge.RenameResources{Receivers: map[string]string{"old": "new"}}}, nil).Once()

		ft := featuremgmt.WithFeatures(featuremgmt.FlagAlertingImportAlertmanagerAPI)
		srv, _, _ := createConvertPrometheusSrv(t, withAlertmanager(mockAM), withFeatureToggles(ft))

		rc := createRequestCtx()
		rc.Req.Header.Set(configIdentifierHeader, identifier)
		rc.Req.Header.Set("X-Grafana-Alerting-Promote", "true")

		response := srv.RouteConvertPrometheusPostAlertmanagerConfig(rc, apimodels.AlertmanagerUserConfig{
			AlertmanagerConfig: `{"route":{"receiver":"default"},"receivers":[{"name":"default"}]}`,
		})

		require.Equal(t, http.StatusAccepted, response.Status())
		var body apimodels.ConvertAlertmanagerResponse
		require.NoError(t, json.Unmarshal(response.Body(), &body))
		require.NotNil(t, body.RenameResources)
		require.Equal(t, "new", body.RenameResources.Receivers["old"])
		mockAM.AssertExpectations(t)
	})

	t.Run("promote=true and dry-run=true validates without saving", func(t *testing.T) {
		mockAM := &mockAlertmanager{}
		mockAM.On("IsExternalAMSyncConfiguredForOrg", mock.Anything, int64(1)).Return(false, nil)
		mockAM.On("SaveAndApplyExtraConfiguration", mock.Anything, int64(1), mock.Anything, mock.Anything,
			mock.MatchedBy(func(ec v1.ExtraConfiguration) bool { return ec.Identifier == identifier }),
			false, true, true).Return(merge.MergeResult{}, nil).Once()

		ft := featuremgmt.WithFeatures(featuremgmt.FlagAlertingImportAlertmanagerAPI)
		srv, _, _ := createConvertPrometheusSrv(t, withAlertmanager(mockAM), withFeatureToggles(ft))

		rc := createRequestCtx()
		rc.Req.Header.Set(configIdentifierHeader, identifier)
		rc.Req.Header.Set(dryRunHeader, "true")
		rc.Req.Header.Set("X-Grafana-Alerting-Promote", "true")

		response := srv.RouteConvertPrometheusPostAlertmanagerConfig(rc, apimodels.AlertmanagerUserConfig{
			AlertmanagerConfig: `{"route":{"receiver":"default"},"receivers":[{"name":"default"}]}`,
		})

		require.Equal(t, http.StatusOK, response.Status())
		mockAM.AssertExpectations(t)
	})
}

func TestRouteConvertPrometheusGetAlertmanagerConfig(t *testing.T) {
	const identifier = "test-config"
	const orgID = int64(1)

	t.Run("without feature flag should return 501", func(t *testing.T) {
		ft := featuremgmt.WithFeatures()
		srv, _, _ := createConvertPrometheusSrv(t, withFeatureToggles(ft))

		rc := createRequestCtx()
		rc.Req.Header.Set(configIdentifierHeader, identifier)
		response := srv.RouteConvertPrometheusGetAlertmanagerConfig(rc)

		require.Equal(t, http.StatusNotImplemented, response.Status())
	})

	t.Run("without config identifier header should use default identifier", func(t *testing.T) {
		mockAM := &mockAlertmanager{}
		mockAM.On("GetAlertmanagerConfiguration", mock.Anything, orgID, false).Return(apimodels.GettableUserConfig{
			ExtraConfigs: []apimodels.ExtraConfiguration{
				{
					Identifier: defaultConfigIdentifier,
					AlertmanagerConfig: `route:
  receiver: default
receivers:
  - name: default`,
				},
			},
		}, nil)
		ft := featuremgmt.WithFeatures(featuremgmt.FlagAlertingImportAlertmanagerAPI)
		srv, _, _ := createConvertPrometheusSrv(t, withAlertmanager(mockAM), withFeatureToggles(ft))

		rc := createRequestCtx()
		response := srv.RouteConvertPrometheusGetAlertmanagerConfig(rc)

		require.Equal(t, http.StatusOK, response.Status())
		mockAM.AssertExpectations(t)
	})

	t.Run("with empty config identifier header should use default identifier", func(t *testing.T) {
		mockAM := &mockAlertmanager{}
		mockAM.On("GetAlertmanagerConfiguration", mock.Anything, orgID, false).Return(apimodels.GettableUserConfig{
			ExtraConfigs: []apimodels.ExtraConfiguration{
				{
					Identifier: defaultConfigIdentifier,
					AlertmanagerConfig: `route:
  receiver: default
receivers:
  - name: default`,
				},
			},
		}, nil)
		ft := featuremgmt.WithFeatures(featuremgmt.FlagAlertingImportAlertmanagerAPI)
		srv, _, _ := createConvertPrometheusSrv(t, withAlertmanager(mockAM), withFeatureToggles(ft))

		rc := createRequestCtx()
		rc.Req.Header.Set(configIdentifierHeader, "")
		response := srv.RouteConvertPrometheusGetAlertmanagerConfig(rc)

		require.Equal(t, http.StatusOK, response.Status())
		mockAM.AssertExpectations(t)
	})

	t.Run("should return config when it is found", func(t *testing.T) {
		mockAM := &mockAlertmanager{}
		ft := featuremgmt.WithFeatures(featuremgmt.FlagAlertingImportAlertmanagerAPI)
		srv, _, _ := createConvertPrometheusSrv(t, withAlertmanager(mockAM), withFeatureToggles(ft))

		// Create a config with secrets to check that they will be hided in the response.
		expectedConfig := apimodels.GettableUserConfig{
			ExtraConfigs: []apimodels.ExtraConfiguration{
				{
					Identifier: identifier,
					TemplateFiles: map[string]string{
						"test.tmpl": "{{ define \"test\" }}Hello{{ end }}",
					},
					AlertmanagerConfig: `route:
  receiver: webhook
receivers:
  - name: webhook
    webhook_configs:
      - url: "http://localhost/webhook"
        http_config:
          bearer_token: "some-token"
`,
				},
			},
		}

		mockAM.On("GetAlertmanagerConfiguration", mock.Anything, int64(1), false).Return(expectedConfig, nil).Once()

		rc := createRequestCtx()
		rc.Req.Header.Set(configIdentifierHeader, identifier)
		response := srv.RouteConvertPrometheusGetAlertmanagerConfig(rc)

		require.Equal(t, http.StatusOK, response.Status())

		expectedResponse := `alertmanager_config: |
  global:
      resolve_timeout: 5m
      http_config:
          follow_redirects: true
          enable_http2: true
      smtp_hello: localhost
      smtp_require_tls: true
      smtp_tls_config:
          insecure_skip_verify: false
      pagerduty_url: https://events.pagerduty.com/v2/enqueue
      opsgenie_api_url: https://api.opsgenie.com/
      wechat_api_url: https://qyapi.weixin.qq.com/cgi-bin/
      victorops_api_url: https://alert.victorops.com/integrations/generic/20131114/alert/
      telegram_api_url: https://api.telegram.org
      webex_api_url: https://webexapis.com/v1/messages
  route:
      receiver: webhook
      continue: false
  receivers:
      - name: webhook
        webhook_configs:
          - send_resolved: true
            http_config:
              authorization:
                  type: Bearer
                  credentials: <secret>
              follow_redirects: true
              enable_http2: true
            url: <secret>
            url_file: ""
            max_alerts: 0
            timeout: 0s
  templates: []
template_files:
  test.tmpl: '{{ define "test" }}Hello{{ end }}'`

		require.YAMLEq(t, expectedResponse, string(response.Body()))
		mockAM.AssertExpectations(t)
	})

	t.Run("when config not found should return 404", func(t *testing.T) {
		mockAM := &mockAlertmanager{}
		ft := featuremgmt.WithFeatures(featuremgmt.FlagAlertingImportAlertmanagerAPI)
		srv, _, _ := createConvertPrometheusSrv(t, withAlertmanager(mockAM), withFeatureToggles(ft))

		expectedConfig := apimodels.GettableUserConfig{
			ExtraConfigs: []apimodels.ExtraConfiguration{
				{
					Identifier: "other-config",
					TemplateFiles: map[string]string{
						"test.tmpl": "{{ define \"test\" }}Hello{{ end }}",
					},
					AlertmanagerConfig: `route:
  receiver: default
receivers:
  - name: default`,
				},
			},
		}

		mockAM.On("GetAlertmanagerConfiguration", mock.Anything, orgID, false).Return(expectedConfig, nil).Once()

		rc := createRequestCtx()
		rc.Req.Header.Set(configIdentifierHeader, identifier)
		response := srv.RouteConvertPrometheusGetAlertmanagerConfig(rc)

		require.Equal(t, http.StatusNotFound, response.Status())
		mockAM.AssertExpectations(t)
	})

	t.Run("should return error when GetAlertmanagerConfiguration fails", func(t *testing.T) {
		mockAM := &mockAlertmanager{}
		ft := featuremgmt.WithFeatures(featuremgmt.FlagAlertingImportAlertmanagerAPI)
		srv, _, _ := createConvertPrometheusSrv(t, withAlertmanager(mockAM), withFeatureToggles(ft))

		mockAM.On("GetAlertmanagerConfiguration", mock.Anything, orgID, false).Return(apimodels.GettableUserConfig{}, errors.New("config error")).Once()

		rc := createRequestCtx()
		rc.Req.Header.Set(configIdentifierHeader, identifier)
		response := srv.RouteConvertPrometheusGetAlertmanagerConfig(rc)

		require.Equal(t, http.StatusInternalServerError, response.Status())
		mockAM.AssertExpectations(t)
	})
}

func TestParseConfigIdentifierHeader(t *testing.T) {
	testCases := []struct {
		name          string
		headerValue   string
		expectedValue string
		expectedError bool
	}{
		{
			name:          "valid identifier should parse correctly",
			headerValue:   "test-config",
			expectedValue: "test-config",
			expectedError: false,
		},
		{
			name:          "identifier with spaces should be trimmed",
			headerValue:   "  test-config  ",
			expectedValue: "test-config",
			expectedError: false,
		},
		{
			name:          "empty identifier should return the default value",
			headerValue:   "",
			expectedValue: defaultConfigIdentifier,
		},
		{
			name:          "whitespace only identifier should return the default value",
			headerValue:   "   ",
			expectedValue: defaultConfigIdentifier,
		},
		{
			name:          "invalid identifier should return error",
			headerValue:   "invalid identifier",
			expectedError: true,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			rc := createRequestCtx()
			rc.Req.Header.Set(configIdentifierHeader, tc.headerValue)

			identifier, err := parseConfigIdentifierHeader(rc)
			if tc.expectedError {
				require.Error(t, err)
			} else {
				require.NoError(t, err)
				require.Equal(t, tc.expectedValue, identifier)
			}
		})
	}
}

func TestRouteConvertPrometheusDeleteAlertmanagerConfig(t *testing.T) {
	const identifier = "test-config"
	const orgID = int64(1)

	mockAM := &mockAlertmanager{}
	ft := featuremgmt.WithFeatures(featuremgmt.FlagAlertingImportAlertmanagerAPI)
	srv, _, _ := createConvertPrometheusSrv(t, withAlertmanager(mockAM), withFeatureToggles(ft))

	t.Run("should parse identifier header and call DeleteExtraConfiguration", func(t *testing.T) {
		mockAM.On("DeleteExtraConfiguration", mock.Anything, orgID, mock.Anything, mock.Anything, identifier).Return(nil).Once()

		rc := createRequestCtx()
		rc.Req.Header.Set(configIdentifierHeader, identifier)

		response := srv.RouteConvertPrometheusDeleteAlertmanagerConfig(rc)

		require.Equal(t, http.StatusAccepted, response.Status())
		mockAM.AssertExpectations(t)
	})

	t.Run("should use default identifier when header is missing", func(t *testing.T) {
		mockAM.On("DeleteExtraConfiguration", mock.Anything, orgID, mock.Anything, mock.Anything, defaultConfigIdentifier).Return(nil).Once()
		rc := createRequestCtx()

		response := srv.RouteConvertPrometheusDeleteAlertmanagerConfig(rc)

		require.Equal(t, http.StatusAccepted, response.Status())
		mockAM.AssertExpectations(t)
	})

	t.Run("should return error when DeleteExtraConfiguration fails", func(t *testing.T) {
		mockAM.On("DeleteExtraConfiguration", mock.Anything, orgID, mock.Anything, mock.Anything, identifier).Return(errors.New("delete error")).Once()

		rc := createRequestCtx()
		rc.Req.Header.Set(configIdentifierHeader, identifier)

		response := srv.RouteConvertPrometheusDeleteAlertmanagerConfig(rc)

		require.Equal(t, http.StatusInternalServerError, response.Status())
		mockAM.AssertExpectations(t)
	})

	t.Run("should return not implemented when feature toggle is disabled", func(t *testing.T) {
		ft := featuremgmt.WithFeatures()
		srv, _, _ := createConvertPrometheusSrv(t, withAlertmanager(mockAM), withFeatureToggles(ft))

		rc := createRequestCtx()
		rc.Req.Header.Set(configIdentifierHeader, identifier)

		response := srv.RouteConvertPrometheusDeleteAlertmanagerConfig(rc)

		require.Equal(t, http.StatusNotImplemented, response.Status())
	})

	t.Run("should use default identifier for empty identifier header", func(t *testing.T) {
		mockAM.On("DeleteExtraConfiguration", mock.Anything, orgID, mock.Anything, mock.Anything, defaultConfigIdentifier).Return(nil).Once()
		rc := createRequestCtx()
		rc.Req.Header.Set(configIdentifierHeader, "")

		response := srv.RouteConvertPrometheusDeleteAlertmanagerConfig(rc)

		require.Equal(t, http.StatusAccepted, response.Status())
		mockAM.AssertExpectations(t)
	})
}

func TestRouteConvertPrometheusPromoteAlertmanagerConfig(t *testing.T) {
	const identifier = "test-config"
	const orgID = int64(1)

	mockAM := &mockAlertmanager{}
	ft := featuremgmt.WithFeatures(featuremgmt.FlagAlertingImportAlertmanagerAPI)
	srv, _, _ := createConvertPrometheusSrv(t, withAlertmanager(mockAM), withFeatureToggles(ft))

	t.Run("should call PromoteExtraConfiguration with path identifier", func(t *testing.T) {
		mockAM.On("PromoteExtraConfiguration", mock.Anything, orgID, mock.Anything, mock.Anything, identifier).
			Return(merge.MergeResult{}, nil).Once()

		rc := createRequestCtx()
		response := srv.RouteConvertPrometheusPromoteAlertmanagerConfig(rc, identifier)

		require.Equal(t, http.StatusAccepted, response.Status())
		mockAM.AssertExpectations(t)
	})

	t.Run("should include rename resources in response", func(t *testing.T) {
		result := merge.MergeResult{
			RenameResources: merge.RenameResources{
				Receivers:     map[string]string{"old-rcv": "old-rcv_test-config"},
				TimeIntervals: map[string]string{"old-ti": "old-ti_test-config"},
			},
		}
		mockAM.On("PromoteExtraConfiguration", mock.Anything, orgID, mock.Anything, mock.Anything, identifier).
			Return(result, nil).Once()

		rc := createRequestCtx()
		response := srv.RouteConvertPrometheusPromoteAlertmanagerConfig(rc, identifier)

		require.Equal(t, http.StatusAccepted, response.Status())

		var body apimodels.ConvertAlertmanagerResponse
		require.NoError(t, json.Unmarshal(response.Body(), &body))
		require.NotNil(t, body.RenameResources)
		require.Equal(t, "old-rcv_test-config", body.RenameResources.Receivers["old-rcv"])
		mockAM.AssertExpectations(t)
	})

	t.Run("should return internal server error when promotion fails", func(t *testing.T) {
		mockAM.On("PromoteExtraConfiguration", mock.Anything, orgID, mock.Anything, mock.Anything, identifier).
			Return(merge.MergeResult{}, errors.New("promote error")).Once()

		rc := createRequestCtx()
		response := srv.RouteConvertPrometheusPromoteAlertmanagerConfig(rc, identifier)

		require.Equal(t, http.StatusInternalServerError, response.Status())
		mockAM.AssertExpectations(t)
	})

	t.Run("should return bad request when the identifier already exists", func(t *testing.T) {
		mockAM := &mockAlertmanager{}
		identifierExists := notifier.ErrIdentifierAlreadyExists.Build(errutil.TemplateData{
			Public: map[string]interface{}{"Identifier": identifier},
		})
		mockAM.On("PromoteExtraConfiguration", mock.Anything, orgID, mock.Anything, mock.Anything, identifier).
			Return(merge.MergeResult{}, identifierExists).Once()
		srv, _, _ := createConvertPrometheusSrv(t, withAlertmanager(mockAM), withFeatureToggles(ft))

		rc := createRequestCtx()
		rc.Req = rc.Req.WithContext(t.Context())
		response := srv.RouteConvertPrometheusPromoteAlertmanagerConfig(rc, identifier)

		require.Equal(t, http.StatusBadRequest, response.Status())
		var body struct {
			Message   string `json:"message"`
			MessageID string `json:"messageId"`
		}
		require.NoError(t, json.Unmarshal(response.Body(), &body))
		require.Equal(t, "Identifier [test-config] is already used by existing managed routes. Use another identifier or delete the existing route.", body.Message)
		require.Equal(t, "alerting.notifications.alertmanager.identifierAlreadyExists", body.MessageID)
		mockAM.AssertExpectations(t)
	})

	t.Run("should return not implemented when feature toggle is disabled", func(t *testing.T) {
		ft := featuremgmt.WithFeatures()
		srv, _, _ := createConvertPrometheusSrv(t, withAlertmanager(mockAM), withFeatureToggles(ft))

		rc := createRequestCtx()
		response := srv.RouteConvertPrometheusPromoteAlertmanagerConfig(rc, identifier)

		require.Equal(t, http.StatusNotImplemented, response.Status())
	})
}

func TestGrafanaNamespacesToPrometheus(t *testing.T) {
	// mimirtool does not support nested folders, so the exported namespace is the
	// leaf folder title parsed from the (escaped) folder fullpath. Escaped separators
	// within a title must be unescaped and must not be treated as path separators
	// (filepath.Base would mishandle these, especially on Windows where "\" splits).
	tests := []struct {
		name           string
		folderFullpath string
		wantNamespace  string
	}{
		{
			name:           "single folder",
			folderFullpath: "production",
			wantNamespace:  "production",
		},
		{
			name:           "nested folder uses the leaf title",
			folderFullpath: "grafana/some folder/production",
			wantNamespace:  "production",
		},
		{
			// leaf folder titled "team/prod" (slash escaped as "\/" in the fullpath)
			name:           "leaf title containing a slash is preserved",
			folderFullpath: `grafana/team\/prod`,
			wantNamespace:  "team/prod",
		},
		{
			// leaf folder titled "team\ops" (backslash escaped as "\\" in the fullpath)
			name:           "leaf title containing a backslash is preserved",
			folderFullpath: `grafana/team\\ops`,
			wantNamespace:  `team\ops`,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			groups := []models.AlertRuleGroupWithFolderFullpath{
				{
					AlertRuleGroup: &models.AlertRuleGroup{Title: "group-1"},
					FolderFullpath: tt.folderFullpath,
				},
			}

			result, err := grafanaNamespacesToPrometheus(groups)
			require.NoError(t, err)
			require.Len(t, result, 1)
			require.Contains(t, result, tt.wantNamespace)
		})
	}
}

func TestRouteConvertPrometheusQualityEnforcement(t *testing.T) {
	for _, rulesAPI := range []bool{false, true} {
		name := "provisioning writer"
		if rulesAPI {
			name = "rules API writer"
		}
		t.Run(name, func(t *testing.T) {
			var clients *groupwritertest.Clients
			provenance := fakes.NewFakeProvisioningStore()
			srv, _, ruleStore := createConvertPrometheusSrv(t, withGroupClients(&clients), withProvenanceStore(provenance), func(opts *convertPrometheusSrvOptions) {
				opts.withoutRuleSequences = !rulesAPI
				opts.ruleValidator = rejectingRuleValidator{}
			})
			req := createRequestCtx()
			req.Req.Header.Set(disableProvenanceHeaderName, "true")
			group := apimodels.PrometheusRuleGroup{
				Name:     "group",
				Interval: prommodel.Duration(time.Minute),
				Rules:    []apimodels.PrometheusRule{{Alert: "Alert", Expr: "vector(1) > 0"}},
			}

			resp := srv.RouteConvertPrometheusPostRuleGroup(req, "namespace", group)
			require.Equal(t, http.StatusAccepted, resp.Status(), string(resp.Body()))
			imported := rulesInGroup(t, ruleStore)
			require.Len(t, imported, 1)
			original := imported[0].Copy()
			require.Empty(t, original.Annotations["summary"])

			group.Rules[0].Expr = "vector(2) > 0"
			resp = srv.RouteConvertPrometheusPostRuleGroup(req, "namespace", group)
			require.Equal(t, http.StatusAccepted, resp.Status(), string(resp.Body()))
			imported = rulesInGroup(t, ruleStore)
			require.Len(t, imported, 1)
			stored := imported[0].Copy()
			require.NotEqual(t, original.Data, stored.Data)
			require.Empty(t, stored.Annotations["summary"])
			manager, err := provenance.GetManagerProperties(t.Context(), stored, 1)
			require.NoError(t, err)
			require.Equal(t, utils.ManagerProperties{}, manager)
			require.False(t, utils.IsPrometheusRuleConversion(req.Req.Context()))

			writeRule := func(rule models.AlertRule, create bool) error {
				if !rulesAPI {
					if create {
						_, err := srv.alertRuleService.CreateAlertRule(req.Req.Context(), req.SignedInUser, rule, utils.ManagerProperties{})
						return err
					}
					_, err := srv.alertRuleService.UpdateAlertRule(req.Req.Context(), req.SignedInUser, rule, utils.ManagerProperties{})
					return err
				}
				client, err := clients.ClientFor(v1beta1.AlertRuleKind())
				require.NoError(t, err)
				obj, err := legacy.AlertRuleToK8s(1, &rule, utils.ManagerProperties{}, func(int64) string { return "default" })
				require.NoError(t, err)
				id := resource.Identifier{Namespace: "default", Name: rule.UID}
				if create {
					_, err = client.Create(req.Req.Context(), id, obj, resource.CreateOptions{})
				} else {
					_, err = client.Update(req.Req.Context(), id, obj, resource.UpdateOptions{})
				}
				return err
			}

			edited := *stored.Copy()
			edited.Title += " edited"
			require.ErrorContains(t, writeRule(edited, false), "do not meet an alert rule quality policy")
			created := *stored.Copy()
			created.UID = "ordinary-create"
			created.GUID = ""
			created.Title = "Ordinary create"
			require.ErrorContains(t, writeRule(created, true), "do not meet an alert rule quality policy")
			unchanged := rulesInGroup(t, ruleStore)
			require.Len(t, unchanged, 1)
			require.Equal(t, stored.Title, unchanged[0].Title)
		})
	}
}

func TestRouteConvertPrometheusRuleSequences(t *testing.T) {
	recordAndAlert := apimodels.PrometheusRuleGroup{
		Name:     "group",
		Interval: prommodel.Duration(2 * time.Minute),
		Rules: []apimodels.PrometheusRule{
			{Alert: "Alert", Expr: "recorded > 0"},
			{Record: "recorded", Expr: "vector(1)"},
		},
	}
	alertOnly := apimodels.PrometheusRuleGroup{
		Name:     "group",
		Interval: prommodel.Duration(2 * time.Minute),
		Rules:    []apimodels.PrometheusRule{{Alert: "Alert", Expr: "vector(1) > 0"}},
	}

	importGroup := func(t *testing.T, group apimodels.PrometheusRuleGroup) (*ConvertPrometheusSrv, *fakes.RuleStore, *groupwritertest.Clients, string) {
		t.Helper()
		var clients *groupwritertest.Clients
		srv, _, ruleStore := createConvertPrometheusSrv(t, withGroupClients(&clients))
		require.Equal(t, http.StatusAccepted, srv.RouteConvertPrometheusPostRuleGroup(createRequestCtx(), "namespace", group).Status())
		rules := rulesInGroup(t, ruleStore)
		require.NotEmpty(t, rules)
		return srv, ruleStore, clients, rules[0].NamespaceUID
	}

	t.Run("an import creates a sequence with the group's recording rules first", func(t *testing.T) {
		_, ruleStore, clients, folderUID := importGroup(t, recordAndAlert)

		seq := clients.Sequences[groupwriter.SequenceUID(1, folderUID, "group")]
		require.NotNil(t, seq)
		require.Equal(t, folderUID, seq.Annotations[v1beta1.FolderAnnotationKey])
		require.Equal(t, v1beta1.RuleSequencePromDuration("2m"), seq.Spec.Trigger.Interval)
		rules := rulesInGroup(t, ruleStore)
		require.Len(t, seq.Spec.RecordingRules, 1)
		require.Len(t, seq.Spec.AlertRules, 1)
		for _, r := range rules {
			ref := seq.Spec.AlertRules[0]
			if r.Type() == models.RuleTypeRecording {
				ref = seq.Spec.RecordingRules[0]
			}
			require.Equal(t, r.UID, string(ref.Name))
		}
	})

	t.Run("a re-import without recording rules deletes the sequence", func(t *testing.T) {
		srv, _, clients, _ := importGroup(t, recordAndAlert)
		require.Equal(t, http.StatusAccepted, srv.RouteConvertPrometheusPostRuleGroup(createRequestCtx(), "namespace", alertOnly).Status())
		require.Empty(t, clients.Sequences)
	})

	t.Run("deleting the group deletes its sequence, and keeps the rules when that fails", func(t *testing.T) {
		srv, ruleStore, clients, _ := importGroup(t, recordAndAlert)

		clients.FailDelete = errors.New("delete failed")
		require.Equal(t, http.StatusInternalServerError, srv.RouteConvertPrometheusDeleteRuleGroup(createRequestCtx(), "namespace", "group").Status())
		require.Len(t, rulesInGroup(t, ruleStore), 2)

		clients.FailDelete = nil
		require.Equal(t, http.StatusAccepted, srv.RouteConvertPrometheusDeleteRuleGroup(createRequestCtx(), "namespace", "group").Status())
		require.Empty(t, clients.Sequences)
		require.Empty(t, rulesInGroup(t, ruleStore))
	})

	t.Run("deleting the namespace deletes the sequences of its groups", func(t *testing.T) {
		srv, _, clients, _ := importGroup(t, recordAndAlert)
		require.Equal(t, http.StatusAccepted, srv.RouteConvertPrometheusDeleteNamespace(createRequestCtx(), "namespace").Status())
		require.Empty(t, clients.Sequences)
	})

	t.Run("with the flag disabled, groups are written through the provisioning service without a sequence", func(t *testing.T) {
		var clients *groupwritertest.Clients
		srv, _, ruleStore := createConvertPrometheusSrv(t, withGroupClients(&clients), withoutRuleSequences())

		require.Equal(t, http.StatusAccepted, srv.RouteConvertPrometheusPostRuleGroup(createRequestCtx(), "namespace", recordAndAlert).Status())
		require.Len(t, rulesInGroup(t, ruleStore), 2)
		require.Empty(t, clients.Ops)

		require.Equal(t, http.StatusAccepted, srv.RouteConvertPrometheusDeleteRuleGroup(createRequestCtx(), "namespace", "group").Status())
		require.Empty(t, rulesInGroup(t, ruleStore))
		require.Empty(t, clients.Ops)
	})
}

// withConsistentCondition makes a generated rule's condition one of its queries, as a stored rule's
// is, so that the rule can be read and deleted through the rules API.
var withConsistentCondition models.AlertRuleMutator = func(r *models.AlertRule) {
	if r.Record == nil {
		r.Condition = r.Data[0].RefID
	}
}

func rulesInGroup(t *testing.T, ruleStore *fakes.RuleStore) models.RulesGroup {
	t.Helper()
	rules, err := ruleStore.ListAlertRules(t.Context(), &models.ListAlertRulesQuery{OrgID: 1, RuleGroups: []string{"group"}})
	require.NoError(t, err)
	return rules
}
