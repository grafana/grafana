package pluginchecker

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gopkg.in/ini.v1"

	"github.com/grafana/grafana/pkg/setting"
)

func TestIsPreinstalled(t *testing.T) {
	cfg := &setting.Cfg{
		PreinstallPluginsAsync: []setting.InstallPlugin{
			{ID: "plugin1"},
			{ID: "plugin2"},
		},
	}
	preinstall := ProvidePreinstall(cfg)

	assert.True(t, preinstall.IsPreinstalled("plugin1"))
	assert.True(t, preinstall.IsPreinstalled("plugin2"))
	assert.False(t, preinstall.IsPreinstalled("plugin3"))
}

func TestIsPinned(t *testing.T) {
	cfg := &setting.Cfg{
		PreinstallPluginsAsync: []setting.InstallPlugin{
			{ID: "plugin1", Version: "1.0.0"},
			{ID: "plugin2"},
		},
	}
	preinstall := ProvidePreinstall(cfg)

	assert.True(t, preinstall.IsPinned("plugin1"))
	assert.False(t, preinstall.IsPinned("plugin2"))
	assert.False(t, preinstall.IsPinned("plugin3"))
}

type preinstallExpectation struct {
	pluginID       string
	isPreinstalled bool
	isPinned       bool
}

func assertPreinstall(t *testing.T, preinstall *PreinstallImpl, expected []preinstallExpectation) {
	t.Helper()
	for _, e := range expected {
		assert.Equal(t, e.isPreinstalled, preinstall.IsPreinstalled(e.pluginID), "IsPreinstalled(%q)", e.pluginID)
		assert.Equal(t, e.isPinned, preinstall.IsPinned(e.pluginID), "IsPinned(%q)", e.pluginID)
	}
}

func TestProvidePreinstall(t *testing.T) {
	tests := []struct {
		name     string
		async    []setting.InstallPlugin
		sync     []setting.InstallPlugin
		expected []preinstallExpectation
	}{
		{
			name:  "preinstall: with version is pinned, without version is only preinstalled",
			async: []setting.InstallPlugin{{ID: "pinned", Version: "1.0.0"}, {ID: "unpinned"}},
			expected: []preinstallExpectation{
				{pluginID: "pinned", isPreinstalled: true, isPinned: true},
				{pluginID: "unpinned", isPreinstalled: true, isPinned: false},
				{pluginID: "unknown", isPreinstalled: false, isPinned: false},
			},
		},
		{
			name: "preinstall_sync: with version is pinned, without version is only preinstalled",
			sync: []setting.InstallPlugin{{ID: "pinned", Version: "1.0.0"}, {ID: "unpinned"}},
			expected: []preinstallExpectation{
				{pluginID: "pinned", isPreinstalled: true, isPinned: true},
				{pluginID: "unpinned", isPreinstalled: true, isPinned: false},
				{pluginID: "unknown", isPreinstalled: false, isPinned: false},
			},
		},
		{
			name:  "both lists: plugins from each list are read",
			async: []setting.InstallPlugin{{ID: "async-pinned", Version: "1.0.0"}, {ID: "async-unpinned"}},
			sync:  []setting.InstallPlugin{{ID: "sync-pinned", Version: "2.0.0"}, {ID: "sync-unpinned"}},
			expected: []preinstallExpectation{
				{pluginID: "async-pinned", isPreinstalled: true, isPinned: true},
				{pluginID: "async-unpinned", isPreinstalled: true, isPinned: false},
				{pluginID: "sync-pinned", isPreinstalled: true, isPinned: true},
				{pluginID: "sync-unpinned", isPreinstalled: true, isPinned: false},
			},
		},
		{
			name:  "same plugin in both lists: the preinstall_sync entry wins (pinned)",
			async: []setting.InstallPlugin{{ID: "plugin"}},
			sync:  []setting.InstallPlugin{{ID: "plugin", Version: "1.0.0"}},
			expected: []preinstallExpectation{
				{pluginID: "plugin", isPreinstalled: true, isPinned: true},
			},
		},
		{
			name:  "same plugin in both lists: the preinstall_sync entry wins (not pinned)",
			async: []setting.InstallPlugin{{ID: "plugin", Version: "1.0.0"}},
			sync:  []setting.InstallPlugin{{ID: "plugin"}},
			expected: []preinstallExpectation{
				{pluginID: "plugin", isPreinstalled: true, isPinned: false},
			},
		},
		{
			name: "no preinstalled plugins",
			expected: []preinstallExpectation{
				{pluginID: "plugin", isPreinstalled: false, isPinned: false},
			},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			cfg := &setting.Cfg{
				PreinstallPluginsAsync: tc.async,
				PreinstallPluginsSync:  tc.sync,
			}
			assertPreinstall(t, ProvidePreinstall(cfg), tc.expected)
		})
	}
}

