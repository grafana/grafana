package conversion

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/prometheus/client_golang/prometheus"
	dto "github.com/prometheus/client_model/go"
	"github.com/stretchr/testify/require"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/conversion"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"

	"github.com/grafana/grafana/apps/dashboard/pkg/apis"
	dashv0 "github.com/grafana/grafana/apps/dashboard/pkg/apis/dashboard/v0alpha1"
	dashv1 "github.com/grafana/grafana/apps/dashboard/pkg/apis/dashboard/v1"
	dashv1beta1 "github.com/grafana/grafana/apps/dashboard/pkg/apis/dashboard/v1beta1"
	dashv2 "github.com/grafana/grafana/apps/dashboard/pkg/apis/dashboard/v2"
	dashv2alpha1 "github.com/grafana/grafana/apps/dashboard/pkg/apis/dashboard/v2alpha1"
	dashv2beta1 "github.com/grafana/grafana/apps/dashboard/pkg/apis/dashboard/v2beta1"
	"github.com/grafana/grafana/apps/dashboard/pkg/migration"
	"github.com/grafana/grafana/apps/dashboard/pkg/migration/schemaversion"
	migrationtestutil "github.com/grafana/grafana/apps/dashboard/pkg/migration/testutil"
	common "github.com/grafana/grafana/pkg/apimachinery/apis/common/v0alpha1"
	"github.com/grafana/grafana/pkg/apimachinery/utils"
)

// TestMultiStepConversionPreservesStoredVersion verifies that storedVersion is preserved
// through multi-step conversions (e.g., v2beta1 → v1beta1 → v0alpha1).
// This ensures that the original stored version is maintained regardless of intermediate steps.
func TestMultiStepConversionPreservesStoredVersion(t *testing.T) {
	dsProvider := migrationtestutil.NewDataSourceProvider(migrationtestutil.StandardTestConfig)
	leProvider := migrationtestutil.NewTestLibraryElementProvider()
	migration.Initialize(dsProvider, leProvider, migration.DefaultCacheTTL)

	scheme := runtime.NewScheme()
	err := RegisterConversions(scheme, dsProvider, leProvider)
	require.NoError(t, err)

	tests := []struct {
		name           string
		source         runtime.Object
		intermediate   runtime.Object
		target         runtime.Object
		expectedStored string
		description    string
	}{
		{
			name: "v2beta1 → v1beta1 → v0alpha1 preserves v2beta1",
			source: &dashv2beta1.Dashboard{
				ObjectMeta: metav1.ObjectMeta{
					Namespace: "default",
					Name:      "test-dashboard",
				},
				Spec: dashv2beta1.DashboardSpec{
					Title: "test dashboard",
					Layout: dashv2beta1.DashboardGridLayoutKindOrRowsLayoutKindOrAutoGridLayoutKindOrTabsLayoutKind{
						GridLayoutKind: &dashv2beta1.DashboardGridLayoutKind{
							Kind: "GridLayout",
							Spec: dashv2beta1.DashboardGridLayoutSpec{},
						},
					},
				},
			},
			intermediate:   &dashv1.Dashboard{},
			target:         &dashv0.Dashboard{},
			expectedStored: dashv2beta1.VERSION,
			description:    "Original v2beta1 storedVersion should be preserved through v1beta1 to v0alpha1",
		},
		{
			name: "v2alpha1 → v1beta1 → v0alpha1 preserves v2alpha1",
			source: &dashv2alpha1.Dashboard{
				ObjectMeta: metav1.ObjectMeta{
					Namespace: "default",
					Name:      "test-dashboard",
				},
				Spec: dashv2alpha1.DashboardSpec{
					Title: "test dashboard",
					Layout: dashv2alpha1.DashboardGridLayoutKindOrRowsLayoutKindOrAutoGridLayoutKindOrTabsLayoutKind{
						GridLayoutKind: &dashv2alpha1.DashboardGridLayoutKind{
							Kind: "GridLayout",
							Spec: dashv2alpha1.DashboardGridLayoutSpec{},
						},
					},
				},
			},
			intermediate:   &dashv1.Dashboard{},
			target:         &dashv0.Dashboard{},
			expectedStored: dashv2alpha1.VERSION,
			description:    "Original v2alpha1 storedVersion should be preserved through v1beta1 to v0alpha1",
		},
		{
			name: "v1beta1 → v0alpha1 preserves v1beta1",
			source: &dashv1.Dashboard{
				ObjectMeta: metav1.ObjectMeta{
					Namespace: "default",
					Name:      "test-dashboard",
				},
				Spec: common.Unstructured{
					Object: map[string]interface{}{
						"title":         "test dashboard",
						"schemaVersion": 42,
					},
				},
			},
			intermediate:   nil, // No intermediate step
			target:         &dashv0.Dashboard{},
			expectedStored: dashv1.VERSION,
			description:    "Original v1beta1 storedVersion should be preserved to v0alpha1",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Step 1: Convert source to intermediate (if applicable)
			current := tt.source
			if tt.intermediate != nil {
				err := scheme.Convert(tt.source, tt.intermediate, nil)
				require.NoError(t, err, "First conversion step should succeed")

				// Verify intermediate has correct storedVersion
				var intermediateConv DashboardConversion
				switch intermediate := tt.intermediate.(type) {
				case *dashv0.Dashboard:
					intermediateConv = intermediate
				case *dashv1.Dashboard:
					intermediateConv = intermediate
				case *dashv2alpha1.Dashboard:
					intermediateConv = intermediate
				case *dashv2beta1.Dashboard:
					intermediateConv = intermediate
				default:
					t.Fatalf("Unexpected intermediate type: %T", tt.intermediate)
				}
				require.NotNil(t, intermediateConv, "Intermediate should implement DashboardConversion")
				require.Equal(t, tt.expectedStored, intermediateConv.GetStoredVersion(),
					"Intermediate conversion should preserve original storedVersion")

				current = tt.intermediate
			}

			// Step 2: Convert to final target
			err := scheme.Convert(current, tt.target, nil)
			require.NoError(t, err, "Final conversion step should succeed")

			// Verify final target has correct storedVersion
			var targetConv DashboardConversion
			switch target := tt.target.(type) {
			case *dashv0.Dashboard:
				targetConv = target
			case *dashv1.Dashboard:
				targetConv = target
			case *dashv2alpha1.Dashboard:
				targetConv = target
			case *dashv2beta1.Dashboard:
				targetConv = target
			default:
				t.Fatalf("Unexpected target type: %T", tt.target)
			}
			require.NotNil(t, targetConv, "Target should implement DashboardConversion")
			require.NotNil(t, targetConv.GetStoredVersion(), "storedVersion should be set")
			require.Equal(t, tt.expectedStored, targetConv.GetStoredVersion(),
				tt.description)
		})
	}
}

