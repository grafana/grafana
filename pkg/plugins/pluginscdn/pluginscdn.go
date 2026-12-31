package pluginscdn

import (
	"errors"
	"net/url"
	"regexp"
	"strings"

	"github.com/grafana/grafana/pkg/plugins/config"
)

const (
	// cdnAssetPathTemplate is the relative path template used to locate plugin CDN assets
	cdnAssetPathTemplate = "{id}/{version}/public/plugins/{id}/{assetPath}"

	// cdnTokenSettingKey is the per-plugin setting holding the access token for plugins whose
	// CDN assets are private. The token is placed in the URL path, so every asset the plugin
	// loads relative to its module URL carries it too.
	cdnTokenSettingKey = "cdn_token"
)

var ErrPluginNotCDN = errors.New("plugin is not a cdn plugin")

// tokenSegmentRegexp matches the access token path segment of a private CDN URL.
var tokenSegmentRegexp = regexp.MustCompile(`/_s/[^/\s"']+`)

// RedactToken replaces any CDN access token in s, which can be a URL or an error message containing
// URLs, so that it can be logged.
func RedactToken(s string) string {
	return tokenSegmentRegexp.ReplaceAllString(s, "/_s/REDACTED")
}

// Service provides methods for the plugins CDN.
type Service struct {
	cfg *config.PluginManagementCfg
}

func ProvideService(cfg *config.PluginManagementCfg) *Service {
	return &Service{cfg: cfg}
}

// NewCDNURLConstructor returns a new URLConstructor for the provided plugin id and version.
// The CDN should be enabled for the plugin, otherwise the returned URLConstructor will have
// and invalid base url.
func (s *Service) NewCDNURLConstructor(pluginID, pluginVersion string) URLConstructor {
	base := strings.TrimRight(s.cfg.PluginsCDNURLTemplate, "/")
	if token := s.cfg.PluginSettings[pluginID][cdnTokenSettingKey]; token != "" {
		base += "/_s/" + token
	}
	return URLConstructor{
		cdnURLTemplate: base + "/" + cdnAssetPathTemplate,
		pluginID:       pluginID,
		pluginVersion:  pluginVersion,
	}
}

// HasToken returns true if the specified plugin has a CDN access token configured.
func (s *Service) HasToken(pluginID string) bool {
	return s.cfg.PluginSettings[pluginID][cdnTokenSettingKey] != ""
}

// IsEnabled returns true if the plugins cdn is enabled.
func (s *Service) IsEnabled() bool {
	return s.cfg.PluginsCDNURLTemplate != ""
}

// PluginSupported returns true if the CDN is enabled in the config and if the specified plugin ID has CDN enabled.
func (s *Service) PluginSupported(pluginID string) bool {
	return s.IsEnabled() && s.cfg.PluginSettings[pluginID]["cdn"] != ""
}

// BaseURL returns the absolute base URL of the plugins CDN.
// This is the "fixed" part of the URL (protocol + host + root url).
// If the plugins CDN is disabled, it returns an empty string.
func (s *Service) BaseURL() (string, error) {
	if !s.IsEnabled() {
		return "", nil
	}
	return s.cfg.PluginsCDNURLTemplate, nil
}

// AssetURL returns the URL of a CDN asset for a CDN plugin. If the specified plugin is not a CDN plugin,
// it returns ErrPluginNotCDN.
func (s *Service) AssetURL(pluginID, pluginVersion, assetPath string) (string, error) {
	if !s.PluginSupported(pluginID) {
		return "", ErrPluginNotCDN
	}
	return s.NewCDNURLConstructor(pluginID, pluginVersion).StringPath(assetPath)
}

func JoinPath(base string, assetPath ...string) (string, error) {
	return url.JoinPath(base, assetPath...)
}
