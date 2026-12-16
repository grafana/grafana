package resources

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/util/sets"
	"k8s.io/apimachinery/pkg/util/validation/field"

	dashboardV0 "github.com/grafana/grafana/apps/dashboard/pkg/apis/dashboard/v0alpha1"
	dashboardV1 "github.com/grafana/grafana/apps/dashboard/pkg/apis/dashboard/v1"
	provisioning "github.com/grafana/grafana/apps/provisioning/pkg/apis/provisioning/v0alpha1"
	"github.com/grafana/grafana/apps/provisioning/pkg/repository"
	"github.com/grafana/grafana/pkg/apimachinery/utils"
)

func TestParser(t *testing.T) {
	clients := NewMockResourceClients(t)
	clients.On("ForKind", mock.Anything, dashboardV0.DashboardResourceInfo.GroupVersionKind()).
		Return(nil, dashboardV0.DashboardResourceInfo.GroupVersionResource(), nil).Maybe()
	clients.On("ForKind", mock.Anything, dashboardV1.DashboardResourceInfo.GroupVersionKind()).
		Return(nil, dashboardV1.DashboardResourceInfo.GroupVersionResource(), nil).Maybe()
	clients.On("SupportedResources").Return(SupportedProvisioningResources).Maybe()

	parser := &parser{
		repo: provisioning.ResourceRepositoryInfo{
			Type:      provisioning.LocalRepositoryType,
			Namespace: "xxx",
			Name:      "repo",
		},
		clients: clients,
		config: &provisioning.Repository{
			ObjectMeta: metav1.ObjectMeta{
				Namespace: "xxx",
				Name:      "repo",
			},
			Spec: provisioning.RepositorySpec{
				Type: provisioning.LocalRepositoryType,
				Sync: provisioning.SyncOptions{Target: provisioning.SyncTargetTypeFolder},
			},
		},
	}

	t.Run("invalid input", func(t *testing.T) {
		_, err := parser.Parse(t.Context(), &repository.FileInfo{
			Data: []byte("hello"), // not a real resource
		})
		require.Error(t, err)
		// Check that it's a ResourceValidationError
		var resourceErr *ResourceValidationError
		require.ErrorAs(t, err, &resourceErr, "error should be a ResourceValidationError")
		require.Contains(t, err.Error(), "resource validation failed")
	})

	t.Run("dashboard parsing (with and without name)", func(t *testing.T) {
		dash, err := parser.Parse(t.Context(), &repository.FileInfo{
			Data: []byte(`apiVersion: dashboard.grafana.app/v0alpha1
kind: Dashboard
metadata:
  name: test-v0
spec:
  title: Test dashboard
`),
		})
		require.NoError(t, err)
		require.Equal(t, "test-v0", dash.Obj.GetName())
		require.Equal(t, "dashboard.grafana.app", dash.GVK.Group)
		require.Equal(t, "v0alpha1", dash.GVK.Version)
		require.Equal(t, "dashboard.grafana.app", dash.GVR.Group)
		require.Equal(t, "v0alpha1", dash.GVR.Version)

		// Now try again without a name
		_, err = parser.Parse(t.Context(), &repository.FileInfo{
			Data: []byte(`apiVersion: ` + dashboardV1.APIVERSION + `
kind: Dashboard
spec:
  title: Test dashboard
`),
		})
		require.EqualError(t, err, "resource validation failed: name.metadata.name: Required value: missing name in resource")
	})

	t.Run("filters file annotations before stamping Grafana metadata", func(t *testing.T) {
		parsed, err := parser.Parse(t.Context(), &repository.FileInfo{
			Path: "dashboard.yaml",
			Data: []byte(`apiVersion: dashboard.grafana.app/v1
kind: Dashboard
metadata:
  name: dash
  annotations:
    grafana.app/useCrossDashboardVariables: '{"global":"all"}'
    grafana.app.thisShouldBeIgnored: "yes"
    grafana.app/alsoThisOne: "ok"
    grafana.app/invalid: true
    grafana.app/managerId: "foreign-repo"
    grafana.com/updatedBy: "user:1"
    kubectl.kubernetes.io/last-applied-configuration: "{}"
    example.com/enabled: true
    example.com/owner: team-a
`),
		})
		require.NoError(t, err)
		require.Equal(t, 1, parsed.invalidAnnotations)
		annotations := parsed.Obj.GetAnnotations()
		require.Equal(t, `{"global":"all"}`, annotations[AnnoKeyUseCrossDashboardVariables])
		require.Equal(t, "team-a", annotations["example.com/owner"])
		require.NotContains(t, annotations, "example.com/enabled")
		require.NotContains(t, annotations, "grafana.app.thisShouldBeIgnored")
		require.NotContains(t, annotations, "grafana.app/alsoThisOne")
		require.NotContains(t, annotations, "grafana.app/invalid")
		require.NotContains(t, annotations, "grafana.com/updatedBy")
		require.NotContains(t, annotations, utils.AnnoKeyKubectlLastAppliedConfig)
		require.Equal(t, "repo", annotations[utils.AnnoKeyManagerIdentity])
		require.Equal(t, string(utils.ManagerKindRepo), annotations[utils.AnnoKeyManagerKind], "Grafana still stamps its own annotations")
	})

	t.Run("keeps the message and the permissions request for Grafana but not in the file", func(t *testing.T) {
		parsed, err := parser.Parse(t.Context(), &repository.FileInfo{
			Path: "dashboard.json",
			Data: []byte(`{"apiVersion":"dashboard.grafana.app/v1","kind":"Dashboard","metadata":{"name":"dash","annotations":{"grafana.app/message":"Save from API","grafana.app/grant-permissions":"default","example.com/invalid":true}},"spec":{"title":"Test dashboard"}}`),
		})
		require.NoError(t, err)
		require.Equal(t, "Save from API", parsed.Meta.GetMessage())
		require.Equal(t, utils.AnnoGrantPermissionsDefault, parsed.Meta.GetAnnotation(utils.AnnoKeyGrantPermissions))

		data, err := parsed.ToSaveBytes()
		require.NoError(t, err)
		require.NotContains(t, string(data), utils.AnnoKeyMessage)
		require.NotContains(t, string(data), utils.AnnoKeyGrantPermissions)
	})

	t.Run("a null annotation keeps the others", func(t *testing.T) {
		info := &repository.FileInfo{
			Path: "dashboard.yaml",
			Data: []byte(`apiVersion: dashboard.grafana.app/v1
kind: Dashboard
metadata:
  name: dash
  annotations:
    grafana.app/useCrossDashboardVariables: '{"global":"all"}'
    example.com/empty:
spec:
  title: Test dashboard
`),
		}
		parsed, err := parser.Parse(t.Context(), info)
		require.NoError(t, err)
		require.Zero(t, parsed.invalidAnnotations)
		annotations := parsed.Obj.GetAnnotations()
		require.Equal(t, `{"global":"all"}`, annotations[AnnoKeyUseCrossDashboardVariables])
		require.Contains(t, annotations, "example.com/empty")
		require.Equal(t, "repo", annotations[utils.AnnoKeyManagerIdentity], "Grafana still stamps its own annotations")

		data, err := parsed.ToSaveBytes()
		require.NoError(t, err)
		require.Contains(t, string(data), "grafana.app/useCrossDashboardVariables")
		require.Contains(t, string(data), `example.com/empty: ""`)
	})

	t.Run("generate name will generate a name", func(t *testing.T) {
		dash, err := parser.Parse(t.Context(), &repository.FileInfo{
			Data: []byte(`apiVersion: dashboard.grafana.app/v0alpha1
kind: Dashboard
metadata:
  generateName: rand-
spec:
  title: Test dashboard
`),
		})
		require.NoError(t, err)
		require.Equal(t, "dashboard.grafana.app", dash.GVK.Group)
		require.Equal(t, "v0alpha1", dash.GVK.Version)
		require.True(t, strings.HasPrefix(dash.Obj.GetName(), "rand-"), "set name")
	})

	t.Run("accepts names allowed by unified storage", func(t *testing.T) {
		for _, name := range []string{"Player_Resolver-ext_proc", "123abc", "my.name:with-punctuation", "search", strings.Repeat("a", 253)} {
			t.Run(name, func(t *testing.T) {
				dash, err := parser.Parse(t.Context(), &repository.FileInfo{
					Data: []byte(fmt.Sprintf(`{"apiVersion":"dashboard.grafana.app/v0alpha1","kind":"Dashboard","metadata":{"name":%q},"spec":{"title":"Test dashboard"}}`, name)),
				})
				require.NoError(t, err)
				require.Equal(t, name, dash.Obj.GetName())
			})
		}
	})

	t.Run("dashboard classic format", func(t *testing.T) {
		dash, err := parser.Parse(t.Context(), &repository.FileInfo{
			Data: []byte(`{ "uid": "test", "schemaVersion": 30, "panels": [], "tags": [] }`),
		})
		require.NoError(t, err)
		require.Equal(t, "test", dash.Obj.GetName())
		require.Equal(t, provisioning.ClassicDashboard, dash.Classic)
		require.Equal(t, "dashboard.grafana.app", dash.GVK.Group)
		require.Equal(t, "v0alpha1", dash.GVK.Version)
		require.Equal(t, "dashboard.grafana.app", dash.GVR.Group)
		require.Equal(t, "v0alpha1", dash.GVR.Version)
	})

	t.Run("strips storage-owned dashboard fields including the deprecated internal ID", func(t *testing.T) {
		// spec uid/version/id and the deprecatedInternalID label are owned by the
		// storage layer, not the repository. Leaving the ID label on a create would
		// bypass the eventually-consistent uniqueness guard and can reintroduce
		// duplicate IDs when several dashboards sync together.
		dash, err := parser.Parse(t.Context(), &repository.FileInfo{
			Data: []byte(`apiVersion: dashboard.grafana.app/v0alpha1
kind: Dashboard
metadata:
  name: test-strip
  labels:
    grafana.app/deprecatedInternalID: "42"
    keep-me: "yes"
spec:
  uid: should-be-removed
  version: 7
  id: 42
  title: Test dashboard
`),
		})
		require.NoError(t, err)

		_, hasUID, _ := unstructured.NestedFieldNoCopy(dash.Obj.Object, "spec", "uid")
		require.False(t, hasUID, "spec.uid should be stripped")
		_, hasVersion, _ := unstructured.NestedFieldNoCopy(dash.Obj.Object, "spec", "version")
		require.False(t, hasVersion, "spec.version should be stripped")
		_, hasID, _ := unstructured.NestedFieldNoCopy(dash.Obj.Object, "spec", "id")
		require.False(t, hasID, "spec.id should be stripped")

		require.Zero(t, dash.Meta.GetDeprecatedInternalID(), "deprecatedInternalID label should be cleared") // nolint:staticcheck
		require.NotContains(t, dash.Obj.GetLabels(), utils.LabelKeyDeprecatedInternalID, "internal ID label should be removed")
		require.Equal(t, "yes", dash.Obj.GetLabels()["keep-me"], "other labels should be preserved")
	})

	t.Run("validate proper folder metadata is set", func(t *testing.T) {
		testCases := []struct {
			name           string
			filePath       string
			expectedFolder string
		}{
			{
				name:           "file in subdirectory should use parsed folder ID",
				filePath:       "team-a/testing-valid-dashboard.json",
				expectedFolder: ParseFolder("team-a/", "repo").ID,
			},
			{
				name:           "file in first-level directory should use parent folder id",
				filePath:       "testing-valid-dashboard.json",
				expectedFolder: parser.repo.Name,
			},
		}

		for _, tc := range testCases {
			t.Run(tc.name, func(t *testing.T) {
				dash, err := parser.Parse(t.Context(), &repository.FileInfo{
					Path: tc.filePath,
					Data: []byte(`apiVersion: dashboard.grafana.app/v0alpha1
kind: Dashboard
metadata:
  name: test-dashboard
spec:
  title: Test dashboard
`),
				})
				require.NoError(t, err)
				require.Equal(t, tc.expectedFolder, dash.Meta.GetFolder(), "folder should match expected")
				annotations := dash.Obj.GetAnnotations()
				require.NotNil(t, annotations, "annotations should not be nil")
				require.Equal(t, tc.expectedFolder, annotations["grafana.app/folder"], "folder annotation should match expected")
			})
		}
	})

	t.Run("user annotations round-trip through the repository file", func(t *testing.T) {
		// What the frontend sends on save: the full metadata it loaded.
		body := []byte(`{
  "apiVersion": "dashboard.grafana.app/v0alpha1",
  "kind": "Dashboard",
  "metadata": {
    "name": "dash",
    "namespace": "xxx",
    "uid": "abc",
    "resourceVersion": "12",
    "generation": 3,
    "creationTimestamp": "2026-01-01T00:00:00Z",
    "labels": {"grafana.app/deprecatedInternalID": "7", "team": "platform"},
    "annotations": {
      "grafana.app/managedBy": "repo",
      "grafana.app/managerId": "repo",
      "grafana.app/sourcePath": "team-a/dash.json",
      "grafana.app/sourceChecksum": "old",
      "grafana.app/folder": "team-a",
      "grafana.app/folderTitle": "Team A",
      "grafana.app/updatedBy": "user:1",
      "grafana.app/useCrossDashboardVariables": "{\"global\":[\"gateway_base_url\"],\"folder\":\"none\"}",
      "example.com/owner": "team-a"
    }
  },
  "spec": {"title": "Test dashboard"},
  "status": {}
}`)
		info := &repository.FileInfo{Path: "team-a/dash.json", Data: body}
		first, err := parser.Parse(t.Context(), info)
		require.NoError(t, err)
		require.Zero(t, first.invalidAnnotations)
		written, err := first.ToSaveBytes()
		require.NoError(t, err)

		var file map[string]any
		require.NoError(t, json.Unmarshal(written, &file))
		require.Equal(t, map[string]any{
			"name": "dash",
			"annotations": map[string]any{
				AnnoKeyUseCrossDashboardVariables: `{"global":["gateway_base_url"],"folder":"none"}`,
				"example.com/owner":               "team-a",
			},
		}, file["metadata"])

		second, err := parser.Parse(t.Context(), &repository.FileInfo{Path: info.Path, Data: written})
		require.NoError(t, err)
		rewritten, err := second.ToSaveBytes()
		require.NoError(t, err)
		require.Equal(t, string(written), string(rewritten))
	})
}

