package meta

import (
	"context"
	"fmt"
	"path"
	"path/filepath"
	"sync"
	"time"

	"github.com/grafana/grafana-app-sdk/logging"

	pluginsv0alpha1 "github.com/grafana/grafana/apps/plugins/pkg/apis/plugins/v0alpha1"
	"github.com/grafana/grafana/pkg/plugins"
	"github.com/grafana/grafana/pkg/plugins/config"
	pluginsLoader "github.com/grafana/grafana/pkg/plugins/manager/loader"
	"github.com/grafana/grafana/pkg/plugins/manager/pipeline/bootstrap"
	"github.com/grafana/grafana/pkg/plugins/manager/pipeline/discovery"
	"github.com/grafana/grafana/pkg/plugins/manager/pipeline/initialization"
	"github.com/grafana/grafana/pkg/plugins/manager/pipeline/termination"
	"github.com/grafana/grafana/pkg/plugins/manager/pipeline/validation"
	"github.com/grafana/grafana/pkg/plugins/manager/signature"
	"github.com/grafana/grafana/pkg/plugins/manager/sources"
	"github.com/grafana/grafana/pkg/plugins/pluginassets"
	"github.com/grafana/grafana/pkg/plugins/pluginerrs"
	"github.com/grafana/grafana/pkg/plugins/pluginscdn"
)

const (
	defaultCoreTTL = 24 * time.Hour
)

// CoreProvider retrieves plugin metadata for core plugins.
type CoreProvider struct {
	loadOnce       sync.Once
	loadErr        error
	loadedPlugins  map[string]pluginsv0alpha1.MetaSpec
	ttl            time.Duration
	loader         pluginsLoader.Service
	staticRootPath string
	logger         logging.Logger
}

type CoreProviderOpts struct {
	// StaticRootPath is a function returning the absolute path to the static root
	// (i.e. the "public/" directory). Core plugins are expected at <StaticRootPath>/app/plugins.
	StaticRootPath func() (string, error)
	// CDNAssets controls whether asset paths are returned relative to StaticRootPath
	// so that the frontend can prepend a CDN domain. Set to true when running in
	// standalone (MT apiserver) mode.
	CDNAssets bool
}

// NewCoreProvider creates a new CoreProvider for core plugins.
func NewCoreProvider(logger logging.Logger, opts CoreProviderOpts) (*CoreProvider, error) {
	staticRootPath, err := opts.StaticRootPath()
	if err != nil {
		logger.Warn("Could not get static root path", "error", err)
		return nil, err
	}

	return NewCoreProviderWithTTL(logger, staticRootPath, opts.CDNAssets, defaultCoreTTL), nil
}

// NewCoreProviderWithTTL creates a new CoreProvider with a custom TTL.
func NewCoreProviderWithTTL(logger logging.Logger, staticRootPath string, cdnAssets bool, ttl time.Duration) *CoreProvider {
	return &CoreProvider{
		loadedPlugins:  make(map[string]pluginsv0alpha1.MetaSpec),
		ttl:            ttl,
		loader:         createLoader(cdnAssets, staticRootPath),
		staticRootPath: staticRootPath,
		logger:         logger,
	}
}

func (p *CoreProvider) Init(ctx context.Context) error {
	p.loadOnce.Do(func() {
		p.loadErr = p.loadPlugins(ctx)
		if p.loadErr != nil {
			p.logger.WithContext(ctx).Error("Could not load core plugins", "error", p.loadErr)
		}
	})
	return p.loadErr
}

// Name returns the name of the provider.
func (p *CoreProvider) Name() string {
	return "core"
}

// Resolve retrieves plugin metadata for core plugins, loading them on first use if Init has not run.
func (p *CoreProvider) Resolve(ctx context.Context, ref PluginRef) Resolution {
	// A broken load says nothing about whether the plugin is core, so it is a failure rather than a miss.
	if err := p.Init(ctx); err != nil {
		return Failed(FailureUnavailable, "init", fmt.Errorf("could not load core plugins: %w", err))
	}

	if meta, found := p.loadedPlugins[ref.ID]; found {
		return Found(meta, p.ttl)
	}
	return Absent("")
}

