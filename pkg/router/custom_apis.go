package router

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"sync/atomic"
	"time"

	"github.com/grafana/authlib/authz"
	authlibtypes "github.com/grafana/authlib/types"
	"github.com/grafana/dskit/services"
	lru "github.com/hashicorp/golang-lru/v2"
	"golang.org/x/sync/singleflight"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	apidiscoveryv2 "k8s.io/api/apidiscovery/v2"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apiserver/pkg/endpoints/request"

	"github.com/grafana/grafana-app-sdk/app"
	"github.com/grafana/grafana-app-sdk/logging"
	"github.com/grafana/grafana-app-sdk/resource"
	pluginproto "github.com/grafana/grafana-plugin-sdk-go/v3/genproto/v3/plugin"
	clientv3 "github.com/grafana/grafana-plugin-sdk-go/v3/plugin/grpcplugin"

	customv0alpha1 "github.com/grafana/grafana/apps/custom/pkg/apis/custom/v0alpha1"
	"github.com/grafana/grafana/apps/custom/pkg/manifests"
	"github.com/grafana/grafana/pkg/apimachinery/identity"
	"github.com/grafana/grafana/pkg/plugins"
	ac "github.com/grafana/grafana/pkg/services/accesscontrol"
	"github.com/grafana/grafana/pkg/services/authz/rbac"
	"github.com/grafana/grafana/pkg/setting"
	"github.com/grafana/grafana/pkg/storage/unified/resourcepb"
	"github.com/grafana/grafana/pkg/util/errhttp"
)

const (
	// customAPIsEnabledKey turns on serving the runtime API groups the
	// custom.grafana.app app declares: [router] custom_apis_enabled.
	customAPIsEnabledKey = "custom_apis_enabled"
	// customAPIsTTLKey is how long a namespace's groups are read from
	// storage before they are read again: [router] custom_apis_ttl.
	customAPIsTTLKey = "custom_apis_ttl"

	defaultCustomAPIsTTL = 30 * time.Second
	// customAPIsNamespaces is how many namespaces' groups are cached.
	customAPIsNamespaces = 10000
	// customAPIsPageSize is the page size of the definitions read.
	customAPIsPageSize = 500

	// customAPIPluginID is the plugin ID a runtime group without a plugin is
	// served under, and the plugin_id every runtime group's requests are
	// recorded under, which keeps the metric label bounded.
	customAPIPluginID = "custom"
)

// storedCustomAPIs serves the runtime API groups that CustomAPI and CustomKind
// objects declare, <name>.<namespace>.x.grafana.app. A namespace's groups are
// read from unified storage when one of its callers needs them, and cached
// for a TTL, so nothing holds every namespace's groups.
type storedCustomAPIs struct {
	deps PluginDependencies
	ttl  time.Duration
	now  func() time.Time
	// read reads a namespace's definitions. It is readStoredDefinitions,
	// replaced in tests.
	read func(ctx context.Context, namespace string) (manifests.Definitions, error)

	cache    *lru.Cache[string, *storedNamespace]
	reads    singleflight.Group
	onChange func(context.Context, string, []Backend)
}

// storedNamespace is one namespace's groups, as last read.
type storedNamespace struct {
	backends   []Backend
	readAt     time.Time
	refreshing atomic.Bool
	retryAt    atomic.Int64
}

var (
	_ CustomAPIs         = (*storedCustomAPIs)(nil)
	_ customAPISnapshots = (*storedCustomAPIs)(nil)
)

func newStoredCustomAPIs(deps PluginDependencies, ttl time.Duration) (*storedCustomAPIs, error) {
	cache, err := lru.New[string, *storedNamespace](customAPIsNamespaces)
	if err != nil {
		return nil, err
	}
	// The groups have no plugin settings for the legacy app-access check.
	// The router has authenticated the caller, and the kind authorizer and
	// storage decide the rest.
	deps.AccessControl = nonPluginAccessControl{}
	c := &storedCustomAPIs{deps: deps, ttl: ttl, now: time.Now, cache: cache}
	c.read = c.readStoredDefinitions
	return c, nil
}

// Namespace owns every name ending in manifests.GroupSuffix, so a malformed
// one is a 404 here rather than an unregistered group.
func (c *storedCustomAPIs) Namespace(group string) (string, bool) {
	if !strings.HasSuffix(group, manifests.GroupSuffix) {
		return "", false
	}
	_, namespace, _ := manifests.ParseGroupName(group)
	return namespace, true
}

