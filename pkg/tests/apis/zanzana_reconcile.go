package apis

import (
	"bytes"
	"fmt"
	"net/http"
	"testing"
	"time"

	dto "github.com/prometheus/client_model/go"
	"github.com/prometheus/common/expfmt"
	"github.com/prometheus/common/model"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/grafana/grafana/pkg/services/featuremgmt"
	"github.com/grafana/grafana/pkg/setting"
)

const (
	zanzanaReconcileLastSuccessMetric = "grafana_zanzana_reconcile_last_success_timestamp_seconds"
	zanzanaMTReconcileDurationMetric  = "iam_authz_zanzana_reconciler_namespace_reconcile_duration_seconds"
	zanzanaMTReconcileSuccessLabel    = "success"
	zanzanaReconcilePollInterval      = 100 * time.Millisecond
)

// ZanzanaMTReconcilerFeatureToggles bundles the IAM API feature flags required
// to run integration tests under the MT reconciler path. The MT reconciler reads
// IAM/folder CRDs from Unistore; these toggles enable real OSS implementations
// (users, teams, service accounts, in-memory GlobalRoles, legacy resource
// permissions) and route legacy HTTP writes into k8s via user/team redirects.
// Roles/RoleBindings are also enabled: OSS omits them from its reconciler CRD
// set so the flags are no-ops in OSS, but the enterprise reconciler CRD set
// adds them and needs the types registered in the scheme.
var ZanzanaMTReconcilerFeatureToggles = []string{
	featuremgmt.FlagZanzana,
	featuremgmt.FlagZanzanaNoLegacyClient,
	featuremgmt.FlagKubernetesAuthzZanzanaSync,
	featuremgmt.FlagKubernetesUsersApi,
	featuremgmt.FlagKubernetesUsersRedirect,
	featuremgmt.FlagKubernetesTeamsApi,
	featuremgmt.FlagKubernetesTeamsRedirect,
	featuremgmt.FlagKubernetesServiceAccountsApi,
	featuremgmt.FlagKubernetesAuthzGlobalRolesApi,
	featuremgmt.FlagKubernetesAuthzRolesApi,
	featuremgmt.FlagKubernetesAuthzRoleBindingsApi,
	featuremgmt.FlagKubernetesAuthzResourcePermissionApis,
}

// AwaitZanzanaReconcileNext waits for two successful Zanzana reconciliation
// cycles after taking a baseline. The zanzana-sync hooks cover the CRUD fast path
// asynchronously, so assertions that depend on reconciled tuples need this
// barrier to avoid flakes.
//
// It is a no-op unless the `zanzana` feature toggle is enabled for the running test env.
func AwaitZanzanaReconcileNext(t *testing.T, helper *K8sTestHelper) {
	t.Helper()

	enabled := false
	if helper != nil {
		enabled = helper.GetEnv().FeatureToggles.GetEnabled(t.Context())[featuremgmt.FlagZanzana]
	}
	if helper == nil || !enabled {
		return
	}

	if mode := helper.GetEnv().Cfg.ZanzanaReconciler.Mode; mode == setting.ZanzanaReconcilerModeMT {
		awaitZanzanaMTReconcileNext(t, helper)
		return
	}

	baselineTimestamp, _ := getZanzanaReconcileLastSuccessTimestampSeconds(t, helper)
	// The first completion after the baseline may belong to a cycle that began
	// before the caller's write; only the second is guaranteed to have observed it.
	const cyclesToAwait = 2
	last := baselineTimestamp
	seen := 0
	require.EventuallyWithT(t, func(c *assert.CollectT) {
		ts, ok := getZanzanaReconcileLastSuccessTimestampSeconds(t, helper)
		assert.True(c, ok, "expected to find %s in /metrics", zanzanaReconcileLastSuccessMetric)
		if !ok {
			return
		}
		if ts > last {
			last = ts
			seen++
		}
		assert.GreaterOrEqual(c, seen, cyclesToAwait, "expected %d reconcile cycles of %s after baseline (%v), saw %d", cyclesToAwait, zanzanaReconcileLastSuccessMetric, baselineTimestamp, seen)
	}, 30*time.Second, zanzanaReconcilePollInterval)
}

