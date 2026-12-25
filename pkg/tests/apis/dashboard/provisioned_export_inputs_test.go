package dashboards

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/grafana/grafana/pkg/infra/db"
	"github.com/grafana/grafana/pkg/tests/apis"
	"github.com/grafana/grafana/pkg/tests/testinfra"
)

// A classic "Export for sharing externally" file loaded by file provisioning is
// stored as v0alpha1 with __inputs intact, so its placeholders must be resolved
// when the dashboard is read as v1 or v2.
func TestProvisionedExportInputs(t *testing.T) {
	if !db.IsTestDbSQLite() {
		t.Skip("test only on sqlite for now")
	}

	opts := testinfra.GrafanaOpts{
		AppModeProduction:    true,
		DisableAnonymous:     true,
		APIServerStorageType: "unified",
	}
	opts.Dir, opts.DirPath = testinfra.CreateGrafDir(t, opts)
	provDir := filepath.Join(opts.Dir, "conf", "provisioning")

	// one Loki resolves; two Prometheus are ambiguous and must stay unresolved
	writeTestFile(t, filepath.Join(provDir, "datasources", "export-inputs.yaml"), []byte(`
apiVersion: 1
datasources:
  - name: Loki
    type: loki
    uid: only-loki
    url: http://localhost:3100
  - name: Prometheus A
    type: prometheus
    uid: prom-a
    url: http://localhost:9090
  - name: Prometheus B
    type: prometheus
    uid: prom-b
    url: http://localhost:9091
`))
	dashboardsDir := filepath.Join(provDir, "dashboards")
	writeTestFile(t, filepath.Join(dashboardsDir, "export-inputs.yaml"), fmt.Appendf(nil, `
apiVersion: 1
providers:
  - name: export inputs
    type: file
    orgId: 1
    options:
      path: %s
`, dashboardsDir))
	export, err := os.ReadFile(filepath.Join("testdata", "provisioned-export-inputs.json"))
	require.NoError(t, err)
	writeTestFile(t, filepath.Join(dashboardsDir, "provisioned-export-inputs.json"), export)

	helper := apis.NewK8sTestHelper(t, opts)
	t.Cleanup(helper.Shutdown)

	get := func(t *testing.T, version string) (int, string) {
		resp := apis.DoRequest(helper, apis.RequestParams{
			User:   helper.Org1.Admin,
			Method: http.MethodGet,
			Path:   fmt.Sprintf("/apis/dashboard.grafana.app/%s/namespaces/default/dashboards/provisioned-export-inputs", version),
		}, &map[string]any{})
		require.NotNil(t, resp.Response)
		return resp.Response.StatusCode, string(resp.Body)
	}

	require.EventuallyWithT(t, func(collect *assert.CollectT) {
		code, _ := get(t, "v1beta1")
		assert.Equal(collect, http.StatusOK, code, "provisioned dashboard should be readable")
	}, 30*time.Second, 100*time.Millisecond)

	t.Run("v1beta1", func(t *testing.T) {
		code, body := get(t, "v1beta1")
		require.Equal(t, http.StatusOK, code)

		var dash struct {
			Spec struct {
				Panels []struct {
					Datasource struct {
						UID string `json:"uid"`
					} `json:"datasource"`
				} `json:"panels"`
				Templating struct {
					List []struct {
						Query string `json:"query"`
					} `json:"list"`
				} `json:"templating"`
			} `json:"spec"`
		}
		require.NoError(t, json.Unmarshal([]byte(body), &dash))
		require.Len(t, dash.Spec.Panels, 2)
		require.Equal(t, "only-loki", dash.Spec.Panels[0].Datasource.UID)
		require.Equal(t, "${DS_PROMETHEUS}", dash.Spec.Panels[1].Datasource.UID)
		require.Equal(t, "100", dash.Spec.Templating.List[0].Query)
		require.NotContains(t, body, "${DS_LOKI}")
		require.NotContains(t, body, "${VAR_SPEED}")
	})

	t.Run("v2beta1", func(t *testing.T) {
		code, body := get(t, "v2beta1")
		require.Equal(t, http.StatusOK, code)
		require.Contains(t, body, "only-loki")
		require.Contains(t, body, "${DS_PROMETHEUS}")
		require.NotContains(t, body, "${DS_LOKI}")
		require.NotContains(t, body, "${VAR_SPEED}")
	})
}

func writeTestFile(t *testing.T, path string, content []byte) {
	t.Helper()
	require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o750))
	require.NoError(t, os.WriteFile(path, content, 0o600)) // #nosec G703 -- test writes to its own temp dir
}
