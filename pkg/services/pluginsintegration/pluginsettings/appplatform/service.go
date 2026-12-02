// Package appplatform serves pluginsettings.Service, the API legacy readers and
// writers of app plugin settings use, from the plugins' settings API on App
// Platform when it is served.
package appplatform

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"github.com/open-feature/go-sdk/openfeature"
	"google.golang.org/grpc"
	"k8s.io/apimachinery/pkg/runtime/schema"

	"github.com/grafana/authlib/types"
	"github.com/grafana/grafana/apps/secret/pkg/decrypt"
	"github.com/grafana/grafana/pkg/apimachinery/identity"
	apppluginV0 "github.com/grafana/grafana/pkg/apis/appplugin/v0alpha1"
	"github.com/grafana/grafana/pkg/bus"
	"github.com/grafana/grafana/pkg/infra/localcache"
	"github.com/grafana/grafana/pkg/infra/log"
	"github.com/grafana/grafana/pkg/plugins"
	"github.com/grafana/grafana/pkg/plugins/manager/registry"
	"github.com/grafana/grafana/pkg/services/apiserver/endpoints/request"
	"github.com/grafana/grafana/pkg/services/apiserver/restcfg"
	"github.com/grafana/grafana/pkg/services/featuremgmt"
	"github.com/grafana/grafana/pkg/services/org"
	"github.com/grafana/grafana/pkg/services/pluginsintegration/plugincontext"
	"github.com/grafana/grafana/pkg/services/pluginsintegration/pluginsettings"
	pluginsettingsservice "github.com/grafana/grafana/pkg/services/pluginsintegration/pluginsettings/service"
	"github.com/grafana/grafana/pkg/setting"
	"github.com/grafana/grafana/pkg/storage/legacysql/dualwrite"
	"github.com/grafana/grafana/pkg/storage/unified/migrations/contract"
	"github.com/grafana/grafana/pkg/storage/unified/resource"
	"github.com/grafana/grafana/pkg/storage/unified/resourcepb"
)

// RouterReadiness is the router that serves the settings API in-process.
type RouterReadiness interface {
	Ready(ctx context.Context) error
}

// pluginRegistry holds the installed plugins. It is the registry rather than
// the plugin store, which depends on this service through the plugin loader:
// every caller that routes by plugin runs once the store has loaded them, see
// Run and mode.
type pluginRegistry interface {
	Plugin(ctx context.Context, id, version string) (*plugins.Plugin, bool)
	Plugins(ctx context.Context) []*plugins.Plugin
}

type orgLister interface {
	Search(ctx context.Context, query *org.SearchOrgsQuery) ([]*org.OrgDTO, error)
}

type storeLister interface {
	List(ctx context.Context, in *resourcepb.ListRequest, opts ...grpc.CallOption) (*resourcepb.ListResponse, error)
}

// Service routes each app plugin's settings by the storage mode of its
// settings API. In Legacy mode, or when the API is not served, it is the SQL
// service. Otherwise writes go through the API in-process, so admission,
// secure values and dual writes apply to them as to any API write; reads go
// there too in Unified mode, where SQL is no longer written.
type Service struct {
	legacy     pluginsettings.Service
	enabled    bool
	plugins    pluginRegistry
	modes      contract.MigrationStatusReader
	clients    clientProvider
	decrypter  decrypt.DecryptService
	cache      *localcache.CacheService
	events     bus.Bus
	orgs       orgLister
	unified    storeLister
	namespacer request.NamespaceMapper
	secrets    decryptedCache
	// awaitRouter waits for the router to serve the settings APIs.
	awaitRouter func(context.Context) error
	log         log.Logger
}

var (
	_ pluginsettings.Service           = (*Service)(nil)
	_ pluginsettings.SettingsAPIWriter = (*Service)(nil)
)