func TestParser_RejectsInvalidNamesBeforeClientResolution(t *testing.T) {
	formats := []struct {
		name         string
		format       string
		generateName bool
	}{
		{
			name:   "dashboard",
			format: `{"apiVersion":"dashboard.grafana.app/v0alpha1","kind":"Dashboard","metadata":{"name":%q},"spec":{"title":"Test dashboard"}}`,
		},
		{
			name:   "classic dashboard",
			format: `{"uid":%q,"schemaVersion":30,"panels":[],"tags":[]}`,
		},
		{
			name:   "playlist",
			format: `{"apiVersion":"playlist.grafana.app/v0alpha1","kind":"Playlist","metadata":{"name":%q},"spec":{"title":"Test playlist"}}`,
		},
		{
			name:         "generated name",
			format:       `{"apiVersion":"dashboard.grafana.app/v0alpha1","kind":"Dashboard","metadata":{"generateName":%q},"spec":{"title":"Test dashboard"}}`,
			generateName: true,
		},
	}
	tests := []struct {
		name   string
		value  string
		detail string
	}{
		{name: "spaces and parentheses", value: "Player Resolver (ext_proc)", detail: "must consist of alphanumeric characters"},
		{name: "slash", value: "invalid/name", detail: "must consist of alphanumeric characters"},
		{name: "percent", value: "invalid%name", detail: "must consist of alphanumeric characters"},
		{name: "too long", value: strings.Repeat("a", 254), detail: "name is too long"},
	}
	for _, format := range formats {
		t.Run(format.name, func(t *testing.T) {
			for _, tt := range tests {
				t.Run(tt.name, func(t *testing.T) {
					clients := NewMockResourceClients(t)
					parser := &parser{
						repo: provisioning.ResourceRepositoryInfo{
							Namespace: "xxx",
							Name:      "repo",
						},
						clients: clients,
					}
					parsed, err := parser.Parse(t.Context(), &repository.FileInfo{
						Path: "resource.json",
						Data: []byte(fmt.Sprintf(format.format, tt.value)),
					})
					require.Nil(t, parsed)
					var validationErr *ResourceValidationError
					require.ErrorAs(t, err, &validationErr)
					require.True(t, apierrors.IsBadRequest(err))
					var fieldErr *field.Error
					require.ErrorAs(t, err, &fieldErr)
					require.Equal(t, field.ErrorTypeInvalid, fieldErr.Type)
					require.Equal(t, "metadata.name", fieldErr.Field)
					require.Contains(t, fieldErr.Detail, tt.detail)
					if format.generateName {
						name := fieldErr.BadValue.(string)
						require.True(t, strings.HasPrefix(name, tt.value))
						require.Greater(t, len(name), len(tt.value))
					} else {
						require.Equal(t, tt.value, fieldErr.BadValue)
					}
					require.Empty(t, clients.Calls)
				})
			}
		})
	}
}

