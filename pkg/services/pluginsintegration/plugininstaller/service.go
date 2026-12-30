package plugininstaller

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"runtime"
	"sync"
	"time"

	"github.com/grafana/dskit/services"
	"github.com/grafana/grafana/pkg/infra/log"
	"github.com/grafana/grafana/pkg/plugins"
	"github.com/grafana/grafana/pkg/plugins/repo"
	"github.com/grafana/grafana/pkg/services/pluginsintegration/pluginchecker"
	"github.com/grafana/grafana/pkg/services/pluginsintegration/pluginstore"
	"github.com/grafana/grafana/pkg/setting"
	"github.com/prometheus/client_golang/prometheus"
)

const ServiceName = "plugin.backgroundinstaller"

var (
	installRequestCounter = prometheus.NewCounterVec(prometheus.CounterOpts{
		Namespace: "plugins",
		Name:      "preinstall_total",
		Help:      "The total amount of plugin preinstallations",
	}, []string{"plugin_id", "version"})

	installRequestDuration = prometheus.NewHistogramVec(prometheus.HistogramOpts{
		Namespace: "plugins",
		Name:      "preinstall_duration_seconds",
		Help:      "Plugin preinstallation duration",
		Buckets:   []float64{.005, .01, .025, .05, .1, .25, .5, 1, 2.5, 5, 10, 25, 50, 100},
	}, []string{"plugin_id", "version"})

	once sync.Once
)

type Service struct {
	services.NamedService
	cfg             *setting.Cfg
	log             log.Logger
	pluginInstaller plugins.Installer
	pluginStore     pluginstore.Store
	pluginRepo      repo.Service
	updateChecker   pluginchecker.PluginUpdateChecker
	installComplete chan struct{} // closed when all plugins are installed (used for testing)
}

func ProvideService(
	cfg *setting.Cfg,
	pluginStore pluginstore.Store,
	pluginInstaller plugins.Installer,
	promReg prometheus.Registerer,
	pluginRepo repo.Service,
	updateChecker pluginchecker.PluginUpdateChecker,
) (*Service, error) {
	once.Do(func() {
		promReg.MustRegister(installRequestCounter)
		promReg.MustRegister(installRequestDuration)
	})

	s := &Service{
		log:             log.New(ServiceName),
		cfg:             cfg,
		pluginInstaller: pluginInstaller,
		pluginStore:     pluginStore,
		pluginRepo:      pluginRepo,
		updateChecker:   updateChecker,
		installComplete: make(chan struct{}),
	}

	s.NamedService = services.NewBasicService(s.starting, s.running, nil).WithName(ServiceName)

	return s, nil
}

// IsDisabled disables background installation of plugins.
func (s *Service) IsDisabled() bool {
	return len(s.cfg.PreinstallPluginsAsync) == 0 && len(s.cfg.PreinstallPluginsSync) == 0
}

func (s *Service) shouldUpdate(pluginID, currentVersion string, pluginURL string, latestVersions map[string]string) (string, bool) {
	// If the plugin is installed from a URL, we cannot check for updates as we do not have the version information
	// from the repository. Therefore, we assume that the plugin should be updated if the URL is provided.
	if pluginURL != "" {
		return "", true
	}
	latestVersion, ok := latestVersions[pluginID]
	if !ok {
		return "", false
	}

	return latestVersion, s.updateChecker.CanUpdate(pluginID, currentVersion, latestVersion, true)
}

func (s *Service) latestVersions(ctx context.Context, pluginsToInstall []setting.InstallPlugin) (map[string]string, error) {
	var pluginIDs []string
	for _, installPlugin := range pluginsToInstall {
		if installPlugin.Version != "" || installPlugin.URL != "" {
			continue
		}
		if _, exists := s.pluginStore.Plugin(ctx, installPlugin.ID); exists && !s.cfg.PreinstallAutoUpdate {
			continue
		}
		pluginIDs = append(pluginIDs, installPlugin.ID)
	}
	if len(pluginIDs) == 0 {
		return nil, nil
	}

	versions, err := s.pluginRepo.GetLatestVersions(ctx, pluginIDs, repo.NewCompatOpts(s.cfg.BuildVersion, runtime.GOOS, runtime.GOARCH))
	if err != nil {
		s.log.Error("Failed to get latest plugin versions", "error", err)
		return nil, err
	}

	return versions, nil
}

type statusError interface {
	error
	StatusCode() int
}

func shouldBackOff(err error) bool {
	statusErr, ok := errors.AsType[statusError](err)
	return ok && (statusErr.StatusCode() == http.StatusTooManyRequests || statusErr.StatusCode() >= http.StatusInternalServerError)
}

func isUnavailableVersion(err error) bool {
	return errors.Is(err, repo.ErrVersionUnsupportedBase) || errors.Is(err, repo.ErrVersionNotFoundBase) || errors.Is(err, repo.ErrVersionNotCompatibleBase)
}

