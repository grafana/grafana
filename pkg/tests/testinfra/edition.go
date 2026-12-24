package testinfra

import (
	"fmt"
	"os"
	"testing"

	"github.com/grafana/grafana/pkg/buildedition"
)

// IsEnterprise reports the edition supplied by the integration-test runner.
func IsEnterprise(t testing.TB) bool {
	t.Helper()
	edition, err := resolveTestEdition(os.Getenv("GRAFANA_TEST_EDITION"), buildedition.Current())
	if err != nil {
		t.Fatal(err)
	}
	return edition.IsEnterprise()
}

func resolveTestEdition(requested string, compiled buildedition.Edition) (buildedition.Edition, error) {
	edition := buildedition.Edition(requested)
	switch edition {
	case "":
		// Keep direct go test invocations using their existing Wire selection.
		return compiled, nil
	case buildedition.OSS, buildedition.Enterprise, buildedition.Pro:
		if edition != compiled {
			return "", fmt.Errorf("GRAFANA_TEST_EDITION=%q does not match the %q test binary", edition, compiled)
		}
		return edition, nil
	default:
		return "", fmt.Errorf("invalid GRAFANA_TEST_EDITION=%q: want oss, enterprise, or pro", edition)
	}
}