func TestParser_FolderAnnotationGuard(t *testing.T) {
	// An org-scoped resource that is declared as supported but is NOT folder-scoped
	// (no CapabilityFolder). It must never receive a folder annotation.
	orgScopedGVK := schema.GroupVersionKind{Group: "playlist.grafana.app", Version: "v0alpha1", Kind: "Playlist"}
	orgScopedGVR := schema.GroupVersionResource{Group: "playlist.grafana.app", Version: "v0alpha1", Resource: "playlists"}

	supported := []SupportedResource{
		{GroupKind: dashboardV0.DashboardResourceInfo.GroupVersionKind().GroupKind(), Capabilities: sets.New(CapabilityFolder)},
		{GroupKind: orgScopedGVK.GroupKind(), Capabilities: sets.New[string]()},
	}

	clients := NewMockResourceClients(t)
	clients.On("ForKind", mock.Anything, dashboardV0.DashboardResourceInfo.GroupVersionKind()).
		Return(nil, dashboardV0.DashboardResourceInfo.GroupVersionResource(), nil).Maybe()
	clients.On("ForKind", mock.Anything, orgScopedGVK).
		Return(nil, orgScopedGVR, nil).Maybe()
	clients.On("SupportedResources").Return(supported).Maybe()

	parser := &parser{
		repo: provisioning.ResourceRepositoryInfo{
			Type:      provisioning.LocalRepositoryType,
			Namespace: "xxx",
			Name:      "repo",
		},
		clients: clients,
		config: &provisioning.Repository{
			ObjectMeta: metav1.ObjectMeta{Namespace: "xxx", Name: "repo"},
			Spec: provisioning.RepositorySpec{
				Type: provisioning.LocalRepositoryType,
				Sync: provisioning.SyncOptions{Target: provisioning.SyncTargetTypeFolder},
			},
		},
	}

	t.Run("folder-scoped resource still gets a folder annotation", func(t *testing.T) {
		parsed, err := parser.Parse(t.Context(), &repository.FileInfo{
			Path: "team-a/test-dashboard.json",
			Data: []byte(`apiVersion: dashboard.grafana.app/v0alpha1
kind: Dashboard
metadata:
  name: test-dashboard
spec:
  title: Test dashboard
`),
		})
		require.NoError(t, err)
		require.True(t, parsed.FolderScoped, "folder-capable kinds must be marked folder-scoped")
		require.Equal(t, ParseFolder("team-a/", "repo").ID, parsed.Meta.GetFolder(),
			"dashboards must continue to get a folder annotation")
		require.Equal(t, ParseFolder("team-a/", "repo").ID, parsed.Obj.GetAnnotations()[utils.AnnoKeyFolder])
	})

	t.Run("org-scoped resource gets no folder annotation", func(t *testing.T) {
		parsed, err := parser.Parse(t.Context(), &repository.FileInfo{
			Path: "team-a/my-playlist.json",
			Data: []byte(`apiVersion: playlist.grafana.app/v0alpha1
kind: Playlist
metadata:
  name: my-playlist
spec:
  title: My playlist
`),
		})
		require.NoError(t, err)
		require.False(t, parsed.FolderScoped,
			"org-scoped kinds must be marked not folder-scoped so the dual writer skips folder stamping")
		require.Empty(t, parsed.Meta.GetFolder(),
			"org-scoped resources must not have a folder annotation stamped on them")
		_, hasFolder := parsed.Obj.GetAnnotations()[utils.AnnoKeyFolder]
		require.False(t, hasFolder, "org-scoped resources must not carry the folder annotation")
	})
}

func TestParser_FolderMetadataRefFallback(t *testing.T) {
	clients := NewMockResourceClients(t)
	clients.On("ForKind", mock.Anything, mock.Anything).
		Return(nil, dashboardV0.DashboardResourceInfo.GroupVersionResource(), nil).Maybe()
	clients.On("SupportedResources").Return(SupportedProvisioningResources).Maybe()

	folderMetadataJSON := `{"apiVersion":"folder.grafana.app/v1beta1","kind":"Folder","metadata":{"name":"stable-uid"},"spec":{"title":"Team A"}}`

	dashboardYAML := `apiVersion: dashboard.grafana.app/v0alpha1
kind: Dashboard
metadata:
  name: test-dashboard
spec:
  title: Test dashboard
`

	repoConfig := &provisioning.Repository{
		ObjectMeta: metav1.ObjectMeta{Namespace: "xxx", Name: "repo"},
		Spec: provisioning.RepositorySpec{
			Type: provisioning.GitHubRepositoryType,
			Sync: provisioning.SyncOptions{Target: provisioning.SyncTargetTypeFolder},
		},
	}

	t.Run("reads folder metadata from target ref", func(t *testing.T) {
		reader := repository.NewMockReader(t)
		reader.On("Config").Return(repoConfig).Maybe()
		reader.On("Read", mock.Anything, "team-a/_folder.json", "feature-branch").
			Return(&repository.FileInfo{Data: []byte(folderMetadataJSON), Hash: "h1"}, nil)

		p := &parser{
			repo:    provisioning.ResourceRepositoryInfo{Type: provisioning.GitHubRepositoryType, Namespace: "xxx", Name: "repo"},
			clients: clients,
			config:  repoConfig,
			reader:  reader,
		}

		parsed, err := p.Parse(t.Context(), &repository.FileInfo{
			Path: "team-a/dashboard.json",
			Ref:  "feature-branch",
			Data: []byte(dashboardYAML),
		})
		require.NoError(t, err)
		require.Equal(t, "stable-uid", parsed.Meta.GetFolder())
	})

	t.Run("falls back to configured branch when target ref not found", func(t *testing.T) {
		reader := repository.NewMockReader(t)
		reader.On("Config").Return(repoConfig).Maybe()
		reader.On("Read", mock.Anything, "team-a/_folder.json", "new-pr-branch").
			Return(nil, fmt.Errorf("ref not found: refs/heads/new-pr-branch: %w", repository.ErrRefNotFound))
		reader.On("Read", mock.Anything, "team-a/_folder.json", "").
			Return(&repository.FileInfo{Data: []byte(folderMetadataJSON), Hash: "h1"}, nil)

		p := &parser{
			repo:    provisioning.ResourceRepositoryInfo{Type: provisioning.GitHubRepositoryType, Namespace: "xxx", Name: "repo"},
			clients: clients,
			config:  repoConfig,
			reader:  reader,
		}

		parsed, err := p.Parse(t.Context(), &repository.FileInfo{
			Path: "team-a/dashboard.json",
			Ref:  "new-pr-branch",
			Data: []byte(dashboardYAML),
		})
		require.NoError(t, err)
		require.Equal(t, "stable-uid", parsed.Meta.GetFolder(),
			"should use stable UID from configured branch when PR branch doesn't exist")
	})

	t.Run("falls back to hash-based ID when both refs lack metadata", func(t *testing.T) {
		reader := repository.NewMockReader(t)
		reader.On("Config").Return(repoConfig).Maybe()
		reader.On("Read", mock.Anything, "team-a/_folder.json", "new-pr-branch").
			Return(nil, fmt.Errorf("ref not found: refs/heads/new-pr-branch: %w", repository.ErrRefNotFound))
		reader.On("Read", mock.Anything, "team-a/_folder.json", "").
			Return(nil, repository.ErrFileNotFound)

		p := &parser{
			repo:    provisioning.ResourceRepositoryInfo{Type: provisioning.GitHubRepositoryType, Namespace: "xxx", Name: "repo"},
			clients: clients,
			config:  repoConfig,
			reader:  reader,
		}

		parsed, err := p.Parse(t.Context(), &repository.FileInfo{
			Path: "team-a/dashboard.json",
			Ref:  "new-pr-branch",
			Data: []byte(dashboardYAML),
		})
		require.NoError(t, err)
		require.Equal(t, ParseFolder("team-a/", "repo").ID, parsed.Meta.GetFolder(),
			"should fall back to hash-based folder ID when no _folder.json on any branch")
	})

	t.Run("does not fall back for non-ref errors", func(t *testing.T) {
		reader := repository.NewMockReader(t)
		reader.On("Config").Return(repoConfig).Maybe()
		reader.On("Read", mock.Anything, "team-a/_folder.json", "feature-branch").
			Return(nil, repository.ErrFileNotFound)

		p := &parser{
			repo:    provisioning.ResourceRepositoryInfo{Type: provisioning.GitHubRepositoryType, Namespace: "xxx", Name: "repo"},
			clients: clients,
			config:  repoConfig,
			reader:  reader,
		}

		parsed, err := p.Parse(t.Context(), &repository.FileInfo{
			Path: "team-a/dashboard.json",
			Ref:  "feature-branch",
			Data: []byte(dashboardYAML),
		})
		require.NoError(t, err)
		require.Equal(t, ParseFolder("team-a/", "repo").ID, parsed.Meta.GetFolder(),
			"should not retry on configured branch for non-ref errors like ErrFileNotFound")
		reader.AssertNotCalled(t, "Read", mock.Anything, "team-a/_folder.json", "")
	})
}

