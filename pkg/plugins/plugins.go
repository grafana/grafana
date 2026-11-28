package plugins

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"path"
	"runtime"
	"strings"
	"sync"

	authlib "github.com/grafana/authlib/types"

	v3 "github.com/grafana/grafana-app-sdk/plugin/client/v3"
	"github.com/grafana/grafana-app-sdk/routes"
	"github.com/grafana/grafana-plugin-sdk-go/backend"
	"github.com/grafana/grafana/pkg/plugins/auth"
	"github.com/grafana/grafana/pkg/plugins/backendplugin"
	"github.com/grafana/grafana/pkg/plugins/log"
)

var (
	ErrFileNotExist              = fs.ErrNotExist
	ErrPluginFileRead            = errors.New("file could not be read")
	ErrUninstallInvalidPluginDir = errors.New("cannot recognize as plugin folder")
	ErrInvalidPluginJSON         = errors.New("did not find valid type or id properties in plugin.json")
)

type Plugin struct {
	JSONData

	FS    FS
	Class Class

	// App fields
	IncludedInAppID string
	DefaultNavURL   string

	// Signature fields
	Signature     SignatureStatus
	SignatureType SignatureType
	SignatureOrg  string
	Parent        *Plugin
	Children      []*Plugin
	Error         *Error

	// SystemJS fields
	Module          string
	BaseURL         string
	LoadingStrategy LoadingStrategy

	Angular AngularMeta

	ExternalService *auth.ExternalService

	client backendplugin.Plugin
	log    log.Logger

	SkipHostEnvVars bool

	mu sync.Mutex

	Translations map[string]string
}

var (
	_ backend.CollectMetricsHandler   = (*Plugin)(nil)
	_ backend.CheckHealthHandler      = (*Plugin)(nil)
	_ backend.QueryDataHandler        = (*Plugin)(nil)
	_ backend.QueryChunkedDataHandler = (*Plugin)(nil)
	_ backend.CallResourceHandler     = (*Plugin)(nil)
	_ backend.StreamHandler           = (*Plugin)(nil)
)

type AngularMeta struct {
	Detected bool `json:"detected"`
}

// JSONData represents the plugin's plugin.json
type JSONData struct {
	// Common settings
	ID           string       `json:"id"`
	Type         Type         `json:"type"`
	Name         string       `json:"name"`
	AliasIDs     []string     `json:"aliasIDs,omitempty"`
	Info         Info         `json:"info"`
	Dependencies Dependencies `json:"dependencies"`
	Includes     []*Includes  `json:"includes"`
	State        ReleaseState `json:"state,omitempty"`
	Category     string       `json:"category"`
	HideFromList bool         `json:"hideFromList,omitempty"`
	Preload      bool         `json:"preload"`
	Backend      bool         `json:"backend"`
	Routes       []*Route     `json:"routes"`

	// AccessControl settings
	Roles      []RoleRegistration `json:"roles,omitempty"`
	ActionSets []ActionSet        `json:"actionSets,omitempty"`

	// Panel settings
	SkipDataQuery    bool `json:"skipDataQuery"`
	SkipDefaultQuery bool `json:"skipDefaultQuery,omitempty"`
	Suggestions      bool `json:"suggestions,omitempty"`

	// App settings
	AutoEnabled bool       `json:"autoEnabled"`
	Extensions  Extensions `json:"extensions"`

	// Datasource settings
	Annotations               bool            `json:"annotations"`
	Metrics                   bool            `json:"metrics"`
	Alerting                  bool            `json:"alerting"`
	Explore                   bool            `json:"explore"`
	Table                     bool            `json:"tables"`
	Logs                      bool            `json:"logs"`
	Tracing                   bool            `json:"tracing"`
	QueryOptions              map[string]bool `json:"queryOptions,omitempty"`
	BuiltIn                   bool            `json:"builtIn,omitempty"`
	Mixed                     bool            `json:"mixed,omitempty"`
	Streaming                 bool            `json:"streaming"`
	SDK                       bool            `json:"sdk,omitempty"`
	MultiValueFilterOperators bool            `json:"multiValueFilterOperators,omitempty"`

	// Backend (Datasource + Renderer)
	Executable string `json:"executable,omitempty"`

	// App Service Auth Registration
	IAM *auth.IAM `json:"iam,omitempty"`

	// List of languages supported by the plugin
	Languages []string `json:"languages,omitempty"`

	// Build mode of the plugin (set automatically at build time)
	BuildMode string `json:"buildMode,omitempty"`

	// Placement of an app plugin in the settings hub
	Settings *SettingsPlacement `json:"settings,omitempty"`
}

