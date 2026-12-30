package fixture

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	k8sruntime "k8s.io/apimachinery/pkg/runtime"

	"github.com/grafana/grafana/pkg/apimachinery/utils"
	"github.com/grafana/grafana/pkg/tests/apis"
)

func MustNestedString(obj map[string]interface{}, fields ...string) string {
	v, _, err := unstructured.NestedString(obj, fields...)
	if err != nil {
		panic(err)
	}
	return v
}

func MustNestedStringSlice(obj map[string]interface{}, fields ...string) []string {
	v, _, err := unstructured.NestedStringSlice(obj, fields...)
	if err != nil {
		panic(err)
	}
	return v
}

func AsJSON(obj any) []byte {
	jj, _ := json.Marshal(obj)
	return jj
}

// FromUnstructured converts an unstructured object to a typed K8s object
// using the canonical DefaultUnstructuredConverter.
func FromUnstructured[T any](obj *unstructured.Unstructured) (*T, error) {
	result := new(T)
	err := k8sruntime.DefaultUnstructuredConverter.FromUnstructured(obj.Object, result)
	return result, err
}

// MustFromUnstructured is a test-fatal wrapper around FromUnstructured.
func MustFromUnstructured[T any](t *testing.T, obj *unstructured.Unstructured) *T {
	t.Helper()
	result, err := FromUnstructured[T](obj)
	require.NoError(t, err)
	return result
}

// RequireRepoManagedDashboard waits until the dashboard with the given uid is
// available in unified storage and is annotated as managed by the named repo
// at the given source path. Polls until the assertions hold or the default
// wait timeout elapses.
func RequireRepoManagedDashboard(t *testing.T, dashboardClient *apis.K8sResourceClient, uid, repoName, sourcePath string) {
	t.Helper()
	require.EventuallyWithT(t, func(c *assert.CollectT) {
		dash, err := dashboardClient.Resource.Get(t.Context(), uid, metav1.GetOptions{})
		if !assert.NoError(c, err) {
			return
		}
		annotations := dash.GetAnnotations()
		assert.Equal(c, string(utils.ManagerKindRepo), annotations[utils.AnnoKeyManagerKind])
		assert.Equal(c, repoName, annotations[utils.AnnoKeyManagerIdentity])
		assert.Equal(c, sourcePath, annotations[utils.AnnoKeySourcePath])
	}, WaitTimeoutDefault, WaitIntervalDefault, "dashboard %q should be managed by repo %q at %q", uid, repoName, sourcePath)
}

// RequireDashboardTitle asserts that the dashboard with the given uid (K8s name)
// has the expected title.
func RequireDashboardTitle(t *testing.T, dashboardClient *apis.K8sResourceClient, uid, expectedTitle string) {
	t.Helper()
	require.EventuallyWithT(t, func(c *assert.CollectT) {
		list, err := dashboardClient.Resource.List(t.Context(), metav1.ListOptions{})
		if !assert.NoError(c, err, "failed to list dashboards") {
			return
		}
		for _, d := range list.Items {
			if d.GetName() != uid {
				continue
			}
			title, _, _ := unstructured.NestedString(d.Object, "spec", "title")
			assert.Equal(c, expectedTitle, title, "dashboard %q title mismatch", uid)
			return
		}
		c.Errorf("dashboard with uid %q not found", uid)
	}, WaitTimeoutDefault, WaitIntervalDefault, "dashboard %q should have title %q", uid, expectedTitle)
}

// DashboardJSON generates a valid dashboard JSON payload for testing.
func DashboardJSON(uid, title string, version int) []byte {
	dashboard := map[string]interface{}{
		"uid":           uid,
		"title":         title,
		"tags":          []string{},
		"timezone":      "browser",
		"schemaVersion": 39,
		"version":       version,
		"refresh":       "",
		"panels":        []interface{}{},
	}
	data, _ := json.MarshalIndent(dashboard, "", "\t")
	return data
}