func TestSameIdentity(t *testing.T) {
	makeParsed := func(name, group, kind string) *ParsedResource {
		return &ParsedResource{
			Obj: &unstructured.Unstructured{Object: map[string]any{
				"metadata": map[string]any{"name": name},
			}},
			GVK: schema.GroupVersionKind{Group: group, Kind: kind},
		}
	}

	t.Run("true when name, group, and kind match", func(t *testing.T) {
		a := makeParsed("dash-1", "dashboard.grafana.app", "Dashboard")
		b := makeParsed("dash-1", "dashboard.grafana.app", "Dashboard")
		require.True(t, a.SameIdentity(b))
	})

	t.Run("false when name differs", func(t *testing.T) {
		a := makeParsed("dash-1", "dashboard.grafana.app", "Dashboard")
		b := makeParsed("dash-2", "dashboard.grafana.app", "Dashboard")
		require.False(t, a.SameIdentity(b))
	})

	t.Run("false when group differs", func(t *testing.T) {
		a := makeParsed("dash-1", "dashboard.grafana.app", "Dashboard")
		b := makeParsed("dash-1", "folder.grafana.app", "Dashboard")
		require.False(t, a.SameIdentity(b))
	})

	t.Run("false when kind differs", func(t *testing.T) {
		a := makeParsed("dash-1", "dashboard.grafana.app", "Dashboard")
		b := makeParsed("dash-1", "dashboard.grafana.app", "Folder")
		require.False(t, a.SameIdentity(b))
	})

	t.Run("ignores version difference", func(t *testing.T) {
		a := &ParsedResource{
			Obj: &unstructured.Unstructured{Object: map[string]any{"metadata": map[string]any{"name": "x"}}},
			GVK: schema.GroupVersionKind{Group: "g", Version: "v1", Kind: "K"},
		}
		b := &ParsedResource{
			Obj: &unstructured.Unstructured{Object: map[string]any{"metadata": map[string]any{"name": "x"}}},
			GVK: schema.GroupVersionKind{Group: "g", Version: "v2", Kind: "K"},
		}
		require.True(t, a.SameIdentity(b))
	})

	t.Run("is symmetric", func(t *testing.T) {
		a := makeParsed("dash-1", "dashboard.grafana.app", "Dashboard")
		b := makeParsed("dash-2", "dashboard.grafana.app", "Dashboard")
		require.Equal(t, a.SameIdentity(b), b.SameIdentity(a))
	})

	t.Run("false when receiver is nil", func(t *testing.T) {
		var a *ParsedResource
		b := makeParsed("dash-1", "dashboard.grafana.app", "Dashboard")
		require.False(t, a.SameIdentity(b))
	})

	t.Run("false when other is nil", func(t *testing.T) {
		a := makeParsed("dash-1", "dashboard.grafana.app", "Dashboard")
		require.False(t, a.SameIdentity(nil))
	})

	t.Run("false when both are nil", func(t *testing.T) {
		var a *ParsedResource
		require.False(t, a.SameIdentity(nil))
	})
}

func TestParsedResource_IsFolder(t *testing.T) {
	for _, tt := range []struct {
		name string
		gvr  schema.GroupVersionResource
		want bool
	}{
		{name: "folder", gvr: FolderResource, want: true},
		{name: "folder in another version", gvr: schema.GroupVersionResource{Group: FolderResource.Group, Version: "v2", Resource: FolderResource.Resource}, want: true},
		{name: "folder without version", gvr: schema.GroupVersionResource{Group: FolderResource.Group, Resource: FolderResource.Resource}, want: true},
		{name: "dashboard", gvr: DashboardResource},
		{name: "same resource in another group", gvr: schema.GroupVersionResource{Group: "example.grafana.app", Resource: FolderResource.Resource}},
		{name: "different resource in folder group", gvr: schema.GroupVersionResource{Group: FolderResource.Group, Resource: "widgets"}},
		{name: "empty resource"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			parsed := &ParsedResource{GVR: tt.gvr}
			require.Equal(t, tt.want, parsed.IsFolder())
		})
	}
}

func TestParsedResource_IsPreviewRead(t *testing.T) {
	for _, tt := range []struct {
		name   string
		modify func(*ParsedResource)
		want   bool
	}{
		{name: "read creating a resource in dry run", want: true},
		{name: "read updating a resource in dry run", want: true, modify: func(p *ParsedResource) { p.Action = provisioning.ResourceActionUpdate }},
		{name: "configured branch", modify: func(p *ParsedResource) { p.Info.Ref = "main" }},
		{name: "implicit configured branch", modify: func(p *ParsedResource) { p.Info.Ref = "" }},
		{name: "missing source", modify: func(p *ParsedResource) { p.Info = nil }},
		{name: "folder manifest", modify: func(p *ParsedResource) { p.GVR = FolderResource }},
		{name: "read at a commit", want: true, modify: func(p *ParsedResource) {
			p.Info.Ref = "0123456789012345678901234567890123456789"
		}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			parsed := &ParsedResource{
				Info:   &repository.FileInfo{Path: "team/resource.json", Ref: "feature"},
				GVR:    DashboardResource,
				Action: provisioning.ResourceActionCreate,
			}
			if tt.modify != nil {
				tt.modify(parsed)
			}
			require.Equal(t, tt.want, parsed.IsPreviewRead("main"))
		})
	}
}

func TestExistingFolder(t *testing.T) {
	t.Run("returns empty when Existing is nil", func(t *testing.T) {
		parsed := &ParsedResource{}
		require.Equal(t, "", parsed.ExistingFolder())
	})

	t.Run("returns empty when Existing has no folder annotation", func(t *testing.T) {
		parsed := &ParsedResource{
			Existing: &unstructured.Unstructured{Object: map[string]any{
				"metadata": map[string]any{"name": "test"},
			}},
		}
		require.Equal(t, "", parsed.ExistingFolder())
	})

	t.Run("returns folder annotation value", func(t *testing.T) {
		parsed := &ParsedResource{
			Existing: &unstructured.Unstructured{Object: map[string]any{
				"metadata": map[string]any{
					"name": "test",
					"annotations": map[string]any{
						utils.AnnoKeyFolder: "my-folder",
					},
				},
			}},
		}
		require.Equal(t, "my-folder", parsed.ExistingFolder())
	})

	t.Run("returns empty when annotations map is empty", func(t *testing.T) {
		parsed := &ParsedResource{
			Existing: &unstructured.Unstructured{Object: map[string]any{
				"metadata": map[string]any{
					"name":        "test",
					"annotations": map[string]any{},
				},
			}},
		}
		require.Equal(t, "", parsed.ExistingFolder())
	})
}

func TestDryRunDeletePopulatesExisting(t *testing.T) {
	t.Run("populates Existing when resource is found", func(t *testing.T) {
		mockClient := &MockDynamicResourceInterface{}
		grafanaObj := managedGrafanaObj("my-resource", "default", nil)
		mockClient.On("Get", mock.Anything, "my-resource", metav1.GetOptions{}, mock.Anything).Return(grafanaObj, nil)

		parsed := &ParsedResource{
			Action: provisioning.ResourceActionDelete,
			Obj: &unstructured.Unstructured{Object: map[string]any{
				"metadata": map[string]any{"name": "my-resource", "namespace": "default"},
			}},
			Client: mockClient,
			Repo:   testRepoInfo(),
		}

		require.NoError(t, parsed.DryRun(t.Context()))
		require.NotNil(t, parsed.Existing)
		require.Equal(t, "my-resource", parsed.Existing.GetName())
	})

	t.Run("does not mutate the resource", func(t *testing.T) {
		mockClient := &MockDynamicResourceInterface{}
		grafanaObj := managedGrafanaObj("my-resource", "default", nil)
		mockClient.On("Get", mock.Anything, "my-resource", metav1.GetOptions{}, mock.Anything).Return(grafanaObj, nil)

		parsed := &ParsedResource{
			Action: provisioning.ResourceActionDelete,
			Obj: &unstructured.Unstructured{Object: map[string]any{
				"metadata": map[string]any{"name": "my-resource", "namespace": "default"},
			}},
			Client: mockClient,
			Repo:   testRepoInfo(),
		}

		require.NoError(t, parsed.DryRun(t.Context()))
		require.Nil(t, parsed.Upsert, "Upsert must remain nil for a dry run")
		mockClient.AssertNotCalled(t, "Create", mock.Anything, mock.Anything, mock.Anything, mock.Anything)
		mockClient.AssertNotCalled(t, "Update", mock.Anything, mock.Anything, mock.Anything, mock.Anything)
		mockClient.AssertNotCalled(t, "Delete", mock.Anything, mock.Anything, mock.Anything, mock.Anything)
	})

	t.Run("NotFound leaves Existing nil without error", func(t *testing.T) {
		mockClient := &MockDynamicResourceInterface{}
		mockClient.On("Get", mock.Anything, "missing", metav1.GetOptions{}, mock.Anything).
			Return(nil, apierrors.NewNotFound(schema.GroupResource{}, "missing"))

		parsed := &ParsedResource{
			Action: provisioning.ResourceActionDelete,
			Obj: &unstructured.Unstructured{Object: map[string]any{
				"metadata": map[string]any{"name": "missing", "namespace": "default"},
			}},
			Client: mockClient,
			Repo:   testRepoInfo(),
		}

		require.NoError(t, parsed.DryRun(t.Context()))
		require.Nil(t, parsed.Existing)
	})

	t.Run("non-NotFound error is propagated", func(t *testing.T) {
		mockClient := &MockDynamicResourceInterface{}
		mockClient.On("Get", mock.Anything, "broken", metav1.GetOptions{}, mock.Anything).
			Return(nil, fmt.Errorf("connection refused"))

		parsed := &ParsedResource{
			Action: provisioning.ResourceActionDelete,
			Obj: &unstructured.Unstructured{Object: map[string]any{
				"metadata": map[string]any{"name": "broken", "namespace": "default"},
			}},
			Client: mockClient,
			Repo:   testRepoInfo(),
		}

		err := parsed.DryRun(t.Context())
		require.Error(t, err)
		require.Contains(t, err.Error(), "failed to get existing resource for delete dry run")
		require.Contains(t, err.Error(), "connection refused")
		require.Nil(t, parsed.Existing)
	})

	t.Run("returns error when Client is nil", func(t *testing.T) {
		parsed := &ParsedResource{
			Action: provisioning.ResourceActionDelete,
			Obj: &unstructured.Unstructured{Object: map[string]any{
				"metadata": map[string]any{"name": "test", "namespace": "default"},
			}},
		}

		err := parsed.DryRun(t.Context())
		require.Error(t, err)
		require.Contains(t, err.Error(), "no client configured")
	})

	t.Run("ExistingFolder works after DryRun populates Existing", func(t *testing.T) {
		mockClient := &MockDynamicResourceInterface{}
		grafanaObj := managedGrafanaObj("my-resource", "default", map[string]any{
			utils.AnnoKeyFolder: "team-a",
		})
		mockClient.On("Get", mock.Anything, "my-resource", metav1.GetOptions{}, mock.Anything).Return(grafanaObj, nil)

		parsed := &ParsedResource{
			Action: provisioning.ResourceActionDelete,
			Obj: &unstructured.Unstructured{Object: map[string]any{
				"metadata": map[string]any{"name": "my-resource", "namespace": "default"},
			}},
			Client: mockClient,
			Repo:   testRepoInfo(),
		}

		require.NoError(t, parsed.DryRun(t.Context()))
		require.Equal(t, "team-a", parsed.ExistingFolder())
	})
}