// SettingsPlacement is the plugin.json `settings` block of an app plugin: where
// it appears in the settings hub. The jsonData form itself is described by the
// plugin's schema/v0alpha1.json, not here. Values are authored by the plugin, so
// consumers treat them as untrusted.
type SettingsPlacement struct {
	// One of ai, observability, cost, incident, security, apps. A string so a
	// group added later does not make older Grafana versions reject the plugin.
	Group       string   `json:"group"`
	Title       string   `json:"title,omitempty"`
	Description string   `json:"description,omitempty"`
	Icon        string   `json:"icon,omitempty"`
	Weight      *float64 `json:"weight,omitempty"`
	Keywords    []string `json:"keywords,omitempty"`
	// The plugin ships schema/v0alpha1.json and wants the core-rendered form as
	// a destination.
	Form     bool              `json:"form,omitempty"`
	Sections []SettingsSection `json:"sections,omitempty"`
	Pages    []SettingsPage    `json:"pages,omitempty"`
}

type SettingsSection struct {
	ID    string `json:"id"`
	Title string `json:"title"`
}

// SettingsPage is a hub destination: a page the plugin owns (Path) or an App
// Platform object rendered by the core form (Resource), exactly one of the two.
type SettingsPage struct {
	ID          string               `json:"id"`
	Title       string               `json:"title"`
	Path        string               `json:"path,omitempty"`
	Resource    *SettingsResourceRef `json:"resource,omitempty"`
	Description string               `json:"description,omitempty"`
	Section     string               `json:"section,omitempty"`
	Icon        string               `json:"icon,omitempty"`
	Weight      *float64             `json:"weight,omitempty"`
	Keywords    []string             `json:"keywords,omitempty"`
	// RBAC actions, any of.
	Actions []string         `json:"actions,omitempty"`
	Role    authlib.RoleType `json:"role,omitempty"`
	// cloud or onprem
	Env   string   `json:"env,omitempty"`
	Paths []string `json:"paths,omitempty"`
}

type SettingsResourceRef struct {
	Group    string `json:"group"`
	Version  string `json:"version"`
	Resource string `json:"resource"`
	Name     string `json:"name"`
}

func ReadPluginJSON(reader io.Reader) (JSONData, error) {
	plugin := JSONData{}
	if err := json.NewDecoder(reader).Decode(&plugin); err != nil {
		return JSONData{}, err
	}

	if err := validatePluginJSON(plugin); err != nil {
		return JSONData{}, err
	}

	if plugin.ID == "grafana-piechart-panel" {
		plugin.Name = "Pie Chart (old)"
	}

	if len(plugin.Dependencies.Plugins) == 0 {
		plugin.Dependencies.Plugins = []Dependency{}
	}

	if plugin.Dependencies.GrafanaVersion == "" {
		plugin.Dependencies.GrafanaVersion = "*"
	}

	if len(plugin.Dependencies.Extensions.ExposedComponents) == 0 {
		plugin.Dependencies.Extensions.ExposedComponents = make([]string, 0)
	}

	if plugin.Extensions.AddedLinks == nil {
		plugin.Extensions.AddedLinks = []AddedLink{}
	}

	if plugin.Extensions.AddedComponents == nil {
		plugin.Extensions.AddedComponents = []AddedComponent{}
	}

	if plugin.Extensions.AddedFunctions == nil {
		plugin.Extensions.AddedFunctions = []AddedFunction{}
	}

	if plugin.Extensions.ExposedComponents == nil {
		plugin.Extensions.ExposedComponents = []ExposedComponent{}
	}

	if plugin.Extensions.ExtensionPoints == nil {
		plugin.Extensions.ExtensionPoints = []ExtensionPoint{}
	}

	for _, include := range plugin.Includes {
		if include.Role == "" {
			include.Role = authlib.RoleViewer
		}

		// Default to app access for app plugins
		if plugin.Type == TypeApp && include.Role == authlib.RoleViewer && include.Action == "" {
			include.Action = ActionAppAccess
		}
	}

	return plugin, nil
}