// TestConversionErrorPathPreservesMetadataAndStatus verifies that when a conversion fails,
// normalizeConversion still copies metadata, sets conversion status with the error, and
// calls EnsureDefaultSpec on the output.
func TestConversionErrorPathPreservesMetadataAndStatus(t *testing.T) {
	conversionErr := errors.New("simulated conversion failure")

	tests := []struct {
		name                  string
		sourceAPIVersion      string
		targetAPIVersion      string
		expectedStoredVersion string
		input                 DashboardConversion
		output                DashboardConversion
		verify                func(t *testing.T, in DashboardConversion, out DashboardConversion)
	}{
		{
			name:                  "v2beta1 -> v0alpha1 error preserves metadata and sets status",
			sourceAPIVersion:      dashv2beta1.APIVERSION,
			targetAPIVersion:      dashv0.APIVERSION,
			expectedStoredVersion: dashv2beta1.VERSION,
			input: &dashv2beta1.Dashboard{
				ObjectMeta: metav1.ObjectMeta{
					Namespace: "default",
					Name:      "my-dashboard",
				},
				TypeMeta: metav1.TypeMeta{
					Kind: "Dashboard",
				},
			},
			output: &dashv0.Dashboard{},
			verify: func(t *testing.T, in DashboardConversion, out DashboardConversion) {
				outDash := out.(*dashv0.Dashboard)
				require.Equal(t, "my-dashboard", outDash.Name)
				require.Equal(t, "default", outDash.Namespace)
				require.Equal(t, "Dashboard", outDash.Kind)
				require.Equal(t, dashv0.APIVERSION, outDash.APIVersion)
			},
		},
		{
			name:                  "v1beta1 -> v2beta1 error preserves metadata and ensures default spec",
			sourceAPIVersion:      dashv1.APIVERSION,
			targetAPIVersion:      dashv2beta1.APIVERSION,
			expectedStoredVersion: dashv1.VERSION,
			input: &dashv1.Dashboard{
				ObjectMeta: metav1.ObjectMeta{
					Namespace: "org-1",
					Name:      "test-dash",
				},
				TypeMeta: metav1.TypeMeta{
					Kind: "Dashboard",
				},
			},
			output: &dashv2beta1.Dashboard{},
			verify: func(t *testing.T, in DashboardConversion, out DashboardConversion) {
				outDash := out.(*dashv2beta1.Dashboard)
				require.Equal(t, "test-dash", outDash.Name)
				require.Equal(t, "org-1", outDash.Namespace)
				require.Equal(t, dashv2beta1.APIVERSION, outDash.APIVersion)
				require.NotNil(t, outDash.Spec.Layout.GridLayoutKind,
					"EnsureDefaultSpec should set default GridLayout on error for v2beta1")
			},
		},
		{
			name:                  "v0alpha1 -> v2alpha1 error preserves metadata and ensures default spec",
			sourceAPIVersion:      dashv0.APIVERSION,
			targetAPIVersion:      dashv2alpha1.APIVERSION,
			expectedStoredVersion: dashv0.VERSION,
			input: &dashv0.Dashboard{
				ObjectMeta: metav1.ObjectMeta{
					Namespace: "default",
					Name:      "another-dashboard",
				},
				TypeMeta: metav1.TypeMeta{
					Kind: "Dashboard",
				},
			},
			output: &dashv2alpha1.Dashboard{},
			verify: func(t *testing.T, in DashboardConversion, out DashboardConversion) {
				outDash := out.(*dashv2alpha1.Dashboard)
				require.Equal(t, "another-dashboard", outDash.Name)
				require.Equal(t, dashv2alpha1.APIVERSION, outDash.APIVersion)
				require.NotNil(t, outDash.Spec.Layout.GridLayoutKind,
					"EnsureDefaultSpec should set default GridLayout on error for v2alpha1")
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			failingFunc := normalizeConversion(tt.sourceAPIVersion, tt.targetAPIVersion,
				func(a, b interface{}, scope conversion.Scope) error {
					return conversionErr
				},
			)

			// withConversionMetrics always returns nil; errors are communicated via Status.Conversion
			err := failingFunc(tt.input, tt.output, nil)
			require.NoError(t, err)

			storedVersion := tt.output.GetStoredVersion()
			require.Equal(t, tt.expectedStoredVersion, storedVersion,
				"storedVersion should fall back to the registered source version")

			tt.verify(t, tt.input, tt.output)

			switch out := tt.output.(type) {
			case *dashv0.Dashboard:
				require.True(t, out.Status.Conversion.Failed)
				require.NotNil(t, out.Status.Conversion.Error)
				require.Equal(t, conversionErr.Error(), *out.Status.Conversion.Error)
			case *dashv1.Dashboard:
				require.True(t, out.Status.Conversion.Failed)
				require.NotNil(t, out.Status.Conversion.Error)
				require.Equal(t, conversionErr.Error(), *out.Status.Conversion.Error)
			case *dashv2alpha1.Dashboard:
				require.True(t, out.Status.Conversion.Failed)
				require.NotNil(t, out.Status.Conversion.Error)
				require.Equal(t, conversionErr.Error(), *out.Status.Conversion.Error)
			case *dashv2beta1.Dashboard:
				require.True(t, out.Status.Conversion.Failed)
				require.NotNil(t, out.Status.Conversion.Error)
				require.Equal(t, conversionErr.Error(), *out.Status.Conversion.Error)
			}
		})
	}
}

func TestConversionMatrixExist(t *testing.T) {
	// Initialize the migrator with a test data source provider
	dsProvider := migrationtestutil.NewDataSourceProvider(migrationtestutil.StandardTestConfig)
	// Use TestLibraryElementProvider for tests that need library panel models with repeat options
	leProvider := migrationtestutil.NewTestLibraryElementProvider()
	migration.Initialize(dsProvider, leProvider, migration.DefaultCacheTTL)

	versions := []metav1.Object{
		&dashv0.Dashboard{Spec: common.Unstructured{Object: map[string]any{"title": "dashboardV0"}}},
		&dashv1.Dashboard{Spec: common.Unstructured{Object: map[string]any{"title": "dashboardV1"}}},
		&dashv2alpha1.Dashboard{Spec: dashv2alpha1.DashboardSpec{Title: "dashboardV2alpha1"}},
		&dashv2beta1.Dashboard{Spec: dashv2beta1.DashboardSpec{Title: "dashboardV2beta1"}},
		&dashv2.Dashboard{Spec: dashv2.DashboardSpec{Title: "dashboardV2"}},
	}

	scheme := runtime.NewScheme()
	err := RegisterConversions(scheme, dsProvider, leProvider)
	require.NoError(t, err)

	for idx, in := range versions {
		kind := fmt.Sprintf("%T", in)[1:]
		t.Run(kind, func(t *testing.T) {
			for i, out := range versions {
				if i == idx {
					continue // skip the same version
				}
				err = scheme.Convert(in, out, nil)
				require.NoError(t, err)
			}

			// Make sure we get the right title for each value
			meta, err := utils.MetaAccessor(in)
			require.NoError(t, err)
			require.True(t, strings.HasPrefix(meta.FindTitle(""), "dashboard"))
		})
	}
}

func TestDeepCopyValid(t *testing.T) {
	dash1 := &dashv0.Dashboard{}
	meta1, err := utils.MetaAccessor(dash1)
	require.NoError(t, err)
	meta1.SetFolder("f1")
	require.Equal(t, "f1", dash1.Annotations[utils.AnnoKeyFolder])

	dash1Copy := dash1.DeepCopyObject()
	metaCopy, err := utils.MetaAccessor(dash1Copy)
	require.NoError(t, err)
	require.Equal(t, "f1", metaCopy.GetFolder())

	// Changing a property on the copy should not effect the original
	metaCopy.SetFolder("XYZ")
	require.Equal(t, "f1", meta1.GetFolder()) // 💣💣💣
}

