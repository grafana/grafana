package dtos

import (
	"github.com/grafana/grafana-azure-sdk-go/v2/azsettings"
	"github.com/grafana/grafana/pkg/plugins"
	"github.com/grafana/grafana/pkg/setting"
)

type FrontendSettingsAuthDTO struct {
	AuthProxyEnableLoginToken bool `json:"AuthProxyEnableLoginToken"`
	// Deprecated: this is no longer used and will be removed in Grafana 11
	OAuthSkipOrgRoleUpdateSync bool `json:"OAuthSkipOrgRoleUpdateSync"`
	// Deprecated: this is no longer used and will be removed in Grafana 11
	SAMLSkipOrgRoleSync bool `json:"SAMLSkipOrgRoleSync"`
	// Deprecated: this is no longer used and will be removed in Grafana 11
	LDAPSkipOrgRoleSync bool `json:"LDAPSkipOrgRoleSync"`
	// Deprecated: this is no longer used and will be removed in Grafana 11
	GoogleSkipOrgRoleSync bool `json:"GoogleSkipOrgRoleSync"`
	// Deprecated: this is no longer used and will be removed in Grafana 11
	GenericOAuthSkipOrgRoleSync bool `json:"GenericOAuthSkipOrgRoleSync"`
	// Deprecated: this is no longer used and will be removed in Grafana 11
	JWTAuthSkipOrgRoleSync bool `json:"JWTAuthSkipOrgRoleSync"`
	// Deprecated: this is no longer used and will be removed in Grafana 11
	GrafanaComSkipOrgRoleSync bool `json:"GrafanaComSkipOrgRoleSync"`
	// Deprecated: this is no longer used and will be removed in Grafana 11
	AzureADSkipOrgRoleSync bool `json:"AzureADSkipOrgRoleSync"`
	// Deprecated: this is no longer used and will be removed in Grafana 11
	GithubSkipOrgRoleSync bool `json:"GithubSkipOrgRoleSync"`
	// Deprecated: this is no longer used and will be removed in Grafana 11
	GitLabSkipOrgRoleSync bool `json:"GitLabSkipOrgRoleSync"`
	// Deprecated: this is no longer used and will be removed in Grafana 11
	OktaSkipOrgRoleSync bool `json:"OktaSkipOrgRoleSync"`

	DisableLogin                  bool `json:"disableLogin"`
	BasicAuthStrongPasswordPolicy bool `json:"basicAuthStrongPasswordPolicy"`
	DisableSignoutMenu            bool `json:"disableSignoutMenu"`
}

type FrontendSettingsBuildInfoDTO struct {
	HideVersion bool `json:"hideVersion"`

	// A semver-ish version string, such as "11.0.0-12345"
	Version string `json:"version"`

	// A branded version string to show in the UI, such as "Grafana v11.0.0-12345"
	VersionString string `json:"versionString,omitempty"`

	Commit        string `json:"commit"`
	CommitShort   string `json:"commitShort"`
	Buildstamp    int64  `json:"buildstamp"`
	Edition       string `json:"edition"`
	LatestVersion string `json:"latestVersion"`
	HasUpdate     bool   `json:"hasUpdate"`
	Env           string `json:"env"`
}

type FrontendSettingsLicenseInfoDTO struct {
	Expiry          int64           `json:"expiry"`
	StateInfo       string          `json:"stateInfo"`
	LicenseUrl      string          `json:"licenseUrl"`
	Edition         string          `json:"edition"`
	EnabledFeatures map[string]bool `json:"enabledFeatures"`

	// Enterprise-only
	TrialExpiry *int64  `json:"trialExpiry,omitempty"`
	AppUrl      *string `json:"appUrl,omitempty"`
}

type FrontendSettingsAzureDTO struct {
	Cloud                                  string                      `json:"cloud,omitempty"`
	Clouds                                 []azsettings.AzureCloudInfo `json:"clouds,omitempty"`
	ManagedIdentityEnabled                 bool                        `json:"managedIdentityEnabled,omitempty"`
	WorkloadIdentityEnabled                bool                        `json:"workloadIdentityEnabled,omitempty"`
	UserIdentityEnabled                    bool                        `json:"userIdentityEnabled,omitempty"`
	UserIdentityFallbackCredentialsEnabled bool                        `json:"userIdentityFallbackCredentialsEnabled,omitempty"`
	AzureEntraPasswordCredentialsEnabled   bool                        `json:"azureEntraPasswordCredentialsEnabled,omitempty"`
}

