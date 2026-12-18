package pluginchecker

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/grafana/grafana/pkg/plugins"
	"github.com/grafana/grafana/pkg/services/pluginsintegration/pluginstore"
	"github.com/grafana/grafana/pkg/services/pluginsintegration/provisionedplugins"
	"github.com/grafana/grafana/pkg/setting"
)

func TestService_IsUpdatable_Preinstalled(t *testing.T) {
	cfg := &setting.Cfg{
		PreinstallPluginsAsync: []setting.InstallPlugin{{ID: "async-pinned", Version: "1.0.0"}, {ID: "async-unpinned"}},
		PreinstallPluginsSync:  []setting.InstallPlugin{{ID: "sync-pinned", Version: "1.0.0"}, {ID: "sync-unpinned"}},
	}
	s := ProvideService(provisionedplugins.NewNoop(), ProvidePreinstall(cfg))

	tests := []struct {
		pluginID string
		expected bool
	}{
		{pluginID: "async-pinned", expected: false},
		{pluginID: "async-unpinned", expected: true},
		{pluginID: "sync-pinned", expected: false},
		{pluginID: "sync-unpinned", expected: true},
		{pluginID: "not-preinstalled", expected: true},
	}
	for _, tc := range tests {
		t.Run(tc.pluginID, func(t *testing.T) {
			p := pluginstore.Plugin{JSONData: plugins.JSONData{ID: tc.pluginID}, Class: plugins.ClassExternal}
			assert.Equal(t, tc.expected, s.IsUpdatable(t.Context(), p))
		})
	}
}
