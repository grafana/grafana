package dtos

import (
	"html/template"

	"github.com/grafana/grafana/pkg/services/navtree"
)

type IndexViewData struct {
	User                                *CurrentUser         `json:"user"`
	Settings                            *FrontendSettingsDTO `json:"settings"`
	AppUrl                              string               `json:"-"`
	AppSubUrl                           string               `json:"-"`
	GoogleAnalyticsId                   string               `json:"-"`
	GoogleAnalytics4Id                  string               `json:"-"`
	GoogleAnalytics4SendManualPageViews bool                 `json:"-"`
	GoogleTagManagerId                  string               `json:"-"`
	NavTree                             *navtree.NavTreeRoot `json:"navTree"`
	BuildVersion                        string               `json:"-"`
	BuildCommit                         string               `json:"-"`
	ThemeType                           string               `json:"-"`
	NewGrafanaVersionExists             bool                 `json:"-"`
	NewGrafanaVersion                   string               `json:"-"`
	AppName                             string               `json:"-"`
	AppNameBodyClass                    string               `json:"-"`
	FavIcon                             template.URL         `json:"-"`
	AppleTouchIcon                      template.URL         `json:"-"`
	AppTitle                            string               `json:"-"`
	LoadingLogo                         template.URL         `json:"-"`
	CSPContent                          string               `json:"-"`
	CSPEnabled                          bool                 `json:"-"`
	IsDevelopmentEnv                    bool                 `json:"-"`
	// Nonce is a cryptographic identifier for use with Content Security Policy.
	Nonce                  string            `json:"-"`
	NewsFeedEnabled        bool              `json:"-"`
	Assets                 *EntryPointAssets `json:"assets"` // Includes CDN info
	RenderBindingSupported bool              `json:"-"`
	UseLuxon               bool              `json:"-"`
	LiveDisabled           bool              `json:"-"`
	// AutoLoginRedirectURL is the URL the frontend should redirect to for auto-login.
	// Empty means no auto-login redirect should occur.
	AutoLoginRedirectURL    string `json:"autoLoginRedirectURL,omitempty"`
	AssetSriChecksEnabled   bool   `json:"-"`
	LegacyFeatureToggleMode string `json:"-"`

	// ESModuleAssetsEnabled mirrors Assets.ESModule — the template uses it to pick the
	// matching <script type>.
	ESModuleAssetsEnabled bool `json:"-"`
}

type EntryPointAssets struct {
	ContentDeliveryURL string `json:"cdn,omitempty"`

	// ESModule is true when the bundler that produced these assets emitted ES modules
	// rather than classic scripts, as declared in assets-manifest.json.
	ESModule bool `json:"-"`

	// PublicPath is the URL prefix the bundler compiled its asset references against.
	// The page rebuilds that prefix for a CDN, and it varies by bundler.
	PublicPath string `json:"-"`

	JSFiles  []EntryPointAsset `json:"jsFiles"`
	CSSFiles []EntryPointAsset `json:"cssFiles"`
	Dark     string            `json:"dark"`
	Light    string            `json:"light"`

	// Remote is the Enterprise frontend, built and shipped next to the core assets. Nil when the
	// build has none.
	Remote *EntryPointRemote `json:"remote,omitempty"`
}

// EntryPointRemote describes a Module Federation remote that the host loads at startup.
type EntryPointRemote struct {
	// Entry is the container file the host registers. It carries a content hash, so its URL
	// changes whenever the remote does.
	Entry EntryPointAsset `json:"entry"`

	// Preload lists the files the host needs during startup, entry included.
	Preload []EntryPointAsset `json:"preload"`
}

type EntryPointAsset struct {
	FilePath  string `json:"filePath"`
	Integrity string `json:"integrity"`
}

func (a *EntryPointAssets) SetContentDeliveryURL(prefix string) {
	if prefix == "" {
		return
	}
	a.ContentDeliveryURL = prefix
	a.Dark = prefix + a.Dark
	a.Light = prefix + a.Light
	for i, p := range a.JSFiles {
		a.JSFiles[i].FilePath = prefix + p.FilePath
	}
	for i, p := range a.CSSFiles {
		a.CSSFiles[i].FilePath = prefix + p.FilePath
	}
	if a.Remote != nil {
		a.Remote.Entry.FilePath = prefix + a.Remote.Entry.FilePath
		for i, p := range a.Remote.Preload {
			a.Remote.Preload[i].FilePath = prefix + p.FilePath
		}
	}
}
