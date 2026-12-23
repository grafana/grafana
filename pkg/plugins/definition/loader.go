package definition

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"

	"github.com/grafana/grafana-app-sdk/app"
	appmanifestV1alpha1 "github.com/grafana/grafana-app-sdk/app/appmanifest/v1alpha1"
	appmanifestV1alpha2 "github.com/grafana/grafana-app-sdk/app/appmanifest/v1alpha2"
	"github.com/grafana/grafana-plugin-sdk-go/backend"
	"github.com/grafana/grafana-plugin-sdk-go/experimental/pluginschema"
	"github.com/grafana/grafana-plugin-sdk-go/v3/manifest"
	"github.com/grafana/grafana-plugin-sdk-go/v3/manifest/manifestio"
	"github.com/grafana/grafana/pkg/plugins"
	"github.com/grafana/grafana/pkg/plugins/manager/sources"
)

// appSDKManifestFile is the statically-named file, read from the root of an app plugin's
// bundle, that holds the plugin's app-sdk manifest (an AppManifest custom resource).
const appSDKManifestFile = "app-sdk-manifest.json"

// pluginAPIManifestFile is the PluginManifest, read from the root of a plugin's
// bundle, that declares every API group the plugin owns. It takes precedence
// over appSDKManifestFile, which holds a single AppManifest.
const pluginAPIManifestFile = "plugin.api.json"

type Options struct {
	// Limit which plugins we are looking for
	Filter func(plugins.JSONData) bool

	// Load the experimental schema structures
	// NOTE: these will eventually be represented in something like AppManifest
	Schemas bool

	// Fill in Manifests and Settings, the APIs the plugin declares as app
	// manifests. The PluginManifest is loaded whatever this says.
	AppManifest bool
}

func LoadPluginDefinition(ctx context.Context, pluginSources sources.Registry, opts Options) ([]PluginDefinition, error) {
	var pluginInfo []PluginDefinition

	if opts.Filter == nil {
		// Keep all plugins
		opts.Filter = func(j plugins.JSONData) bool { return true }
	}

	// It's possible that the same plugin will be found in different sources.
	// Registering the same plugin twice in the API is Probably A Bad Thing,
	// so this map keeps track of uniques, so we can skip duplicates.
	var uniquePlugins = map[string]bool{}

	for _, pluginSource := range pluginSources.List(ctx) {
		res, err := pluginSource.Discover(ctx)
		if err != nil {
			return nil, err
		}
		for _, p := range res {
			if opts.Filter(p.Primary.JSONData) {
				if _, found := uniquePlugins[p.Primary.JSONData.ID]; found {
					backend.Logger.Info("Found duplicate plugin when registering API groups", "pluginId", p.Primary.JSONData.ID)
					continue
				}
				info, err := loadInfo(p.Primary.FS, p.Primary.JSONData, opts)
				if err != nil {
					return nil, err
				}
				uniquePlugins[info.JSONData.ID] = true
				pluginInfo = append(pluginInfo, info)
			}

			for _, child := range p.Children {
				if opts.Filter(child.JSONData) {
					if _, found := uniquePlugins[child.JSONData.ID]; found {
						backend.Logger.Info("Found duplicate plugin when registering API groups", "pluginId", child.JSONData.ID)
						continue
					}

					info, err := loadInfo(child.FS, child.JSONData, opts)
					if err != nil {
						return nil, err
					}
					uniquePlugins[info.JSONData.ID] = true
					pluginInfo = append(pluginInfo, info)
				}
			}
		}
	}
	return pluginInfo, nil
}

func loadInfo(rootfs fs.FS, jsondata plugins.JSONData, opts Options) (PluginDefinition, error) {
	info := PluginDefinition{
		JSONData: jsondata,
	}

	loadAPIs(rootfs, &info)

	if opts.Schemas {
		fss, err := fs.Sub(rootfs, "schema")
		if err != nil {
			return info, fmt.Errorf("error accessing plugin fs %s: %w", jsondata.ID, err)
		}

		p := pluginschema.NewSchemaProvider(fss)
		schema, err := p.Get("v0alpha1")
		if err != nil {
			return info, fmt.Errorf("error loading schema %s: %w", jsondata.ID, err)
		}
		if !schema.IsZero() {
			info.Schemas = map[string]*pluginschema.PluginSchema{
				"v0alpha1": schema,
			}
		}
	}

	// The settings API is built from the schemas too, so this comes last.
	if err := info.completePluginManifest(); err != nil {
		warnOnce("Parts of the plugin manifest are not served", jsondata.ID, err)
	}
	if !opts.AppManifest {
		info.Manifests, info.Settings = nil, nil
	}
	return info, nil
}

// loadAPIs reads the APIs a plugin declares into info. A malformed manifest
// must not take down every other plugin's API: this runs during server startup
// via DI, so the plugin is served without its manifest kinds instead of
// failing the whole load.
func loadAPIs(rootfs fs.FS, info *PluginDefinition) {
	id := info.JSONData.ID
	plugin, err := LoadPluginManifest(rootfs, id)
	switch {
	case err != nil:
		backend.Logger.Error("Skipping invalid plugin manifest", "pluginId", id, "error", err)
		return
	case plugin != nil:
		info.Plugin = plugin
		if err := info.ApplyPluginManifest(); err != nil {
			backend.Logger.Error("Skipping invalid plugin manifest", "pluginId", id, "error", err)
			info.Plugin = nil
		}
		return
	}

	manifest, err := LoadManifest(rootfs)
	if err != nil {
		backend.Logger.Error("Skipping invalid app manifest", "pluginId", id, "error", err)
	}
	if manifest != nil && manifest.Group == id {
		// It describes the settings API, not an API of its own.
		info.Settings = manifest
	} else if manifest != nil {
		info.Manifests = append(info.Manifests, manifest)
	}
	// Every plugin has a PluginManifest, whatever it ships. What cannot be
	// converted is left out of it, and readers of the other fields still see it.
	var errs []error
	if info.Plugin, errs = convertPluginManifest(*info); len(errs) > 0 {
		warnOnce("Parts of the plugin's app manifests are left out of its plugin manifest", id, errors.Join(errs...))
	}
}