func TestSkipsStrictValidation(t *testing.T) {
	// Behaviour must be identical to the previous hardcoded dashboard check
	// (f.GVR == DashboardResource): only the v1 dashboard GVR is exempt.
	require.True(t, skipsStrictValidation(DashboardResource),
		"v1 dashboard resource must be exempt from strict validation")
	require.False(t, skipsStrictValidation(FolderResource),
		"non-dashboard resources must use strict validation")
	// The exemption is version-specific: v2 dashboards keep strict validation so
	// their CUE schema is enforced by apiserver admission.
	require.False(t, skipsStrictValidation(DashboardResourceV2),
		"v2 dashboard resource must keep strict validation")
	require.False(t, skipsStrictValidation(DashboardResourceV2alpha1),
		"v2alpha1 dashboard resource must keep strict validation")
	require.False(t, skipsStrictValidation(DashboardResourceV2beta1),
		"v2beta1 dashboard resource must keep strict validation")
}

func TestParsedResource_DryRun_FieldValidation(t *testing.T) {
	notFound := apierrors.NewNotFound(schema.GroupResource{Resource: "test"}, "my-resource")

	tests := []struct {
		name                string
		gvr                 schema.GroupVersionResource
		skipStrict          bool
		wantFieldValidation string
	}{
		{
			name:                "v1 dashboard resource is exempt and uses Ignore",
			gvr:                 DashboardResource,
			wantFieldValidation: "Ignore",
		},
		{
			name:                "v2 dashboard resource is not exempt and uses Strict",
			gvr:                 DashboardResourceV2,
			wantFieldValidation: "Strict",
		},
		{
			name:                "non-dashboard resource uses Strict",
			gvr:                 FolderResource,
			wantFieldValidation: "Strict",
		},
		{
			name:                "SkipStrictValidation forces Ignore regardless of resource",
			gvr:                 FolderResource,
			skipStrict:          true,
			wantFieldValidation: "Ignore",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mockClient := &MockDynamicResourceInterface{}
			// No existing resource, so DryRun takes the Create path.
			mockClient.On("Get", mock.Anything, "my-resource", metav1.GetOptions{}, mock.Anything).
				Return(nil, notFound)

			obj := &unstructured.Unstructured{Object: map[string]any{
				"metadata": map[string]any{"name": "my-resource", "namespace": "default"},
			}}
			mockClient.On("Create", mock.Anything, obj,
				mock.MatchedBy(func(opts metav1.CreateOptions) bool {
					return opts.FieldValidation == tt.wantFieldValidation
				}), mock.Anything).
				Return(obj, nil)

			parsed := &ParsedResource{
				Action:               provisioning.ResourceActionCreate,
				Obj:                  obj,
				GVR:                  tt.gvr,
				SkipStrictValidation: tt.skipStrict,
				Client:               mockClient,
				Repo:                 testRepoInfo(),
			}

			require.NoError(t, parsed.DryRun(t.Context()))
			mockClient.AssertExpectations(t)
		})
	}
}

func TestParsedResource_DryRun_CarriesResourceVersion(t *testing.T) {
	existing := managedGrafanaObj("my-resource", "default", nil)
	existing.SetResourceVersion("42")

	obj := &unstructured.Unstructured{Object: map[string]any{
		"metadata": map[string]any{"name": "my-resource", "namespace": "default"},
	}}
	meta, err := utils.MetaAccessor(obj)
	require.NoError(t, err)

	mockClient := &MockDynamicResourceInterface{}
	mockClient.On("Get", mock.Anything, "my-resource", metav1.GetOptions{}, mock.Anything).
		Return(existing, nil)
	mockClient.On("Update", mock.Anything, mock.MatchedBy(func(o *unstructured.Unstructured) bool {
		return o.GetResourceVersion() == "42"
	}), mock.Anything, mock.Anything).Return(obj, nil)

	parsed := &ParsedResource{
		Obj:    obj,
		Meta:   meta,
		GVR:    FolderResource,
		Client: mockClient,
		Repo:   testRepoInfo(),
	}

	require.NoError(t, parsed.DryRun(t.Context()))
	require.Equal(t, provisioning.ResourceActionUpdate, parsed.Action)
	mockClient.AssertExpectations(t)
}

func newParsedResource(client *MockDynamicResourceInterface, opts ...func(*ParsedResource)) *ParsedResource {
	obj := &unstructured.Unstructured{Object: map[string]any{
		"apiVersion": "dashboard.grafana.app/v1",
		"kind":       "Dashboard",
		"metadata":   map[string]any{"name": "my-dash", "namespace": "default"},
	}}
	meta, _ := utils.MetaAccessor(obj)
	p := &ParsedResource{
		Obj:    obj,
		Meta:   meta,
		Client: client,
		Repo:   testRepoInfo(),
		GVR:    DashboardResource,
	}
	for _, fn := range opts {
		fn(p)
	}
	return p
}

func withDryRun() func(*ParsedResource) {
	return func(p *ParsedResource) {
		p.DryRunResponse = &unstructured.Unstructured{}
	}
}

func withExisting(obj *unstructured.Unstructured) func(*ParsedResource) {
	return func(p *ParsedResource) {
		p.Existing = obj
	}
}

func withAction(action provisioning.ResourceAction) func(*ParsedResource) {
	return func(p *ParsedResource) {
		p.Action = action
	}
}