type FrontendSettingsCachingDTO struct {
	Enabled           bool  `json:"enabled"`
	CleanCacheEnabled bool  `json:"cleanCacheEnabled"`
	DefaultTTLMs      int64 `json:"defaultTTLMs"`
}

type FrontendSettingsRecordedQueriesDTO struct {
	Enabled bool `json:"enabled"`
}

type FrontendSettingsReportingDTO struct {
	Enabled bool `json:"enabled"`
}

type FrontendSettingsAnalyticsDTO struct {
	Enabled                    bool `json:"enabled"`
	PresenceIndicatorsDisabled bool `json:"presenceIndicatorsDisabled,omitempty"`
}

type FrontendSettingsUnifiedAlertingStateHistoryDTO struct {
	Backend                       string `json:"backend,omitempty"`
	Primary                       string `json:"primary,omitempty"`
	PrometheusTargetDatasourceUID string `json:"prometheusTargetDatasourceUID,omitempty"`
	PrometheusMetricName          string `json:"prometheusMetricName,omitempty"`
}

type FrontendSettingsUnifiedAlertingDTO struct {
	MinInterval                              string                                          `json:"minInterval"`
	StateHistory                             *FrontendSettingsUnifiedAlertingStateHistoryDTO `json:"stateHistory,omitempty"`
	RecordingRulesEnabled                    bool                                            `json:"recordingRulesEnabled"`
	DefaultRecordingRulesTargetDatasourceUID string                                          `json:"defaultRecordingRulesTargetDatasourceUID,omitempty"`

	// Backward compatibility fields - deprecated
	AlertStateHistoryBackend string `json:"alertStateHistoryBackend,omitempty"`
	AlertStateHistoryPrimary string `json:"alertStateHistoryPrimary,omitempty"`
}

// Enterprise-only
type FrontendSettingsLicensingDTO struct {
	Slug                   *string `json:"slug,omitempty"`
	LimitBy                *string `json:"limitBy,omitempty"`
	IncludedUsers          *int64  `json:"includedUsers,omitempty"`
	LicenseExpiry          *int64  `json:"licenseExpiry,omitempty"`
	LicenseExpiryWarnDays  *int64  `json:"licenseExpiryWarnDays,omitempty"`
	TokenExpiry            *int64  `json:"tokenExpiry,omitempty"`
	IsTrial                *bool   `json:"isTrial,omitempty"`
	TokenExpiryWarnDays    *int64  `json:"tokenExpiryWarnDays,omitempty"`
	UsageBilling           *bool   `json:"usageBilling,omitempty"`
	ActiveAdminsAndEditors *int64  `json:"activeAdminsAndEditors,omitempty"`
	ActiveViewers          *int64  `json:"activeViewers,omitempty"`
	ActiveUsers            *int64  `json:"ActiveUsers,omitempty"`
}

// Enterprise-only
type FrontendSettingsFooterConfigItemDTO struct {
	Text   string `json:"text"`
	Url    string `json:"url"`
	Icon   string `json:"icon"`
	Target string `json:"blank"`
}

// Enterprise-only
type FrontendSettingsPublicDashboardConfigDTO struct {
	FooterHide     bool   `json:"footerHide"`
	FooterText     string `json:"footerText"`
	FooterLogo     string `json:"footerLogo"`
	FooterLink     string `json:"footerLink"`
	HeaderLogoHide bool   `json:"headerLogoHide"`
}

// Enterprise-only
type FrontendSettingsWhitelabelingDTO struct {
	Links              []FrontendSettingsFooterConfigItemDTO     `json:"links"`
	LoginTitle         string                                    `json:"loginTitle"`
	AppTitle           *string                                   `json:"appTitle,omitempty"`
	LoginLogo          *string                                   `json:"loginLogo,omitempty"`
	MenuLogo           *string                                   `json:"menuLogo,omitempty"`
	FavIcon            *string                                   `json:"favIcon,omitempty"`
	LoginBackground    *string                                   `json:"loginBackground,omitempty"`
	LoginSubtitle      *string                                   `json:"loginSubtitle,omitempty"`
	LoginBoxBackground *string                                   `json:"loginBoxBackground,omitempty"`
	LoadingLogo        *string                                   `json:"loadingLogo,omitempty"`
	HideEdition        *bool                                     `json:"hideEdition,omitempty"`
	PublicDashboard    *FrontendSettingsPublicDashboardConfigDTO `json:"publicDashboard,omitempty"`
}

