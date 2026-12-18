package pluginchecker

import "github.com/grafana/grafana/pkg/setting"

type Preinstall interface {
	IsPreinstalled(pluginID string) bool
	IsPinned(pluginID string) bool
}

func ProvidePreinstall(
	cfg *setting.Cfg,
) *PreinstallImpl {
	plugins := make(map[string]setting.InstallPlugin, len(cfg.PreinstallPluginsAsync)+len(cfg.PreinstallPluginsSync))
	for _, p := range cfg.PreinstallPluginsAsync {
		plugins[p.ID] = p
	}
	// Read preinstall_sync last so that its entry wins when a plugin is in both lists.
	// This matches the precedence in the settings parser. GF_INSTALL_PLUGINS and
	// preinstall_async = false also put plugins in this list, so their pins must count too.
	for _, p := range cfg.PreinstallPluginsSync {
		plugins[p.ID] = p
	}
	return &PreinstallImpl{
		plugins: plugins,
	}
}

type PreinstallImpl struct {
	plugins map[string]setting.InstallPlugin
}

func (c *PreinstallImpl) IsPreinstalled(pluginID string) bool {
	_, ok := c.plugins[pluginID]
	return ok
}

func (c *PreinstallImpl) IsPinned(pluginID string) bool {
	if p, ok := c.plugins[pluginID]; ok {
		return p.Version != ""
	}
	return false
}
