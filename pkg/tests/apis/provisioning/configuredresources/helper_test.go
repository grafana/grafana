package configuredresources

import (
	"testing"

	"github.com/grafana/grafana/pkg/tests/apis/provisioning/common"
	"github.com/grafana/grafana/pkg/tests/testinfra"
)

// env declares the supported resources through configuration only. This suite has its own package
// and its own Grafana: a second Grafana in a package with a shared one shares its database on
// MySQL and Postgres, and the other server marks this suite's repositories as unhealthy.
//
// example.grafana.app/Example is added purely through config (it need not be served: admission
// validates the configured descriptor without discovery). playlist is declared but disabled, so
// it must not be accepted for export.
var env = common.NewSharedEnv(
	func(opts *testinfra.GrafanaOpts) {
		opts.ProvisioningResources = []string{
			"folder.grafana.app/Folder:folder",
			"dashboard.grafana.app/Dashboard:folder",
			"example.grafana.app/Example",
			"playlist.grafana.app/Playlist:disabled",
		}
	},
)

func sharedHelper(t *testing.T) *common.ProvisioningTestHelper {
	return common.SharedHelper(t, env)
}

func TestMain(m *testing.M) {
	env.RunTestMain(m)
}
