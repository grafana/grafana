package resources

import (
	"bytes"
	"context"
	"testing"

	"github.com/stretchr/testify/require"
	"k8s.io/apimachinery/pkg/runtime/schema"

	provisioning "github.com/grafana/grafana/apps/provisioning/pkg/apis/provisioning/v0alpha1"
	"github.com/grafana/grafana/apps/provisioning/pkg/repository"
)

func TestUtils(t *testing.T) {
	t.Run("load playlist json", func(t *testing.T) {
		obj, gvk, err := DecodeYAMLObject(bytes.NewReader([]byte(`{
			"kind": "Playlist",
			"apiVersion": "playlist.grafana.app/v0alpha1",
			"metadata": {
				"name": "hello"
			},
			"spec": {
				"title": "Playlist from provisioning"
			}
		}`)))

		require.NoError(t, err)
		require.Equal(t, &schema.GroupVersionKind{
			Group:   "playlist.grafana.app",
			Version: "v0alpha1",
			Kind:    "Playlist",
		}, gvk)
		require.NotNil(t, obj)
	})

	t.Run("YAML Parsing", func(t *testing.T) {
		obj, gvk, err := DecodeYAMLObject(bytes.NewReader([]byte("kind: xyz\npi: 3.1415")))
		require.NoError(t, err)
		require.NotNil(t, gvk)
		require.Equal(t, "xyz", obj.Object["kind"])
		require.Equal(t, 3.1415, obj.Object["pi"])

		// // Tabs in the value
		// _, _, err = LoadYAMLOrJSON(bytes.NewReader([]byte("kind: xyz\n\tpi: 3.1415")))
		// require.Equal(t, ErrYamlContainsTabs, err)
	})

	t.Run("load playlist yaml", func(t *testing.T) {
		obj, gvk, err := DecodeYAMLObject(bytes.NewReader([]byte(`
apiVersion: playlist.grafana.app/v0alpha1
kind: Playlist
metadata:
  name: hello
spec:
  title: a title
`)))

		require.NoError(t, err)
		require.Equal(t, &schema.GroupVersionKind{
			Group:   "playlist.grafana.app",
			Version: "v0alpha1",
			Kind:    "Playlist",
		}, gvk)
		require.NotNil(t, obj)
	})

	t.Run("load dashboard json", func(t *testing.T) {
		// Support dashboard conversion
		obj, gvk, classic, err := ReadClassicResource(context.Background(), &repository.FileInfo{
			Data: []byte(`{
			"schemaVersion": 7,
			"panels": [],
			"tags": []
		}`),
		})

		require.NoError(t, err)
		require.Equal(t, provisioning.ClassicDashboard, classic)
		require.Equal(t, &schema.GroupVersionKind{
			Group:   "dashboard.grafana.app",
			Version: "v0alpha1",
			Kind:    "Dashboard",
		}, gvk)
		require.NotNil(t, obj)
	})

	t.Run("lint dashboard", func(t *testing.T) {
		// Use an inline classic (v1) dashboard rather than reading a devenv file, which
		// avoids a cross-package file dependency and stays a classic dashboard regardless
		// of how the gdev dashboards are stored.
		info := &repository.FileInfo{
			Path: "dashboard.json",
			Data: []byte(`{
				"uid": "test-dashboard",
				"schemaVersion": 7,
				"panels": [],
				"tags": []
			}`),
		}

		parser := &parser{
			repo: provisioning.ResourceRepositoryInfo{
				Name: "test",
			},
		}

		// Support dashboard conversion
		parsed, err := parser.Parse(context.Background(), info)
		require.EqualError(t, err, "no clients configured")
		err = parsed.DryRun(context.Background())
		require.EqualError(t, err, "no client configured")

		require.Equal(t, provisioning.ClassicDashboard, parsed.Classic)
		require.Equal(t, schema.GroupVersionKind{
			Group:   "dashboard.grafana.app",
			Version: "v0alpha1",
			Kind:    "Dashboard",
		}, parsed.GVK)
	})

	t.Run("load dashboard with UTF-8 BOM prefix", func(t *testing.T) {
		// UTF-8 BOM is EF BB BF at the start of the file
		dashboardJSON := make([]byte, 0, 96)
		dashboardJSON = append(dashboardJSON, 0xEF, 0xBB, 0xBF)
		dashboardJSON = append(dashboardJSON, []byte(`{
			"title": "Dashboard with BOM",
			"schemaVersion": 7,
			"panels": [],
			"tags": []
		}`)...)

		obj, gvk, classic, err := ReadClassicResource(context.Background(), &repository.FileInfo{
			Data: dashboardJSON,
		})

		require.NoError(t, err)
		require.Equal(t, provisioning.ClassicDashboard, classic)
		require.Equal(t, &schema.GroupVersionKind{
			Group:   "dashboard.grafana.app",
			Version: "v0alpha1",
			Kind:    "Dashboard",
		}, gvk)
		require.NotNil(t, obj)

		// Verify BOM was stripped from the stored dashboard
		spec, ok := obj.Object["spec"].(map[string]any)
		require.True(t, ok)
		title, ok := spec["title"].(string)
		require.True(t, ok)
		require.Equal(t, "Dashboard with BOM", title)
		require.NotContains(t, title, "\ufeff", "BOM should be stripped from title")
	})

	t.Run("load dashboard with Unicode BOM in strings", func(t *testing.T) {
		// Dashboard with BOM characters embedded in string values
		obj, gvk, classic, err := ReadClassicResource(context.Background(), &repository.FileInfo{
			Data: []byte(`{
				"title": "\ufeffDashboard Title",
				"description": "Description\ufeffwith BOM",
				"schemaVersion": 7,
				"panels": [
					{
						"title": "\ufeffPanel 1",
						"type": "graph"
					}
				],
				"tags": []
			}`),
		})

		require.NoError(t, err)
		require.Equal(t, provisioning.ClassicDashboard, classic)
		require.Equal(t, &schema.GroupVersionKind{
			Group:   "dashboard.grafana.app",
			Version: "v0alpha1",
			Kind:    "Dashboard",
		}, gvk)
		require.NotNil(t, obj)

		// Verify BOMs were stripped from all fields
		spec, ok := obj.Object["spec"].(map[string]any)
		require.True(t, ok)

		title, ok := spec["title"].(string)
		require.True(t, ok)
		require.Equal(t, "Dashboard Title", title, "BOM should be stripped from title")
		require.NotContains(t, title, "\ufeff")

		description, ok := spec["description"].(string)
		require.True(t, ok)
		require.Equal(t, "Descriptionwith BOM", description, "BOM should be stripped from description")
		require.NotContains(t, description, "\ufeff")

		panels, ok := spec["panels"].([]any)
		require.True(t, ok)
		require.Len(t, panels, 1)

		panel := panels[0].(map[string]any)
		panelTitle, ok := panel["title"].(string)
		require.True(t, ok)
		require.Equal(t, "Panel 1", panelTitle, "BOM should be stripped from panel title")
		require.NotContains(t, panelTitle, "\ufeff")
	})

	t.Run("load YAML dashboard with BOM", func(t *testing.T) {
		// YAML dashboard with UTF-8 BOM prefix
		yamlData := make([]byte, 0, 173)
		yamlData = append(yamlData, 0xEF, 0xBB, 0xBF)
		yamlData = append(yamlData, []byte(`
apiVersion: dashboard.grafana.app/v0alpha1
kind: Dashboard
metadata:
  name: test-dashboard
spec:
  title: Dashboard with BOM
  schemaVersion: 7
  panels: []
  tags: []
`)...)

		obj, gvk, err := DecodeYAMLObject(bytes.NewReader(yamlData))

		require.NoError(t, err)
		require.Equal(t, &schema.GroupVersionKind{
			Group:   "dashboard.grafana.app",
			Version: "v0alpha1",
			Kind:    "Dashboard",
		}, gvk)
		require.NotNil(t, obj)

		// Verify BOM was stripped
		spec, ok := obj.Object["spec"].(map[string]any)
		require.True(t, ok)
		title, ok := spec["title"].(string)
		require.True(t, ok)
		require.NotContains(t, title, "\ufeff", "BOM should be stripped from YAML content")
	})

	t.Run("load playlist YAML with embedded BOMs", func(t *testing.T) {
		obj, gvk, err := DecodeYAMLObject(bytes.NewReader([]byte(`
apiVersion: playlist.grafana.app/v0alpha1
kind: Playlist
metadata:
  name: hello
spec:
  title: "\ufeffPlaylist Title\ufeff"
  items:
    - title: "\ufeffItem 1"
    - title: "Item 2\ufeff"
`)))

		require.NoError(t, err)
		require.Equal(t, &schema.GroupVersionKind{
			Group:   "playlist.grafana.app",
			Version: "v0alpha1",
			Kind:    "Playlist",
		}, gvk)
		require.NotNil(t, obj)

		// Note: YAML decoder may handle BOMs differently than JSON
		// This test verifies the file can be parsed successfully
		spec, ok := obj.Object["spec"].(map[string]any)
		require.True(t, ok)
		require.NotNil(t, spec["title"])
	})
}