func (c *storedCustomAPIs) MetricGroup() string { return customv0alpha1.APIGroup }

func (c *storedCustomAPIs) SetOnChange(observer func(context.Context, string, []Backend)) {
	c.onChange = observer
}

func (c *storedCustomAPIs) IsCurrent(namespace, group, key string) bool {
	entry, ok := c.cache.Peek(namespace)
	if !ok {
		return false
	}
	// Build sorts manifests by group, and refresh preserves that order.
	i, found := slices.BinarySearchFunc(entry.backends, group, func(b Backend, group string) int {
		return strings.Compare(b.Group().Name, group)
	})
	return found && entry.backends[i].Key() == key
}

// Backends returns namespace's groups. A result older than the TTL is
// refreshed in the background while it keeps being served; a failed refresh
// keeps it. Without one, the caller waits for the read.
func (c *storedCustomAPIs) Backends(ctx context.Context, namespace string) ([]Backend, error) {
	cached, ok := c.cache.Get(namespace)
	if ok {
		c.refreshCached(ctx, namespace, cached)
		return cached.backends, nil
	}
	// The read is shared and outlives this request, so the caller stops
	// waiting on its own context instead.
	read := c.reads.DoChan(namespace, func() (any, error) {
		return c.refresh(context.WithoutCancel(ctx), namespace)
	})
	select {
	case res := <-read:
		if res.Err != nil {
			return nil, res.Err
		}
		return res.Val.(*storedNamespace).backends, nil
	case <-ctx.Done():
		return nil, context.Cause(ctx)
	}
}

// refreshCached starts at most one background waiter per cached snapshot. Failed
// reads wait a TTL before retrying, so an outage cannot turn request rate into
// storage read and log volume.
func (c *storedCustomAPIs) refreshCached(ctx context.Context, namespace string, cached *storedNamespace) {
	now := c.now()
	if now.Sub(cached.readAt) < c.ttl || now.UnixNano() < cached.retryAt.Load() || !cached.refreshing.CompareAndSwap(false, true) {
		return
	}
	go func() {
		defer cached.refreshing.Store(false)
		_, err, _ := c.reads.Do(namespace, func() (any, error) {
			// A previous refresh may have finished since this caller read the cache.
			if latest, ok := c.cache.Peek(namespace); ok && (latest != cached || c.now().UnixNano() < cached.retryAt.Load()) {
				return latest, nil
			}
			return c.refresh(context.WithoutCancel(ctx), namespace)
		})
		if err != nil {
			cached.retryAt.Store(c.now().Add(c.ttl).UnixNano())
			logging.FromContext(ctx).Warn("router: could not refresh a namespace's custom APIs, serving the last ones read", "namespace", namespace, "err", err)
		}
	}()
}

// customAPIReadTimeout bounds one read of a namespace's definitions. The
// read is detached from its request, so without a bound a hung storage call
// would keep the namespace's refresh (and every caller waiting on it) stuck.
const customAPIReadTimeout = 30 * time.Second

// refresh reads namespace's definitions and caches its groups.
func (c *storedCustomAPIs) refresh(ctx context.Context, namespace string) (*storedNamespace, error) {
	readCtx, cancel := context.WithTimeout(ctx, customAPIReadTimeout)
	defs, err := c.read(readCtx, namespace)
	cancel()
	if err != nil {
		return nil, err
	}
	built, errs := manifests.BuildAPIs(defs)
	for _, err := range errs {
		logging.FromContext(ctx).Warn("router: skipping a custom kind or route", "namespace", namespace, "err", err)
	}
	entry := &storedNamespace{backends: make([]Backend, 0, len(built)), readAt: c.now()}
	for _, api := range built {
		backend, err := c.backend(api)
		if err != nil {
			logging.FromContext(ctx).Warn("router: skipping a custom API", "group", api.Manifest.Group, "err", err)
			continue
		}
		entry.backends = append(entry.backends, backend)
	}
	c.cache.Add(namespace, entry)
	if c.onChange != nil {
		c.onChange(ctx, namespace, entry.backends)
	}
	return entry, nil
}

// noPluginClient is the client provider of a runtime group without a plugin:
// only its storage-backed kinds are served.
func noPluginClient(context.Context, string) (plugins.Client, clientv3.Client, error) {
	return nil, nil, nil
}

