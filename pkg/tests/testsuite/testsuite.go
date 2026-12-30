package testsuite

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/open-feature/go-sdk/openfeature"

	"github.com/grafana/grafana/pkg/infra/db"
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