// loadPlugins discovers and caches all core plugins by fully loading them.
// Returns an error if the plugins path cannot be found or if plugin loading fails.
// Resolve reports it as a failure.
func (p *CoreProvider) loadPlugins(ctx context.Context) error {
	pluginsPath := filepath.Join(p.staticRootPath, "app", "plugins")
	src := sources.NewLocalSource(plugins.ClassCore, []string{pluginsPath})
	loadedPlugins, err := p.loader.Load(ctx, src)
	if err != nil {
		return err
	}

	if len(loadedPlugins) == 0 {
		p.logger.WithContext(ctx).Warn("No core plugins found during loading")
		return nil
	}

	for _, plugin := range loadedPlugins {
		metaSpec := pluginToMetaSpec(plugin)
		p.loadedPlugins[plugin.ID] = metaSpec
	}

	return nil
}

// createLoader creates a loader service configured for core plugins.
func createLoader(cdnAssets bool, staticRootPath string) pluginsLoader.Service {
	cfg := &config.PluginManagementCfg{}
	d := discovery.New(cfg, discovery.Opts{
		FilterFuncs: []discovery.FilterFunc{
			// Allow all plugin types for core plugins
		},
	})
	b := bootstrap.New(cfg, bootstrap.Opts{
		ConstructFunc: bootstrap.DefaultConstructFunc(cfg, signature.DefaultCalculator(cfg), newAssetProvider(cdnAssets, staticRootPath)),
		DecorateFuncs: []bootstrap.DecorateFunc{
			bootstrap.LoadingStrategyDecorateFunc(cfg, pluginscdn.ProvideService(cfg)),
		}, // no decoration required for metadata
	})
	v := validation.New(cfg, validation.Opts{
		ValidateFuncs: []validation.ValidateFunc{
			// Skip validation for core plugins - they're trusted
		},
	})
	i := initialization.New(cfg, initialization.Opts{
		InitializeFuncs: []initialization.InitializeFunc{
			// Skip initialization - we only need metadata, not running plugins
		},
	})
	t, _ := termination.New(cfg, termination.Opts{
		TerminateFuncs: []termination.TerminateFunc{
			// No termination needed for metadata-only loading
		},
	})

	et := pluginerrs.ProvideErrorTracker()

	return pluginsLoader.New(cfg, d, b, v, i, t, et)
}

type assetProvider struct {
	// cdnAssets controls whether to return paths relative to staticRootPath (CDN)
	// or in "plugins/<id>/..." format (on-prem, frontend prepends "public/").
	cdnAssets bool
	// staticRootPath is the absolute path to the static root ("public/" directory).
	staticRootPath string
}

func newAssetProvider(cdnAssets bool, staticRootPath string) *assetProvider {
	return &assetProvider{cdnAssets: cdnAssets, staticRootPath: staticRootPath}
}

func (p *assetProvider) Module(pi pluginassets.PluginInfo) (string, error) {
	if filepath.Base(pi.FS.Base()) != "dist" {
		return path.Join("core:plugin", filepath.Base(pi.FS.Base())), nil
	}

	return p.AssetPath(pi, "module.js")
}

func (p *assetProvider) AssetPath(pi pluginassets.PluginInfo, assetPath ...string) (string, error) {
	if !p.cdnAssets {
		// frontend will prepend `public/` instead
		return path.Join("plugins", pi.JsonData.ID, path.Join(assetPath...)), nil
	}
	absPath := filepath.Join(pi.FS.Base(), filepath.Join(assetPath...))
	rel, err := filepath.Rel(p.staticRootPath, absPath)
	if err != nil {
		return absPath, nil
	}
	return filepath.ToSlash(rel), nil
}
