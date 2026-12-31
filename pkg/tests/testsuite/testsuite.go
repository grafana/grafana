package testsuite

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/open-feature/go-sdk/openfeature"
	"github.com/stretchr/testify/require"
	"k8s.io/kube-openapi/pkg/spec3"

	searchv0 "github.com/grafana/grafana/pkg/apis/search/v0alpha1"
	"github.com/grafana/grafana/pkg/infra/db"
	"github.com/grafana/grafana/pkg/registry/apis/search"
	"github.com/grafana/grafana/pkg/storage/unified/resource"
)

func Run(m *testing.M) {
	db.SetupTestDB()
	code := m.Run()
	db.CleanupTestDB()
	os.Exit(code)
}

// FindTestLicense locates the Enterprise license fixture in either checkout layout.
func FindTestLicense(rootDir string) string {
	for _, candidate := range []string{
		filepath.Join(rootDir, "pkg", "extensions", "apiserver", "testdata", "valid", "license.jwt"),
		filepath.Join(rootDir, "..", "grafana-enterprise", "pkg", "apiserver", "testdata", "valid", "license.jwt"),
	} {
		if _, err := os.Stat(candidate); err == nil {
			return candidate
		}
	}
	return ""
}

// suiteFeatureProvider is set once by TestMain before any tests start.
var suiteFeatureProvider openfeature.FeatureProvider

// SetSuiteFeatureProvider installs the feature provider for a test suite.
// Call it from TestMain before m.Run.
func SetSuiteFeatureProvider(provider openfeature.FeatureProvider) error {
	if err := installFeatureProvider(provider); err != nil {
		return err
	}
	suiteFeatureProvider = provider
	return nil
}

// FeatureProviderCleanup restores the suite provider if it is active now.
// Call it before starting a full Grafana server, then run the returned
// function after shutdown. Other suites keep their existing provider behavior.
func FeatureProviderCleanup() func() {
	provider := suiteFeatureProvider
	if provider == nil || openfeature.ProviderMetadata().Name != provider.Metadata().Name {
		return func() {}
	}

	return func() {
		if err := installFeatureProvider(provider); err != nil {
			panic(fmt.Errorf("restore suite feature provider: %w", err))
		}
	}
}

func installFeatureProvider(provider openfeature.FeatureProvider) error {
	if err := openfeature.SetProviderAndWait(provider); err != nil {
		return err
	}
	openfeature.SetEvaluationContext(openfeature.EvaluationContext{})
	return nil
}

// NormalizeOpenAPISnapshot removes build and distribution metadata from a snapshot.
func NormalizeOpenAPISnapshot(t *testing.T, api *spec3.OpenAPI, raw []byte) string {
	t.Helper()
	var err error
	body := raw

	// Clear the plugin version and build stamp from snapshot
	if v, ok := api.Info.Extensions["x-grafana-plugin"]; ok && v != nil {
		if pluginInfo, ok := v.(map[string]any); ok {
			delete(pluginInfo, "version")
			delete(pluginInfo, "build")

			body, err = api.MarshalJSON()
			require.NoError(t, err)
		}
	}

	// Types a distribution adds to the global search are named apart, so this
	// snapshot covers only what every build serves.
	if dropAddedGlobalSearchTypes(api) {
		body, err = api.MarshalJSON()
		require.NoError(t, err)
	}

	var prettyJSON bytes.Buffer
	err = json.Indent(&prettyJSON, body, "", "  ")
	require.NoError(t, err)
	// The extension is served so unknown fields are kept, but the API client
	// generator ignores it and relies on the additionalProperties next to it, so
	// it stays out of the snapshots the clients are built from.
	// TODO: remove once the client generator understands the extension.
	pretty := dropPreserveUnknownFields(prettyJSON.String())
	return pretty
}

// globalSearchPath is the global search route as the search group's OpenAPI
// spec names it.
const globalSearchPath = "/apis/" + searchv0.APIVERSION + "/namespaces/{namespace}/" + resource.GlobalSearchResource + "/" + searchv0.SearchPathSegment

// dropAddedGlobalSearchTypes removes the final paragraph of the global search
// description when it names the types a distribution adds, and reports whether
// it did. Nothing else is touched, so the snapshot still catches any other
// change to that description or to another route.
func dropAddedGlobalSearchTypes(api *spec3.OpenAPI) bool {
	if api == nil || api.Paths == nil {
		return false
	}
	path := api.Paths.Paths[globalSearchPath]
	if path == nil || path.Post == nil {
		return false
	}
	description := path.Post.Description
	last := strings.LastIndex(description, "\n\n")
	if last < 0 || !strings.HasPrefix(description[last+len("\n\n"):], search.GlobalSearchDeploymentTypesPrefix) {
		return false
	}
	path.Post.Description = description[:last]
	return true
}

var (
	emptyAdditionalProperties = regexp.MustCompile(`("model": \{\n\s*"type": "object",\n\s*)"additionalProperties": true,\n\s*"x-kubernetes-preserve-unknown-fields": true`)
	unstructuredSchema        = regexp.MustCompile(`((?:Unstructured|jsonData|valueListDefinition|properties)": \{\n(?:\s*"description": "[^\n]*",\n)?\s*"type": "object",\n\s*"additionalProperties": true,\n\s*)"x-kubernetes-preserve-unknown-fields"`)
	// preserveUnknownFieldsMiddle matches the extension followed by more keys.
	preserveUnknownFieldsMiddle = regexp.MustCompile(`\n\s*"x-kubernetes-preserve-unknown-fields": true,`)
	// preserveUnknownFieldsLast matches the extension as the final key, along with
	// the comma on the key before it.
	preserveUnknownFieldsLast = regexp.MustCompile(`,\n\s*"x-kubernetes-preserve-unknown-fields": true(\n\s*\})`)
)

// dropPreserveUnknownFields removes x-kubernetes-preserve-unknown-fields from an
// indented OpenAPI document without reordering its keys.
func dropPreserveUnknownFields(pretty string) string {
	// app-sdk publishes "additionalProperties: {}" the same way as "true", so the
	// alert rule expression model, which has always been the former, is put back.
	pretty = emptyAdditionalProperties.ReplaceAllString(pretty, `${1}"additionalProperties": {}`)
	// Hand-written schemas (Unstructured, datasource jsonData, queries valueListDefinition and properties) have always declared
	// the extension themselves.
	pretty = unstructuredSchema.ReplaceAllString(pretty, "${1}@@keep@@")
	pretty = preserveUnknownFieldsMiddle.ReplaceAllString(pretty, "")
	pretty = preserveUnknownFieldsLast.ReplaceAllString(pretty, "$1")
	return strings.ReplaceAll(pretty, "@@keep@@", `"x-kubernetes-preserve-unknown-fields"`)
}
