package export

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"testing"

	"github.com/grafana/grafana/pkg/apimachinery/utils"
	mock "github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/dynamic"

	dashv0 "github.com/grafana/grafana/apps/dashboard/pkg/apis/dashboard/v0alpha1"
	dashv1beta1 "github.com/grafana/grafana/apps/dashboard/pkg/apis/dashboard/v1beta1"
	provisioningV0 "github.com/grafana/grafana/apps/provisioning/pkg/apis/provisioning/v0alpha1"
	"github.com/grafana/grafana/apps/provisioning/pkg/repository"
	"github.com/grafana/grafana/pkg/registry/apis/provisioning/jobs"
	"github.com/grafana/grafana/pkg/registry/apis/provisioning/resources"
)

func TestLibraryPanelExportRejectsLossyFallback(t *testing.T) {
	for _, panel := range []map[string]any{
		{"type": "text", "datasource": map[string]any{"uid": "ds", "name": "legacy metadata"}},
		{"type": "text", "maxPerRow": "old", "links": []any{map[string]any{"title": "Docs", "url": 42}}},
	} {
		source := &unstructured.Unstructured{Object: map[string]any{"spec": map[string]any{"title": "Library", "panel": panel}}}
		obj, err := exportPortableLibraryPanel(t.Context(), source)
		require.Error(t, err)
		require.Nil(t, obj, "no unimportable or lossy file should reach the repository writer")
	}
}

func TestLibraryPanelExportResolvesAvailableVersion(t *testing.T) {
	alpha := dashv0.LibraryPanelResourceInfo
	beta := dashv1beta1.LibraryPanelResourceInfo
	for _, group := range []string{alpha.GroupVersionResource().Group, ""} {
		t.Run("group="+group, func(t *testing.T) {
			kind := schema.GroupKind{Group: group, Kind: "LibraryPanel"}
			t.Run("beta available", func(t *testing.T) {
				clients := resources.NewMockResourceClients(t)
				alphaClient, betaClient := &mockDynamicInterface{}, &mockDynamicInterface{}
				clients.EXPECT().ForKind(t.Context(), kind.WithVersion("")).Return(alphaClient, alpha.GroupVersionResource(), nil).Once()
				clients.EXPECT().ForKind(t.Context(), beta.GroupVersionKind()).Return(betaClient, beta.GroupVersionResource(), nil).Once()
				client, gvr, err := clientForExport(t.Context(), clients, kind)
				require.NoError(t, err)
				require.Same(t, betaClient, client)
				require.Equal(t, beta.GroupVersionResource(), gvr)
			})
			t.Run("alpha only", func(t *testing.T) {
				clients := resources.NewMockResourceClients(t)
				alphaClient := &mockDynamicInterface{}
				clients.EXPECT().ForKind(t.Context(), kind.WithVersion("")).Return(alphaClient, alpha.GroupVersionResource(), nil).Once()
				clients.EXPECT().ForKind(t.Context(), beta.GroupVersionKind()).Return(nil, schema.GroupVersionResource{},
					&meta.NoKindMatchError{GroupKind: beta.GroupVersionKind().GroupKind(), SearchedVersions: []string{dashv1beta1.VERSION}}).Once()
				client, gvr, err := clientForExport(t.Context(), clients, kind)
				require.NoError(t, err)
				require.Same(t, alphaClient, client)
				require.Equal(t, alpha.GroupVersionResource(), gvr)
			})
			t.Run("beta version not served", func(t *testing.T) {
				clients := resources.NewMockResourceClients(t)
				alphaClient := &mockDynamicInterface{}
				clients.EXPECT().ForKind(t.Context(), kind.WithVersion("")).Return(alphaClient, alpha.GroupVersionResource(), nil).Once()
				clients.EXPECT().ForKind(t.Context(), beta.GroupVersionKind()).Return(nil, schema.GroupVersionResource{},
					apierrors.NewNotFound(schema.GroupResource{Resource: "apis"}, beta.GroupVersionKind().GroupVersion().String())).Once()
				client, gvr, err := clientForExport(t.Context(), clients, kind)
				require.NoError(t, err)
				require.Same(t, alphaClient, client)
				require.Equal(t, alpha.GroupVersionResource(), gvr)
			})
			t.Run("discovery failure", func(t *testing.T) {
				clients := resources.NewMockResourceClients(t)
				discoveryErr := errors.New("discovery request failed")
				clients.EXPECT().ForKind(t.Context(), kind.WithVersion("")).Return(&mockDynamicInterface{}, alpha.GroupVersionResource(), nil).Once()
				clients.EXPECT().ForKind(t.Context(), beta.GroupVersionKind()).Return(nil, schema.GroupVersionResource{}, discoveryErr).Once()
				_, _, err := clientForExport(t.Context(), clients, kind)
				require.ErrorIs(t, err, discoveryErr)
			})
		})
	}
}

func TestAlphaLibraryPanelExportKeepsSettingsWithoutStatus(t *testing.T) {
	var alpha unstructured.Unstructured
	require.NoError(t, json.Unmarshal([]byte(`{
		"apiVersion":"dashboard.grafana.app/v0alpha1","kind":"LibraryPanel",
		"metadata":{"name":"panel"},
		"spec":{"title":"Panel","type":"text","additionalProperties":{"maxDataPoints":100}},
		"status":{"missing":{"maxDataPoints":200,"aliasColors":{"series":"red"}}}
	}`), &alpha))
	shim := conversionForExport(dashv0.LibraryPanelResourceInfo.GroupVersionResource(), nil)
	require.NotNil(t, shim)
	converted, err := shim(t.Context(), &alpha)
	require.NoError(t, err)
	parsed := resources.ParsedResource{Obj: converted, Info: &repository.FileInfo{Path: "panel.json"}}
	file, err := parsed.ToSaveBytes()
	require.NoError(t, err)
	require.JSONEq(t, `{
		"apiVersion":"dashboard.grafana.app/v0alpha1","kind":"LibraryPanel",
		"metadata":{"name":"panel"},
		"spec":{"title":"Panel","type":"text","additionalProperties":{"maxDataPoints":200,"aliasColors":{"series":"red"}}}
	}`, string(file))
	original, found, err := unstructured.NestedMap(alpha.Object, "spec", "additionalProperties")
	require.NoError(t, err)
	require.True(t, found)
	require.Equal(t, map[string]any{"maxDataPoints": int64(100)}, original, "the source object must not change")

	require.NoError(t, unstructured.SetNestedMap(alpha.Object, map[string]any{}, "status", "missing"))
	cleared, err := shim(t.Context(), &alpha)
	require.NoError(t, err)
	settings, found, err := unstructured.NestedMap(cleared.Object, "spec", "additionalProperties")
	require.NoError(t, err)
	require.True(t, found)
	require.Empty(t, settings, "an explicit status clear must not export stale settings")

	require.NoError(t, unstructured.SetNestedField(alpha.Object, nil, "status", "missing"))
	unchanged, err := shim(t.Context(), &alpha)
	require.NoError(t, err)
	require.Same(t, &alpha, unchanged)
}