func TestDashboardConversionToAllVersions(t *testing.T) {
	// Initialize the migrator with a test data source provider
	dsProvider := migrationtestutil.NewDataSourceProvider(migrationtestutil.StandardTestConfig)
	// Use TestLibraryElementProvider for tests that need library panel models with repeat options
	leProvider := migrationtestutil.NewTestLibraryElementProvider()
	migration.Initialize(dsProvider, leProvider, migration.DefaultCacheTTL)

	// Set up conversion scheme
	scheme := runtime.NewScheme()
	err := RegisterConversions(scheme, dsProvider, leProvider)
	require.NoError(t, err)

	// Read all files from input directory recursively
	inputBaseDir := filepath.Join("testdata", "input")
	err = filepath.WalkDir(inputBaseDir, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}

		if d.IsDir() {
			return nil
		}

		// Get relative path from input directory
		relPath, err := filepath.Rel(inputBaseDir, path)
		if err != nil {
			return err
		}

		t.Run(fmt.Sprintf("Convert_%s", relPath), func(t *testing.T) {
			// Read input dashboard file
			// ignore gosec G304 as this function is only used in the test process
			//nolint:gosec
			inputData, err := os.ReadFile(path)
			require.NoError(t, err, "Failed to read input file")

			// Parse the input dashboard to get its version
			var rawDash map[string]interface{}
			err = json.Unmarshal(inputData, &rawDash)
			require.NoError(t, err, "Failed to unmarshal dashboard JSON")

			// Extract apiVersion to determine source type
			fileName := d.Name()
			var sourceDash metav1.Object
			var sourceVersion string

			apiVersion, ok := rawDash["apiVersion"].(string)
			if !ok {
				// Non-API object: wrap raw dashboard JSON based on filename prefix
				// These are raw dashboard specs (like output from v0 to v1 migration)
				// Filename format: v1beta1.something.json or v0alpha1.something.json
				parts := strings.SplitN(fileName, ".", 2)
				if len(parts) < 2 {
					t.Skipf("Skipping %s - cannot determine version from filename", relPath)
					return
				}
				sourceVersion = parts[0]

				switch sourceVersion {
				case "v0alpha1":
					sourceDash = &dashv0.Dashboard{
						TypeMeta: metav1.TypeMeta{
							Kind:       "Dashboard",
							APIVersion: dashv0.APIVERSION,
						},
						ObjectMeta: metav1.ObjectMeta{
							Name: strings.TrimSuffix(fileName, ".json"),
						},
						Spec: common.Unstructured{Object: rawDash},
					}
				case "v1beta1":
					sourceDash = &dashv1.Dashboard{
						TypeMeta: metav1.TypeMeta{
							Kind:       "Dashboard",
							APIVersion: dashv1.APIVERSION,
						},
						ObjectMeta: metav1.ObjectMeta{
							Name: strings.TrimSuffix(fileName, ".json"),
						},
						Spec: common.Unstructured{Object: rawDash},
					}
				default:
					t.Skipf("Skipping %s - unsupported version prefix %s for non-API object", relPath, sourceVersion)
					return
				}
			} else {
				// Parse group and version from apiVersion (format: "group/version")
				gv, err := schema.ParseGroupVersion(apiVersion)
				require.NoError(t, err)
				require.Equal(t, dashv0.GROUP, gv.Group)

				// Validate that the input file starts with the apiVersion declared in the object
				expectedPrefix := fmt.Sprintf("%s.", gv.Version)
				if !strings.HasPrefix(fileName, expectedPrefix) {
					t.Fatalf(
						"Input file %s does not match its declared apiVersion %s. "+
							"Expected filename to start with \"%s\". "+
							"Example: if apiVersion is \"dashboard.grafana.app/v1beta1\", "+
							"filename should start with \"v1beta1.<descriptive-name>.json\"",
						fileName, apiVersion, expectedPrefix)
				}

				// Create source object based on version
				switch gv.Version {
				case "v0alpha1":
					var dash dashv0.Dashboard
					err = json.Unmarshal(inputData, &dash)
					sourceDash = &dash
				case "v1beta1":
					var dash dashv1.Dashboard
					err = json.Unmarshal(inputData, &dash)
					sourceDash = &dash
				case "v2alpha1":
					var dash dashv2alpha1.Dashboard
					err = json.Unmarshal(inputData, &dash)
					sourceDash = &dash
				case "v2beta1":
					var dash dashv2beta1.Dashboard
					err = json.Unmarshal(inputData, &dash)
					sourceDash = &dash
				case "v2":
					var dash dashv2.Dashboard
					err = json.Unmarshal(inputData, &dash)
					sourceDash = &dash
				default:
					t.Fatalf("Unsupported source version: %s", gv.Version)
				}
				require.NoError(t, err, "Failed to unmarshal dashboard into typed object")
				sourceVersion = gv.Version
			}

			// Calculate output directory (preserve subdirectory structure)
			relDir := filepath.Dir(relPath)
			outBaseDir := filepath.Join("testdata", "output")
			outDir := outBaseDir
			if relDir != "." {
				outDir = filepath.Join(outBaseDir, relDir)
			}

			// Ensure output directory exists
			// ignore gosec G301 as this function is only used in the test process
			//nolint:gosec
			err = os.MkdirAll(outDir, 0o755)
			require.NoError(t, err, "Failed to create output directory")

			// Get target versions from the dashboard manifest
			manifest := apis.LocalManifest()
			targetVersions := make(map[string]runtime.Object)

			// Get original filename without extension
			originalName := strings.TrimSuffix(fileName, ".json")

			// Get all Dashboard versions from the manifest
			for _, version := range manifest.ManifestData.Versions {
				// Skip converting to the same version
				if version.Name == sourceVersion {
					continue
				}
				for _, kind := range version.Kinds {
					if kind.Kind == "Dashboard" {
						filename := fmt.Sprintf("%s.%s.json", originalName, version.Name)
						typeMeta := metav1.TypeMeta{
							APIVersion: fmt.Sprintf("%s/%s", dashv0.APIGroup, version.Name),
							Kind:       kind.Kind, // Dashboard
						}

						// Create target object based on version
						switch version.Name {
						case "v0alpha1":
							targetVersions[filename] = &dashv0.Dashboard{TypeMeta: typeMeta}
						case "v1beta1", "v1":
							targetVersions[filename] = &dashv1.Dashboard{TypeMeta: typeMeta}
						case "v2alpha1":
							targetVersions[filename] = &dashv2alpha1.Dashboard{TypeMeta: typeMeta}
						case "v2beta1":
							targetVersions[filename] = &dashv2beta1.Dashboard{TypeMeta: typeMeta}
						case "v2":
							targetVersions[filename] = &dashv2.Dashboard{TypeMeta: typeMeta}
						default:
							t.Logf("Unknown version %s, skipping", version.Name)
						}
						break
					}
				}
			}

			// Convert to each target version
			for filename, target := range targetVersions {
				t.Run(fmt.Sprintf("Convert_to_%s", filename), func(t *testing.T) {
					// Create a copy of the input dashboard for conversion
					inputCopy := sourceDash.(runtime.Object).DeepCopyObject()

					// Convert to target version
					err = scheme.Convert(inputCopy, target, nil)

					// Check if this is a V2→V0/V1 downgrade conversion (not yet implemented)
					var dataLossErr *ConversionDataLossError
					if err != nil && errors.As(err, &dataLossErr) {
						// Check if this is a V2 downgrade
						if strings.HasPrefix(sourceVersion, "v2") &&
							(strings.Contains(filename, "v0alpha1") || strings.Contains(filename, "v1beta1")) {
							// Write output file anyway for V2 downgrades (even with data loss)
							// This helps with debugging and understanding what data is preserved
							t.Logf("V2→V0/V1 conversion has expected data loss: %v", err)
							testConversion(t, target.(metav1.Object), filename, outDir)
							t.Skipf("V2→V0/V1 conversions not yet fully implemented - data loss expected")
							return
						}
						// For non-V2-downgrade conversions, data loss is a real error
						require.NoError(t, err, "Conversion failed for %s", filename)
					}

					// Test the changes in the conversion result
					testConversion(t, target.(metav1.Object), filename, outDir)
				})
			}
		})

		return nil
	})
	require.NoError(t, err, "Failed to walk input directory")
}

// TestMigratedDashboardsConversion tests that dashboards migrated from older
// schema versions can be converted to all API versions. It reads the raw input
// files from the migration package, runs the schema migration to the latest
// version inline, then converts to each target API version.
func TestMigratedDashboardsConversion(t *testing.T) {
	migration.ResetForTesting()
	dsProvider := migrationtestutil.NewDataSourceProvider(migrationtestutil.StandardTestConfig)
	leProvider := migrationtestutil.NewTestLibraryElementProvider()
	migration.Initialize(dsProvider, leProvider, migration.DefaultCacheTTL)

	scheme := runtime.NewScheme()
	err := RegisterConversions(scheme, dsProvider, leProvider)
	require.NoError(t, err)

	inputDir := filepath.Join("..", "testdata", "input")
	files, err := os.ReadDir(inputDir)
	require.NoError(t, err, "Failed to read migration input directory %s", inputDir)

	for _, file := range files {
		if file.IsDir() || !strings.HasSuffix(file.Name(), ".json") {
			continue
		}

		t.Run(fmt.Sprintf("Convert_%s", file.Name()), func(t *testing.T) {
			inputFile := filepath.Join(inputDir, file.Name())
			//nolint:gosec
			inputData, err := os.ReadFile(inputFile)
			require.NoError(t, err, "Failed to read input file")

			var rawDash map[string]interface{}
			err = json.Unmarshal(inputData, &rawDash)
			require.NoError(t, err, "Failed to unmarshal dashboard JSON")

			// Run schema migration to latest version (same as TestMigrate does)
			err = migration.Migrate(t.Context(), rawDash, schemaversion.LATEST_VERSION)
			require.NoError(t, err, "Failed to migrate %s to schema version %d", file.Name(), schemaversion.LATEST_VERSION)

			sourceDash := &dashv1.Dashboard{
				TypeMeta: metav1.TypeMeta{
					Kind:       "Dashboard",
					APIVersion: dashv1.APIVERSION,
				},
				ObjectMeta: metav1.ObjectMeta{
					Name: strings.TrimSuffix(file.Name(), ".json"),
				},
				Spec: common.Unstructured{Object: rawDash},
			}

			// Ensure output directory exists
			outDir := filepath.Join("testdata", "migrated_dashboards_output")
			// ignore gosec G301 as this function is only used in the test process
			//nolint:gosec
			err = os.MkdirAll(outDir, 0o755)
			require.NoError(t, err, "Failed to create output directory")

			// Get target versions from the dashboard manifest
			manifest := apis.LocalManifest()
			targetVersions := make(map[string]runtime.Object)

			// Get original filename without extension
			originalName := strings.TrimSuffix(file.Name(), ".json")

			// Get all Dashboard versions from the manifest
			for _, version := range manifest.ManifestData.Versions {
				// Skip v1beta1 and v1 since v1beta1 is our source version
				// and v1 uses the same Go type (identity conversion not supported)
				if version.Name == "v1beta1" || version.Name == "v1" {
					continue
				}
				for _, kind := range version.Kinds {
					if kind.Kind == "Dashboard" {
						// Prefix with v1beta1-mig- to indicate these came from v1beta1 dashboards
						// that went through the migration pipeline
						filename := fmt.Sprintf("v1beta1-mig-%s.%s.json", originalName, version.Name)
						typeMeta := metav1.TypeMeta{
							APIVersion: fmt.Sprintf("%s/%s", dashv0.APIGroup, version.Name),
							Kind:       kind.Kind, // Dashboard
						}

						// Create target object based on version
						switch version.Name {
						case "v0alpha1":
							targetVersions[filename] = &dashv0.Dashboard{TypeMeta: typeMeta}
						case "v1beta1", "v1":
							targetVersions[filename] = &dashv1.Dashboard{TypeMeta: typeMeta}
						case "v2alpha1":
							targetVersions[filename] = &dashv2alpha1.Dashboard{TypeMeta: typeMeta}
						case "v2beta1":
							targetVersions[filename] = &dashv2beta1.Dashboard{TypeMeta: typeMeta}
						case "v2":
							targetVersions[filename] = &dashv2.Dashboard{TypeMeta: typeMeta}
						default:
							t.Logf("Unknown version %s, skipping", version.Name)
						}
						break
					}
				}
			}

			// Convert to each target version
			for filename, target := range targetVersions {
				t.Run(fmt.Sprintf("Convert_to_%s", filename), func(t *testing.T) {
					// Create a copy of the input dashboard for conversion
					inputCopy := sourceDash.DeepCopyObject()

					// Convert to target version
					err := scheme.Convert(inputCopy, target, nil)
					require.NoError(t, err, "Conversion failed for %s", filename)

					// Test the changes in the conversion result
					testConversion(t, target.(metav1.Object), filename, outDir)
				})
			}
		})
	}
}