func validatePluginJSON(data JSONData) error {
	if data.ID == "" || !data.Type.IsValid() {
		return ErrInvalidPluginJSON
	}
	return nil
}

func (d JSONData) DashboardIncludes() []*Includes {
	result := []*Includes{}
	for _, include := range d.Includes {
		if include.Type == TypeDashboard {
			result = append(result, include)
		}
	}

	return result
}

// Route describes a plugin route that is defined in
// the plugin.json file for a plugin.
type Route struct {
	Path         string                 `json:"path"`
	Method       string                 `json:"method"`
	ReqRole      authlib.RoleType       `json:"reqRole"`
	ReqAction    string                 `json:"reqAction"`
	URL          string                 `json:"url"`
	URLParams    []routes.ProxyURLParam `json:"urlParams"`
	Headers      []routes.ProxyHeader   `json:"headers"`
	AuthType     string                 `json:"authType"`
	TokenAuth    *routes.ProxyTokenAuth `json:"tokenAuth"`
	JwtTokenAuth *routes.ProxyTokenAuth `json:"jwtTokenAuth"`
	Body         json.RawMessage        `json:"body"`
}

func (p *Plugin) PluginID() string {
	return p.ID
}

func (p *Plugin) Logger() log.Logger {
	return p.log
}

func (p *Plugin) SetLogger(l log.Logger) {
	p.log = l
}

func (p *Plugin) Start(ctx context.Context) error {
	p.mu.Lock()
	defer p.mu.Unlock()

	if p.client == nil {
		return fmt.Errorf("could not start plugin %s as no plugin client exists", p.ID)
	}

	return p.client.Start(ctx)
}

func (p *Plugin) Stop(ctx context.Context) error {
	p.mu.Lock()
	defer p.mu.Unlock()

	if p.client == nil {
		return nil
	}

	return p.client.Stop(ctx)
}

func (p *Plugin) IsManaged() bool {
	if p.client != nil {
		return p.client.IsManaged()
	}
	return false
}

func (p *Plugin) Decommission() error {
	p.mu.Lock()
	defer p.mu.Unlock()

	if p.client != nil {
		return p.client.Decommission()
	}
	return nil
}

func (p *Plugin) IsDecommissioned() bool {
	if p.client != nil {
		return p.client.IsDecommissioned()
	}
	return false
}

func (p *Plugin) Exited() bool {
	if p.client != nil {
		return p.client.Exited()
	}
	return false
}

func (p *Plugin) Target() backendplugin.Target {
	if !p.Backend {
		return backendplugin.TargetNone
	}
	if p.client == nil {
		return backendplugin.TargetUnknown
	}
	return p.client.Target()
}

func (p *Plugin) QueryData(ctx context.Context, req *backend.QueryDataRequest) (*backend.QueryDataResponse, error) {
	pluginClient, ok := p.Client()
	if !ok {
		return nil, ErrPluginUnavailable
	}
	return pluginClient.QueryData(ctx, req)
}

func (p *Plugin) QueryChunkedData(ctx context.Context, req *backend.QueryChunkedDataRequest, w backend.ChunkedDataWriter) error {
	pluginClient, ok := p.Client()
	if !ok {
		return ErrPluginUnavailable
	}
	return pluginClient.QueryChunkedData(ctx, req, w)
}

func (p *Plugin) CallResource(ctx context.Context, req *backend.CallResourceRequest, sender backend.CallResourceResponseSender) error {
	pluginClient, ok := p.Client()
	if !ok {
		return ErrPluginUnavailable
	}
	return pluginClient.CallResource(ctx, req, sender)
}

func (p *Plugin) CheckHealth(ctx context.Context, req *backend.CheckHealthRequest) (*backend.CheckHealthResult, error) {
	pluginClient, ok := p.Client()
	if !ok {
		return nil, ErrPluginUnavailable
	}
	return pluginClient.CheckHealth(ctx, req)
}