func TestLibraryPanelExportOldAlphaContract(t *testing.T) {
	alpha, beta := dashv0.LibraryPanelResourceInfo, dashv1beta1.LibraryPanelResourceInfo
	var legacy unstructured.Unstructured
	require.NoError(t, json.Unmarshal([]byte(`{
		"apiVersion":"dashboard.grafana.app/v0alpha1","kind":"LibraryPanel",
		"metadata":{"name":"legacy-panel"},
		"spec":{"title":"Panel","type":"text"},
		"status":{"missing":{"maxDataPoints":200}}
	}`), &legacy))
	plain := legacy.DeepCopy()
	plain.SetName("plain-panel")
	require.NoError(t, unstructured.SetNestedMap(plain.Object, map[string]any{}, "status", "missing"))
	dash := createDashboardObject("other-dashboard")

	// This is the old server's typed contract for the fields in the fixture.
	// In particular, its Strict decoder does not accept spec.additionalProperties.
	validateOldAlpha := func(data []byte) error {
		var old struct {
			APIVersion string            `json:"apiVersion"`
			Kind       string            `json:"kind"`
			Metadata   map[string]string `json:"metadata"`
			Spec       struct {
				Title string `json:"title"`
				Type  string `json:"type"`
			} `json:"spec"`
		}
		decoder := json.NewDecoder(bytes.NewReader(data))
		decoder.DisallowUnknownFields()
		return decoder.Decode(&old)
	}
	require.ErrorContains(t, validateOldAlpha([]byte(`{"spec":{"title":"Panel","type":"text","additionalProperties":{"maxDataPoints":200}}}`)), `unknown field "additionalProperties"`)

	for _, selective := range []bool{false, true} {
		t.Run(fmt.Sprintf("selective=%v", selective), func(t *testing.T) {
			clients := resources.NewMockResourceClients(t)
			var alphaClient dynamic.ResourceInterface = &mockDynamicInterface{items: []unstructured.Unstructured{legacy, *plain}}
			if selective {
				alphaClient = &mockGetByName{items: map[string]*unstructured.Unstructured{legacy.GetName(): &legacy, plain.GetName(): plain}}
			}
			clients.EXPECT().ForKind(t.Context(), alpha.GroupVersionKind().GroupKind().WithVersion("")).Return(
				alphaClient, alpha.GroupVersionResource(), nil).Once()
			clients.EXPECT().ForKind(t.Context(), beta.GroupVersionKind()).Return(nil, schema.GroupVersionResource{},
				&meta.NoKindMatchError{GroupKind: beta.GroupVersionKind().GroupKind(), SearchedVersions: []string{dashv1beta1.VERSION}}).Once()
			clients.EXPECT().ForKind(t.Context(), dashboardGVK()).Return(&mockDynamicInterface{items: []unstructured.Unstructured{dash}}, resources.DashboardResource, nil).Once()

			repo := resources.NewMockRepositoryResources(t)
			files := map[string][]byte{}
			repo.On("WriteResourceFileFromObject", mock.Anything, mock.Anything, resources.WriteOptions{}).
				Run(func(args mock.Arguments) {
					obj := args.Get(1).(*unstructured.Unstructured)
					parsed := resources.ParsedResource{Obj: obj, Info: &repository.FileInfo{Path: obj.GetName() + ".json"}}
					data, err := parsed.ToSaveBytes()
					require.NoError(t, err)
					files[obj.GetName()] = data
				}).Return("exported.json", 0, nil)

			progress := jobs.NewMockJobProgressRecorder(t)
			progress.On("SetMessage", mock.Anything, mock.Anything).Return()
			results := map[string]jobs.JobResourceResult{}
			progress.On("Record", mock.Anything, mock.Anything).Run(func(args mock.Arguments) {
				r := args.Get(1).(jobs.JobResourceResult)
				results[r.Name()] = r
			}).Return()
			progress.On("TooManyErrors").Return(nil).Maybe()

			if selective {
				options := provisioningV0.ExportJobOptions{Resources: []provisioningV0.ResourceRef{
					{Name: legacy.GetName(), Kind: legacy.GetKind(), Group: alpha.GroupVersionKind().Group},
					{Name: plain.GetName(), Kind: plain.GetKind(), Group: alpha.GroupVersionKind().Group},
					{Name: dash.GetName(), Kind: dash.GetKind(), Group: resources.DashboardResource.Group},
				}}
				require.NoError(t, ExportSpecificResources(t.Context(), options, emptyFolderClient(), clients, repo, progress, false))
			} else {
				clients.EXPECT().SupportedResources().Return([]resources.SupportedResource{
					{GroupKind: alpha.GroupVersionKind().GroupKind()},
					{GroupKind: dashboardGVK().GroupKind()},
				}).Once()
				require.NoError(t, ExportResources(t.Context(), provisioningV0.ExportJobOptions{}, clients, repo, progress, false))
			}

			require.Contains(t, files, plain.GetName())
			require.Contains(t, files, dash.GetName(), "the incompatible panel must not block other resource kinds")
			for name, data := range files {
				if name != dash.GetName() {
					require.NoError(t, validateOldAlpha(data), "file %q must re-import under the old strict contract", name)
				}
			}
			require.NotContains(t, files, legacy.GetName(), "do not silently lose status-only settings")
			skipped := results[legacy.GetName()]
			require.Equal(t, repository.FileActionIgnored, skipped.Action())
			require.ErrorContains(t, skipped.Warning(), "spec.additionalProperties")
		})
	}
}