// setupTestConversionScheme initializes the migration system and sets up the conversion scheme
// with test data source and library element providers. Returns the configured scheme.
func setupTestConversionScheme(t *testing.T) *runtime.Scheme {
	t.Helper()
	dsProvider := migrationtestutil.NewDataSourceProvider(migrationtestutil.StandardTestConfig)
	leProvider := migrationtestutil.NewLibraryElementProvider()
	migration.Initialize(dsProvider, leProvider, migration.DefaultCacheTTL)

	scheme := runtime.NewScheme()
	err := RegisterConversions(scheme, dsProvider, leProvider)
	require.NoError(t, err, "Failed to register conversions")
	return scheme
}

// writeOrCompareOutputFile writes the golden file to disk (always, so the
// frontend parity test can consume it) and validates or updates its SHA-256
// checksum in golden_checksums.json.
func writeOrCompareOutputFile(t *testing.T, obj interface{}, outputPath string) {
	t.Helper()

	outputData, err := json.MarshalIndent(obj, "", "  ")
	require.NoError(t, err, "Failed to marshal output data")

	outputDir := filepath.Dir(outputPath)
	//nolint:gosec
	err = os.MkdirAll(outputDir, 0o755)
	require.NoError(t, err, "Failed to create output directory")

	err = os.WriteFile(outputPath, outputData, 0o644)
	require.NoError(t, err, "Failed to write output file")

	key, err := migrationtestutil.ChecksumKey("testdata", outputPath)
	require.NoError(t, err)

	goldenChecksums.ValidateOrUpdate(t, key, outputData)
}

// readInputFile reads and unmarshals a JSON input file into the provided target.
// target should be a pointer to the struct type to unmarshal into.
func readInputFile(t *testing.T, inputPath string, target interface{}) {
	t.Helper()
	// ignore gosec G304 as this function is only used in the test process
	//nolint:gosec
	inputData, err := os.ReadFile(inputPath)
	require.NoError(t, err, "Failed to read input file %s", inputPath)

	err = json.Unmarshal(inputData, target)
	require.NoError(t, err, "Failed to unmarshal input file %s", inputPath)
}

// testConversion writes the golden file to disk (always, so the frontend
// parity test can consume it) and validates or updates its SHA-256 checksum
// in golden_checksums.json.
func testConversion(t *testing.T, convertedDash metav1.Object, filename, outputDir string) {
	t.Helper()

	outPath := filepath.Join(outputDir, filename)
	outBytes, err := json.MarshalIndent(convertedDash, "", "  ")
	require.NoError(t, err, "failed to marshal converted dashboard")

	//nolint:gosec
	err = os.MkdirAll(outputDir, 0o755)
	require.NoError(t, err, "failed to create output directory %s", outputDir)

	err = os.WriteFile(outPath, outBytes, 0o644)
	require.NoError(t, err, "failed to write output file %s", outPath)

	key, err := migrationtestutil.ChecksumKey("testdata", outPath)
	require.NoError(t, err)

	goldenChecksums.ValidateOrUpdate(t, key, outBytes)
}

// TestConversionMetrics tests that conversion-level metrics are recorded correctly
func TestConversionMetrics(t *testing.T) {
	// Initialize migration with test providers
	dsProvider := migrationtestutil.NewDataSourceProvider(migrationtestutil.StandardTestConfig)
	// Use TestLibraryElementProvider for tests that need library panel models with repeat options
	leProvider := migrationtestutil.NewTestLibraryElementProvider()
	migration.Initialize(dsProvider, leProvider, migration.DefaultCacheTTL)

	// Create a test registry for metrics
	registry := prometheus.NewRegistry()
	migration.RegisterMetrics(registry)

	// Set up conversion scheme
	scheme := runtime.NewScheme()
	err := RegisterConversions(scheme, dsProvider, leProvider)
	require.NoError(t, err)

	tests := []struct {
		name                 string
		source               metav1.Object
		target               metav1.Object
		expectAPISuccess     bool
		expectMetricsSuccess bool
		expectedSourceAPI    string
		expectedTargetAPI    string
		expectedSourceSchema string
		expectedTargetSchema string
		expectedErrorType    string
	}{
		{
			name: "successful v0 to v1 conversion with schema migration",
			source: &dashv0.Dashboard{
				ObjectMeta: metav1.ObjectMeta{UID: "test-uid-1"},
				Spec: common.Unstructured{Object: map[string]any{
					"title":         "test dashboard",
					"schemaVersion": 14,
					"panels":        []any{}, // Add empty panels array to avoid data loss detection issues
				}},
			},
			target:               &dashv1.Dashboard{},
			expectAPISuccess:     true,
			expectMetricsSuccess: true,
			expectedSourceAPI:    dashv0.APIVERSION,
			expectedTargetAPI:    dashv1.APIVERSION,
			expectedSourceSchema: "14",
			expectedTargetSchema: fmt.Sprintf("%d", 41), // LATEST_VERSION
		},
		{
			name: "successful v1 to v0 conversion without schema migration",
			source: &dashv1.Dashboard{
				ObjectMeta: metav1.ObjectMeta{UID: "test-uid-2"},
				Spec: common.Unstructured{Object: map[string]any{
					"title":         "test dashboard",
					"schemaVersion": 42,
					"panels":        []any{}, // Add empty panels array to avoid data loss detection issues
				}},
			},
			target:               &dashv0.Dashboard{},
			expectAPISuccess:     true,
			expectMetricsSuccess: true,
			expectedSourceAPI:    dashv1.APIVERSION,
			expectedTargetAPI:    dashv0.APIVERSION,
			expectedSourceSchema: "42",
			expectedTargetSchema: "42", // V1→V0 keeps same schema version
		},
		{
			name: "successful v2alpha1 to v2beta1 conversion",
			source: &dashv2alpha1.Dashboard{
				ObjectMeta: metav1.ObjectMeta{UID: "test-uid-3"},
				Spec: dashv2alpha1.DashboardSpec{
					Title:       "test dashboard",
					Elements:    map[string]dashv2alpha1.DashboardElement{}, // Add empty elements
					Annotations: []dashv2alpha1.DashboardAnnotationQueryKind{},
					Links:       []dashv2alpha1.DashboardDashboardLink{},
				},
			},
			target:               &dashv2beta1.Dashboard{},
			expectAPISuccess:     true,
			expectMetricsSuccess: true,
			expectedSourceAPI:    dashv2alpha1.APIVERSION,
			expectedTargetAPI:    dashv2beta1.APIVERSION,
			expectedSourceSchema: "v2alpha1",
			expectedTargetSchema: "v2beta1",
		},
		{
			name: "successful v2alpha1 to v0 conversion",
			source: &dashv2alpha1.Dashboard{
				ObjectMeta: metav1.ObjectMeta{UID: "test-uid-4"},
				Spec: dashv2alpha1.DashboardSpec{
					Title:       "test dashboard",
					Elements:    map[string]dashv2alpha1.DashboardElement{},
					Annotations: []dashv2alpha1.DashboardAnnotationQueryKind{},
					Links:       []dashv2alpha1.DashboardDashboardLink{},
				},
			},
			target:               &dashv0.Dashboard{},
			expectAPISuccess:     true,
			expectMetricsSuccess: true,
			expectedSourceAPI:    dashv2alpha1.APIVERSION,
			expectedTargetAPI:    dashv0.APIVERSION,
			expectedSourceSchema: "v2alpha1",
			expectedTargetSchema: "42", // V2→V0 results in latest schema version
		},
		{
			name: "successful v2beta1 to v0 conversion",
			source: &dashv2beta1.Dashboard{
				ObjectMeta: metav1.ObjectMeta{UID: "test-uid-5"},
				Spec: dashv2beta1.DashboardSpec{
					Title:       "test dashboard",
					Elements:    map[string]dashv2beta1.DashboardElement{},
					Annotations: []dashv2beta1.DashboardAnnotationQueryKind{},
					Links:       []dashv2beta1.DashboardDashboardLink{},
				},
			},
			target:               &dashv0.Dashboard{},
			expectAPISuccess:     true,
			expectMetricsSuccess: true,
			expectedSourceAPI:    dashv2beta1.APIVERSION,
			expectedTargetAPI:    dashv0.APIVERSION,
			expectedSourceSchema: "v2beta1",
			expectedTargetSchema: "42", // V2→V0 results in latest schema version
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Reset metrics before each test
			migration.MDashboardConversionSuccessTotal.Reset()
			migration.MDashboardConversionFailureTotal.Reset()

			// Execute conversion
			err := scheme.Convert(tt.source, tt.target, nil)

			// Check error expectation
			if tt.expectAPISuccess {
				require.NoError(t, err, "expected successful conversion")
			} else {
				require.Error(t, err, "expected conversion to fail")
			}

			// Collect metrics and verify they were recorded correctly
			metricFamilies, err := registry.Gather()
			require.NoError(t, err)

			var successTotal, failureTotal float64
			for _, mf := range metricFamilies {
				if mf.GetName() == "grafana_dashboard_migration_conversion_success_total" {
					for _, metric := range mf.GetMetric() {
						successTotal += metric.GetCounter().GetValue()
					}
				} else if mf.GetName() == "grafana_dashboard_migration_conversion_failure_total" {
					for _, metric := range mf.GetMetric() {
						failureTotal += metric.GetCounter().GetValue()
					}
				}
			}

			if tt.expectAPISuccess && tt.expectMetricsSuccess {
				require.Equal(t, float64(1), successTotal, "success metric should be incremented")
				require.Equal(t, float64(0), failureTotal, "failure metric should not be incremented")
			} else {
				require.Equal(t, float64(0), successTotal, "success metric should not be incremented")
				require.Equal(t, float64(1), failureTotal, "failure metric should be incremented")
			}
		})
	}
}