// unreachablePluginClient is the client provider of a runtime group whose
// plugin this router can't reach. Its kinds are still served from storage,
// but every admission hook and route fails, so no write skips its hooks.
func unreachablePluginClient(_ context.Context, pluginID string) (plugins.Client, clientv3.Client, error) {
	return nil, unreachablePlugin{pluginID: pluginID}, nil
}

type unreachablePlugin struct{ pluginID string }

var _ clientv3.Client = unreachablePlugin{}

func (p unreachablePlugin) err() error {
	return apierrors.NewServiceUnavailable(fmt.Sprintf("plugin %q serves this custom API, and this router can't reach plugins yet", p.pluginID))
}

func (p unreachablePlugin) AdmissionReview(context.Context, *pluginproto.AdmissionReviewRequest) (*pluginproto.AdmissionReviewResponse, error) {
	return nil, p.err()
}

func (p unreachablePlugin) ConvertObjects(context.Context, *pluginproto.ConvertObjectsRequest) (*pluginproto.ConvertObjectsResponse, error) {
	return nil, p.err()
}

func (p unreachablePlugin) CallRoute(context.Context, *pluginproto.CallRouteRequest) (grpc.ServerStreamingClient[pluginproto.CallRouteResponse], error) {
	return nil, p.err()
}

func (p unreachablePlugin) QueryChunkedData(context.Context, *pluginproto.QueryChunkedDataRequest) (grpc.ServerStreamingClient[pluginproto.QueryChunkedDataResponse], error) {
	return nil, p.err()
}

func (p unreachablePlugin) CheckHealth(context.Context, *pluginproto.CheckHealthRequest) (*pluginproto.CheckHealthResponse, error) {
	return nil, p.err()
}

func (p unreachablePlugin) CollectMetrics(context.Context, *pluginproto.CollectMetricsRequest) (*pluginproto.CollectMetricsResponse, error) {
	return nil, p.err()
}

// backend builds the backend of one runtime group. Its key is derived from
// the manifest and plugin, so it changes exactly when the group does.
func (c *storedCustomAPIs) backend(api manifests.API) (*customAPIBackend, error) {
	key, err := json.Marshal(api)
	if err != nil {
		return nil, err
	}
	// Runtime groups are not plugin groups, and their names are checked by
	// the custom.grafana.app app's admission and by manifests.BuildAPIs.
	deps := c.deps
	if deps.Unified != nil {
		deps.Unified = customAPIStore{ResourceClient: deps.Unified}
	}
	clients := noPluginClient
	pluginID := customAPIPluginID
	if api.Plugin != "" {
		// The plugin ID is the audience of the tokens its hooks and routes are
		// called with.
		pluginID, clients = api.Plugin, deps.CustomAPIDelegates
		if clients == nil {
			clients = unreachablePluginClient
		}
	}
	b, err := buildPluginBackend(pluginID, api.Manifest, clients, deps, key, true)
	if err != nil {
		return nil, err
	}
	b.source = sourceCustomAPIs
	b.metricsID = customAPIPluginID
	if api.Plugin != "" {
		// The owning plugin manages the API's objects as itself.
		b.ownedBy = func(requester identity.Requester) bool {
			return pluginServiceIdentity(requester) == api.Plugin
		}
	}
	return &customAPIBackend{PluginBackend: b, plugin: api.Plugin, discovery: manifestDiscovery(api.Manifest, b.Group())}, nil
}

// readStoredDefinitions reads namespace's CustomAPIs, CustomKinds and
// CustomRoutes from unified storage, as the router's service identity in that
// namespace.
func (c *storedCustomAPIs) readStoredDefinitions(ctx context.Context, namespace string) (manifests.Definitions, error) {
	var defs manifests.Definitions
	if c.deps.Unified == nil {
		return defs, fmt.Errorf("no unified storage client")
	}
	ctx = identity.WithServiceIdentityForSingleNamespaceContext(ctx, namespace)
	var err error
	if defs.APIs, err = listStored[customv0alpha1.CustomAPI](ctx, c.deps.Unified, namespace, customv0alpha1.CustomAPIKind()); err != nil {
		return defs, err
	}
	if defs.Kinds, err = listStored[customv0alpha1.CustomKind](ctx, c.deps.Unified, namespace, customv0alpha1.CustomKindKind()); err != nil {
		return defs, err
	}
	if defs.Routes, err = listStored[customv0alpha1.CustomRoutes](ctx, c.deps.Unified, namespace, customv0alpha1.CustomRoutesKind()); err != nil {
		return defs, err
	}
	return defs, nil
}