// Helper function to create dashboard objects
func createDashboardObject(name string) unstructured.Unstructured {
	return unstructured.Unstructured{
		Object: map[string]interface{}{
			"apiVersion": resources.DashboardResource.GroupVersion().String(),
			"kind":       "Dashboard",
			"metadata": map[string]interface{}{
				"name": name,
			},
		},
	}
}

// Helper function to create v2 dashboard objects
func createV2DashboardObject(name, version string) unstructured.Unstructured {
	return unstructured.Unstructured{
		Object: map[string]interface{}{
			"apiVersion": fmt.Sprintf("dashboard.grafana.app/%s", version),
			"kind":       "Dashboard",
			"metadata": map[string]interface{}{
				"name": name,
			},
			"spec": map[string]interface{}{
				"version": 2,
				"title":   "V2 Dashboard",
			},
		},
	}
}

// Helper function to run export test
func runExportTest(t *testing.T, mockItems []unstructured.Unstructured, setupProgress func(*jobs.MockJobProgressRecorder), setupResources func(*resources.MockRepositoryResources, *resources.MockResourceClients, *mockDynamicInterface, schema.GroupVersionKind)) error {
	mockClient := &mockDynamicInterface{
		items: mockItems,
	}

	resourceClients := resources.NewMockResourceClients(t)
	resourceClients.EXPECT().SupportedResources().Return(resources.SupportedProvisioningResources).Maybe()
	mockProgress := jobs.NewMockJobProgressRecorder(t)
	setupProgress(mockProgress)

	repoResources := resources.NewMockRepositoryResources(t)
	setupResources(repoResources, resourceClients, mockClient, schema.GroupVersionKind{
		Group:   resources.DashboardResource.Group,
		Version: resources.DashboardResource.Version,
		Kind:    "DashboardList",
	})

	options := provisioningV0.ExportJobOptions{
		Path:   "grafana",
		Branch: "feature/branch",
	}

	err := ExportResources(t.Context(), options, resourceClients, repoResources, mockProgress, false)

	mockProgress.AssertExpectations(t)
	repoResources.AssertExpectations(t)
	resourceClients.AssertExpectations(t)

	return err
}

func TestExportResources_Dashboards_Success(t *testing.T) {
	mockItems := []unstructured.Unstructured{
		createDashboardObject("dashboard-1"),
		createDashboardObject("dashboard-2"),
	}

	setupProgress := func(progress *jobs.MockJobProgressRecorder) {
		progress.On("SetMessage", mock.Anything, "start resource export").Return()
		progress.On("SetMessage", mock.Anything, "export dashboards").Return()
		progress.On("Record", mock.Anything, mock.MatchedBy(func(result jobs.JobResourceResult) bool {
			return result.Name() == "dashboard-1" && result.Action() == repository.FileActionCreated
		})).Return()
		progress.On("Record", mock.Anything, mock.MatchedBy(func(result jobs.JobResourceResult) bool {
			return result.Name() == "dashboard-2" && result.Action() == repository.FileActionCreated
		})).Return()
		progress.On("TooManyErrors").Return(nil)
		progress.On("TooManyErrors").Return(nil)
	}

	setupResources := func(repoResources *resources.MockRepositoryResources, resourceClients *resources.MockResourceClients, mockClient *mockDynamicInterface, gvk schema.GroupVersionKind) {
		resourceClients.On("ForKind", mock.Anything, mock.Anything).Return(mockClient, resources.DashboardResource, nil)
		options := resources.WriteOptions{
			Path: "grafana",
			Ref:  "feature/branch",
		}

		repoResources.On("WriteResourceFileFromObject", mock.Anything, mock.MatchedBy(func(obj *unstructured.Unstructured) bool {
			return obj.GetName() == "dashboard-1"
		}), options).Return("dashboard-1.json", 0, nil)

		repoResources.On("WriteResourceFileFromObject", mock.Anything, mock.MatchedBy(func(obj *unstructured.Unstructured) bool {
			return obj.GetName() == "dashboard-2"
		}), options).Return("dashboard-2.json", 0, nil)
	}

	err := runExportTest(t, mockItems, setupProgress, setupResources)
	require.NoError(t, err)
}

func TestExportResources_Dashboards_ClientError(t *testing.T) {
	setupProgress := func(progress *jobs.MockJobProgressRecorder) {
		progress.On("SetMessage", mock.Anything, "start resource export").Return()
	}

	setupResources := func(repoResources *resources.MockRepositoryResources, resourceClients *resources.MockResourceClients, mockClient *mockDynamicInterface, gvk schema.GroupVersionKind) {
		// ForKind fails before the plural resource is known, so the error refers to the kind.
		resourceClients.On("ForKind", mock.Anything, mock.Anything).Return(mockClient, resources.DashboardResource, fmt.Errorf("didn't work"))
	}

	err := runExportTest(t, nil, setupProgress, setupResources)
	require.EqualError(t, err, "get client for Dashboard: didn't work")
}