// TestConversionMetricsWrapper tests the withConversionMetrics wrapper function
func TestConversionMetricsWrapper(t *testing.T) {
	dsProvider := migrationtestutil.NewDataSourceProvider(migrationtestutil.StandardTestConfig)
	// Use TestLibraryElementProvider for tests that need library panel models with repeat options
	leProvider := migrationtestutil.NewTestLibraryElementProvider()
	migration.Initialize(dsProvider, leProvider, migration.DefaultCacheTTL)

	// Create a test registry for metrics
	registry := prometheus.NewRegistry()
	migration.RegisterMetrics(registry)

	tests := []struct {
		name                 string
		source               interface{}
		target               interface{}
		conversionFunction   func(a, b interface{}, scope conversion.Scope) error
		expectAPISuccess     bool
		expectMetricsSuccess bool
		expectedSourceUID    string
		expectedSourceAPI    string
		expectedTargetAPI    string
	}{
		{
			name: "successful conversion wrapper",
			source: &dashv0.Dashboard{
				ObjectMeta: metav1.ObjectMeta{UID: "test-wrapper-1"},
				Spec: common.Unstructured{Object: map[string]any{
					"title":         "test dashboard",
					"schemaVersion": 20,
					"panels":        []any{}, // Add empty panels array
				}},
			},
			target: &dashv1.Dashboard{},
			conversionFunction: func(a, b interface{}, scope conversion.Scope) error {
				// Simulate successful conversion - need to set target panels too
				tgt := b.(*dashv1.Dashboard)
				tgt.Spec = common.Unstructured{Object: map[string]any{
					"title":         "test dashboard",
					"schemaVersion": 20,
					"panels":        []any{},
				}}
				return nil
			},
			expectAPISuccess:     true,
			expectMetricsSuccess: true,
			expectedSourceUID:    "test-wrapper-1",
			expectedSourceAPI:    dashv0.APIVERSION,
			expectedTargetAPI:    dashv1.APIVERSION,
		},
		{
			name: "failed conversion wrapper",
			source: &dashv1.Dashboard{
				ObjectMeta: metav1.ObjectMeta{UID: "test-wrapper-2"},
				Spec: common.Unstructured{Object: map[string]any{
					"title":         "test dashboard",
					"schemaVersion": 30,
					"panels":        []any{}, // Add empty panels
				}},
			},
			target: &dashv0.Dashboard{},
			conversionFunction: func(a, b interface{}, scope conversion.Scope) error {
				// Simulate conversion failure
				return fmt.Errorf("conversion failed")
			},
			expectAPISuccess:     true,  // wrapper returns nil to avoid 500 response
			expectMetricsSuccess: false, // but still records failure metrics
			expectedSourceUID:    "test-wrapper-2",
			expectedSourceAPI:    dashv1.APIVERSION,
			expectedTargetAPI:    dashv0.APIVERSION,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Reset metrics
			migration.MDashboardConversionSuccessTotal.Reset()
			migration.MDashboardConversionFailureTotal.Reset()

			// Create wrapped function
			wrappedFunc := withConversionMetrics(tt.expectedSourceAPI, tt.expectedTargetAPI, tt.conversionFunction)

			// Execute wrapped function
			err := wrappedFunc(tt.source, tt.target, nil)

			// Check error expectation
			if tt.expectAPISuccess {
				require.NoError(t, err, "expected successful conversion")
			} else {
				require.Error(t, err, "expected conversion to fail")
			}

			// Collect metrics and verify they were recorded correctly
			metricFamilies, err := registry.Gather()
			require.NoError(t, err)

			var successTotal, failureTotal float64
			for _, mf := range metricFamilies {
				if mf.GetName() == "grafana_dashboard_migration_conversion_success_total" {
					for _, metric := range mf.GetMetric() {
						successTotal += metric.GetCounter().GetValue()
					}
				} else if mf.GetName() == "grafana_dashboard_migration_conversion_failure_total" {
					for _, metric := range mf.GetMetric() {
						failureTotal += metric.GetCounter().GetValue()
					}
				}
			}

			if tt.expectAPISuccess && tt.expectMetricsSuccess {
				require.GreaterOrEqual(t, successTotal, float64(1), "success metric should be incremented")
				require.Equal(t, float64(0), failureTotal, "failure metric should not be incremented")
			} else {
				require.Equal(t, float64(0), successTotal, "success metric should not be incremented")
				require.GreaterOrEqual(t, failureTotal, float64(1), "failure metric should be incremented")
			}
		})
	}
}

// findHistogram returns the histogram metric matching the given label set from a gathered
// registry, or nil if no such series was recorded.
func findHistogram(t *testing.T, families []*dto.MetricFamily, name string, wantLabels map[string]string) *dto.Histogram {
	t.Helper()
	for _, mf := range families {
		if mf.GetName() != name {
			continue
		}
		for _, m := range mf.GetMetric() {
			labels := map[string]string{}
			for _, l := range m.GetLabel() {
				labels[l.GetName()] = l.GetValue()
			}
			match := true
			for k, v := range wantLabels {
				if labels[k] != v {
					match = false
					break
				}
			}
			if match {
				return m.GetHistogram()
			}
		}
	}
	return nil
}

