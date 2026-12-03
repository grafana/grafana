package pluginsources

import (
	"context"
	"io/fs"
	"path/filepath"

	"github.com/grafana/grafana/pkg/plugins"
	"github.com/grafana/grafana/pkg/plugins/config"
	"github.com/grafana/grafana/pkg/plugins/log"
	"github.com/grafana/grafana/pkg/plugins/manager/sources"
	"github.com/grafana/grafana/pkg/setting"
)

type Service struct {
	cfg            *config.PluginManagementCfg
	staticRootPath string
	// staticRootFS is set when the static root comes from setting.Cfg.HomeFS
	// instead of staticRootPath on disk.
	staticRootFS fs.FS

	log log.Logger
}

func ProvideService(cfg *setting.Cfg, pCcfg *config.PluginManagementCfg) *Service {
	s := &Service{
		cfg:            pCcfg,
		staticRootPath: cfg.StaticRootPath,
		log:            log.New("plugin.sources"),
	}
	if staticRootFS, fromHomeFS := cfg.StaticRootFS(); fromHomeFS {
		s.staticRootFS = staticRootFS
	}
	return s
}

func (s *Service) List(_ context.Context) []plugins.PluginSource {
	r := []plugins.PluginSource{ //nolint:prealloc
		s.corePluginSource(),
	}
	r = append(r, s.externalPluginSources()...)
	r = append(r, s.pluginSettingSources()...)
	return r
}

func (s *Service) externalPluginSources() []plugins.PluginSource {
	localSrcs := sources.DirAsLocalSources(s.cfg, s.cfg.PluginsPaths, plugins.ClassExternal, s.log)

	srcs := make([]plugins.PluginSource, len(localSrcs))
	for i, src := range localSrcs {
		srcs[i] = src
	}

	return srcs
}

func (s *Service) pluginSettingSources() []plugins.PluginSource {
	srcs := make([]plugins.PluginSource, 0, len(s.cfg.PluginSettings))
	for _, ps := range s.cfg.PluginSettings {
		path, exists := ps["path"]
		if !exists || path == "" {
			continue
		}
		if s.cfg.DevMode {
			srcs = append(srcs, sources.NewUnsafeLocalSource(plugins.ClassExternal, []string{path}))
		} else {
			srcs = append(srcs, sources.NewLocalSource(plugins.ClassExternal, []string{path}))
		}
	}

	return srcs
}

func (s *Service) corePluginSource() plugins.PluginSource {
	if s.staticRootFS != nil {
		corePlugins, err := fs.Sub(s.staticRootFS, "app/plugins")
		if err == nil {
			return sources.NewIOFSSource(plugins.ClassCore, filepath.Join(s.staticRootPath, "app", "plugins"), corePlugins)
		}
		s.log.Error("Failed to read core plugins from the static root FS", "error", err)
	}
	return sources.NewLocalSource(plugins.ClassCore, s.corePluginPaths())
}

// corePluginPaths provides a list of the Core plugin file system paths
func (s *Service) corePluginPaths() []string {
	datasourcePaths := filepath.Join(s.staticRootPath, "app", "plugins", "datasource")
	panelsPath := filepath.Join(s.staticRootPath, "app", "plugins", "panel")
	return []string{datasourcePaths, panelsPath}
}