func TestExportResources_Dashboards_WithErrors(t *testing.T) {
	mockItems := []unstructured.Unstructured{
		createDashboardObject("dashboard-1"),
		createDashboardObject("dashboard-2"),
	}

	setupProgress := func(progress *jobs.MockJobProgressRecorder) {
		progress.On("SetMessage", mock.Anything, "start resource export").Return()
		progress.On("SetMessage", mock.Anything, "export dashboards").Return()
		progress.On("Record", mock.Anything, mock.MatchedBy(func(result jobs.JobResourceResult) bool {
			return result.Name() == "dashboard-1" && result.Action() == repository.FileActionCreated && result.Error() != nil && result.Error().Error() == "writing resource file for dashboard-1: failed to export dashboard"
		})).Return()
		progress.On("Record", mock.Anything, mock.MatchedBy(func(result jobs.JobResourceResult) bool {
			return result.Name() == "dashboard-2" && result.Action() == repository.FileActionCreated
		})).Return()
		progress.On("TooManyErrors").Return(nil)
		progress.On("TooManyErrors").Return(nil)
	}

	setupResources := func(repoResources *resources.MockRepositoryResources, resourceClients *resources.MockResourceClients, mockClient *mockDynamicInterface, gvk schema.GroupVersionKind) {
		resourceClients.On("ForKind", mock.Anything, mock.Anything).Return(mockClient, resources.DashboardResource, nil)
		options := resources.WriteOptions{
			Path: "grafana",
			Ref:  "feature/branch",
		}

		repoResources.On("WriteResourceFileFromObject", mock.Anything, mock.MatchedBy(func(obj *unstructured.Unstructured) bool {
			return obj.GetName() == "dashboard-1"
		}), options).Return("", 0, fmt.Errorf("failed to export dashboard"))

		repoResources.On("WriteResourceFileFromObject", mock.Anything, mock.MatchedBy(func(obj *unstructured.Unstructured) bool {
			return obj.GetName() == "dashboard-2"
		}), options).Return("dashboard-2.json", 0, nil)
	}

	err := runExportTest(t, mockItems, setupProgress, setupResources)
	require.NoError(t, err)
}

func TestExportResources_Dashboards_TooManyErrors(t *testing.T) {
	mockItems := []unstructured.Unstructured{
		createDashboardObject("dashboard-1"),
	}

	setupProgress := func(progress *jobs.MockJobProgressRecorder) {
		progress.On("SetMessage", mock.Anything, "start resource export").Return()
		progress.On("SetMessage", mock.Anything, "export dashboards").Return()
		progress.On("Record", mock.Anything, mock.MatchedBy(func(result jobs.JobResourceResult) bool {
			return result.Name() == "dashboard-1" && result.Action() == repository.FileActionCreated && result.Error() != nil && result.Error().Error() == "writing resource file for dashboard-1: failed to export dashboard"
		})).Return()
		progress.On("TooManyErrors").Return(fmt.Errorf("too many errors encountered"))
	}

	setupResources := func(repoResources *resources.MockRepositoryResources, resourceClients *resources.MockResourceClients, mockClient *mockDynamicInterface, gvk schema.GroupVersionKind) {
		resourceClients.On("ForKind", mock.Anything, mock.Anything).Return(mockClient, resources.DashboardResource, nil)
		options := resources.WriteOptions{
			Path: "grafana",
			Ref:  "feature/branch",
		}

		repoResources.On("WriteResourceFileFromObject", mock.Anything, mock.MatchedBy(func(obj *unstructured.Unstructured) bool {
			return obj.GetName() == "dashboard-1"
		}), options).Return("", 0, fmt.Errorf("failed to export dashboard"))
	}

	err := runExportTest(t, mockItems, setupProgress, setupResources)
	require.EqualError(t, err, "export dashboards: too many errors encountered")
}

func TestExportResources_Dashboards_IgnoresExisting(t *testing.T) {
	mockItems := []unstructured.Unstructured{
		createDashboardObject("existing-dashboard"),
	}

	setupProgress := func(progress *jobs.MockJobProgressRecorder) {
		progress.On("SetMessage", mock.Anything, "start resource export").Return()
		progress.On("SetMessage", mock.Anything, "export dashboards").Return()
		progress.On("Record", mock.Anything, mock.MatchedBy(func(result jobs.JobResourceResult) bool {
			return result.Name() == "existing-dashboard" && result.Action() == repository.FileActionIgnored && result.Reason() == provisioningV0.ReasonAlreadyInRepository
		})).Return()
		progress.On("TooManyErrors").Return(nil)
	}

	setupResources := func(repoResources *resources.MockRepositoryResources, resourceClients *resources.MockResourceClients, mockClient *mockDynamicInterface, gvk schema.GroupVersionKind) {
		resourceClients.On("ForKind", mock.Anything, mock.Anything).Return(mockClient, resources.DashboardResource, nil)
		options := resources.WriteOptions{
			Path: "grafana",
			Ref:  "feature/branch",
		}

		repoResources.On("WriteResourceFileFromObject", mock.Anything, mock.MatchedBy(func(obj *unstructured.Unstructured) bool {
			return obj.GetName() == "existing-dashboard"
		}), options).Return("", 0, resources.ErrAlreadyInRepository)
	}

	err := runExportTest(t, mockItems, setupProgress, setupResources)
	require.NoError(t, err)
}