func TestParsedResource_Run(t *testing.T) {
	successObj := &unstructured.Unstructured{Object: map[string]any{
		"metadata": map[string]any{"name": "my-dash", "namespace": "default"},
	}}
	badRequestErr := apierrors.NewBadRequest("uid too long, max 40 characters")
	forbiddenErr := apierrors.NewForbidden(schema.GroupResource{Resource: "dashboards"}, "my-dash", fmt.Errorf("quota reached"))
	alreadyExistsErr := apierrors.NewAlreadyExists(schema.GroupResource{Resource: "dashboards"}, "my-dash")
	notFoundErr := apierrors.NewNotFound(schema.GroupResource{Resource: "dashboards"}, "my-dash")
	internalErr := apierrors.NewInternalError(fmt.Errorf("something broke"))

	t.Run("nil client returns error", func(t *testing.T) {
		parsed := &ParsedResource{
			Obj: &unstructured.Unstructured{Object: map[string]any{
				"metadata": map[string]any{"name": "x", "namespace": "default"},
			}},
		}
		err := parsed.Run(t.Context())
		require.ErrorContains(t, err, "unable to find client")
	})

	// --- Create path (DryRun + no Existing) ---

	t.Run("create succeeds on first attempt", func(t *testing.T) {
		mc := &MockDynamicResourceInterface{}
		mc.On("Create", mock.Anything, mock.Anything, mock.Anything, mock.Anything).Return(successObj, nil)

		parsed := newParsedResource(mc, withDryRun())
		err := parsed.Run(t.Context())

		require.NoError(t, err)
		require.Equal(t, provisioning.ResourceActionCreate, parsed.Action)
		mc.AssertNumberOfCalls(t, "Create", 1)
		mc.AssertNotCalled(t, "Update")
	})

	t.Run("create validation error returns immediately without update", func(t *testing.T) {
		mc := &MockDynamicResourceInterface{}
		mc.On("Create", mock.Anything, mock.Anything, mock.Anything, mock.Anything).Return(nil, badRequestErr)

		parsed := newParsedResource(mc, withDryRun())
		err := parsed.Run(t.Context())

		require.True(t, apierrors.IsBadRequest(err))
		mc.AssertNumberOfCalls(t, "Create", 1)
		mc.AssertNotCalled(t, "Update")
	})

	t.Run("create forbidden error returns immediately without update", func(t *testing.T) {
		mc := &MockDynamicResourceInterface{}
		mc.On("Create", mock.Anything, mock.Anything, mock.Anything, mock.Anything).Return(nil, forbiddenErr)

		parsed := newParsedResource(mc, withDryRun())
		err := parsed.Run(t.Context())

		require.True(t, apierrors.IsForbidden(err))
		mc.AssertNotCalled(t, "Update")
	})

	t.Run("create internal error returns immediately without update", func(t *testing.T) {
		mc := &MockDynamicResourceInterface{}
		mc.On("Create", mock.Anything, mock.Anything, mock.Anything, mock.Anything).Return(nil, internalErr)

		parsed := newParsedResource(mc, withDryRun())
		err := parsed.Run(t.Context())

		require.True(t, apierrors.IsInternalError(err))
		mc.AssertNotCalled(t, "Update")
	})

	t.Run("create AlreadyExists falls through to update", func(t *testing.T) {
		existing := managedGrafanaObj("my-dash", "default", nil)
		mc := &MockDynamicResourceInterface{}
		mc.On("Create", mock.Anything, mock.Anything, mock.Anything, mock.Anything).Return(nil, alreadyExistsErr)
		// The fall-through fetches the existing resource to carry its
		// resourceVersion into the update.
		mc.On("Get", mock.Anything, "my-dash", mock.Anything, mock.Anything).Return(existing, nil)
		mc.On("Update", mock.Anything, mock.Anything, mock.Anything, mock.Anything).Return(successObj, nil)

		parsed := newParsedResource(mc, withDryRun())
		err := parsed.Run(t.Context())

		require.NoError(t, err)
		require.Equal(t, provisioning.ResourceActionUpdate, parsed.Action)
		mc.AssertNumberOfCalls(t, "Create", 1)
		mc.AssertNumberOfCalls(t, "Update", 1)
	})

	t.Run("create AlreadyExists then existing fetch fails returns error without update", func(t *testing.T) {
		mc := &MockDynamicResourceInterface{}
		mc.On("Create", mock.Anything, mock.Anything, mock.Anything, mock.Anything).Return(nil, alreadyExistsErr)
		// The fall-through fetch fails with a non-NotFound error, which must surface
		// instead of masquerading as a resourceVersion error on a blind update.
		mc.On("Get", mock.Anything, "my-dash", mock.Anything, mock.Anything).Return(nil, internalErr)

		parsed := newParsedResource(mc, withDryRun())
		err := parsed.Run(t.Context())

		require.ErrorContains(t, err, "get existing resource to carry resourceVersion into update")
		mc.AssertNotCalled(t, "Update")
	})

	// --- Update path (no DryRun, fetches existing) ---

	t.Run("update succeeds when existing resource found", func(t *testing.T) {
		existing := managedGrafanaObj("my-dash", "default", nil)
		mc := &MockDynamicResourceInterface{}
		mc.On("Get", mock.Anything, "my-dash", mock.Anything, mock.Anything).Return(existing, nil)
		mc.On("Update", mock.Anything, mock.Anything, mock.Anything, mock.Anything).Return(successObj, nil)

		parsed := newParsedResource(mc)
		err := parsed.Run(t.Context())

		require.NoError(t, err)
		require.Equal(t, provisioning.ResourceActionUpdate, parsed.Action)
		mc.AssertNotCalled(t, "Create")
	})

	t.Run("update carries the existing resourceVersion", func(t *testing.T) {
		existing := managedGrafanaObj("my-dash", "default", nil)
		existing.SetResourceVersion("42")
		mc := &MockDynamicResourceInterface{}
		mc.On("Get", mock.Anything, "my-dash", mock.Anything, mock.Anything).Return(existing, nil)
		mc.On("Update", mock.Anything, mock.MatchedBy(func(obj *unstructured.Unstructured) bool {
			return obj.GetResourceVersion() == "42"
		}), mock.Anything, mock.Anything).Return(successObj, nil)

		parsed := newParsedResource(mc)
		err := parsed.Run(t.Context())

		require.NoError(t, err)
		require.Equal(t, provisioning.ResourceActionUpdate, parsed.Action)
		mc.AssertNumberOfCalls(t, "Update", 1)
	})

	t.Run("update validation error returns immediately without create fallback", func(t *testing.T) {
		existing := managedGrafanaObj("my-dash", "default", nil)
		mc := &MockDynamicResourceInterface{}
		mc.On("Get", mock.Anything, "my-dash", mock.Anything, mock.Anything).Return(existing, nil)
		mc.On("Update", mock.Anything, mock.Anything, mock.Anything, mock.Anything).Return(nil, badRequestErr)

		parsed := newParsedResource(mc)
		err := parsed.Run(t.Context())

		require.True(t, apierrors.IsBadRequest(err))
		mc.AssertNotCalled(t, "Create")
	})

	t.Run("update NotFound falls through to create", func(t *testing.T) {
		mc := &MockDynamicResourceInterface{}
		mc.On("Get", mock.Anything, "my-dash", mock.Anything, mock.Anything).Return(nil, notFoundErr)
		mc.On("Update", mock.Anything, mock.Anything, mock.Anything, mock.Anything).Return(nil, notFoundErr)
		mc.On("Create", mock.Anything, mock.Anything, mock.Anything, mock.Anything).Return(successObj, nil)

		parsed := newParsedResource(mc)
		err := parsed.Run(t.Context())

		require.NoError(t, err)
		require.Equal(t, provisioning.ResourceActionCreate, parsed.Action)
		mc.AssertNumberOfCalls(t, "Update", 1)
		mc.AssertNumberOfCalls(t, "Create", 1)
	})

	t.Run("update NotFound clears carried resourceVersion before create fallback", func(t *testing.T) {
		existing := managedGrafanaObj("my-dash", "default", nil)
		existing.SetResourceVersion("42")
		mc := &MockDynamicResourceInterface{}
		mc.On("Get", mock.Anything, "my-dash", mock.Anything, mock.Anything).Return(existing, nil)
		mc.On("Update", mock.Anything, mock.Anything, mock.Anything, mock.Anything).Return(nil, notFoundErr)
		mc.On("Create", mock.Anything, mock.MatchedBy(func(obj *unstructured.Unstructured) bool {
			return obj.GetResourceVersion() == ""
		}), mock.Anything, mock.Anything).Return(successObj, nil)

		parsed := newParsedResource(mc)
		err := parsed.Run(t.Context())

		require.NoError(t, err)
		require.Equal(t, provisioning.ResourceActionCreate, parsed.Action)
		mc.AssertNumberOfCalls(t, "Create", 1)
	})

	t.Run("update NotFound then create also fails returns create error", func(t *testing.T) {
		mc := &MockDynamicResourceInterface{}
		mc.On("Get", mock.Anything, "my-dash", mock.Anything, mock.Anything).Return(nil, notFoundErr)
		mc.On("Update", mock.Anything, mock.Anything, mock.Anything, mock.Anything).Return(nil, notFoundErr)
		mc.On("Create", mock.Anything, mock.Anything, mock.Anything, mock.Anything).Return(nil, forbiddenErr)

		parsed := newParsedResource(mc)
		err := parsed.Run(t.Context())

		require.True(t, apierrors.IsForbidden(err))
	})

	// --- Delete path ---

	t.Run("delete succeeds", func(t *testing.T) {
		existing := managedGrafanaObj("my-dash", "default", nil)
		mc := &MockDynamicResourceInterface{}
		mc.On("Delete", mock.Anything, "my-dash", mock.Anything, mock.Anything).Return(nil)

		parsed := newParsedResource(mc, withAction(provisioning.ResourceActionDelete), withDryRun(), withExisting(existing))
		err := parsed.Run(t.Context())

		require.NoError(t, err)
		require.NotNil(t, parsed.Upsert)
	})

	t.Run("delete without dry run fetches existing first", func(t *testing.T) {
		existing := managedGrafanaObj("my-dash", "default", nil)
		mc := &MockDynamicResourceInterface{}
		mc.On("Get", mock.Anything, "my-dash", mock.Anything, mock.Anything).Return(existing, nil)
		mc.On("Delete", mock.Anything, "my-dash", mock.Anything, mock.Anything).Return(nil)

		parsed := newParsedResource(mc, withAction(provisioning.ResourceActionDelete))
		err := parsed.Run(t.Context())

		require.NoError(t, err)
		mc.AssertNumberOfCalls(t, "Get", 1)
	})

	t.Run("delete resource not found returns nil", func(t *testing.T) {
		mc := &MockDynamicResourceInterface{}
		mc.On("Get", mock.Anything, "my-dash", mock.Anything, mock.Anything).Return(nil, notFoundErr)

		parsed := newParsedResource(mc, withAction(provisioning.ResourceActionDelete))
		err := parsed.Run(t.Context())

		require.NoError(t, err)
		mc.AssertNotCalled(t, "Delete")
	})

	t.Run("delete already deleted returns nil", func(t *testing.T) {
		existing := managedGrafanaObj("my-dash", "default", nil)
		mc := &MockDynamicResourceInterface{}
		mc.On("Delete", mock.Anything, "my-dash", mock.Anything, mock.Anything).Return(notFoundErr)

		parsed := newParsedResource(mc, withAction(provisioning.ResourceActionDelete), withDryRun(), withExisting(existing))
		err := parsed.Run(t.Context())

		require.NoError(t, err)
	})

	t.Run("delete other error returns error", func(t *testing.T) {
		existing := managedGrafanaObj("my-dash", "default", nil)
		mc := &MockDynamicResourceInterface{}
		mc.On("Delete", mock.Anything, "my-dash", mock.Anything, mock.Anything).Return(internalErr)

		parsed := newParsedResource(mc, withAction(provisioning.ResourceActionDelete), withDryRun(), withExisting(existing))
		err := parsed.Run(t.Context())

		require.True(t, apierrors.IsInternalError(err))
	})

	// --- Ownership checks ---

	t.Run("ownership conflict on upsert returns error", func(t *testing.T) {
		otherOwner := managedGrafanaObj("my-dash", "default", nil)
		otherMeta, _ := utils.MetaAccessor(otherOwner)
		otherMeta.SetManagerProperties(utils.ManagerProperties{
			Kind:     utils.ManagerKindRepo,
			Identity: "other-repo",
		})

		mc := &MockDynamicResourceInterface{}
		mc.On("Get", mock.Anything, "my-dash", mock.Anything, mock.Anything).Return(otherOwner, nil)

		parsed := newParsedResource(mc)
		err := parsed.Run(t.Context())

		require.Error(t, err)
		mc.AssertNotCalled(t, "Create")
		mc.AssertNotCalled(t, "Update")
	})
}

