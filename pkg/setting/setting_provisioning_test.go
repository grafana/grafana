package setting

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestReadClassicProvisioningDashboardsWaitForReady(t *testing.T) {
	for _, tc := range []struct {
		name     string
		config   string
		expected bool
	}{
		{name: "defaults to off"},
		{name: "enabled", config: "[classic_provisioning]\ndashboards_wait_for_ready = true\n", expected: true},
		{name: "disabled", config: "[classic_provisioning]\ndashboards_wait_for_ready = false\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg, err := NewCfgFromBytes([]byte(tc.config))
			require.NoError(t, err)
			assert.Equal(t, tc.expected, cfg.ClassicProvisioningDashboardsWaitForReady)
		})
	}

	t.Run("environment overrides the default", func(t *testing.T) {
		t.Setenv("GF_CLASSIC_PROVISIONING_DASHBOARDS_WAIT_FOR_READY", "true")
		cfg := NewCfg()
		require.NoError(t, cfg.Load(CommandLineArgs{HomePath: "../../"}))
		assert.True(t, cfg.ClassicProvisioningDashboardsWaitForReady)
	})
}

func TestReadProvisioningResources(t *testing.T) {
	t.Run("defaults when [provisioning] resources is unset", func(t *testing.T) {
		cfg, err := NewCfgFromBytes([]byte(``))
		require.NoError(t, err)

		assert.Equal(t, []string{
			"folder.grafana.app/Folder:folder",
			"dashboard.grafana.app/Dashboard:folder",
			"dashboard.grafana.app/LibraryPanel:folder:disabled",
			"playlist.grafana.app/Playlist:disabled",
		}, cfg.ProvisioningResources)
	})

	t.Run("parses the comma-separated token list", func(t *testing.T) {
		iniContent := `
[provisioning]
resources = dashboard.grafana.app/Dashboard:folder, playlist.grafana.app/Playlist
`
		cfg, err := NewCfgFromBytes([]byte(iniContent))
		require.NoError(t, err)

		assert.Equal(t, []string{
			"dashboard.grafana.app/Dashboard:folder",
			"playlist.grafana.app/Playlist",
		}, cfg.ProvisioningResources)
	})
}

func TestReadProvisioningResourceListerPageSize(t *testing.T) {
	t.Run("absent reads as zero, which the reader maps to its default", func(t *testing.T) {
		cfg, err := NewCfgFromBytes([]byte(``))
		require.NoError(t, err)

		assert.Zero(t, cfg.ProvisioningResourceListerPageSize)
	})

	t.Run("reads the key", func(t *testing.T) {
		cfg, err := NewCfgFromBytes([]byte("[provisioning]\nresource_lister_page_size = 50\n"))
		require.NoError(t, err)

		assert.Equal(t, int64(50), cfg.ProvisioningResourceListerPageSize)
	})
}

func TestReadProvisioningSettings_FolderCountsEnabled(t *testing.T) {
	t.Run("defaults to off", func(t *testing.T) {
		cfg, err := NewCfgFromBytes([]byte(``))
		require.NoError(t, err)

		assert.False(t, cfg.ProvisioningFolderCountsEnabled)
	})

	t.Run("reads the key", func(t *testing.T) {
		cfg, err := NewCfgFromBytes([]byte("[provisioning]\nfolder_counts_enabled = true\n"))
		require.NoError(t, err)

		assert.True(t, cfg.ProvisioningFolderCountsEnabled)
	})
}

func TestReadProvisioningSettings_RouterClient(t *testing.T) {
	t.Run("defaults to off", func(t *testing.T) {
		cfg, err := NewCfgFromBytes([]byte(``))
		require.NoError(t, err)

		assert.False(t, cfg.ProvisioningRouterClient)
	})

	t.Run("reads the key", func(t *testing.T) {
		cfg, err := NewCfgFromBytes([]byte("[provisioning]\nrouter_client = true\n"))
		require.NoError(t, err)

		assert.True(t, cfg.ProvisioningRouterClient)
	})
}