// TestExportResources_Dashboards_V0StoredVersionExportsAsV1 asserts that a
// dashboard whose stored version is v0 is re-fetched at v1 and exported with the
// v1 apiVersion, rather than being relabeled back to v0alpha1. The export lists
// dashboards at the preferred version (here v2), which lossily converts a classic
// dashboard, so the shim must re-Get the un-converted form. A file labeled
// v0alpha1 is rejected by the frontend dashboard loader (and the provisioning
// preview path) and fails to load once synced back in, so v0 is exported as v1.
func TestExportResources_Dashboards_V0StoredVersionExportsAsV1(t *testing.T) {
	// Listed at the preferred version with a v0 stored version + failed conversion.
	mockItems := []unstructured.Unstructured{
		{
			Object: map[string]interface{}{
				"apiVersion": resources.DashboardResourceV2.GroupVersion().String(),
				"kind":       "Dashboard",
				"metadata": map[string]interface{}{
					"name": "existing-dashboard",
				},
				"status": map[string]interface{}{
					"conversion": map[string]interface{}{
						"failed":        true,
						"storedVersion": "v0alpha1",
					},
				},
			},
		},
	}

	// The un-converted object the v1 client returns for the re-fetch.
	v1Dashboard := unstructured.Unstructured{
		Object: map[string]interface{}{
			"apiVersion": resources.DashboardResource.GroupVersion().String(),
			"kind":       "Dashboard",
			"metadata": map[string]interface{}{
				"name": "existing-dashboard",
			},
			"spec": map[string]interface{}{
				"title": "classic dashboard",
			},
		},
	}

	setupProgress := func(progress *jobs.MockJobProgressRecorder) {
		progress.On("SetMessage", mock.Anything, "start resource export").Return()
		progress.On("SetMessage", mock.Anything, "export dashboards").Return()
		progress.On("Record", mock.Anything, mock.MatchedBy(func(result jobs.JobResourceResult) bool {
			return result.Name() == "existing-dashboard" && result.Action() == repository.FileActionCreated
		})).Return()
		progress.On("TooManyErrors").Return(nil)
	}

	setupResources := func(repoResources *resources.MockRepositoryResources, resourceClients *resources.MockResourceClients, mockClient *mockDynamicInterface, gvk schema.GroupVersionKind) {
		resourceClients.On("ForKind", mock.Anything, mock.Anything).Return(mockClient, resources.DashboardResource, nil)

		// v0 must be re-fetched through the v1 client, not v0alpha1.
		v1GVR := schema.GroupVersionResource{
			Group:    resources.DashboardResource.Group,
			Version:  resources.DashboardResource.Version,
			Resource: resources.DashboardResource.Resource,
		}
		versionClient := &mockDynamicInterface{items: []unstructured.Unstructured{v1Dashboard}}
		resourceClients.On("ForResource", mock.Anything, v1GVR).Return(versionClient, gvk, nil)

		options := resources.WriteOptions{
			Path: "grafana",
			Ref:  "feature/branch",
		}
		repoResources.On("WriteResourceFileFromObject", mock.Anything, mock.MatchedBy(func(obj *unstructured.Unstructured) bool {
			// The exported object must carry the v1 apiVersion, not v0alpha1.
			return obj.GetName() == "existing-dashboard" &&
				obj.GetAPIVersion() == resources.DashboardResource.GroupVersion().String()
		}), options).Return("existing-dashboard.json", 0, nil)
	}

	err := runExportTest(t, mockItems, setupProgress, setupResources)
	require.NoError(t, err)
}

func TestExportResources_Dashboards_FailedConversionNoStoredVersion(t *testing.T) {
	mockItems := []unstructured.Unstructured{
		{
			Object: map[string]interface{}{
				"apiVersion": resources.DashboardResource.GroupVersion().String(),
				"kind":       "Dashboard",
				"metadata": map[string]interface{}{
					"name": "dashboard-no-stored-version",
				},
				"status": map[string]interface{}{
					"conversion": map[string]interface{}{
						"failed": true,
						// No storedVersion field
					},
				},
			},
		},
	}

	setupProgress := func(progress *jobs.MockJobProgressRecorder) {
		progress.On("SetMessage", mock.Anything, "start resource export").Return()
		progress.On("SetMessage", mock.Anything, "export dashboards").Return()
		progress.On("Record", mock.Anything, mock.MatchedBy(func(result jobs.JobResourceResult) bool {
			return result.Name() == "dashboard-no-stored-version" &&
				result.Action() == repository.FileActionCreated &&
				result.Error() != nil
		})).Return()
		progress.On("TooManyErrors").Return(nil)
	}

	setupResources := func(repoResources *resources.MockRepositoryResources, resourceClients *resources.MockResourceClients, mockClient *mockDynamicInterface, gvk schema.GroupVersionKind) {
		resourceClients.On("ForKind", mock.Anything, mock.Anything).Return(mockClient, resources.DashboardResource, nil)
		// The value is not saved
	}

	err := runExportTest(t, mockItems, setupProgress, setupResources)
	require.NoError(t, err)
}