func TestExistingFolderCanonicalRoot(t *testing.T) {
	parsed := &ParsedResource{Existing: &unstructured.Unstructured{Object: map[string]interface{}{"metadata": map[string]interface{}{"annotations": map[string]interface{}{"grafana.app/folder": "general"}}}}}
	require.Empty(t, parsed.ExistingFolder(), "root must not become an orphan-folder cleanup target")
}

// TestParserAcceptsSecureValuesForIdentityReads pins that the secure-value guard
// is not in Parse: a file that already carries a secret must still parse, or it
// could never be deleted or superseded.
func TestParserAcceptsSecureValuesForIdentityReads(t *testing.T) {
	gvk := schema.GroupVersionKind{Group: "prometheus.datasource.grafana.app", Version: "v0alpha1", Kind: "DataSource"}
	gvr := schema.GroupVersionResource{Group: gvk.Group, Version: gvk.Version, Resource: "datasources"}

	clients := NewMockResourceClients(t)
	clients.On("ForKind", mock.Anything, gvk).Return(nil, gvr, nil).Maybe()
	clients.On("SupportedResources").Return(SupportedProvisioningResources).Maybe()

	p := &parser{
		repo: provisioning.ResourceRepositoryInfo{
			Type:      provisioning.GitHubRepositoryType,
			Namespace: "xxx",
			Name:      "repo",
		},
		clients: clients,
		config: &provisioning.Repository{
			ObjectMeta: metav1.ObjectMeta{Namespace: "xxx", Name: "repo"},
			Spec:       provisioning.RepositorySpec{Type: provisioning.GitHubRepositoryType},
		},
	}

	parsed, err := p.Parse(t.Context(), &repository.FileInfo{
		Path: "datasource.yaml",
		Data: []byte(`apiVersion: ` + gvk.GroupVersion().String() + `
kind: DataSource
metadata:
  name: my-ds
secure:
  basicAuthPassword:
    create: super-secret
`),
	})
	require.NoError(t, err)
	require.Equal(t, "my-ds", parsed.Obj.GetName())
}

func TestParser_ForeignNamespace(t *testing.T) {
	const file = `{"apiVersion":"dashboard.grafana.app/v0alpha1","kind":"Dashboard","metadata":{"name":"dash","namespace":"org-2"},"spec":{"title":"Test dashboard"}}`

	t.Run("a connected repository may not write outside its own namespace", func(t *testing.T) {
		p := &parser{repo: provisioning.ResourceRepositoryInfo{Namespace: "default", Name: "repo"}}

		parsed, err := p.Parse(t.Context(), &repository.FileInfo{Path: "dash.json", Data: []byte(file)})

		require.Nil(t, parsed)
		require.NotErrorIs(t, err, ErrForeignNamespace)
		require.ErrorContains(t, err, "the file namespace does not match target namespace")
	})

	t.Run("the bootstrap repository leaves the file to the org it names", func(t *testing.T) {
		p := &parser{
			fileProvisioned: true,
			repo:            provisioning.ResourceRepositoryInfo{Namespace: "default", Name: "bootstrap"},
		}

		parsed, err := p.Parse(t.Context(), &repository.FileInfo{Path: "dash.json", Data: []byte(file)})

		require.Nil(t, parsed)
		require.ErrorIs(t, err, ErrForeignNamespace)
		require.ErrorContains(t, err, "org-2")
	})

	t.Run("the bootstrap repository still owns a file that names its own namespace", func(t *testing.T) {
		clients := NewMockResourceClients(t)
		clients.On("SupportedResources").Return(SupportedProvisioningResources).Maybe()
		clients.On("ForKind", mock.Anything, mock.Anything).Return(nil, schema.GroupVersionResource{
			Group: "dashboard.grafana.app", Version: "v0alpha1", Resource: "dashboards",
		}, nil)
		p := &parser{
			fileProvisioned: true,
			repo:            provisioning.ResourceRepositoryInfo{Namespace: "org-2", Name: "bootstrap"},
			clients:         clients,
			config: &provisioning.Repository{
				ObjectMeta: metav1.ObjectMeta{Namespace: "org-2", Name: "bootstrap"},
				Spec: provisioning.RepositorySpec{
					Type: provisioning.LocalRepositoryType,
					Sync: provisioning.SyncOptions{Target: provisioning.SyncTargetTypeFolderless},
				},
			},
		}

		parsed, err := p.Parse(t.Context(), &repository.FileInfo{Path: "dash.json", Data: []byte(file)})

		require.NoError(t, err)
		require.Equal(t, "org-2", parsed.Obj.GetNamespace())
	})
}

func TestFileProvisioned(t *testing.T) {
	repo := &provisioning.Repository{ObjectMeta: metav1.ObjectMeta{Name: "bootstrap"}}
	require.False(t, fileProvisioned(repo))

	meta, err := utils.MetaAccessor(repo)
	require.NoError(t, err)
	meta.SetManagerProperties(utils.ManagerProperties{Kind: utils.ManagerKindRepo, Identity: "repo"})
	require.False(t, fileProvisioned(repo))

	meta.SetManagerProperties(utils.ManagerProperties{Kind: utils.ManagerKindFileProvisioning, Identity: "bootstrap"})
	require.True(t, fileProvisioned(repo))
}