// ProvideService takes the SQL service itself: the settings API's own legacy
// store writes to it too, and must never come back here.
func ProvideService(
	cfg *setting.Cfg,
	legacy *pluginsettingsservice.Service,
	plugins registry.Service,
	restConfig restcfg.RestConfigProvider,
	router RouterReadiness,
	decrypter decrypt.DecryptService,
	cache *localcache.CacheService,
	events bus.Bus,
	orgs org.Service,
	unified resource.ResourceClient,
) *Service {
	clients := newRoutedClients(restConfig, router)
	return &Service{
		legacy:  legacy,
		enabled: settingsAPIServed(cfg),
		plugins: plugins,
		// The dual-write service would depend on this service through the
		// storage migrations' dependencies. Its status reader resolves an app
		// plugin's settings from config alone, since no migration definition
		// names their group resource, so the config reader gives the same mode.
		modes:       dualwrite.NewConfigBasedMigrationStatusReader(cfg),
		clients:     clients,
		decrypter:   decrypter,
		cache:       cache,
		events:      events,
		orgs:        orgs,
		unified:     unified,
		namespacer:  request.GetNamespaceMapper(cfg),
		awaitRouter: clients.awaitRouter,
		log:         log.New("pluginsettings.appplatform"),
	}
}

// Run implements registry.BackgroundService. It copies the secure values the
// migration left in SQL. As a background service outside the dependency map
// it starts after the plugin store has loaded the plugins, which the copy
// needs to know which settings are served: with pluginStoreServiceLoading
// plugins load beside the router. It never blocks startup; what fails is
// logged and copied on the next start.
func (s *Service) Run(ctx context.Context) error {
	if !s.enabled {
		return nil
	}
	if err := s.awaitRouter(ctx); err != nil {
		s.log.Warn("Legacy plugin secure values not copied to the settings API, retrying on next start", "error", err)
		return nil
	}
	s.copyLegacySecrets(ctx)
	return nil
}

// settingsAPIServed matches when the router serves app plugin settings: when
// appplugins.registerAPIServer is on, read once at startup through OpenFeature,
// except in the standalone router.
func settingsAPIServed(cfg *setting.Cfg) bool {
	if cfg != nil && slices.Contains(cfg.Target, "router") {
		return false
	}
	ctx := context.Background()
	return openfeature.NewDefaultClient().Boolean(ctx, featuremgmt.FlagApppluginsRegisterAPIServer, false, openfeature.TransactionContext(ctx))
}

// isAppPluginID matches the IDs the router serves settings for.
func isAppPluginID(id string) bool {
	return strings.Contains(id, "-") && !strings.Contains(id, ".")
}

func settingsGroupResource(pluginID string) schema.GroupResource {
	return schema.GroupResource{Group: pluginID, Resource: apppluginV0.APP_RESOURCE_NAME}
}

// mode is the storage mode of the plugin's settings API. Only installed apps
// have one. The registry is complete for every caller: the plugin store loads
// plugins before provisioning, the HTTP server and Run start, or at
// construction without pluginStoreServiceLoading.
func (s *Service) mode(ctx context.Context, pluginID string) contract.StorageMode {
	if !s.enabled || !isAppPluginID(pluginID) {
		return contract.StorageModeLegacy
	}
	mode, err := s.modes.GetStorageMode(ctx, settingsGroupResource(pluginID))
	if err != nil {
		s.log.FromContext(ctx).Warn("Failed to resolve plugin settings storage mode, using legacy storage", "pluginId", pluginID, "error", err)
		return contract.StorageModeLegacy
	}
	// Aliases resolve to another plugin, whose settings are not these.
	p, ok := s.plugins.Plugin(ctx, pluginID, "")
	if !ok || p.ID != pluginID || !p.IsApp() {
		if mode != contract.StorageModeLegacy {
			s.log.FromContext(ctx).Warn("Plugin settings use SQL: no installed app plugin serves their settings API", "pluginId", pluginID, "configuredMode", mode)
		}
		return contract.StorageModeLegacy
	}
	return mode
}

// With a stack id, orgs other than 1 share org 1's namespace; their settings stay in SQL.
func (s *Service) ownsNamespace(orgID int64) bool {
	info, err := types.ParseNamespace(s.namespacer(orgID))
	return err == nil && info.OrgID == orgID
}

// WritesThroughSettingsAPI implements pluginsettings.SettingsAPIWriter.
func (s *Service) WritesThroughSettingsAPI(ctx context.Context, pluginID string, orgID int64) bool {
	return s.ownsNamespace(orgID) && s.mode(ctx, pluginID) != contract.StorageModeLegacy
}