func TestExportResources_Dashboards_Versions(t *testing.T) {
	tests := []struct {
		name            string
		storedVersion   string
		dashboardName   string
		expectSuccess   bool
		clientError     error
		expectedError   string
		createDashboard func(name, version string) unstructured.Unstructured
	}{
		{
			name:          "v1beta1 success",
			storedVersion: "v1beta1",
			dashboardName: "v1-dashboard",
			expectSuccess: true,
			createDashboard: func(name, version string) unstructured.Unstructured {
				dashboard := createDashboardObject(name)
				dashboard.SetAPIVersion(fmt.Sprintf("%s/%s", resources.DashboardResource.Group, version))
				dashboard.Object["status"] = map[string]interface{}{
					"conversion": map[string]interface{}{
						"failed":        true,
						"storedVersion": version,
					},
				}
				return dashboard
			},
		},
		{
			name:          "v2alpha1 success",
			storedVersion: "v2alpha1",
			dashboardName: "v2alpha-dashboard",
			expectSuccess: true,
			createDashboard: func(name, version string) unstructured.Unstructured {
				return createV2DashboardObject(name, version)
			},
		},
		{
			name:          "v2alpha1 client error",
			storedVersion: "v2alpha1",
			dashboardName: "v2alpha-dashboard-error",
			expectSuccess: false,
			clientError:   fmt.Errorf("v2 client error"),
			expectedError: "writing resource file for v2alpha-dashboard-error: get client for version v2alpha1: v2 client error",
			createDashboard: func(name, version string) unstructured.Unstructured {
				return createV2DashboardObject(name, version)
			},
		},
		{
			name:          "v2beta1 success",
			storedVersion: "v2beta1",
			dashboardName: "v2beta-dashboard",
			expectSuccess: true,
			createDashboard: func(name, version string) unstructured.Unstructured {
				return createV2DashboardObject(name, version)
			},
		},
		{
			name:          "v2beta1 client error",
			storedVersion: "v2beta1",
			dashboardName: "v2beta-dashboard-error",
			expectSuccess: false,
			clientError:   fmt.Errorf("v2 client error"),
			expectedError: "writing resource file for v2beta-dashboard-error: get client for version v2beta1: v2 client error",
			createDashboard: func(name, version string) unstructured.Unstructured {
				return createV2DashboardObject(name, version)
			},
		},
		{
			name:          "v2gamma1 success",
			storedVersion: "v2gamma1",
			dashboardName: "v2gamma-dashboard",
			expectSuccess: true,
			createDashboard: func(name, version string) unstructured.Unstructured {
				return createV2DashboardObject(name, version)
			},
		},
		{
			name:          "v2 success",
			storedVersion: "v2",
			dashboardName: "v2-dashboard",
			expectSuccess: true,
			createDashboard: func(name, version string) unstructured.Unstructured {
				return createV2DashboardObject(name, version)
			},
		},
		{
			name:          "v3alpha1 success",
			storedVersion: "v3alpha1",
			dashboardName: "v3-dashboard",
			expectSuccess: true,
			createDashboard: func(name, version string) unstructured.Unstructured {
				return unstructured.Unstructured{
					Object: map[string]interface{}{
						"apiVersion": fmt.Sprintf("dashboard.grafana.app/%s", version),
						"kind":       "Dashboard",
						"metadata": map[string]interface{}{
							"name": name,
						},
						"spec": map[string]interface{}{
							"version": 3,
							"title":   "V3 Dashboard",
						},
					},
				}
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mockItems := []unstructured.Unstructured{
				{
					Object: map[string]interface{}{
						"apiVersion": resources.DashboardResource.GroupVersion().String(),
						"kind":       "Dashboard",
						"metadata": map[string]interface{}{
							"name": tt.dashboardName,
						},
						"status": map[string]interface{}{
							"conversion": map[string]interface{}{
								"failed":        true,
								"storedVersion": tt.storedVersion,
							},
						},
					},
				},
			}

			setupProgress := func(progress *jobs.MockJobProgressRecorder) {
				progress.On("SetMessage", mock.Anything, "start resource export").Return()
				progress.On("SetMessage", mock.Anything, "export dashboards").Return()
				if tt.expectSuccess {
					progress.On("Record", mock.Anything, mock.MatchedBy(func(result jobs.JobResourceResult) bool {
						return result.Name() == tt.dashboardName && result.Action() == repository.FileActionCreated
					})).Return()
				} else {
					progress.On("Record", mock.Anything, mock.MatchedBy(func(result jobs.JobResourceResult) bool {
						if result.Name() != tt.dashboardName {
							return false
						}
						if result.Action() != repository.FileActionCreated {
							return false
						}
						if result.Error() == nil {
							return false
						}
						return result.Error().Error() == tt.expectedError
					})).Return()
				}
				progress.On("TooManyErrors").Return(nil)
			}

			setupResources := func(repoResources *resources.MockRepositoryResources, resourceClients *resources.MockResourceClients, mockClient *mockDynamicInterface, gvk schema.GroupVersionKind) {
				// Setup v1 client
				resourceClients.On("ForKind", mock.Anything, mock.Anything).Return(mockClient, resources.DashboardResource, nil)

				// Setup version-specific client
				versionGVR := schema.GroupVersionResource{
					Group:    resources.DashboardResource.Group,
					Version:  tt.storedVersion,
					Resource: resources.DashboardResource.Resource,
				}

				if tt.clientError != nil {
					resourceClients.On("ForResource", mock.Anything, versionGVR).Return(nil, gvk, tt.clientError)
				} else {
					dashboard := tt.createDashboard(tt.dashboardName, tt.storedVersion)
					versionClient := &mockDynamicInterface{items: []unstructured.Unstructured{dashboard}}
					resourceClients.On("ForResource", mock.Anything, versionGVR).Return(versionClient, gvk, nil)

					options := resources.WriteOptions{
						Path: "grafana",
						Ref:  "feature/branch",
					}
					repoResources.On("WriteResourceFileFromObject", mock.Anything, &dashboard, options).Return(fmt.Sprintf("%s.json", tt.dashboardName), 0, nil)
				}
			}

			err := runExportTest(t, mockItems, setupProgress, setupResources)
			require.NoError(t, err)
		})
	}
}

func TestExportResources_Dashboards_SkipsManagedResources(t *testing.T) {
	// Create a dashboard managed by file provisioning
	dashboard := createDashboardObject("managed-dashboard")

	// Add manager metadata using utils package
	meta, err := utils.MetaAccessor(&dashboard)
	require.NoError(t, err)
	meta.SetManagerProperties(utils.ManagerProperties{
		Kind:        utils.ManagerKindTerraform,
		Identity:    "terraform-provisioning",
		AllowsEdits: false,
		Suspended:   false,
	})

	mockItems := []unstructured.Unstructured{dashboard}

	setupProgress := func(progress *jobs.MockJobProgressRecorder) {
		progress.On("SetMessage", mock.Anything, "start resource export").Return()
		progress.On("SetMessage", mock.Anything, "export dashboards").Return()
		progress.On("Record", mock.Anything, mock.MatchedBy(func(result jobs.JobResourceResult) bool {
			return result.Name() == "managed-dashboard" && result.Action() == repository.FileActionIgnored && result.Reason() != provisioningV0.ReasonAlreadyInRepository
		})).Return()
		progress.On("TooManyErrors").Return(nil).Maybe()
	}

	setupResources := func(repoResources *resources.MockRepositoryResources, resourceClients *resources.MockResourceClients, mockClient *mockDynamicInterface, gvk schema.GroupVersionKind) {
		resourceClients.On("ForKind", mock.Anything, mock.Anything).Return(mockClient, resources.DashboardResource, nil)
		// No WriteResourceFileFromObject call expected since resource should be skipped
	}

	err = runExportTest(t, mockItems, setupProgress, setupResources)
	require.NoError(t, err)
}

func TestExportResources_Dashboards_SkipsClassicManagedResourceWithoutIdentity(t *testing.T) {
	// Classic shim kinds are reported as managed without an identity.
	// Such a resource must still be skipped, not exported.
	dashboard := createDashboardObject("classic-managed-dashboard")

	meta, err := utils.MetaAccessor(&dashboard)
	require.NoError(t, err)
	meta.SetManagerProperties(utils.ManagerProperties{
		Kind: utils.ManagerKindClassicAPI, //nolint:staticcheck
	})

	mockItems := []unstructured.Unstructured{dashboard}

	setupProgress := func(progress *jobs.MockJobProgressRecorder) {
		progress.On("SetMessage", mock.Anything, "start resource export").Return()
		progress.On("SetMessage", mock.Anything, "export dashboards").Return()
		progress.On("Record", mock.Anything, mock.MatchedBy(func(result jobs.JobResourceResult) bool {
			return result.Name() == "classic-managed-dashboard" && result.Action() == repository.FileActionIgnored
		})).Return()
		progress.On("TooManyErrors").Return(nil).Maybe()
	}

	setupResources := func(repoResources *resources.MockRepositoryResources, resourceClients *resources.MockResourceClients, mockClient *mockDynamicInterface, gvk schema.GroupVersionKind) {
		resourceClients.On("ForKind", mock.Anything, mock.Anything).Return(mockClient, resources.DashboardResource, nil)
		// No WriteResourceFileFromObject call expected since resource should be skipped
	}

	err = runExportTest(t, mockItems, setupProgress, setupResources)
	require.NoError(t, err)
}