// getStored reads the definition name in namespace, as the router's service
// identity in that namespace. It returns an error apierrors.IsNotFound reports
// when there is none.
func getStored[T any](ctx context.Context, client resourcepb.ResourceStoreClient, namespace, name string, kind resource.Kind) (*T, error) {
	if client == nil {
		return nil, fmt.Errorf("no unified storage client")
	}
	ctx = identity.WithServiceIdentityForSingleNamespaceContext(ctx, namespace)
	key := &resourcepb.ResourceKey{
		Namespace: namespace,
		Group:     kind.Group(),
		Resource:  kind.Plural(),
		Name:      name,
	}
	res, err := client.Read(ctx, &resourcepb.ReadRequest{Key: key})
	if err != nil {
		if status.Code(err) == codes.NotFound {
			return nil, apierrors.NewNotFound(schema.GroupResource{Group: key.Group, Resource: key.Resource}, name)
		}
		return nil, fmt.Errorf("reading %s %s in %s: %w", kind.Kind(), name, namespace, err)
	}
	var obj T
	if err := json.Unmarshal(res.Value, &obj); err != nil {
		return nil, fmt.Errorf("decoding %s %s in %s: %w", kind.Kind(), name, namespace, err)
	}
	return &obj, nil
}

// listStored lists every object of kind in namespace.
func listStored[T any](ctx context.Context, client resourcepb.ResourceStoreClient, namespace string, kind resource.Kind) ([]T, error) {
	req := &resourcepb.ListRequest{
		Limit: customAPIsPageSize,
		Options: &resourcepb.ListOptions{Key: &resourcepb.ResourceKey{
			Namespace: namespace,
			Group:     kind.Group(),
			Resource:  kind.Plural(),
		}},
	}
	var out []T
	for {
		res, err := client.List(ctx, req)
		if err != nil {
			return nil, fmt.Errorf("listing %s in %s: %w", kind.Plural(), namespace, err)
		}
		for _, item := range res.Items {
			var obj T
			if err := json.Unmarshal(item.Value, &obj); err != nil {
				return nil, fmt.Errorf("decoding %s in %s: %w", kind.Plural(), namespace, err)
			}
			out = append(out, obj)
		}
		if res.NextPageToken == "" {
			return out, nil
		}
		req.NextPageToken = res.NextPageToken
	}
}

// customAPIBackend is a runtime group's backend: a trusted plugin backend
// without a plugin, whose aggregated discovery comes from its manifest so
// that root discovery never builds its handler.
type customAPIBackend struct {
	*PluginBackend
	// plugin owns the group's CustomAPI, or is empty.
	plugin    string
	discovery apidiscoveryv2.APIGroupDiscovery
}

var _ DiscoveryProvider = (*customAPIBackend)(nil)

func (b *customAPIBackend) Discovery() (apidiscoveryv2.APIGroupDiscovery, bool) {
	return b.discovery, true
}

// Load loads the group's handler behind customAPIAuthorizer.
func (b *customAPIBackend) Load(ctx context.Context) (http.Handler, error) {
	handler, err := b.PluginBackend.Load(ctx)
	if err != nil {
		return nil, err
	}
	return &customAPIAuthorizedHandler{Handler: handler, writeRole: authlibtypes.RoleEditor, owner: b.plugin}, nil
}

// customAPIAuthorizedHandler authorizes each request by basic role before its
// handler serves it: viewers read, and writeRole writes. The plugin that owns
// the group's CustomAPI, owner, may do either.
type customAPIAuthorizedHandler struct {
	http.Handler
	writeRole authlibtypes.RoleType
	owner     string
}

// Destroy releases the group's API server.
func (h *customAPIAuthorizedHandler) Destroy() {
	if d, ok := h.Handler.(destroyer); ok {
		d.Destroy()
	}
}

func (h *customAPIAuthorizedHandler) ServeHTTP(w http.ResponseWriter, req *http.Request) {
	if allowed, reason := authorizeCustomAPI(req, h.writeRole, h.owner); !allowed {
		info, _ := request.RequestInfoFrom(req.Context())
		var gr schema.GroupResource
		var name string
		if info != nil {
			gr, name = schema.GroupResource{Group: info.APIGroup, Resource: info.Resource}, info.Name
		}
		_ = errhttp.Write(req.Context(), apierrors.NewForbidden(gr, name, errors.New(reason)), w)
		return
	}
	h.Handler.ServeHTTP(w, req)
}