// unifiedPlugins returns the installed app plugins whose settings are read
// from the API.
func (s *Service) unifiedPlugins(ctx context.Context) []string {
	var ids []string
	for _, p := range s.plugins.Plugins(ctx) {
		if p.IsApp() && s.mode(ctx, p.ID) == contract.StorageModeUnified {
			ids = append(ids, p.ID)
		}
	}
	return ids
}

func (s *Service) GetPluginSettings(ctx context.Context, args *pluginsettings.GetArgs) ([]*pluginsettings.InfoDTO, error) {
	rows, err := s.legacy.GetPluginSettings(ctx, args)
	if err != nil || !s.enabled {
		return rows, err
	}
	unified := s.unifiedPlugins(ctx)
	if len(unified) == 0 {
		return rows, nil
	}

	result := make([]*pluginsettings.InfoDTO, 0, len(rows))
	for _, row := range rows {
		// SQL rows of a unified plugin are what it had before the migration.
		if !slices.Contains(unified, row.PluginID) || !s.ownsNamespace(row.OrgID) {
			result = append(result, row)
		}
	}

	orgIDs := []int64{args.OrgID}
	if args.OrgID == 0 {
		if orgIDs, err = s.allOrgIDs(ctx); err != nil {
			return nil, err
		}
	}
	for _, orgID := range orgIDs {
		if !s.ownsNamespace(orgID) {
			continue
		}
		objs, err := s.listStored(ctx, orgID)
		if err != nil {
			return nil, err
		}
		for _, obj := range objs {
			// The collection also holds the settings of plugins that are not
			// installed, or whose settings are still read from SQL.
			if !slices.Contains(unified, obj.Name) {
				continue
			}
			result = append(result, &pluginsettings.InfoDTO{
				PluginID:      obj.Name,
				OrgID:         orgID,
				Enabled:       obj.Spec.Enabled,
				PluginVersion: obj.Annotations[pluginsettings.AnnoKeyPluginVersion],
			})
		}
	}
	return result, nil
}

// listPageSize bounds one page of an org's settings; an org has at most one
// object per installed app plugin.
const listPageSize = 500

// listStored reads every app plugin's settings of an org with one list of the
// collection they share, instead of a request per plugin, since bootdata and
// the nav tree ask on every page load. The objects are as stored: the shared
// group and each plugin's ID as the name. It reads storage directly, as the
// service: the settings API serves a single object per plugin and cannot list
// across plugins.
func (s *Service) listStored(ctx context.Context, orgID int64) ([]*apppluginV0.Settings, error) {
	ctx = identity.WithServiceIdentityContext(ctx, orgID)
	req := &resourcepb.ListRequest{
		Limit: listPageSize,
		Options: &resourcepb.ListOptions{Key: &resourcepb.ResourceKey{
			Namespace: s.namespacer(orgID),
			Group:     apppluginV0.GROUP,
			Resource:  apppluginV0.APP_RESOURCE_NAME,
		}},
	}
	var objs []*apppluginV0.Settings
	for {
		resp, err := s.unified.List(ctx, req)
		if err != nil {
			return nil, fmt.Errorf("listing plugin settings: %w", resource.StatusErrorFromGRPC(err))
		}
		for _, item := range resp.Items {
			obj := &apppluginV0.Settings{}
			if err := json.Unmarshal(item.Value, obj); err != nil {
				return nil, fmt.Errorf("decoding stored plugin settings: %w", err)
			}
			objs = append(objs, obj)
		}
		if resp.NextPageToken == "" {
			return objs, nil
		}
		req.NextPageToken = resp.NextPageToken
	}
}

func (s *Service) allOrgIDs(ctx context.Context) ([]int64, error) {
	orgs, err := s.orgs.Search(ctx, &org.SearchOrgsQuery{})
	if err != nil {
		return nil, fmt.Errorf("listing organizations: %w", err)
	}
	ids := make([]int64, 0, len(orgs))
	for _, o := range orgs {
		ids = append(ids, o.ID)
	}
	return ids, nil
}