type FrontendSettingsSqlConnectionLimitsDTO struct {
	MaxOpenConns    int `json:"maxOpenConns"`
	MaxIdleConns    int `json:"maxIdleConns"`
	ConnMaxLifetime int `json:"connMaxLifetime"`
}

type FrontendSettingsDTO struct {
	DefaultDatasource    string                           `json:"defaultDatasource"`
	Datasources          map[string]plugins.DataSourceDTO `json:"datasources"`
	MinRefreshInterval   string                           `json:"minRefreshInterval"`
	Panels               map[string]plugins.PanelDTO      `json:"panels"`
	Apps                 map[string]*plugins.AppDTO       `json:"apps"`
	AppUrl               string                           `json:"appUrl"`
	AppSubUrl            string                           `json:"appSubUrl"`
	AllowOrgCreate       bool                             `json:"allowOrgCreate"`
	AuthProxyEnabled     bool                             `json:"authProxyEnabled"`
	LdapEnabled          bool                             `json:"ldapEnabled"`
	JwtHeaderName        string                           `json:"jwtHeaderName"`
	JwtUrlLogin          bool                             `json:"jwtUrlLogin"`
	LiveEnabled          bool                             `json:"liveEnabled"`
	LiveMessageSizeLimit int                              `json:"liveMessageSizeLimit"`
	LiveNamespaced       bool                             `json:"liveNamespaced"`
	AutoAssignOrg        bool                             `json:"autoAssignOrg"`

	VerifyEmailEnabled  bool `json:"verifyEmailEnabled"`
	SigV4AuthEnabled    bool `json:"sigV4AuthEnabled"`
	AzureAuthEnabled    bool `json:"azureAuthEnabled"`
	RbacEnabled         bool `json:"rbacEnabled"`
	ExploreEnabled      bool `json:"exploreEnabled"`
	HelpEnabled         bool `json:"helpEnabled"`
	ProfileEnabled      bool `json:"profileEnabled"`
	NewsFeedEnabled     bool `json:"newsFeedEnabled"`
	QueryHistoryEnabled bool `json:"queryHistoryEnabled"`

	AnnotationAppPlatformEnabled bool `json:"annotationAppPlatformEnabled"`

	GoogleAnalyticsId                   string `json:"googleAnalyticsId"`
	GoogleAnalytics4Id                  string `json:"googleAnalytics4Id"`
	GoogleAnalytics4SendManualPageViews bool   `json:"GoogleAnalytics4SendManualPageViews"`

	RudderstackWriteKey        string `json:"rudderstackWriteKey"`
	RudderstackDataPlaneUrl    string `json:"rudderstackDataPlaneUrl"`
	RudderstackSdkUrl          string `json:"rudderstackSdkUrl"`
	RudderstackV3SdkUrl        string `json:"rudderstackV3SdkUrl"`
	RudderstackConfigUrl       string `json:"rudderstackConfigUrl"`
	RudderstackIntegrationsUrl string `json:"rudderstackIntegrationsUrl"`

	PostHogToken string `json:"postHogToken"`
	PostHogHost  string `json:"postHogHost"`

	AnalyticsConsoleReporting bool `json:"analyticsConsoleReporting"`

	DashboardPerformanceMetrics []string `json:"dashboardPerformanceMetrics"`
	PanelSeriesLimit            int      `json:"panelSeriesLimit"`
	DashboardDefaultPreload     bool     `json:"dashboardDefaultPreload"`

	FeedbackLinksEnabled                 bool                `json:"feedbackLinksEnabled"`
	ApplicationInsightsConnectionString  string              `json:"applicationInsightsConnectionString"`
	ApplicationInsightsEndpointUrl       string              `json:"applicationInsightsEndpointUrl"`
	ApplicationInsightsAutoRouteTracking bool                `json:"applicationInsightsAutoRouteTracking"`
	DisableLoginForm                     bool                `json:"disableLoginForm"`
	DisableUserSignUp                    bool                `json:"disableUserSignUp"`
	LoginHint                            string              `json:"loginHint"`
	PasswordHint                         string              `json:"passwordHint"`
	ExternalUserMngInfo                  string              `json:"externalUserMngInfo"`
	ExternalUserMngLinkUrl               string              `json:"externalUserMngLinkUrl"`
	ExternalUserMngLinkName              string              `json:"externalUserMngLinkName"`
	ExternalUserMngAnalytics             bool                `json:"externalUserMngAnalytics"`
	ExternalUserMngAnalyticsParams       string              `json:"externalUserMngAnalyticsParams"`
	ExternalUserUpgradeLinkUrl           string              `json:"externalUserUpgradeLinkUrl"`
	ViewersCanEdit                       bool                `json:"viewersCanEdit"`
	DisableSanitizeHtml                  bool                `json:"disableSanitizeHtml"`
	TrustedTypesDefaultPolicyEnabled     bool                `json:"trustedTypesDefaultPolicyEnabled"`
	CSPReportOnlyEnabled                 bool                `json:"cspReportOnlyEnabled"`
	EnableFrontendSandboxForPlugins      []string            `json:"enableFrontendSandboxForPlugins"`
	PluginRestrictedAPIsAllowList        map[string][]string `json:"pluginRestrictedAPIsAllowList"`
	PluginRestrictedAPIsBlockList        map[string][]string `json:"pluginRestrictedAPIsBlockList"`
	ExploreDefaultTimeOffset             string              `json:"exploreDefaultTimeOffset"`
	ExploreHideLogsDownload              bool                `json:"exploreHideLogsDownload"`

	Auth FrontendSettingsAuthDTO `json:"auth"`

	BuildInfo FrontendSettingsBuildInfoDTO `json:"buildInfo"`

	LicenseInfo FrontendSettingsLicenseInfoDTO `json:"licenseInfo"`

	FeatureToggles                      map[string]bool                `json:"featureToggles"`
	AnonymousEnabled                    bool                           `json:"anonymousEnabled"`
	AnonymousDeviceLimit                int64                          `json:"anonymousDeviceLimit"`
	RendererAvailable                   bool                           `json:"rendererAvailable"`
	RendererVersion                     string                         `json:"rendererVersion"`
	RendererDefaultImageWidth           int                            `json:"rendererDefaultImageWidth"`
	RendererDefaultImageHeight          int                            `json:"rendererDefaultImageHeight"`
	RendererDefaultImageScale           float64                        `json:"rendererDefaultImageScale"`
	Http2Enabled                        bool                           `json:"http2Enabled"`
	GrafanaJavascriptAgent              setting.GrafanaJavascriptAgent `json:"grafanaJavascriptAgent"`
	PluginCatalogURL                    string                         `json:"pluginCatalogURL"`
	PluginAdminEnabled                  bool                           `json:"pluginAdminEnabled"`
	PluginAdminExternalManageEnabled    bool                           `json:"pluginAdminExternalManageEnabled"`
	PluginCatalogHiddenPlugins          []string                       `json:"pluginCatalogHiddenPlugins"`
	PluginCatalogManagedPlugins         []string                       `json:"pluginCatalogManagedPlugins"`
	PluginCatalogPreinstalledPlugins    []PreinstalledPlugin           `json:"pluginCatalogPreinstalledPlugins"`
	PluginCatalogPreinstalledAutoUpdate bool                           `json:"pluginCatalogPreinstalledAutoUpdate"`
	ExpressionsEnabled                  bool                           `json:"expressionsEnabled"`
	AwsAllowedAuthProviders             []string                       `json:"awsAllowedAuthProviders"`
	AwsAssumeRoleEnabled                bool                           `json:"awsAssumeRoleEnabled"`
	AwsPerDatasourceHTTPProxyEnabled    bool                           `json:"awsPerDatasourceHTTPProxyEnabled"`
	SupportBundlesEnabled               bool                           `json:"supportBundlesEnabled"`
	SnapshotEnabled                     bool                           `json:"snapshotEnabled"`
	SecureSocksDSProxyEnabled           bool                           `json:"secureSocksDSProxyEnabled"`
	ReportingStaticContext              map[string]string              `json:"reportingStaticContext"`

	Azure FrontendSettingsAzureDTO `json:"azure"`

	DefaultDatasourceManageAlertsUIToggle          bool `json:"defaultDatasourceManageAlertsUiToggle"`
	DefaultAllowRecordingRulesTargetAlertsUIToggle bool `json:"defaultAllowRecordingRulesTargetAlertsUiToggle"`

	Caching                 FrontendSettingsCachingDTO         `json:"caching"`
	RecordedQueries         FrontendSettingsRecordedQueriesDTO `json:"recordedQueries"`
	Reporting               FrontendSettingsReportingDTO       `json:"reporting"`
	Analytics               FrontendSettingsAnalyticsDTO       `json:"analytics"`
	UnifiedAlertingEnabled  bool                               `json:"unifiedAlertingEnabled"`
	UnifiedAlerting         FrontendSettingsUnifiedAlertingDTO `json:"unifiedAlerting"`
	Oauth                   map[string]any                     `json:"oauth"`
	SamlEnabled             bool                               `json:"samlEnabled"`
	SamlName                string                             `json:"samlName"`
	TokenExpirationDayLimit int                                `json:"tokenExpirationDayLimit"`
	SharedWithMeFolderUID   string                             `json:"sharedWithMeFolderUID"`
	RootFolderUID           string                             `json:"rootFolderUID"`

	GeomapDefaultBaseLayerConfig *map[string]any `json:"geomapDefaultBaseLayerConfig,omitempty"`
	GeomapDisableCustomBaseLayer bool            `json:"geomapDisableCustomBaseLayer"`

	PublicDashboardAccessToken string `json:"publicDashboardAccessToken"`
	PublicDashboardsEnabled    bool   `json:"publicDashboardsEnabled"`

	CloudMigrationEnabled        bool `json:"cloudMigrationEnabled"`
	CloudMigrationIsTarget       bool `json:"cloudMigrationIsTarget"`
	CloudMigrationPollIntervalMs int  `json:"cloudMigrationPollIntervalMs"`

	DateFormats setting.DateFormats  `json:"dateFormats,omitempty"`
	QuickRanges []setting.QuickRange `json:"quickRanges,omitempty"`

	LoginError string `json:"loginError,omitempty"`

	// The K8s namespace to use for this user
	Namespace string `json:"namespace,omitempty"`

	PluginsCDNBaseURL string `json:"pluginsCDNBaseURL,omitempty"`

	SqlConnectionLimits FrontendSettingsSqlConnectionLimitsDTO `json:"sqlConnectionLimits"`

	// Enterprise
	Licensing     *FrontendSettingsLicensingDTO     `json:"licensing,omitempty"`
	Whitelabeling *FrontendSettingsWhitelabelingDTO `json:"whitelabeling,omitempty"`

	LocalFileSystemAvailable bool `json:"localFileSystemAvailable"`

	ProvisioningEnabled bool `json:"provisioningEnabled"`
	// Experimental Scope settings
	ListScopesEndpoint          string            `json:"listScopesEndpoint"`
	ListDashboardScopesEndpoint string            `json:"listDashboardScopesEndpoint"`
	OpenFeatureContext          map[string]string `json:"openFeatureContext"`
}

// PreinstalledPlugin is the subset of setting.InstallPlugin exposed to the frontend.
// The URL is deliberately omitted: it may embed credentials for a private plugin catalog
// and this payload is served by unauthenticated endpoints such as /bootdata.
type PreinstalledPlugin struct {
	ID      string `json:"id"`
	Version string `json:"version"`
}

// NewPreinstalledPlugins converts the configured preinstall plugins into their frontend representation.
func NewPreinstalledPlugins(plugins ...[]setting.InstallPlugin) []PreinstalledPlugin {
	res := []PreinstalledPlugin{}
	for _, list := range plugins {
		for _, p := range list {
			res = append(res, PreinstalledPlugin{ID: p.ID, Version: p.Version})
		}
	}
	return res
}