var (
	customAPIReadVerbs  = []string{"get", "list", "watch"}
	customAPIWriteVerbs = []string{"create", "update", "patch", "delete", "deletecollection"}
)

// authorizeCustomAPI decides a request by the requester's basic role:
// viewers read objects, and writeRole writes them. No role grants the runtime
// groups' actions, so this is their only RBAC check: storage is called as the
// router (customAPIStore). It applies to every object in the namespace, since
// the kinds aren't in folders. Discovery and OpenAPI need no role.
//
// The plugin that owns the group's CustomAPI, owner, manages everything in
// it as its own access policy. Its token can't name the group's actions in
// advance, since the group's name includes the namespace, so owning the API
// is the grant. Any other access policy is refused.
func authorizeCustomAPI(req *http.Request, writeRole authlibtypes.RoleType, owner string) (bool, string) {
	info, ok := request.RequestInfoFrom(req.Context())
	if !ok || info == nil || !info.IsResourceRequest {
		return true, ""
	}
	requester, err := identity.GetRequester(req.Context())
	if err != nil || requester == nil {
		return false, "a requester is required"
	}
	if identity.IsServiceIdentityAuth(requester) {
		return true, ""
	}
	role := authlibtypes.RoleViewer
	switch {
	case slices.Contains(customAPIReadVerbs, info.Verb):
	case slices.Contains(customAPIWriteVerbs, info.Verb):
		role = writeRole
	default:
		return false, fmt.Sprintf("verb %q is not supported", info.Verb)
	}
	if requester.IsIdentityType(authlibtypes.TypeAccessPolicy) {
		if owner != "" && pluginServiceIdentity(requester) == owner {
			return true, ""
		}
		return false, "only the plugin that owns a custom API can call it as an access policy"
	}
	// Token-authenticated calls must stay within the calling service's delegated
	// grants before storage replaces the caller with the router's identity.
	// Session-authenticated middleware calls have no access token to check.
	if requester.GetAccessToken() != "" {
		verb, ok := rbac.ActionVerb(info.Verb)
		if !ok || !authz.CheckServicePermissions(requester, info.APIGroup, info.Resource, info.Subresource, verb).Allowed {
			return false, "the calling service lacks delegated permission for this action"
		}
	}
	if requester.HasRole(role) {
		return true, ""
	}
	return false, fmt.Sprintf("the %s role is required", strings.ToLower(string(role)))
}

// customKindVerbs are the verbs every stored kind serves.
var customKindVerbs = []string{"create", "delete", "deletecollection", "get", "list", "patch", "update", "watch"}

// manifestDiscovery is the aggregated discovery the group's handler serves,
// built from its manifest. TestCustomAPIDiscoveryMatchesHandler checks the
// two agree.
func manifestDiscovery(manifest *app.ManifestData, group metav1.APIGroup) apidiscoveryv2.APIGroupDiscovery {
	d := apidiscoveryv2.APIGroupDiscovery{ObjectMeta: metav1.ObjectMeta{Name: manifest.Group}}
	for _, gv := range group.Versions {
		i := slices.IndexFunc(manifest.Versions, func(v app.ManifestVersion) bool { return v.Name == gv.Version })
		if i < 0 {
			continue
		}
		version := apidiscoveryv2.APIVersionDiscovery{Version: gv.Version, Freshness: apidiscoveryv2.DiscoveryFreshnessCurrent}
		for _, kind := range manifest.Versions[i].Kinds {
			scope := apidiscoveryv2.ScopeNamespace
			if kind.Scope == string(resource.ClusterScope) {
				scope = apidiscoveryv2.ScopeCluster
			}
			version.Resources = append(version.Resources, apidiscoveryv2.APIResourceDiscovery{
				Resource: kind.Resource,
				// As the API server does, the response kind names only the kind, since
				// its group and version are the resource's own.
				ResponseKind:     &metav1.GroupVersionKind{Kind: kind.Kind},
				Scope:            scope,
				SingularResource: strings.ToLower(kind.Kind),
				Verbs:            slices.Clone(customKindVerbs),
			})
		}
		slices.SortFunc(version.Resources, func(a, b apidiscoveryv2.APIResourceDiscovery) int { return strings.Compare(a.Resource, b.Resource) })
		d.Versions = append(d.Versions, version)
	}
	return d
}