func TestExportResources_Dashboards_SkipsAppGeneratedResources(t *testing.T) {
	// SLO-app-generated dashboards (grafana_slo_app-… prefix) are derived,
	// app-owned artifacts that must be excluded from export even though they
	// carry no manager annotation. A regular dashboard is exported alongside it
	// so the exclusion is proven specific to the SLO prefix, not a blanket skip.
	regular := createDashboardObject("regular-dashboard")
	sloGenerated := createDashboardObject("grafana_slo_app-ih91jevcngaq3n2njghbw")

	mockItems := []unstructured.Unstructured{regular, sloGenerated}

	setupProgress := func(progress *jobs.MockJobProgressRecorder) {
		progress.On("SetMessage", mock.Anything, "start resource export").Return()
		progress.On("SetMessage", mock.Anything, "export dashboards").Return()
		// The regular dashboard is exported normally.
		progress.On("Record", mock.Anything, mock.MatchedBy(func(result jobs.JobResourceResult) bool {
			return result.Name() == "regular-dashboard" && result.Action() == repository.FileActionCreated
		})).Return()
		// The SLO-generated dashboard is excluded: recorded as Ignored, never written.
		progress.On("Record", mock.Anything, mock.MatchedBy(func(result jobs.JobResourceResult) bool {
			return result.Name() == "grafana_slo_app-ih91jevcngaq3n2njghbw" && result.Action() == repository.FileActionIgnored
		})).Return()
		progress.On("TooManyErrors").Return(nil).Maybe()
	}

	setupResources := func(repoResources *resources.MockRepositoryResources, resourceClients *resources.MockResourceClients, mockClient *mockDynamicInterface, gvk schema.GroupVersionKind) {
		resourceClients.On("ForKind", mock.Anything, mock.Anything).Return(mockClient, resources.DashboardResource, nil)
		// Only the regular dashboard may be written. If the SLO dashboard is ever
		// written (i.e. the exclusion regresses), the object won't match this
		// matcher and the mock fails on an unexpected call.
		repoResources.On("WriteResourceFileFromObject", mock.Anything, mock.MatchedBy(func(obj *unstructured.Unstructured) bool {
			return obj.GetName() == "regular-dashboard"
		}), mock.Anything).Return("regular-dashboard.json", 0, nil)
	}

	err := runExportTest(t, mockItems, setupProgress, setupResources)
	require.NoError(t, err)
}

func TestExportResources_GenerateNewUIDs(t *testing.T) {
	mockItems := []unstructured.Unstructured{
		createDashboardObject("original-name-1"),
		createDashboardObject("original-name-2"),
	}

	mockClient := &mockDynamicInterface{items: mockItems}
	resourceClients := resources.NewMockResourceClients(t)
	resourceClients.EXPECT().SupportedResources().Return(resources.SupportedProvisioningResources).Maybe()
	mockProgress := jobs.NewMockJobProgressRecorder(t)
	repoResources := resources.NewMockRepositoryResources(t)

	mockProgress.On("SetMessage", mock.Anything, "start resource export").Return()
	mockProgress.On("SetMessage", mock.Anything, "export dashboards").Return()

	// The result builder should still record the original names
	mockProgress.On("Record", mock.Anything, mock.MatchedBy(func(result jobs.JobResourceResult) bool {
		return result.Name() == "original-name-1" && result.Action() == repository.FileActionCreated
	})).Return()
	mockProgress.On("Record", mock.Anything, mock.MatchedBy(func(result jobs.JobResourceResult) bool {
		return result.Name() == "original-name-2" && result.Action() == repository.FileActionCreated
	})).Return()
	mockProgress.On("TooManyErrors").Return(nil).Times(2)

	resourceClients.On("ForKind", mock.Anything, mock.Anything).Return(mockClient, resources.DashboardResource, nil)

	// The object written should have a NEW name (not the original)
	repoResources.On("WriteResourceFileFromObject", mock.Anything, mock.MatchedBy(func(obj *unstructured.Unstructured) bool {
		name := obj.GetName()
		return name != "original-name-1" && name != "original-name-2" && name != ""
	}), resources.WriteOptions{Path: "grafana", Ref: "feature/branch"}).Return("exported.json", 0, nil).Times(2)

	options := provisioningV0.ExportJobOptions{
		Path:   "grafana",
		Branch: "feature/branch",
	}

	err := ExportResources(t.Context(), options, resourceClients, repoResources, mockProgress, true)
	require.NoError(t, err)

	mockProgress.AssertExpectations(t)
	repoResources.AssertExpectations(t)
	resourceClients.AssertExpectations(t)
}