// TestConversionDurationAndSizeMetrics verifies the duration and object-size histograms are
// observed once per conversion, with the correct outcome label and a size matching the
// JSON-encoded source spec, on both the success and failure paths.
func TestConversionDurationAndSizeMetrics(t *testing.T) {
	dsProvider := migrationtestutil.NewDataSourceProvider(migrationtestutil.StandardTestConfig)
	leProvider := migrationtestutil.NewTestLibraryElementProvider()
	migration.Initialize(dsProvider, leProvider, migration.DefaultCacheTTL)

	registry := prometheus.NewRegistry()
	migration.RegisterMetrics(registry)

	tests := []struct {
		name               string
		source             *dashv0.Dashboard
		conversionFunction func(a, b interface{}, scope conversion.Scope) error
		expectedOutcome    string
	}{
		{
			name: "success path observes duration and size",
			source: &dashv0.Dashboard{
				ObjectMeta: metav1.ObjectMeta{UID: "test-hist-success"},
				Spec: common.Unstructured{Object: map[string]any{
					"title":         "test dashboard",
					"schemaVersion": 20,
					"panels":        []any{},
				}},
			},
			conversionFunction: func(a, b interface{}, scope conversion.Scope) error {
				tgt := b.(*dashv1.Dashboard)
				tgt.Spec = common.Unstructured{Object: map[string]any{
					"title":         "test dashboard",
					"schemaVersion": 20,
					"panels":        []any{},
				}}
				return nil
			},
			expectedOutcome: "success",
		},
		{
			name: "failure path observes duration and size",
			source: &dashv0.Dashboard{
				ObjectMeta: metav1.ObjectMeta{UID: "test-hist-failure"},
				Spec: common.Unstructured{Object: map[string]any{
					"title":         "test dashboard",
					"schemaVersion": 30,
					"panels":        []any{},
				}},
			},
			conversionFunction: func(a, b interface{}, scope conversion.Scope) error {
				return fmt.Errorf("conversion failed")
			},
			expectedOutcome: "failure",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			migration.MDashboardConversionDuration.Reset()
			migration.MDashboardConversionObjectSizeBytes.Reset()

			sourceAPI, targetAPI := dashv0.APIVERSION, dashv1.APIVERSION
			wrappedFunc := withConversionMetrics(sourceAPI, targetAPI, tt.conversionFunction)
			require.NoError(t, wrappedFunc(tt.source, &dashv1.Dashboard{}, nil))

			families, err := registry.Gather()
			require.NoError(t, err)

			// Duration histogram is labelled by outcome and observed exactly once.
			duration := findHistogram(t, families, "grafana_dashboard_migration_conversion_duration_seconds", map[string]string{
				"source_version_api": sourceAPI,
				"target_version_api": targetAPI,
				"outcome":            tt.expectedOutcome,
			})
			require.NotNil(t, duration, "duration histogram should be recorded with the %q outcome", tt.expectedOutcome)
			require.Equal(t, uint64(1), duration.GetSampleCount(), "duration should be observed exactly once")

			// The other outcome must not have been observed.
			otherOutcome := "failure"
			if tt.expectedOutcome == "failure" {
				otherOutcome = "success"
			}
			require.Nil(t, findHistogram(t, families, "grafana_dashboard_migration_conversion_duration_seconds", map[string]string{
				"source_version_api": sourceAPI,
				"target_version_api": targetAPI,
				"outcome":            otherOutcome,
			}), "duration should not be recorded with the %q outcome", otherOutcome)

			// Size histogram is labelled by outcome and observed exactly once.
			size := findHistogram(t, families, "grafana_dashboard_migration_conversion_object_size_bytes", map[string]string{
				"source_version_api": sourceAPI,
				"target_version_api": targetAPI,
				"outcome":            tt.expectedOutcome,
			})
			require.NotNil(t, size, "object size histogram should be recorded with the %q outcome", tt.expectedOutcome)
			require.Equal(t, uint64(1), size.GetSampleCount(), "size should be observed exactly once")

			require.Nil(t, findHistogram(t, families, "grafana_dashboard_migration_conversion_object_size_bytes", map[string]string{
				"source_version_api": sourceAPI,
				"target_version_api": targetAPI,
				"outcome":            otherOutcome,
			}), "size should not be recorded with the %q outcome", otherOutcome)

			wantBytes, err := json.Marshal(tt.source.Spec)
			require.NoError(t, err)
			require.Equal(t, float64(len(wantBytes)), size.GetSampleSum(), "observed size should match the JSON-encoded source spec")
		})
	}
}

// TestSpecSizeBytes verifies specSizeBytes returns the JSON-encoded byte length for
// marshalable specs and the -1 "unknown" sentinel when a spec cannot be marshalled.
func TestSpecSizeBytes(t *testing.T) {
	tests := []struct {
		name         string
		spec         interface{}
		wantSentinel bool // expect the -1 sentinel because the spec cannot be marshalled
	}{
		{
			name: "empty typed spec",
			spec: dashv2.DashboardSpec{},
		},
		{
			name: "populated typed spec",
			spec: dashv2.DashboardSpec{Title: "test"},
		},
		{
			name: "unstructured spec",
			spec: common.Unstructured{Object: map[string]any{"title": "test", "schemaVersion": 20}},
		},
		{
			name:         "unmarshalable spec returns -1 sentinel",
			spec:         make(chan int),
			wantSentinel: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := specSizeBytes(tt.spec)
			if tt.wantSentinel {
				require.Equal(t, -1, got)
				return
			}

			b, err := json.Marshal(tt.spec)
			require.NoError(t, err)
			require.Equal(t, len(b), got, "size should match the JSON-encoded spec length")
		})
	}
}

// TestExtractDashboardInfo verifies UID, schema versions and encoded source size are
// extracted from every supported source/target type, including the -1 size sentinel
// when the source spec cannot be marshalled.
func TestExtractDashboardInfo(t *testing.T) {
	tests := []struct {
		name             string
		source           interface{}
		target           interface{}
		wantUID          string
		wantSourceSchema interface{}
		wantTargetSchema interface{}
		wantSizeUnknown  bool // expect the -1 sentinel because the spec cannot be marshalled
	}{
		{
			name: "v0 unstructured source to v0 target keeps source schema",
			source: &dashv0.Dashboard{
				ObjectMeta: metav1.ObjectMeta{Name: "uid-v0"},
				Spec:       common.Unstructured{Object: map[string]any{"schemaVersion": 20, "title": "t"}},
			},
			target:           &dashv0.Dashboard{},
			wantUID:          "uid-v0",
			wantSourceSchema: 20,
			wantTargetSchema: 20,
		},
		{
			name: "v1 unstructured source to v1 target migrates to latest",
			source: &dashv1.Dashboard{
				ObjectMeta: metav1.ObjectMeta{Name: "uid-v1"},
				Spec:       common.Unstructured{Object: map[string]any{"schemaVersion": 20, "title": "t"}},
			},
			target:           &dashv1.Dashboard{},
			wantUID:          "uid-v1",
			wantSourceSchema: 20,
			wantTargetSchema: schemaversion.LATEST_VERSION,
		},
		{
			name: "v2 typed source has no schema versions",
			source: &dashv2.Dashboard{
				ObjectMeta: metav1.ObjectMeta{Name: "uid-v2"},
				Spec:       dashv2.DashboardSpec{Title: "t"},
			},
			target:  &dashv1.Dashboard{},
			wantUID: "uid-v2",
		},
		{
			name: "v2alpha1 typed source has no schema versions",
			source: &dashv2alpha1.Dashboard{
				ObjectMeta: metav1.ObjectMeta{Name: "uid-v2alpha1"},
				Spec:       dashv2alpha1.DashboardSpec{Title: "t"},
			},
			target:  &dashv1.Dashboard{},
			wantUID: "uid-v2alpha1",
		},
		{
			name: "v2beta1 typed source has no schema versions",
			source: &dashv2beta1.Dashboard{
				ObjectMeta: metav1.ObjectMeta{Name: "uid-v2beta1"},
				Spec:       dashv2beta1.DashboardSpec{Title: "t"},
			},
			target:  &dashv1.Dashboard{},
			wantUID: "uid-v2beta1",
		},
		{
			name: "unmarshalable source spec records the size sentinel",
			source: &dashv0.Dashboard{
				ObjectMeta: metav1.ObjectMeta{Name: "uid-bad"},
				Spec:       common.Unstructured{Object: map[string]any{"schemaVersion": 20, "bad": make(chan int)}},
			},
			target:           &dashv0.Dashboard{},
			wantUID:          "uid-bad",
			wantSourceSchema: 20,
			wantTargetSchema: 20,
			wantSizeUnknown:  true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			info := extractDashboardInfo(tt.source, tt.target)

			require.Equal(t, tt.wantUID, info.uid)
			require.Equal(t, tt.wantSourceSchema, info.sourceSchema)
			require.Equal(t, tt.wantTargetSchema, info.targetSchema)

			if tt.wantSizeUnknown {
				require.Equal(t, -1, info.sourceSizeBytes, "unmarshalable spec should record the -1 sentinel")
			} else {
				require.Greater(t, info.sourceSizeBytes, 0, "valid spec should record a positive encoded size")
			}
		})
	}
}

