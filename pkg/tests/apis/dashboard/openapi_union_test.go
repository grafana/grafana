package dashboards

import (
	"encoding/json"
	"os"
	"testing"

	"github.com/getkin/kin-openapi/openapi3"
)

func TestDashboardUnionContract(t *testing.T) {
	data, err := os.ReadFile("testdata/legacy/get-v2-admin-apiversion-v2beta1.json")
	if err != nil {
		t.Fatal(err)
	}
	var fixture struct {
		Body struct {
			Dashboard struct{ Layout map[string]any }
		}
	}
	if err = json.Unmarshal(data, &fixture); err != nil {
		t.Fatal(err)
	}
	for _, v := range []string{"v2alpha1", "v2beta1", "v2"} {
		t.Run(v, func(t *testing.T) {
			doc, err := openapi3.NewLoader().LoadFromFile("../openapi_snapshots/dashboard.grafana.app-" + v + ".json")
			if err != nil {
				t.Fatal(err)
			}
			prefix := "com.github.grafana.grafana.apps.dashboard.pkg.apis.dashboard." + v + "."
			validate := func(name string, value map[string]any, wrapper string) {
				t.Helper()
				ref := doc.Components.Schemas[prefix+name]
				if ref == nil || ref.Value == nil {
					t.Fatalf("missing schema %s", name)
				}
				schema := ref.Value
				if err := schema.VisitJSON(value); err != nil {
					t.Fatalf("valid %s: %.450s", name, err)
				}
				for _, bad := range []map[string]any{{wrapper: value}, {"kind": "Unsupported", "spec": value["spec"]}, {}} {
					if schema.VisitJSON(bad) == nil {
						t.Errorf("accepted invalid %s: %v", name, bad)
					}
				}
			}
			validate("DashboardGridLayoutKindOrAutoGridLayoutKindOrTabsLayoutKindOrRowsLayoutKind", fixture.Body.Dashboard.Layout, "GridLayoutKind")
			if v != "v2alpha1" {
				var variable map[string]any
				for _, info := range variableResourceInfos {
					if info.GroupVersion().Version == v {
						variable = buildVariableObject(info, "", "region", "").Object["spec"].(map[string]any)
						break
					}
				}
				if variable == nil {
					t.Fatalf("no Variable fixture for %s", v)
				}
				validate("VariableSpec", variable, "CustomVariableKind")
			}
		})
	}
}