func TestReadClassicResource_TypeAssertions(t *testing.T) {
	t.Run("numeric apiVersion does not panic", func(t *testing.T) {
		_, _, _, err := ReadClassicResource(context.Background(), &repository.FileInfo{
			Data: []byte(`{"apiVersion": 42}`),
		})
		require.Error(t, err)
		require.Contains(t, err.Error(), "not a string")
	})

	t.Run("numeric Kind does not panic", func(t *testing.T) {
		_, _, _, err := ReadClassicResource(context.Background(), &repository.FileInfo{
			Data: []byte(`{"apiVersion": "playlist.grafana.app/v0alpha1", "Kind": 99}`),
		})
		require.Error(t, err)
		require.Contains(t, err.Error(), "not a string")
	})

	t.Run("float64 apiVersion does not panic", func(t *testing.T) {
		_, _, _, err := ReadClassicResource(context.Background(), &repository.FileInfo{
			Data: []byte(`{"apiVersion": 1.5}`),
		})
		require.Error(t, err)
		require.Contains(t, err.Error(), "not a string")
	})
}

func TestReadClassicResource_EmptyInput(t *testing.T) {
	for _, tt := range []struct {
		name string
		data []byte
	}{
		{name: "nil"},
		{name: "empty", data: []byte{}},
		{name: "UTF-8 BOM only", data: []byte{0xEF, 0xBB, 0xBF}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			obj, gvk, classic, err := ReadClassicResource(context.Background(), &repository.FileInfo{Data: tt.data})
			require.ErrorIs(t, err, ErrUnableToReadResourceBytes)
			require.Nil(t, obj)
			require.Nil(t, gvk)
			require.Empty(t, classic)
		})
	}
}