func (p *Plugin) CollectMetrics(ctx context.Context, req *backend.CollectMetricsRequest) (*backend.CollectMetricsResult, error) {
	pluginClient, ok := p.Client()
	if !ok {
		return nil, ErrPluginUnavailable
	}
	return pluginClient.CollectMetrics(ctx, req)
}

func (p *Plugin) SubscribeStream(ctx context.Context, req *backend.SubscribeStreamRequest) (*backend.SubscribeStreamResponse, error) {
	pluginClient, ok := p.Client()
	if !ok {
		return nil, ErrPluginUnavailable
	}
	return pluginClient.SubscribeStream(ctx, req)
}

func (p *Plugin) PublishStream(ctx context.Context, req *backend.PublishStreamRequest) (*backend.PublishStreamResponse, error) {
	pluginClient, ok := p.Client()
	if !ok {
		return nil, ErrPluginUnavailable
	}
	return pluginClient.PublishStream(ctx, req)
}

func (p *Plugin) RunStream(ctx context.Context, req *backend.RunStreamRequest, sender *backend.StreamSender) error {
	pluginClient, ok := p.Client()
	if !ok {
		return ErrPluginUnavailable
	}
	return pluginClient.RunStream(ctx, req, sender)
}

func (p *Plugin) File(name string) (fs.File, error) {
	cleanPath, err := CleanRelativePath(name)
	if err != nil {
		// CleanRelativePath should clean and make the path relative so this is not expected to fail
		return nil, err
	}

	if p.FS == nil {
		return nil, ErrFileNotExist
	}

	f, err := p.FS.Open(cleanPath)
	if err != nil {
		return nil, err
	}

	return f, nil
}

func (p *Plugin) RegisterClient(c backendplugin.Plugin) {
	p.client = c
}

func (p *Plugin) Client() (PluginClient, bool) {
	if p.client != nil {
		return p.client, true
	}
	return nil, false
}

func (p *Plugin) ClientV3(ctx context.Context) (v3.Client, bool) {
	client, ok := p.client.(backendplugin.PluginV3)
	if !ok {
		return nil, false
	}
	return client.ClientV3(ctx)
}

func (p *Plugin) ExecutablePath() string {
	if p.IsRenderer() {
		return p.executablePath("plugin_start")
	}

	return p.executablePath(p.Executable)
}

func (p *Plugin) executablePath(f string) string {
	os := strings.ToLower(runtime.GOOS)
	arch := runtime.GOARCH
	extension := ""

	if os == "windows" {
		extension = ".exe"
	}
	return path.Join(p.FS.Base(), fmt.Sprintf("%s_%s_%s%s", f, os, strings.ToLower(arch), extension))
}

type PluginClient interface {
	backend.QueryDataHandler
	backend.QueryChunkedDataHandler
	backend.CollectMetricsHandler
	backend.CheckHealthHandler
	backend.CallResourceHandler
	backend.StreamHandler
}

func (p *Plugin) StaticRoute() *StaticRoute {
	if p.IsCorePlugin() {
		return nil
	}

	if p.FS == nil {
		return nil
	}

	return &StaticRoute{Directory: p.FS.Base(), PluginID: p.ID}
}

func (p *Plugin) IsRenderer() bool {
	return p.Type == TypeRenderer
}

func (p *Plugin) IsApp() bool {
	return p.Type == TypeApp
}

func (p *Plugin) IsCorePlugin() bool {
	return p.Class == ClassCore
}

func (p *Plugin) IsExternalPlugin() bool {
	return p.Class == ClassExternal
}

type Class string

const (
	ClassCore     Class = "core"
	ClassExternal Class = "external"
)

func (c Class) String() string {
	return string(c)
}

var PluginTypes = []Type{
	TypeDataSource,
	TypePanel,
	TypeApp,
	TypeRenderer,
}

type Type string

const (
	TypeDataSource Type = "datasource"
	TypePanel      Type = "panel"
	TypeApp        Type = "app"
	TypeRenderer   Type = "renderer"
)

func (pt Type) IsValid() bool {
	switch pt {
	case TypeDataSource, TypePanel, TypeApp, TypeRenderer:
		return true
	}
	return false
}