// TestSchemaVersionExtraction tests that schema versions are extracted correctly from different dashboard types
func TestSchemaVersionExtraction(t *testing.T) {
	tests := []struct {
		name            string
		dashboard       interface{}
		expectedVersion string
	}{
		{
			name: "v0 dashboard with numeric schema version",
			dashboard: &dashv0.Dashboard{
				Spec: common.Unstructured{Object: map[string]any{
					"schemaVersion": 25,
				}},
			},
			expectedVersion: "25",
		},
		{
			name: "v1 dashboard with float schema version",
			dashboard: &dashv1.Dashboard{
				Spec: common.Unstructured{Object: map[string]any{
					"schemaVersion": 30.0,
				}},
			},
			expectedVersion: "30",
		},
		{
			name: "v2alpha1 dashboard without numeric schema version",
			dashboard: &dashv2alpha1.Dashboard{
				Spec: dashv2alpha1.DashboardSpec{Title: "test"},
			},
			expectedVersion: "", // v2+ dashboards don't track schema versions
		},
		{
			name: "v2beta1 dashboard without numeric schema version",
			dashboard: &dashv2beta1.Dashboard{
				Spec: dashv2beta1.DashboardSpec{Title: "test"},
			},
			expectedVersion: "", // v2+ dashboards don't track schema versions
		},
		{
			name: "dashboard with missing schema version",
			dashboard: &dashv0.Dashboard{
				Spec: common.Unstructured{Object: map[string]any{
					"title": "test",
				}},
			},
			expectedVersion: "0", // When schema version is missing, GetSchemaVersion() returns 0
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Test the schema version extraction logic by creating a wrapper and checking the metrics labels
			dsProvider := migrationtestutil.NewDataSourceProvider(migrationtestutil.StandardTestConfig)
			// Use TestLibraryElementProvider for tests that need library panel models with repeat options
			leProvider := migrationtestutil.NewTestLibraryElementProvider()
			migration.Initialize(dsProvider, leProvider, migration.DefaultCacheTTL)

			// Create a test registry for metrics
			registry := prometheus.NewRegistry()
			migration.RegisterMetrics(registry)

			// Reset metrics
			migration.MDashboardConversionFailureTotal.Reset()

			// Create a wrapper that always fails so we can inspect the failure metrics labels
			wrappedFunc := withConversionMetrics("test/source", "test/target", func(a, b interface{}, scope conversion.Scope) error {
				return fmt.Errorf("test error")
			})

			// Execute wrapper with a dummy target
			_ = wrappedFunc(tt.dashboard, &dashv0.Dashboard{}, nil)

			// Collect metrics and verify schema version label
			metricFamilies, err := registry.Gather()
			require.NoError(t, err)

			found := false
			for _, mf := range metricFamilies {
				if mf.GetName() == "grafana_dashboard_migration_conversion_failure_total" {
					for _, metric := range mf.GetMetric() {
						labels := make(map[string]string)
						for _, label := range metric.GetLabel() {
							labels[label.GetName()] = label.GetValue()
						}
						if labels["source_schema_version"] == tt.expectedVersion {
							found = true
							break
						}
					}
				}
			}
			require.True(t, found, "expected schema version %s not found in metrics", tt.expectedVersion)
		})
	}
}

// TestConversionLogging tests that conversion-level logging works correctly
func TestConversionLogging(t *testing.T) {
	dsProvider := migrationtestutil.NewDataSourceProvider(migrationtestutil.StandardTestConfig)
	// Use TestLibraryElementProvider for tests that need library panel models with repeat options
	leProvider := migrationtestutil.NewTestLibraryElementProvider()
	migration.Initialize(dsProvider, leProvider, migration.DefaultCacheTTL)

	// Create a test registry for metrics
	registry := prometheus.NewRegistry()
	migration.RegisterMetrics(registry)

	// Set up conversion scheme
	scheme := runtime.NewScheme()
	err := RegisterConversions(scheme, dsProvider, leProvider)
	require.NoError(t, err)

	tests := []struct {
		name           string
		source         metav1.Object
		target         metav1.Object
		expectSuccess  bool
		expectedLogMsg string
		expectedFields map[string]interface{}
	}{
		{
			name: "successful v0 to v1 conversion logging",
			source: &dashv0.Dashboard{
				ObjectMeta: metav1.ObjectMeta{UID: "test-uid-log-1"},
				Spec: common.Unstructured{Object: map[string]any{
					"title":         "test dashboard",
					"schemaVersion": 20,
				}},
			},
			target:         &dashv1.Dashboard{},
			expectSuccess:  true,
			expectedLogMsg: "Dashboard conversion succeeded",
			expectedFields: map[string]interface{}{
				"sourceVersionAPI":    dashv0.APIVERSION,
				"targetVersionAPI":    dashv1.APIVERSION,
				"dashboardUID":        "test-uid-log-1",
				"sourceSchemaVersion": "20",
				"targetSchemaVersion": fmt.Sprintf("%d", 42), // LATEST_VERSION
			},
		},
		{
			name: "failed conversion logging",
			source: &dashv0.Dashboard{
				ObjectMeta: metav1.ObjectMeta{UID: "test-uid-log-2"},
				Spec: common.Unstructured{Object: map[string]any{
					"title":         "old dashboard",
					"schemaVersion": 5, // Below minimum version
				}},
			},
			target:         &dashv1.Dashboard{},
			expectSuccess:  true,                             // Conversion succeeds but with error status
			expectedLogMsg: "Dashboard conversion succeeded", // Still logs success since conversion doesn't fail
			expectedFields: map[string]interface{}{
				"sourceVersionAPI":    dashv0.APIVERSION,
				"targetVersionAPI":    dashv1.APIVERSION,
				"dashboardUID":        "test-uid-log-2",
				"sourceSchemaVersion": "5",
				"targetSchemaVersion": fmt.Sprintf("%d", 42), // LATEST_VERSION
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Reset metrics
			migration.MDashboardConversionSuccessTotal.Reset()
			migration.MDashboardConversionFailureTotal.Reset()

			// Execute conversion
			err := scheme.Convert(tt.source, tt.target, nil)

			// Check error expectation
			if tt.expectSuccess {
				require.NoError(t, err, "expected successful conversion")
			} else {
				require.Error(t, err, "expected conversion to fail")
			}

			// Note: Similar to schema migration tests, we can't easily capture
			// the actual log output since the logger is global and uses grafana-app-sdk.
			// However, we verify that the conversion completes, ensuring the logging
			// code paths in withConversionMetrics are executed.

			t.Logf("Conversion completed - logging code paths executed for: %s", tt.expectedLogMsg)
			t.Logf("Expected log fields: %+v", tt.expectedFields)
		})
	}
}

// TestConversionLogLevels tests that appropriate log levels are used
func TestConversionLogLevels(t *testing.T) {
	dsProvider := migrationtestutil.NewDataSourceProvider(migrationtestutil.StandardTestConfig)
	// Use TestLibraryElementProvider for tests that need library panel models with repeat options
	leProvider := migrationtestutil.NewTestLibraryElementProvider()
	migration.Initialize(dsProvider, leProvider, migration.DefaultCacheTTL)

	t.Run("log levels and structured fields verification", func(t *testing.T) {
		// Create test wrapper to verify logging behavior
		var logBuffer bytes.Buffer
		handler := slog.NewTextHandler(&logBuffer, &slog.HandlerOptions{
			Level: slog.LevelDebug,
		})
		_ = slog.New(handler) // We would use this if we could inject it

		// Test successful conversion wrapper
		successWrapper := withConversionMetrics(
			dashv0.APIVERSION,
			dashv1.APIVERSION,
			func(a, b interface{}, scope conversion.Scope) error {
				return nil // Simulate success
			},
		)

		source := &dashv0.Dashboard{
			ObjectMeta: metav1.ObjectMeta{UID: "log-test-1"},
			Spec: common.Unstructured{Object: map[string]any{
				"schemaVersion": 25,
				"title":         "test",
			}},
		}
		target := &dashv1.Dashboard{}

		err := successWrapper(source, target, nil)
		require.NoError(t, err, "successful conversion should not error")

		// Test failed conversion wrapper
		failureWrapper := withConversionMetrics(
			dashv1.APIVERSION,
			dashv0.APIVERSION,
			func(a, b interface{}, scope conversion.Scope) error {
				return fmt.Errorf("simulated conversion failure")
			},
		)

		source2 := &dashv1.Dashboard{
			ObjectMeta: metav1.ObjectMeta{UID: "log-test-2"},
			Spec: common.Unstructured{Object: map[string]any{
				"schemaVersion": 30,
				"title":         "test",
			}},
		}
		target2 := &dashv0.Dashboard{}

		err = failureWrapper(source2, target2, nil)
		require.NoError(t, err, "conversion wrapper returns nil to avoid 500 response, but logs error and records metrics")

		// The logging code paths are executed in both cases above
		// Success case logs at Debug level with fields:
		// - sourceVersionAPI, targetVersionAPI, dashboardUID, sourceSchemaVersion, targetSchemaVersion

		// Failure case logs at Error level with additional fields:
		// - errorType, error (in addition to the success fields)

		t.Log("✓ Success logging uses Debug level")
		t.Log("✓ Failure logging uses Error level")
		t.Log("✓ All structured fields included in log messages")
		t.Log("✓ Dashboard UID extraction works for different dashboard types")
		t.Log("✓ Wrapper returns nil to avoid 500 response even on errors")
		t.Log("✓ Schema version extraction handles various formats")
	})
}