// TestProvidePreinstall_FromConfig parses real configuration, because several config paths
// move plugins from preinstall into preinstall_sync without the operator choosing it.
func TestProvidePreinstall_FromConfig(t *testing.T) {
	tests := []struct {
		name             string
		pluginsSection   map[string]string
		gfInstallPlugins string
		expected         []preinstallExpectation
	}{
		{
			name:           "pin in preinstall",
			pluginsSection: map[string]string{"preinstall": "pinned@1.0.0,unpinned"},
			expected: []preinstallExpectation{
				{pluginID: "pinned", isPreinstalled: true, isPinned: true},
				{pluginID: "unpinned", isPreinstalled: true, isPinned: false},
			},
		},
		{
			name:           "pin in preinstall_sync",
			pluginsSection: map[string]string{"preinstall_sync": "pinned@1.0.0,unpinned"},
			expected: []preinstallExpectation{
				{pluginID: "pinned", isPreinstalled: true, isPinned: true},
				{pluginID: "unpinned", isPreinstalled: true, isPinned: false},
			},
		},
		{
			name: "plugin in both lists keeps the pin from preinstall_sync",
			pluginsSection: map[string]string{
				"preinstall":      "plugin",
				"preinstall_sync": "plugin@1.0.0",
			},
			expected: []preinstallExpectation{
				{pluginID: "plugin", isPreinstalled: true, isPinned: true},
			},
		},
		{
			name:             "GF_INSTALL_PLUGINS is migrated to preinstall_sync",
			gfInstallPlugins: "pinned 1.0.0,unpinned",
			expected: []preinstallExpectation{
				{pluginID: "pinned", isPreinstalled: true, isPinned: true},
				{pluginID: "unpinned", isPreinstalled: true, isPinned: false},
			},
		},
		{
			name: "preinstall_async = false moves preinstall to preinstall_sync",
			pluginsSection: map[string]string{
				"preinstall":       "pinned@1.0.0,unpinned",
				"preinstall_async": "false",
			},
			expected: []preinstallExpectation{
				{pluginID: "pinned", isPreinstalled: true, isPinned: true},
				{pluginID: "unpinned", isPreinstalled: true, isPinned: false},
				// A default preinstalled plugin also moves to preinstall_sync.
				{pluginID: "grafana-lokiexplore-app", isPreinstalled: true, isPinned: false},
			},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("GF_INSTALL_PLUGINS", tc.gfInstallPlugins)
			t.Setenv("GF_INSTALL_PLUGINS_FORCE", "")

			iniFile := ini.Empty()
			sec, err := iniFile.NewSection("plugins")
			require.NoError(t, err)
			for k, v := range tc.pluginsSection {
				_, err = sec.NewKey(k, v)
				require.NoError(t, err)
			}
			cfg, err := setting.NewCfgFromINIFileWithoutGlobals(iniFile)
			require.NoError(t, err)

			assertPreinstall(t, ProvidePreinstall(cfg), tc.expected)
		})
	}
}