func awaitZanzanaMTReconcileNext(t *testing.T, helper *K8sTestHelper) {
	t.Helper()

	ensureZanzanaStoreForOrg1(t, helper)

	// The first success may come from a cycle that began before the caller's
	// write; only the second is guaranteed to have observed it.
	const cyclesToAwait = 2
	baseline := getZanzanaMTReconcileSuccessCount(t, helper)
	require.EventuallyWithT(t, func(c *assert.CollectT) {
		count := getZanzanaMTReconcileSuccessCount(t, helper)
		assert.GreaterOrEqual(c, count, baseline+cyclesToAwait,
			"expected %s{status=%s} (%v) >= baseline (%v) + %d",
			zanzanaMTReconcileDurationMetric, zanzanaMTReconcileSuccessLabel, count, baseline, cyclesToAwait)
	}, 30*time.Second, zanzanaReconcilePollInterval)
}

// ensureZanzanaStoreForOrg1 issues an authenticated request so the Zanzana
// authorizer creates Org1's OpenFGA store. Without an existing store, the
// reconciler tick finds nothing in ListAllStores and never observes
// namespace_reconcile_duration_seconds, so awaitZanzanaMTReconcileNext can
// time out at start-of-test.
//
// Only Org1 is needed: MT-mode tests set RBACSingleOrganization: true.
// Cross-org Zanzana tests run on the legacy reconciler, which uses a
// different metric.
func ensureZanzanaStoreForOrg1(t *testing.T, helper *K8sTestHelper) {
	t.Helper()
	ns := helper.Org1.Admin.Identity.GetNamespace()
	rsp := DoRequest(helper, RequestParams{
		User:   helper.Org1.Admin,
		Method: "GET",
		Path:   fmt.Sprintf("/apis/iam.grafana.app/v0alpha1/namespaces/%s/users", ns),
		Accept: "application/json",
	}, &struct{}{})
	require.NotNil(t, rsp.Response, "no response from iam users LIST")
	require.Lessf(t, rsp.Response.StatusCode, http.StatusInternalServerError,
		"iam users LIST returned 5xx: status=%d body=%s",
		rsp.Response.StatusCode, string(rsp.Body))
}

// fetchMetricFamilies scrapes the test server's /metrics endpoint and returns
// the parsed Prometheus metric families, or nil on transport/parse failure.
func fetchMetricFamilies(helper *K8sTestHelper) map[string]*dto.MetricFamily {
	rsp := DoRequest(helper, RequestParams{
		User:   helper.Org1.Admin,
		Path:   "/metrics",
		Accept: "text/plain",
	}, &struct{}{})
	if rsp.Response == nil || rsp.Response.StatusCode != http.StatusOK {
		return nil
	}

	parser := expfmt.NewTextParser(model.UTF8Validation)
	metrics, err := parser.TextToMetricFamilies(bytes.NewReader(rsp.Body))
	if err != nil {
		return nil
	}
	return metrics
}

func getZanzanaMTReconcileSuccessCount(t *testing.T, helper *K8sTestHelper) float64 {
	t.Helper()

	family := fetchMetricFamilies(helper)[zanzanaMTReconcileDurationMetric]
	if family == nil {
		return 0
	}

	var total float64
	for _, m := range family.Metric {
		for _, l := range m.GetLabel() {
			if l.GetName() == "status" && l.GetValue() == zanzanaMTReconcileSuccessLabel {
				if h := m.GetHistogram(); h != nil {
					total += float64(h.GetSampleCount())
				}
				break
			}
		}
	}
	return total
}

func getZanzanaReconcileLastSuccessTimestampSeconds(t *testing.T, helper *K8sTestHelper) (float64, bool) {
	t.Helper()

	family := fetchMetricFamilies(helper)[zanzanaReconcileLastSuccessMetric]
	if family == nil || len(family.Metric) == 0 {
		return 0, false
	}

	m := family.Metric[0]
	switch family.GetType() {
	case dto.MetricType_GAUGE:
		if m.Gauge == nil {
			return 0, false
		}
		return m.Gauge.GetValue(), true
	case dto.MetricType_UNTYPED:
		if m.Untyped == nil {
			return 0, false
		}
		return m.Untyped.GetValue(), true
	default:
		return 0, false
	}
}