func TestParseFileResource(t *testing.T) {
	for _, tt := range []struct {
		name          string
		data          []byte
		emptyAfterBOM bool
	}{
		{name: "nil", emptyAfterBOM: true},
		{name: "empty", data: []byte{}, emptyAfterBOM: true},
		{name: "UTF-8 BOM only", data: []byte{0xEF, 0xBB, 0xBF}, emptyAfterBOM: true},
		{name: "UTF-16 LE BOM only", data: []byte{0xFF, 0xFE}},
		{name: "UTF-16 BE BOM only", data: []byte{0xFE, 0xFF}},
	} {
		t.Run(tt.name+" returns validation error", func(t *testing.T) {
			obj, gvk, classic, err := ParseFileResource(context.Background(), &repository.FileInfo{Data: tt.data})
			var validationErr *ResourceValidationError
			require.ErrorAs(t, err, &validationErr)
			if tt.emptyAfterBOM {
				require.ErrorIs(t, err, ErrUnableToReadResourceBytes)
			}
			require.Nil(t, obj)
			require.Nil(t, gvk)
			require.Empty(t, classic)
		})
	}

	t.Run("k8s resource parsed directly", func(t *testing.T) {
		info := &repository.FileInfo{
			Data: []byte(`{
				"apiVersion": "playlist.grafana.app/v0alpha1",
				"kind": "Playlist",
				"metadata": { "name": "hello" },
				"spec": { "title": "A playlist" }
			}`),
		}
		obj, gvk, classic, err := ParseFileResource(context.Background(), info)
		require.NoError(t, err)
		require.NotNil(t, obj)
		require.NotNil(t, gvk)
		require.Equal(t, "Playlist", gvk.Kind)
		require.Empty(t, classic, "k8s resources should not have a classic type")
	})

	t.Run("classic dashboard parsed via fallback", func(t *testing.T) {
		info := &repository.FileInfo{
			Data: []byte(`{
				"uid": "my-dash",
				"schemaVersion": 7,
				"panels": [],
				"tags": []
			}`),
		}
		obj, gvk, classic, err := ParseFileResource(context.Background(), info)
		require.NoError(t, err)
		require.NotNil(t, obj)
		require.NotNil(t, gvk)
		require.Equal(t, "Dashboard", gvk.Kind)
		require.Equal(t, provisioning.ClassicDashboard, classic)
		require.Equal(t, "my-dash", obj.GetName())
	})

	t.Run("non-resource JSON returns validation error", func(t *testing.T) {
		info := &repository.FileInfo{
			Data: []byte(`{"random": "data"}`),
		}
		obj, gvk, _, err := ParseFileResource(context.Background(), info)
		require.Error(t, err)
		require.Nil(t, obj)
		require.Nil(t, gvk)

		var validationErr *ResourceValidationError
		require.ErrorAs(t, err, &validationErr, "should be a ResourceValidationError")
		require.Contains(t, err.Error(), "file does not contain a valid resource")
	})
}

