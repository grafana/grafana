package dtos

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/grafana/grafana/pkg/setting"
)

func TestNewPreinstalledPluginsDoesNotExposeURL(t *testing.T) {
	async := []setting.InstallPlugin{{ID: "async-app", Version: "1.0.0", URL: "https://user:secret@catalog.example.com/async-app.zip"}}
	sync := []setting.InstallPlugin{{ID: "sync-app", Version: "2.0.0", URL: "https://user:secret@catalog.example.com/sync-app.zip"}}

	res := NewPreinstalledPlugins(async, sync)
	assert.Equal(t, []PreinstalledPlugin{
		{ID: "async-app", Version: "1.0.0"},
		{ID: "sync-app", Version: "2.0.0"},
	}, res)

	b, err := json.Marshal(FrontendSettingsDTO{PluginCatalogPreinstalledPlugins: res})
	require.NoError(t, err)
	assert.NotContains(t, string(b), "secret")
	assert.NotContains(t, string(b), "catalog.example.com")
}