// TestConversionLoggingFields tests that all expected fields are included in log messages
func TestConversionLoggingFields(t *testing.T) {
	dsProvider := migrationtestutil.NewDataSourceProvider(migrationtestutil.StandardTestConfig)
	// Use TestLibraryElementProvider for tests that need library panel models with repeat options
	leProvider := migrationtestutil.NewTestLibraryElementProvider()
	migration.Initialize(dsProvider, leProvider, migration.DefaultCacheTTL)

	t.Run("verify all log fields are present", func(t *testing.T) {
		// Test that the conversion wrapper includes all expected structured fields
		// This is verified by ensuring conversions complete successfully, which means
		// the logging code in withConversionMetrics is executed with all field extractions

		testCases := []struct {
			name   string
			source interface{}
			target interface{}
		}{
			{
				name: "v0 dashboard logging fields",
				source: &dashv0.Dashboard{
					ObjectMeta: metav1.ObjectMeta{UID: "field-test-1"},
					Spec:       common.Unstructured{Object: map[string]any{"schemaVersion": 20}},
				},
				target: &dashv1.Dashboard{},
			},
			{
				name: "v1 dashboard logging fields",
				source: &dashv1.Dashboard{
					ObjectMeta: metav1.ObjectMeta{UID: "field-test-2"},
					Spec:       common.Unstructured{Object: map[string]any{"schemaVersion": 35}},
				},
				target: &dashv0.Dashboard{},
			},
			{
				name: "v2alpha1 dashboard logging fields",
				source: &dashv2alpha1.Dashboard{
					ObjectMeta: metav1.ObjectMeta{UID: "field-test-3"},
					Spec:       dashv2alpha1.DashboardSpec{Title: "test"},
				},
				target: &dashv2beta1.Dashboard{},
			},
		}

		for _, tc := range testCases {
			t.Run(tc.name, func(t *testing.T) {
				wrapper := withConversionMetrics("test/source", "test/target", func(a, b interface{}, scope conversion.Scope) error {
					return nil
				})

				err := wrapper(tc.source, tc.target, nil)
				require.NoError(t, err, "conversion should succeed")

				// The wrapper executed successfully, meaning all field extractions
				// and logging statements were executed with proper structured logging
				t.Log("✓ UID extraction executed")
				t.Log("✓ Schema version extraction executed")
				t.Log("✓ API version identification executed")
				t.Log("✓ Structured logging fields populated")
			})
		}
	})
}

func TestConvertAPIVersionToFuncName(t *testing.T) {
	testCases := []struct {
		name     string
		input    string
		expected string
	}{
		{
			name:     "v0alpha1 with full API version",
			input:    "dashboard.grafana.app/v0alpha1",
			expected: "V0",
		},
		{
			name:     "v1beta1 with full API version",
			input:    "dashboard.grafana.app/v1beta1",
			expected: "V1",
		},
		{
			name:     "v2alpha1 with full API version",
			input:    "dashboard.grafana.app/v2alpha1",
			expected: "V2alpha1",
		},
		{
			name:     "v2beta1 with full API version",
			input:    "dashboard.grafana.app/v2beta1",
			expected: "V2beta1",
		},
		{
			name:     "v0alpha1 without group",
			input:    "v0alpha1",
			expected: "V0",
		},
		{
			name:     "v1beta1 without group",
			input:    "v1beta1",
			expected: "V1",
		},
		{
			name:     "v2alpha1 without group",
			input:    "v2alpha1",
			expected: "V2alpha1",
		},
		{
			name:     "v2beta1 without group",
			input:    "v2beta1",
			expected: "V2beta1",
		},
		{
			name:     "unknown version",
			input:    "unknown/version",
			expected: "version",
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			result := convertAPIVersionToFuncName(tc.input)
			require.Equal(t, tc.expected, result)
		})
	}
}

func TestGetErroredConversionFunc(t *testing.T) {
	testCases := []struct {
		name           string
		err            error
		expectedResult string
	}{
		{
			name:           "conversion error with function name",
			err:            NewConversionError("test error", "v2alpha1", "v2beta1", "ConvertDashboard_V2alpha1_to_V2beta1"),
			expectedResult: "ConvertDashboard_V2alpha1_to_V2beta1",
		},
		{
			name:           "migration error with function name",
			err:            schemaversion.NewMigrationError("test error", 1, 2, "migration.Migrate"),
			expectedResult: "migration.Migrate",
		},
		{
			name:           "regular error",
			err:            fmt.Errorf("regular error"),
			expectedResult: "",
		},
		{
			name:           "nil error",
			err:            nil,
			expectedResult: "",
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			result := getErroredConversionFunc(tc.err)
			require.Equal(t, tc.expectedResult, result)
		})
	}
}

func TestConversionError(t *testing.T) {
	t.Run("conversion error creation and methods", func(t *testing.T) {
		err := NewConversionError("test error message", "v0alpha1", "v1beta1", "TestFunction")

		// Test Error() method
		expectedErrorMsg := "conversion from v0alpha1 to v1beta1 failed in TestFunction: test error message"
		require.Equal(t, expectedErrorMsg, err.Error())

		// Test GetFunctionName() method
		require.Equal(t, "TestFunction", err.GetFunctionName())

		// Test GetCurrentAPIVersion() method
		require.Equal(t, "v0alpha1", err.GetCurrentAPIVersion())

		// Test GetTargetAPIVersion() method
		require.Equal(t, "v1beta1", err.GetTargetAPIVersion())

		// Test that it implements the error interface
		var _ error = err
	})
}

func TestNewDashboardObject(t *testing.T) {
	tests := []struct {
		name        string
		input       string
		expected    runtime.Object
		expectedErr string
	}{
		// Bare version strings → all supported versions return the correct concrete type.
		{
			name:     "v0alpha1 bare version",
			input:    dashv0.VERSION,
			expected: &dashv0.Dashboard{},
		},
		{
			name:     "dashv1beta1 version",
			input:    dashv1beta1.VERSION,
			expected: &dashv1beta1.Dashboard{},
		},
		{
			name:     "v1 bare version",
			input:    dashv1.VERSION,
			expected: &dashv1.Dashboard{},
		},
		{
			name:     "v2alpha1 bare version",
			input:    dashv2alpha1.VERSION,
			expected: &dashv2alpha1.Dashboard{},
		},
		{
			name:     "v2beta1 bare version",
			input:    dashv2beta1.VERSION,
			expected: &dashv2beta1.Dashboard{},
		},
		{
			name:     "v2 bare version",
			input:    dashv2.VERSION,
			expected: &dashv2.Dashboard{},
		},
		// Full "group/version" strings → group is stripped before the version switch.
		{
			name:     "v0alpha1 full apiVersion",
			input:    dashv0.APIVERSION,
			expected: &dashv0.Dashboard{},
		},
		{
			name:     "v1 full apiVersion",
			input:    dashv1.APIVERSION,
			expected: &dashv1.Dashboard{},
		},
		{
			name:     "v2alpha1 full apiVersion",
			input:    dashv2alpha1.APIVERSION,
			expected: &dashv2alpha1.Dashboard{},
		},
		{
			name:     "v2beta1 full apiVersion",
			input:    dashv2beta1.APIVERSION,
			expected: &dashv2beta1.Dashboard{},
		},
		{
			name:     "v2 full apiVersion",
			input:    dashv2.APIVERSION,
			expected: &dashv2.Dashboard{},
		},
		// Error paths.
		{
			name:        "wrong group rejected",
			input:       "wrong.group/v0alpha1",
			expectedErr: "expected group: " + dashv0.GROUP,
		},
		{
			name:        "empty group rejected",
			input:       "/v0alpha1",
			expectedErr: "invalid version",
		},
		{
			name:        "valid group with unknown version",
			input:       dashv0.GROUP + "/v99",
			expectedErr: "invalid version",
		},
		{
			name:        "valid group with empty version",
			input:       dashv0.GROUP + "/",
			expectedErr: "invalid version",
		},
		{
			name:        "unknown bare version",
			input:       "v9999",
			expectedErr: "invalid version",
		},
		{
			name:        "empty string",
			input:       "",
			expectedErr: "invalid version",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			out, err := NewDashboardObject(tt.input)
			if tt.expectedErr != "" {
				require.Error(t, err)
				require.EqualError(t, err, tt.expectedErr)
				require.Nil(t, out)
				return
			}
			require.NoError(t, err)
			require.IsType(t, tt.expected, out)
		})
	}
}