// LoadManifests returns the API groups a plugin ships at the root of its files.
// plugin.api.json wins when present, with one manifest per API group. Otherwise
// it falls back to the single AppManifest in app-sdk-manifest.json. It returns
// nil if the plugin has neither. A plugin.api.json that cannot be read is an
// error, even when app-sdk-manifest.json is valid: the two must not silently
// disagree about which APIs the plugin serves.
func LoadManifests(rootfs fs.FS, pluginID string) ([]*app.ManifestData, error) {
	raw, err := readRootFile(rootfs, pluginAPIManifestFile)
	if err != nil {
		return nil, err
	}
	if raw != nil {
		pm, err := readPluginManifest(raw, pluginID)
		if err == nil {
			var manifests []*app.ManifestData
			if manifests, err = appManifests(pm); err == nil {
				return manifests, nil
			}
		}
		return nil, fmt.Errorf("%s: %w", pluginAPIManifestFile, err)
	}

	manifest, err := LoadManifest(rootfs)
	if err != nil || manifest == nil {
		return nil, err
	}
	return []*app.ManifestData{manifest}, nil
}

// LoadManifest returns the app-sdk manifest a plugin ships at the root of its
// files as app-sdk-manifest.json, or nil if it has none. It does not read
// plugin.api.json: use LoadManifests for that.
func LoadManifest(rootfs fs.FS) (*app.ManifestData, error) {
	raw, err := readRootFile(rootfs, appSDKManifestFile)
	if err != nil || raw == nil {
		return nil, err
	}
	manifest, err := ParseManifest(raw)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", appSDKManifestFile, err)
	}
	return manifest, nil
}

// readRootFile returns the content of name, or nil if the file does not exist.
func readRootFile(rootfs fs.FS, name string) ([]byte, error) {
	f, err := rootfs.Open(name)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil, nil
		}
		return nil, fmt.Errorf("opening %s: %w", name, err)
	}
	defer f.Close() //nolint:errcheck

	raw, err := io.ReadAll(f)
	if err != nil {
		return nil, fmt.Errorf("reading %s: %w", name, err)
	}
	if raw == nil {
		raw = []byte{}
	}
	return raw, nil
}

// LoadPluginManifest returns the PluginManifest a plugin ships at the root of
// its files as plugin.api.json, or nil if it has none.
func LoadPluginManifest(rootfs fs.FS, pluginID string) (*manifest.PluginManifest, error) {
	raw, err := readRootFile(rootfs, pluginAPIManifestFile)
	if err != nil || raw == nil {
		return nil, err
	}
	pm, err := readPluginManifest(raw, pluginID)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", pluginAPIManifestFile, err)
	}
	return &pm, nil
}

// readPluginManifest decodes the PluginManifest a plugin ships as
// plugin.api.json. The SDK validates it.
func readPluginManifest(raw []byte, pluginID string) (manifest.PluginManifest, error) {
	pm, err := manifestio.Read(bytes.NewReader(raw))
	if err != nil {
		return manifest.PluginManifest{}, err
	}
	if pm.ID != pluginID {
		return manifest.PluginManifest{}, fmt.Errorf("manifest plugin ID %q does not match installed plugin %q", pm.ID, pluginID)
	}
	return pm, nil
}

// ParseManifest decodes the app-sdk AppManifest a plugin ships as
// app-sdk-manifest.json.
//
// The schema differs between versions (v1alpha1 kinds carry "schema", v1alpha2
// carries "schemas") and json decoding would silently drop the mismatched
// field, so dispatch on the declared apiVersion and reject anything we cannot
// faithfully decode -- including a manifest that declares no apiVersion.
func ParseManifest(raw []byte) (*app.ManifestData, error) {
	var meta struct {
		APIVersion string `json:"apiVersion"`
	}
	if err := json.Unmarshal(raw, &meta); err != nil {
		return nil, fmt.Errorf("decoding AppManifest CR: %w", err)
	}

	var manifest app.ManifestData
	var err error
	switch meta.APIVersion {
	case "apps.grafana.app/v1alpha2":
		var cr appmanifestV1alpha2.AppManifest
		if err := json.Unmarshal(raw, &cr); err != nil {
			return nil, fmt.Errorf("decoding AppManifest CR (%s): %w", meta.APIVersion, err)
		}
		manifest, err = cr.Spec.ToManifestData()
	case "apps.grafana.app/v1alpha1":
		var cr appmanifestV1alpha1.AppManifest
		if err := json.Unmarshal(raw, &cr); err != nil {
			return nil, fmt.Errorf("decoding AppManifest CR (%s): %w", meta.APIVersion, err)
		}
		manifest, err = cr.Spec.ToManifestData()
	default:
		return nil, fmt.Errorf("unsupported AppManifest apiVersion %q", meta.APIVersion)
	}
	if err != nil {
		return nil, fmt.Errorf("converting AppManifestSpec to ManifestData: %w", err)
	}
	MigrateDeprecatedRoutes(&manifest)
	return &manifest, nil
}