func TestDecodeYAMLObject_YAML12KeysAndValues(t *testing.T) {
	t.Run("preserves bare y key in gridPos and N/Y refId values", func(t *testing.T) {
		yamlData := []byte(`apiVersion: dashboard.grafana.app/v1
kind: Dashboard
metadata:
  name: test-dashboard
spec:
  title: Test Dashboard
  editable: true
  liveNow: false
  panels:
    - id: 1
      type: timeseries
      gridPos:
        h: 8
        w: 12
        x: 0
        y: 0
      targets:
        - refId: N
        - refId: Y
        - refId: on
        - refId: off
        - refId: yes
        - refId: no
`)

		obj, gvk, err := DecodeYAMLObject(bytes.NewReader(yamlData))
		require.NoError(t, err)
		require.Equal(t, &schema.GroupVersionKind{
			Group:   "dashboard.grafana.app",
			Version: "v1",
			Kind:    "Dashboard",
		}, gvk)
		require.NotNil(t, obj)

		spec, ok := obj.Object["spec"].(map[string]any)
		require.True(t, ok)
		require.Equal(t, true, spec["editable"])
		require.Equal(t, false, spec["liveNow"])

		panels, ok := spec["panels"].([]any)
		require.True(t, ok)
		require.Len(t, panels, 1)

		panel, ok := panels[0].(map[string]any)
		require.True(t, ok)

		gridPos, ok := panel["gridPos"].(map[string]any)
		require.True(t, ok)
		require.NotContains(t, gridPos, "true")
		require.Equal(t, int64(0), gridPos["y"])
		require.Equal(t, int64(0), gridPos["x"])
		require.Equal(t, int64(8), gridPos["h"])
		require.Equal(t, int64(12), gridPos["w"])

		targets, ok := panel["targets"].([]any)
		require.True(t, ok)
		require.Len(t, targets, 6)
		expectedRefIDs := []string{"N", "Y", "on", "off", "yes", "no"}
		for i, expected := range expectedRefIDs {
			target, ok := targets[i].(map[string]any)
			require.True(t, ok)
			require.Equal(t, expected, target["refId"])
		}
	})
}

func TestYAMLToJSONDuplicateKeys(t *testing.T) {
	data, err := yamlToJSON([]byte(`
first: &first {a: y, shared: old}
second: &second {b: n, shared: new}
spec:
  <<: *first
  <<: *second
  y: 1
  y: 2
  b: explicit
`))
	require.NoError(t, err)
	require.JSONEq(t, `{
 "first":{"a":"y","shared":"old"},
 "second":{"b":"n","shared":"new"},
 "spec":{"a":"y","b":"explicit","shared":"new","y":2}
 }`, string(data))
}
