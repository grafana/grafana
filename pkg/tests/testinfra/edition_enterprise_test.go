//go:build enterprise || pro

package testinfra

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/grafana/grafana/pkg/setting"
)

func TestEnterpriseEditionBeforeStartup(t *testing.T) {
	// Suites choose fixtures before testinfra starts the server.
	require.True(t, setting.IsEnterprise)

	cfg, err := setting.NewCfgFromArgs(setting.CommandLineArgs{HomePath: "../../.."})
	require.NoError(t, err)
	require.True(t, cfg.IsEnterprise)
}