func (s *Service) installPlugins(ctx context.Context, pluginsToInstall []setting.InstallPlugin, failOnErr bool) error {
	ctx = repo.WithRequestOrigin(ctx, "preinstall")
	latestVersions, checkErr := s.latestVersions(ctx, pluginsToInstall)
	backOff := !failOnErr && shouldBackOff(checkErr)
	for _, installPlugin := range pluginsToInstall {
		version := installPlugin.Version
		// Check if the plugin is already installed
		p, exists := s.pluginStore.Plugin(ctx, installPlugin.ID)
		if exists {
			// If it's installed, check if we are looking for a specific version
			if p.Info.Version == installPlugin.Version {
				s.log.Debug("Plugin already installed", "pluginId", installPlugin.ID, "version", installPlugin.Version)
				continue
			}
			if installPlugin.Version == "" {
				if !s.cfg.PreinstallAutoUpdate {
					// Skip updating the plugin if auto-update is disabled
					continue
				}
				// The plugin is installed but it's not pinned to a specific version
				// Check if there is a newer version available
				latestVersion, ok := s.shouldUpdate(installPlugin.ID, p.Info.Version, installPlugin.URL, latestVersions)
				if !ok {
					continue
				}
				version = latestVersion
			}
		} else if version == "" {
			version = latestVersions[installPlugin.ID]
		}
		if backOff && installPlugin.URL == "" {
			s.log.Warn("Skipping plugin until the next start, grafana.com is rate limiting or failing", "pluginId", installPlugin.ID)
			continue
		}

		s.log.Info("Installing plugin", "pluginId", installPlugin.ID, "version", version)
		start := time.Now()
		compatOpts := plugins.NewAddOpts(s.cfg.BuildVersion, runtime.GOOS, runtime.GOARCH, installPlugin.URL)
		err := s.pluginInstaller.Add(ctx, installPlugin.ID, version, compatOpts)
		if err != nil && version != installPlugin.Version && isUnavailableVersion(err) {
			if !exists {
				version = installPlugin.Version
			} else {
				info, infoErr := s.pluginRepo.GetPluginArchiveInfo(ctx, installPlugin.ID, "", repo.NewCompatOpts(s.cfg.BuildVersion, runtime.GOOS, runtime.GOARCH))
				if infoErr != nil {
					if !failOnErr && shouldBackOff(infoErr) {
						backOff = true
					}
					s.log.Error("Failed to get plugin info", "pluginId", installPlugin.ID, "error", infoErr)
					continue
				}
				if info.Version == version || !s.updateChecker.CanUpdate(installPlugin.ID, p.Info.Version, info.Version, true) {
					s.log.Info("No installable update for this system", "pluginId", installPlugin.ID, "version", version, "error", err)
					continue
				}
				version = info.Version
			}
			err = s.pluginInstaller.Add(ctx, installPlugin.ID, version, compatOpts)
		}
		if err != nil {
			if _, ok := errors.AsType[plugins.DuplicateError](err); ok {
				s.log.Debug("Plugin already installed", "pluginId", installPlugin.ID, "version", version)
				continue
			}
			if failOnErr {
				// Halt execution in the synchronous scenario
				return fmt.Errorf("failed to install plugin %s@%s: %w", installPlugin.ID, version, err)
			}
			if installPlugin.URL == "" && shouldBackOff(err) {
				backOff = true
			}
			s.log.Error("Failed to install plugin", "pluginId", installPlugin.ID, "version", version, "error", err)
			continue
		}
		elapsed := time.Since(start)
		s.log.Info("Plugin successfully installed", "pluginId", installPlugin.ID, "version", version, "duration", elapsed)
		installRequestDuration.WithLabelValues(installPlugin.ID, version).Observe(elapsed.Seconds())
		installRequestCounter.WithLabelValues(installPlugin.ID, version).Inc()
	}

	return nil
}

func (s *Service) starting(ctx context.Context) error {
	if len(s.cfg.PreinstallPluginsSync) > 0 {
		s.log.Info("Installing plugins", "plugins", s.cfg.PreinstallPluginsSync)
		if err := s.installPlugins(ctx, s.cfg.PreinstallPluginsSync, true); err != nil {
			s.log.Error("Failed to install plugins", "error", err)
			return err
		}
	}
	s.log.Info("Plugins installed", "plugins", s.cfg.PreinstallPluginsSync)
	return nil
}

func (s *Service) running(ctx context.Context) error {
	if len(s.cfg.PreinstallPluginsAsync) > 0 {
		s.log.Info("Installing plugins", "plugins", s.cfg.PreinstallPluginsAsync)
		if err := s.installPlugins(ctx, s.cfg.PreinstallPluginsAsync, false); err != nil {
			s.log.Error("Failed to install plugins", "error", err)
			return err
		}
	}
	close(s.installComplete)
	<-ctx.Done()
	return nil
}

func (s *Service) Run(ctx context.Context) error {
	if err := s.StartAsync(ctx); err != nil {
		return err
	}
	return s.AwaitTerminated(ctx)
}