// Every org's bootstrap repository reads the same directory, so without an owner for the
// files that name no namespace each of them claims all of those files.
func TestParser_UnnamespacedFileBelongsToTheDefaultOrgOnly(t *testing.T) {
	const file = `{"apiVersion":"dashboard.grafana.app/v0alpha1","kind":"Dashboard","metadata":{"name":"dash"},"spec":{"title":"Test dashboard"}}`

	t.Run("another org's bootstrap repository leaves it alone", func(t *testing.T) {
		p := &parser{
			fileProvisioned: true,
			repo:            provisioning.ResourceRepositoryInfo{Namespace: "org-2", Name: "bootstrap"},
		}

		parsed, err := p.Parse(t.Context(), &repository.FileInfo{Path: "dash.json", Data: []byte(file)})

		require.Nil(t, parsed)
		require.ErrorIs(t, err, ErrForeignNamespace)
		require.ErrorContains(t, err, "the default org")
	})

	t.Run("the default org's bootstrap repository provisions it", func(t *testing.T) {
		p := namespacedParser(t, "default", true)
		p.defaultOrg = true

		parsed, err := p.Parse(t.Context(), &repository.FileInfo{Path: "dash.json", Data: []byte(file)})

		require.NoError(t, err)
		require.Equal(t, "default", parsed.Obj.GetNamespace())
	})

	t.Run("a connected repository still adopts it", func(t *testing.T) {
		p := namespacedParser(t, "org-2", false)

		parsed, err := p.Parse(t.Context(), &repository.FileInfo{Path: "dash.json", Data: []byte(file)})

		require.NoError(t, err)
		require.Equal(t, "org-2", parsed.Obj.GetNamespace())
	})
}

// The committed file is the only record of which org owns the resource, so an edit that drops
// the namespace hands it to the default org on the next sync.
func TestParsedResource_ToSaveBytesKeepsTheOwningNamespace(t *testing.T) {
	const file = `{"apiVersion":"dashboard.grafana.app/v0alpha1","kind":"Dashboard","metadata":{"name":"dash","namespace":"org-2"},"spec":{"title":"Test dashboard"}}`

	t.Run("a bootstrap repository outside the default org writes it back", func(t *testing.T) {
		p := namespacedParser(t, "org-2", true)

		parsed, err := p.Parse(t.Context(), &repository.FileInfo{Path: "dash.json", Data: []byte(file)})
		require.NoError(t, err)

		saved, err := parsed.ToSaveBytes()
		require.NoError(t, err)
		assert.Contains(t, string(saved), `"namespace": "org-2"`)
	})

	t.Run("the default org leaves the file as it was", func(t *testing.T) {
		unnamespaced := `{"apiVersion":"dashboard.grafana.app/v0alpha1","kind":"Dashboard","metadata":{"name":"dash"},"spec":{"title":"Test dashboard"}}`
		p := namespacedParser(t, "default", true)
		p.defaultOrg = true

		parsed, err := p.Parse(t.Context(), &repository.FileInfo{Path: "dash.json", Data: []byte(unnamespaced)})
		require.NoError(t, err)

		saved, err := parsed.ToSaveBytes()
		require.NoError(t, err)
		assert.NotContains(t, string(saved), "namespace")
	})

	t.Run("a connected repository does not start writing namespaces", func(t *testing.T) {
		unnamespaced := `{"apiVersion":"dashboard.grafana.app/v0alpha1","kind":"Dashboard","metadata":{"name":"dash"},"spec":{"title":"Test dashboard"}}`
		p := namespacedParser(t, "org-2", false)

		parsed, err := p.Parse(t.Context(), &repository.FileInfo{Path: "dash.json", Data: []byte(unnamespaced)})
		require.NoError(t, err)

		saved, err := parsed.ToSaveBytes()
		require.NoError(t, err)
		assert.NotContains(t, string(saved), "namespace")
	})
}

func namespacedParser(t *testing.T, namespace string, fileProvisioned bool) *parser {
	t.Helper()
	clients := NewMockResourceClients(t)
	clients.On("SupportedResources").Return(SupportedProvisioningResources).Maybe()
	clients.On("ForKind", mock.Anything, mock.Anything).Return(nil, schema.GroupVersionResource{
		Group: "dashboard.grafana.app", Version: "v0alpha1", Resource: "dashboards",
	}, nil).Maybe()
	return &parser{
		fileProvisioned: fileProvisioned,
		repo:            provisioning.ResourceRepositoryInfo{Namespace: namespace, Name: "bootstrap"},
		clients:         clients,
		config: &provisioning.Repository{
			ObjectMeta: metav1.ObjectMeta{Namespace: namespace, Name: "bootstrap"},
			Spec: provisioning.RepositorySpec{
				Type: provisioning.LocalRepositoryType,
				Sync: provisioning.SyncOptions{Target: provisioning.SyncTargetTypeFolderless},
			},
		},
	}
}

func TestParsedResource_ToSaveBytes(t *testing.T) {
	newObj := func(metadata map[string]any) *unstructured.Unstructured {
		return &unstructured.Unstructured{Object: map[string]any{
			"apiVersion": "dashboard.grafana.app/v1",
			"kind":       "Dashboard",
			"metadata":   metadata,
			"spec":       map[string]any{"title": "Test dashboard"},
			"status":     map[string]any{"conversion": map[string]any{"failed": false}},
		}}
	}
	serverMetadata := func() map[string]any {
		return map[string]any{
			"name":              "dash",
			"namespace":         "default",
			"uid":               "abc",
			"resourceVersion":   "12",
			"generation":        int64(3),
			"generateName":      "d",
			"creationTimestamp": "2026-01-01T00:00:00Z",
			"managedFields":     []any{map[string]any{"manager": "grafana"}},
			"labels":            map[string]any{"team": "platform", utils.LabelKeyDeprecatedInternalID: "7"},
			"annotations": map[string]any{
				utils.AnnoKeyManagerKind:     "repo",
				utils.AnnoKeyManagerIdentity: "repo",
				utils.AnnoKeySourcePath:      "dash.json",
				utils.AnnoKeyFolder:          "team-a",
				utils.AnnoKeyCreatedBy:       "user:1",
			},
		}
	}

	t.Run("without user annotations only the name is kept, as before", func(t *testing.T) {
		parsed := &ParsedResource{Info: &repository.FileInfo{Path: "dash.json"}, Obj: newObj(serverMetadata())}

		data, err := parsed.ToSaveBytes()
		require.NoError(t, err)

		want, err := json.MarshalIndent(map[string]any{
			"apiVersion": "dashboard.grafana.app/v1",
			"kind":       "Dashboard",
			"metadata":   map[string]any{"name": "dash"},
			"spec":       map[string]any{"title": "Test dashboard"},
		}, "", "  ")
		require.NoError(t, err)
		require.Equal(t, string(want), string(data), "existing files must stay byte-identical")
	})

	t.Run("a non-string annotation does not drop the others", func(t *testing.T) {
		metadata := serverMetadata()
		annotations := metadata["annotations"].(map[string]any)
		annotations["example.com/owner"] = "team-a"
		annotations["example.com/enabled"] = true
		parsed := &ParsedResource{Info: &repository.FileInfo{Path: "dash.json"}, Obj: newObj(metadata)}

		data, err := parsed.ToSaveBytes()
		require.NoError(t, err)

		var file map[string]any
		require.NoError(t, json.Unmarshal(data, &file))
		require.Equal(t, map[string]any{
			"name":        "dash",
			"annotations": map[string]any{"example.com/owner": "team-a"},
		}, file["metadata"])
	})

	t.Run("keeps user annotations and drops labels and everything else", func(t *testing.T) {
		metadata := serverMetadata()
		annotations := metadata["annotations"].(map[string]any)
		annotations[AnnoKeyUseCrossDashboardVariables] = `{"global":"all","folder":"none"}`
		annotations["example.com/owner"] = "team-a"
		annotations[utils.AnnoKeyKubectlLastAppliedConfig] = `{"secure":{"token":{"create":"old-value"}}}`
		obj := newObj(metadata)
		before := obj.DeepCopy()
		parsed := &ParsedResource{Info: &repository.FileInfo{Path: "dash.json"}, Obj: obj}

		data, err := parsed.ToSaveBytes()
		require.NoError(t, err)

		var file map[string]any
		require.NoError(t, json.Unmarshal(data, &file))
		require.Equal(t, map[string]any{
			"apiVersion": "dashboard.grafana.app/v1",
			"kind":       "Dashboard",
			"metadata": map[string]any{
				"name": "dash",
				"annotations": map[string]any{
					AnnoKeyUseCrossDashboardVariables: `{"global":"all","folder":"none"}`,
					"example.com/owner":               "team-a",
				},
			},
			"spec": map[string]any{"title": "Test dashboard"},
		}, file)
		require.Equal(t, before, obj, "the object is written to Grafana afterwards and must not be modified")
	})

	t.Run("folder manifests retain only the name in metadata", func(t *testing.T) {
		obj := &unstructured.Unstructured{}
		obj.SetGroupVersionKind(FolderKind)
		obj.SetName("team")
		obj.SetAnnotations(map[string]string{"example.com/owner": "team-a"})

		for _, path := range []string{"_folder.json", "team/_folder.json"} {
			parsed := &ParsedResource{Info: &repository.FileInfo{Path: path}, Obj: obj}
			data, err := parsed.ToSaveBytes()
			require.NoError(t, err)
			var file map[string]any
			require.NoError(t, json.Unmarshal(data, &file))
			require.Equal(t, map[string]any{"name": "team"}, file["metadata"], path)
		}
	})
}