func TestExportResources_GenerateNewUIDs_UniquePerResource(t *testing.T) {
	mockItems := []unstructured.Unstructured{
		createDashboardObject("dash-a"),
		createDashboardObject("dash-b"),
	}

	mockClient := &mockDynamicInterface{items: mockItems}
	resourceClients := resources.NewMockResourceClients(t)
	resourceClients.EXPECT().SupportedResources().Return(resources.SupportedProvisioningResources).Maybe()
	mockProgress := jobs.NewMockJobProgressRecorder(t)
	repoResources := resources.NewMockRepositoryResources(t)

	mockProgress.On("SetMessage", mock.Anything, mock.Anything).Return()
	mockProgress.On("Record", mock.Anything, mock.Anything).Return()
	mockProgress.On("TooManyErrors").Return(nil)

	resourceClients.On("ForKind", mock.Anything, mock.Anything).Return(mockClient, resources.DashboardResource, nil)

	// Collect generated names to verify uniqueness
	var generatedNames []string
	repoResources.On("WriteResourceFileFromObject", mock.Anything, mock.Anything, mock.Anything).
		Run(func(args mock.Arguments) {
			obj := args.Get(1).(*unstructured.Unstructured)
			generatedNames = append(generatedNames, obj.GetName())
		}).Return("exported.json", 0, nil)

	options := provisioningV0.ExportJobOptions{
		Path:   "grafana",
		Branch: "feature/branch",
	}

	err := ExportResources(t.Context(), options, resourceClients, repoResources, mockProgress, true)
	require.NoError(t, err)

	require.Len(t, generatedNames, 2, "should have written 2 resources")
	require.NotEqual(t, generatedNames[0], generatedNames[1], "generated names should be unique")
	require.NotEqual(t, generatedNames[0], "dash-a")
	require.NotEqual(t, generatedNames[0], "dash-b")
	require.NotEqual(t, generatedNames[1], "dash-a")
	require.NotEqual(t, generatedNames[1], "dash-b")
}

func TestExportResources_Dashboards_MultipleVersions(t *testing.T) {
	// Test that we can handle multiple dashboards with different stored versions
	mockItems := []unstructured.Unstructured{
		{
			Object: map[string]interface{}{
				"apiVersion": resources.DashboardResource.GroupVersion().String(),
				"kind":       "Dashboard",
				"metadata": map[string]interface{}{
					"name": "v2alpha-dashboard",
				},
				"status": map[string]interface{}{
					"conversion": map[string]interface{}{
						"failed":        true,
						"storedVersion": "v2alpha1",
					},
				},
			},
		},
		{
			Object: map[string]interface{}{
				"apiVersion": resources.DashboardResource.GroupVersion().String(),
				"kind":       "Dashboard",
				"metadata": map[string]interface{}{
					"name": "v2beta-dashboard",
				},
				"status": map[string]interface{}{
					"conversion": map[string]interface{}{
						"failed":        true,
						"storedVersion": "v2beta1",
					},
				},
			},
		},
		{
			Object: map[string]interface{}{
				"apiVersion": resources.DashboardResource.GroupVersion().String(),
				"kind":       "Dashboard",
				"metadata": map[string]interface{}{
					"name": "v3-dashboard",
				},
				"status": map[string]interface{}{
					"conversion": map[string]interface{}{
						"failed":        true,
						"storedVersion": "v3alpha1",
					},
				},
			},
		},
	}

	setupProgress := func(progress *jobs.MockJobProgressRecorder) {
		progress.On("SetMessage", mock.Anything, "start resource export").Return()
		progress.On("SetMessage", mock.Anything, "export dashboards").Return()
		progress.On("Record", mock.Anything, mock.MatchedBy(func(result jobs.JobResourceResult) bool {
			return (result.Name() == "v2alpha-dashboard" || result.Name() == "v2beta-dashboard" || result.Name() == "v3-dashboard") &&
				result.Action() == repository.FileActionCreated
		})).Return().Times(3)
		progress.On("TooManyErrors").Return(nil).Times(3)
	}

	setupResources := func(repoResources *resources.MockRepositoryResources, resourceClients *resources.MockResourceClients, mockClient *mockDynamicInterface, gvk schema.GroupVersionKind) {
		// Setup v1 client
		resourceClients.On("ForKind", mock.Anything, mock.Anything).Return(mockClient, resources.DashboardResource, nil)

		// Setup v2alpha1 client
		v2alphaDashboard := createV2DashboardObject("v2alpha-dashboard", "v2alpha1")
		v2alphaClient := &mockDynamicInterface{items: []unstructured.Unstructured{v2alphaDashboard}}
		v2alphaGVR := schema.GroupVersionResource{
			Group:    resources.DashboardResource.Group,
			Version:  "v2alpha1",
			Resource: resources.DashboardResource.Resource,
		}
		resourceClients.On("ForResource", mock.Anything, v2alphaGVR).Return(v2alphaClient, gvk, nil)

		// Setup v2beta1 client
		v2betaDashboard := createV2DashboardObject("v2beta-dashboard", "v2beta1")
		v2betaClient := &mockDynamicInterface{items: []unstructured.Unstructured{v2betaDashboard}}
		v2betaGVR := schema.GroupVersionResource{
			Group:    resources.DashboardResource.Group,
			Version:  "v2beta1",
			Resource: resources.DashboardResource.Resource,
		}
		resourceClients.On("ForResource", mock.Anything, v2betaGVR).Return(v2betaClient, gvk, nil)

		// Setup v3alpha1 client
		v3Dashboard := unstructured.Unstructured{
			Object: map[string]interface{}{
				"apiVersion": "dashboard.grafana.app/v3alpha1",
				"kind":       "Dashboard",
				"metadata": map[string]interface{}{
					"name": "v3-dashboard",
				},
				"spec": map[string]interface{}{
					"version": 3,
					"title":   "V3 Dashboard",
				},
			},
		}
		v3Client := &mockDynamicInterface{items: []unstructured.Unstructured{v3Dashboard}}
		v3GVR := schema.GroupVersionResource{
			Group:    resources.DashboardResource.Group,
			Version:  "v3alpha1",
			Resource: resources.DashboardResource.Resource,
		}
		resourceClients.On("ForResource", mock.Anything, v3GVR).Return(v3Client, gvk, nil)

		options := resources.WriteOptions{
			Path: "grafana",
			Ref:  "feature/branch",
		}
		repoResources.On("WriteResourceFileFromObject", mock.Anything, &v2alphaDashboard, options).Return("v2alpha-dashboard.json", 0, nil)
		repoResources.On("WriteResourceFileFromObject", mock.Anything, &v2betaDashboard, options).Return("v2beta-dashboard.json", 0, nil)
		repoResources.On("WriteResourceFileFromObject", mock.Anything, &v3Dashboard, options).Return("v3-dashboard.json", 0, nil)
	}

	err := runExportTest(t, mockItems, setupProgress, setupResources)
	require.NoError(t, err)
}
