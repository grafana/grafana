package repo

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"path"
	"strings"

	"github.com/grafana/grafana/pkg/plugins/config"
	"github.com/grafana/grafana/pkg/plugins/log"
)

const (
	getPluginsInfoMaxPlugins = 50
)

type Manager struct {
	client *Client

	log log.PrettyLogger
}

func ProvideService(cfg *config.PluginManagementCfg) (*Manager, error) {
	baseURL, err := url.JoinPath(cfg.GrafanaComAPIURL, "/plugins")
	if err != nil {
		return nil, err
	}

	return NewManager(ManagerCfg{
		SkipTLSVerify:      false,
		BaseURL:            baseURL,
		Logger:             log.NewPrettyLogger("plugin.repository"),
		GrafanaComAPIToken: cfg.GrafanaComAPIToken,
		GrafanaEdition:     cfg.GrafanaEdition,
	}), nil
}

type ManagerCfg struct {
	SkipTLSVerify      bool
	BaseURL            string
	GrafanaComAPIToken string
	// GrafanaEdition is sent to grafana.com as the grafana-edition header. Left empty, no header is sent.
	GrafanaEdition string
	Logger         log.PrettyLogger
}

func NewManager(cfg ManagerCfg) *Manager {
	client := NewClient(cfg.SkipTLSVerify, cfg.GrafanaComAPIToken, cfg.BaseURL, cfg.Logger)
	client.grafanaEdition = cfg.GrafanaEdition
	return &Manager{
		client: client,
		log:    cfg.Logger,
	}
}

// GetPluginArchive fetches the requested plugin archive
func (m *Manager) GetPluginArchive(ctx context.Context, pluginID, version string, compatOpts CompatOpts) (*PluginArchive, error) {
	dlOpts, err := m.GetPluginArchiveInfo(ctx, pluginID, version, compatOpts)
	if err != nil {
		return nil, err
	}

	return m.client.Download(ctx, dlOpts.URL, dlOpts.Checksum, compatOpts)
}

// GetPluginArchiveByURL fetches the requested plugin archive from the provided `pluginZipURL`
func (m *Manager) GetPluginArchiveByURL(ctx context.Context, pluginZipURL string, compatOpts CompatOpts) (*PluginArchive, error) {
	return m.client.Download(ctx, pluginZipURL, "", compatOpts)
}

// GetPluginArchiveInfo returns the options for downloading the requested plugin (with optional `version`)
func (m *Manager) GetPluginArchiveInfo(ctx context.Context, pluginID, version string, compatOpts CompatOpts) (*PluginArchiveInfo, error) {
	v, err := m.PluginVersion(ctx, pluginID, version, compatOpts)
	if err != nil {
		return nil, err
	}

	return &PluginArchiveInfo{
		Version:  v.Version,
		Checksum: v.Checksum,
		URL:      m.downloadURL(pluginID, v.Version),
	}, nil
}

// PluginVersion will return plugin version based on the requested information
func (m *Manager) PluginVersion(ctx context.Context, pluginID, version string, compatOpts CompatOpts) (VersionData, error) {
	if version != "" {
		if v, ok := m.specificPluginVersion(ctx, pluginID, version, compatOpts); ok {
			if err := corePluginError(pluginID, v); err != nil {
				return VersionData{}, err
			}
			return v, nil
		}
		// The requested version couldn't be used directly, so fall through to
		// the version listing, which reproduces the existing error behavior.
	}

	versions, err := m.grafanaCompatiblePluginVersions(ctx, pluginID, compatOpts)
	if err != nil {
		return VersionData{}, err
	}

	compatibleVer, err := SelectSystemCompatibleVersion(m.log, versions, pluginID, version, compatOpts)
	if err != nil {
		return VersionData{}, err
	}

	if err = corePluginError(pluginID, compatibleVer); err != nil {
		return VersionData{}, err
	}

	return compatibleVer, nil
}

func corePluginError(pluginID string, v VersionData) error {
	isGrafanaCorePlugin := strings.HasPrefix(v.URL, "https://github.com/grafana/grafana/tree/main/public/app/plugins/")
	_, hasAnyArch := v.Arch["any"]
	if isGrafanaCorePlugin && hasAnyArch {
		// Trying to install a coupled core plugin
		return ErrCorePlugin(pluginID)
	}
	return nil
}