// customAPIsLoader is the routes loader with the runtime groups alongside:
// ProvideService finds them through customAPIsSource and gives them to the
// router.
type customAPIsLoader struct {
	RoutesLoader
	apis        *storedCustomAPIs
	definitions Backend
}

// Load adds custom.grafana.app to the base loader's groups.
func (l *customAPIsLoader) Load(ctx context.Context) ([]Backend, error) {
	backends, err := l.RoutesLoader.Load(ctx)
	if err != nil {
		return nil, err
	}
	return append(backends, l.definitions), nil
}

type customAPIsServiceLoader struct {
	*customAPIsLoader
	services.Service
}

func (l *customAPIsLoader) sourceStatuses() []sourceStatus {
	if s, ok := l.RoutesLoader.(loaderStatus); ok {
		return s.sourceStatuses()
	}
	return nil
}

func (l *customAPIsLoader) counters() []LoaderCounter {
	if s, ok := l.RoutesLoader.(loaderStatus); ok {
		return s.counters()
	}
	return nil
}

func (l *customAPIsLoader) shadowedGroups() []shadowedGroup {
	if s, ok := l.RoutesLoader.(loaderStatus); ok {
		return s.shadowedGroups()
	}
	return nil
}

func (l *customAPIsLoader) durations() []LoaderDuration {
	if s, ok := l.RoutesLoader.(loaderDurations); ok {
		return s.durations()
	}
	return nil
}

func (l *customAPIsLoader) UnregisteredGroupHandler() http.Handler {
	if s, ok := l.RoutesLoader.(unregisteredGroupLoader); ok {
		return s.UnregisteredGroupHandler()
	}
	return nil
}

// customAPIsSource is implemented by a loader that also supplies
// CustomAPIs groups.
type customAPIsSource interface {
	CustomAPIs() CustomAPIs
}

func (l *customAPIsLoader) CustomAPIs() CustomAPIs { return l.apis }

// WithCustomAPIs wraps loader to serve custom.grafana.app and the runtime
// groups when [router] custom_apis_enabled is set: by the standalone router,
// or by the router in Grafana's middleware mode. Grafana declares the
// definitions' roles either way, since the standalone router authorizes the
// definitions through the AuthZ service, which reads the stack's roles from
// Grafana's database. roles is nil in the standalone router.
func WithCustomAPIs(ctx context.Context, cfg *setting.Cfg, deps PluginDependencies, roles ac.Service, loader RoutesLoader) (RoutesLoader, error) {
	section := cfg.SectionWithEnvOverrides(routerSection)
	if !section.Key(customAPIsEnabledKey).MustBool(false) {
		return loader, nil
	}
	// The definitions' roles are declared like a local plugin's, before
	// Grafana registers its fixed roles at startup.
	if roles != nil {
		manifest, err := definitionsManifest()
		if err != nil {
			return nil, fmt.Errorf("%s: %w", customv0alpha1.APIGroup, err)
		}
		if err := declareManifestRoles(roles, manifest.Group, customAPIPluginID, manifest); err != nil {
			return nil, fmt.Errorf("%s: declaring roles: %w", customv0alpha1.APIGroup, err)
		}
	}
	if !standaloneRouter(cfg) && !MiddlewareEnabled(cfg, deps.Features) {
		logging.FromContext(ctx).Info("router: custom APIs are served by the standalone router or in middleware mode; only declaring their roles", "key", customAPIsEnabledKey)
		return loader, nil
	}
	ttl := section.Key(customAPIsTTLKey).MustDuration(defaultCustomAPIsTTL)
	if ttl <= 0 {
		return nil, fmt.Errorf("%s: %s must be positive", routerSection, customAPIsTTLKey)
	}
	apis, err := newStoredCustomAPIs(deps, ttl)
	if err != nil {
		return nil, err
	}
	definitions, err := newDefinitionsBackend(apis.deps)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", customv0alpha1.APIGroup, err)
	}
	wrapped := &customAPIsLoader{RoutesLoader: loader, apis: apis, definitions: definitions}
	if lifecycle, ok := loader.(services.Service); ok {
		return &customAPIsServiceLoader{customAPIsLoader: wrapped, Service: lifecycle}, nil
	}
	return wrapped, nil
}