func (s *Service) GetPluginSettingByPluginID(ctx context.Context, args *pluginsettings.GetByPluginIDArgs) (*pluginsettings.DTO, error) {
	// Without an org there is no namespace to read. Such reads only ask
	// whether any org has a row, at startup, before the API is served.
	if args.OrgID == 0 || !s.ownsNamespace(args.OrgID) || s.mode(ctx, args.PluginID) != contract.StorageModeUnified {
		return s.legacy.GetPluginSettingByPluginID(ctx, args)
	}
	obj, err := s.get(ctx, args.PluginID, args.OrgID)
	if err != nil {
		return nil, err
	}
	return toDTO(obj, args.OrgID, args.PluginID), nil
}

func (s *Service) UpdatePluginSetting(ctx context.Context, args *pluginsettings.UpdateArgs) error {
	mode := s.mode(ctx, args.PluginID)
	if !s.ownsNamespace(args.OrgID) {
		mode = contract.StorageModeLegacy
	}
	var err error
	switch mode {
	case contract.StorageModeUnified:
		err = s.write(ctx, args, true)
	case contract.StorageModeDualWrite:
		if err = s.write(ctx, args, false); err == nil && args.PluginVersion != "" {
			// The settings object has no plugin version, so the API's legacy
			// store clears the column; legacy writes kept it.
			err = s.legacy.UpdatePluginSettingPluginVersion(ctx, &pluginsettings.UpdatePluginVersionArgs{
				PluginVersion: args.PluginVersion,
				PluginID:      args.PluginID,
				OrgID:         args.OrgID,
			})
		}
	default:
		err = s.legacy.UpdatePluginSetting(ctx, args)
	}
	if err != nil {
		return err
	}
	plugincontext.InvalidateSettingsCache(s.cache, args.PluginID)
	return nil
}

func (s *Service) UpdatePluginSettingPluginVersion(ctx context.Context, args *pluginsettings.UpdatePluginVersionArgs) error {
	if !s.ownsNamespace(args.OrgID) || s.mode(ctx, args.PluginID) != contract.StorageModeUnified {
		return s.legacy.UpdatePluginSettingPluginVersion(ctx, args)
	}
	return s.updatePluginVersion(ctx, args)
}

func (s *Service) DecryptedValues(ps *pluginsettings.DTO) map[string]string {
	if !ps.SecureValueNames {
		return s.legacy.DecryptedValues(ps)
	}
	values, err := s.secrets.get(ps, s.decryptSecureValues)
	if err != nil {
		s.log.Error("Failed to decrypt plugin secure values", "pluginId", ps.PluginID, "orgId", ps.OrgID, "error", err)
		return map[string]string{}
	}
	return values
}

// decryptSecureValues decrypts with the service's own identity, like the
// legacy secrets service: callers pass no context.
func (s *Service) decryptSecureValues(ps *pluginsettings.DTO) (map[string]string, error) {
	if len(ps.SecureJSONData) == 0 {
		return map[string]string{}, nil
	}
	namespace := s.namespacer(ps.OrgID)
	ctx := identity.WithServiceIdentityContext(context.Background(), ps.OrgID)
	names := make([]string, 0, len(ps.SecureJSONData))
	for _, name := range ps.SecureJSONData {
		if string(name) != legacySecretName {
			names = append(names, string(name))
		}
	}
	values := make(map[string]string, len(ps.SecureJSONData))
	if len(names) > 0 {
		// Inline secure values are owned by the stored object, in the shared group.
		results, err := s.decrypter.Decrypt(ctx, apppluginV0.GROUP, namespace, names...)
		if err != nil {
			return nil, err
		}
		for key, name := range ps.SecureJSONData {
			if string(name) == legacySecretName {
				continue
			}
			res, ok := results[string(name)]
			if !ok {
				return nil, fmt.Errorf("secure value %q of key %q not found", name, key)
			}
			if err := res.Error(); err != nil {
				return nil, fmt.Errorf("secure value of key %q: %w", key, err)
			}
			if v := res.Value(); v != nil {
				values[key] = v.DangerouslyExposeAndConsumeValue()
			}
		}
	}
	// Until the migrated values are copied, plugins get them from SQL.
	return s.withLegacySecrets(ctx, ps, values)
}