// specificPluginVersion optimistically fetches the requested version from
// /api/plugins/$pluginID/versions/$version, which is much cheaper for the
// backend than the full version listing. It returns false whenever the
// version can't be used directly, so the caller falls back to the listing.
// The version listing only contains active versions, so any other status
// must be rejected here to keep hidden versions uninstallable.
func (m *Manager) specificPluginVersion(ctx context.Context, pluginID, version string, compatOpts CompatOpts) (VersionData, bool) {
	sysCompatOpts, exists := compatOpts.System()
	if !exists {
		return VersionData{}, false
	}

	u, err := url.Parse(m.client.grafanaComAPIURL)
	if err != nil {
		return VersionData{}, false
	}

	u.Path = path.Join(u.Path, pluginID, "versions", normalizeVersion(version))

	body, err := m.client.SendReq(ctx, u, compatOpts)
	if err != nil {
		m.log.Debugf("Failed to fetch plugin version %s v%s directly, falling back to the version listing: %s", pluginID, version, err)
		return VersionData{}, false
	}

	var v Version
	if err = json.Unmarshal(body, &v); err != nil {
		m.log.Error("Failed to unmarshal plugin repo response", err)
		return VersionData{}, false
	}

	if v.Status != "active" {
		return VersionData{}, false
	}
	if v.IsCompatible != nil && !*v.IsCompatible {
		return VersionData{}, false
	}
	if !supportsCurrentArch(v, sysCompatOpts) {
		return VersionData{}, false
	}

	return VersionData{
		Version:  v.Version,
		Checksum: checksum(v, sysCompatOpts),
		Arch:     v.Arch,
		URL:      v.URL,
	}, true
}

func (m *Manager) downloadURL(pluginID, version string) string {
	return fmt.Sprintf("%s/%s/versions/%s/download", m.client.grafanaComAPIURL, pluginID, version)
}

// grafanaCompatiblePluginVersions will get version info from /api/plugins/$pluginID/versions
func (m *Manager) grafanaCompatiblePluginVersions(ctx context.Context, pluginID string, compatOpts CompatOpts) ([]Version, error) {
	u, err := url.Parse(m.client.grafanaComAPIURL)
	if err != nil {
		return nil, err
	}

	u.Path = path.Join(u.Path, pluginID, "versions")

	body, err := m.client.SendReq(ctx, u, compatOpts)
	if err != nil {
		return nil, err
	}

	var v PluginVersions
	err = json.Unmarshal(body, &v)
	if err != nil {
		m.log.Error("Failed to unmarshal plugin repo response", err)
		return nil, err
	}

	if len(v.Versions) == 0 {
		// /plugins/{pluginId}/versions returns 200 even if the plugin doesn't exists
		// but the response is empty. In this case we return 404.
		return nil, newErrResponse4xx(http.StatusNotFound).withMessage("Plugin not found")
	}

	return v.Versions, nil
}

type GetPluginsInfoOptions struct {
	IncludeDeprecated bool
	Plugins           []string
}

func (m *Manager) GetPluginsInfo(ctx context.Context, options GetPluginsInfoOptions, compatOpts CompatOpts) ([]PluginInfo, error) {
	u, err := url.Parse(m.client.grafanaComAPIURL)
	if err != nil {
		return nil, err
	}

	// If we are requesting more than 50 plugins, split the request into multiple requests to avoid
	// the URL limit (local testing shows that the URL is <2000 characters for 100 plugins, so 50 is
	// a safe limit).
	plugins := [][]string{}
	results := []PluginInfo{}
	if len(options.Plugins) > getPluginsInfoMaxPlugins {
		for i := 0; i < len(options.Plugins); i += getPluginsInfoMaxPlugins {
			plugins = append(plugins, options.Plugins[i:min(i+getPluginsInfoMaxPlugins, len(options.Plugins))])
		}
	} else {
		plugins = [][]string{options.Plugins}
	}
	for _, p := range plugins {
		q := u.Query()
		if options.IncludeDeprecated {
			q.Set("includeDeprecated", "true")
		}
		if len(p) > 0 {
			q.Set("slugIn", strings.Join(p, ","))
		}
		u.RawQuery = q.Encode()

		body, err := m.client.SendReq(ctx, u, compatOpts)
		if err != nil {
			return nil, err
		}

		var v struct {
			Items []PluginInfo `json:"items"`
		}
		err = json.Unmarshal(body, &v)
		if err != nil {
			m.log.Error("Failed to unmarshal plugin repo response", "error", err)
			return nil, err
		}

		results = append(results, v.Items...)
	}

	return results, nil
}

func (m *Manager) GetLatestVersions(ctx context.Context, pluginIDs []string, compatOpts CompatOpts) (map[string]string, error) {
	u, err := url.Parse(m.client.grafanaComAPIURL)
	if err != nil {
		return nil, err
	}

	grafanaVersion, _ := compatOpts.GrafanaVersion()
	u.Path = path.Join(u.Path, "versioncheck")
	u.RawQuery = url.Values{
		"slugIn":         {strings.Join(pluginIDs, ",")},
		"grafanaVersion": {grafanaVersion},
	}.Encode()

	body, err := m.client.SendReq(ctx, u, compatOpts)
	if err != nil {
		return nil, err
	}

	var plugins []PluginInfo
	if err = json.Unmarshal(body, &plugins); err != nil {
		return nil, err
	}

	versions := make(map[string]string, len(plugins))
	for _, p := range plugins {
		versions[p.Slug] = p.Version
	}

	return versions, nil
}
