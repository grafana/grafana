// Package legacypermissions loads legacy permission snapshots. Transport callers
// must authenticate requests and authorize the namespace before loading permissions.
package legacypermissions

import (
	"context"
	"errors"
	"time"

	authcache "github.com/grafana/authlib/cache"
	claims "github.com/grafana/authlib/types"
	"github.com/open-feature/go-sdk/openfeature"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/trace"
	"golang.org/x/sync/singleflight"

	"github.com/grafana/grafana/pkg/apimachinery/identity"
	"github.com/grafana/grafana/pkg/infra/db"
	"github.com/grafana/grafana/pkg/infra/localcache"
	"github.com/grafana/grafana/pkg/infra/log"
	"github.com/grafana/grafana/pkg/infra/metrics"
	ac "github.com/grafana/grafana/pkg/services/accesscontrol"
	"github.com/grafana/grafana/pkg/services/accesscontrol/database"
	"github.com/grafana/grafana/pkg/services/accesscontrol/shadow"
	"github.com/grafana/grafana/pkg/services/authz/zanzana/legacyscopes"
	"github.com/grafana/grafana/pkg/services/featuremgmt"
	"github.com/grafana/grafana/pkg/services/folder"
	"github.com/grafana/grafana/pkg/services/licensing"
	"github.com/grafana/grafana/pkg/setting"
	"github.com/grafana/grafana/pkg/storage/legacysql"
)

const cacheTTL = ac.PermissionCacheTTL

var tracer = otel.Tracer("github.com/grafana/grafana/pkg/services/authz/rbac/legacypermissions")

// Snapshot once per request so its SQL contributions use the same settings,
// while subsequent requests observe license and feature changes.
type loadSettings struct {
	enforcementEnabled                 bool
	excludeRedundantManagedPermissions bool
}

// MigratedPermissions resolves only Zanzana grants, never legacy RBAC grants.
type MigratedPermissions interface {
	ResolveCurrentUserPermissions(context.Context, identity.Requester, bool) ([]ac.Permission, error)
}

type Loader struct {
	store             permissionStore
	catalog           *RoleCatalog
	actions           ac.ActionResolver
	cache             permissionCache
	cacheTTLOverride  *time.Duration
	cfg               *setting.Cfg
	openFeatureClient *openfeature.Client
	license           licensing.Licensing
	enforced          bool // Standalone loading always uses SQL-backed permissions without a license service.
	zanzana           MigratedPermissions
	scopeResolver     legacyscopes.ScopeResolver
	search            *PermissionSearch
	flight            singleflight.Group
	log               log.Logger
}

func NewLoader(sql db.DB, catalog *RoleCatalog, actionResolver ac.ActionResolver,
	cache *localcache.CacheService, cfg *setting.Cfg,
	license licensing.Licensing, zanzana MigratedPermissions,
) *Loader {
	return newEmbeddedLoader(sql, catalog, actionResolver, cache, cfg, license, zanzana, nil)
}

func newEmbeddedLoader(sql db.DB, catalog *RoleCatalog, actionResolver ac.ActionResolver,
	cache *localcache.CacheService, cfg *setting.Cfg,
	license licensing.Licensing, zanzana MigratedPermissions, scopeResolver legacyscopes.ScopeResolver,
) *Loader {
	loader := newLoader(legacysql.NewDatabaseProvider(sql), actionResolver, localPermissionCache{cache: cache}, cfg, zanzana,
		WithLicensing(license), WithRoleCatalog(catalog))
	loader.scopeResolver = scopeResolver
	searchResolver, _ := zanzana.(*ZanzanaPermissionResolver)
	loader.search = NewPermissionSearch(database.ProvideService(sql), catalog.snapshot, actionResolver, cache, scopeResolver, searchResolver, loader.log)
	return loader
}

// NewEnforcedLoader follows standalone AuthZ's SQL-backed policy without a local
// license or role catalog. Default roles must already be persisted in SQL.
// RemoteServer scopes cache keys to the validated transport tenant. Direct callers
// must not share a cached loader across tenants. This constructor registers no handler.
// The cache is the AuthZ server cache, which replicas can share.
func NewEnforcedLoader(database legacysql.LegacyDatabaseProvider, actions ac.ActionResolver,
	cache authcache.Cache, cfg *setting.Cfg,
	zanzana MigratedPermissions, scopeResolver legacyscopes.ScopeResolver,
	options ...LoaderOption,
) *Loader {
	loader := newLoader(database, actions, newSharedPermissionCache(cache), cfg, zanzana, options...)
	loader.enforced = true
	loader.scopeResolver = scopeResolver
	return loader
}

type LoaderOption func(*Loader)

// WithPermissionCacheTTL configures standalone permission cache expiry.
// Non-positive durations bypass cache storage without changing permission assembly.
func WithPermissionCacheTTL(ttl time.Duration) LoaderOption {
	return func(loader *Loader) { loader.cacheTTLOverride = &ttl }
}

func (l *Loader) permissionCacheTTL() time.Duration {
	if l.cacheTTLOverride != nil {
		return *l.cacheTTLOverride
	}
	return cacheTTL
}

func WithLicensing(license licensing.Licensing) LoaderOption {
	return func(loader *Loader) {
		loader.license = license
	}
}

func WithRoleCatalog(catalog *RoleCatalog) LoaderOption {
	return func(loader *Loader) {
		loader.catalog = catalog
	}
}

func newLoader(database legacysql.LegacyDatabaseProvider, actionResolver ac.ActionResolver,
	cache permissionCache, cfg *setting.Cfg,
	zanzana MigratedPermissions, options ...LoaderOption,
) *Loader {
	loader := &Loader{
		store:             permissionStore{database: database},
		actions:           actionResolver,
		cache:             cache,
		cfg:               cfg,
		openFeatureClient: openfeature.NewDefaultClient(),
		zanzana:           zanzana,
		log:               log.New("authz.legacypermissions"),
	}
	for _, option := range options {
		option(loader)
	}
	return loader
}

func (l *Loader) enforcementEnabled() bool {
	return l.enforced || l.license.FeatureEnabled("accesscontrol.enforcement")
}

var _ ac.UserPermissionsEvaluator = (*Loader)(nil)

// GetLocalUserPermissions is the existing RBAC RPC's evaluator seam. Identity
// reconstruction and final deduplication stay in that RPC, not in the loader.
func (l *Loader) GetLocalUserPermissions(ctx context.Context, user identity.Requester, options ac.Options) ([]ac.Permission, error) {
	return l.GetUserPermissions(ctx, user, options)
}

// GetUserPermissions accepts an already authenticated, normalized requester.
// The eventual transport adapter must validate caller trust and namespace before
// constructing it. This method does not authenticate arbitrary identity claims.
func (l *Loader) GetUserPermissions(ctx context.Context, user identity.Requester, options ac.Options) ([]ac.Permission, error) {
	ctx, span := tracer.Start(ctx, "authz.legacypermissions.GetUserPermissions")
	defer span.End()
	settings := l.settings(ctx)
	started := time.Now()
	// OSS timing includes Zanzana merging; licensed Enterprise measures only RBAC loading.
	if !settings.enforcementEnabled {
		defer func() { metrics.MAccessPermissionsSummary.Observe(time.Since(started).Seconds()) }()
	}
	cached := l.cfg.RBAC.PermissionCache && user.HasUniqueId()
	span.SetAttributes(attribute.Bool("cache.enabled", cached), attribute.Bool("cache.reload", options.ReloadCache), attribute.Bool("permission.shadow", shadow.IsShadow(ctx)))
	var permissions []ac.Permission
	var err error
	if !cached {
		permissions, err = l.withoutUniqueID(ctx, user, options, settings)
	} else if settings.enforcementEnabled || options.ReloadCache || shadow.IsShadow(ctx) {
		permissions, err = l.assemble(ctx, user, options, settings)
	} else {
		value, loadErr, _ := l.flight.Do(tenantCacheKey(ctx, ac.ManagedPermissionCacheKey(user.GetCacheKey(), settings.excludeRedundantManagedPermissions)), func() (any, error) {
			return l.assemble(ctx, user, options, settings)
		})
		err = loadErr
		if err == nil {
			permissions = value.([]ac.Permission)
		}
	}
	if settings.enforcementEnabled {
		metrics.MAccessPermissionsSummary.Observe(time.Since(started).Seconds())
	}
	if err != nil {
		return nil, err
	}
	if cached && !settings.enforcementEnabled {
		// Catalog grants must stay outside caches and singleflight: a request
		// joining an older SQL assembly still needs the current complete batch.
		static := l.catalog.Permissions(ac.GetOrgRoles(user)...)
		permissions = append(static, permissions...)
	}
	// Enterprise's unlicensed fallback has no Zanzana resolver. OSS itself
	// still merges Zanzana grants even though enforcement is always disabled.
	if l.zanzana == nil || (!settings.enforcementEnabled && l.license.Edition() != licensing.OpenSourceEdition) {
		return legacyscopes.ResolveUserScopes(ctx, user, l.scopeResolver, permissions)
	}
	resolve := func(ctx context.Context) ([]ac.Permission, error) {
		return l.zanzana.ResolveCurrentUserPermissions(ctx, user, options.ReloadCache)
	}
	var migrated []ac.Permission
	// Request-supplied memberships must be composed again; principal grants remain cacheable.
	if !cached || options.SkipZanzanaCache || l.cfg.IDUseExternalGroupsForGroupsClaim {
		migrated, err = resolve(ctx)
	} else {
		migrated, err = l.cached(ctx, "zanzana", ac.GetZanzanaUserPermissionCacheKey(user), options, resolve)
	}
	if err != nil {
		l.log.Warn("could not get zanzana user permissions, using legacy only", "error", err)
		return legacyscopes.ResolveUserScopes(ctx, user, l.scopeResolver, permissions)
	}
	return legacyscopes.ResolveUserScopes(ctx, user, l.scopeResolver, MergeUserPermissions(permissions, migrated))
}

func (l *Loader) settings(ctx context.Context) loadSettings {
	const defaultExcludeRedundantManagedPermissions = false

	return loadSettings{
		enforcementEnabled: l.enforcementEnabled(),
		excludeRedundantManagedPermissions: l.openFeatureClient.Boolean(
			ctx,
			featuremgmt.FlagExcludeRedundantManagedPermissions,
			defaultExcludeRedundantManagedPermissions,
			openfeature.TransactionContext(ctx),
		),
	}
}

func queryFor(orgID int64, p loadSettings) ac.GetUserPermissionsQuery {
	q := ac.GetUserPermissionsQuery{OrgID: orgID, ExcludeRedundantManagedPermissions: p.excludeRedundantManagedPermissions}
	if !p.enforcementEnabled {
		q.RolePrefixes = []string{ac.ManagedRolePrefix, ac.ExternalServiceRolePrefix}
	}
	return q
}

func basicRoleQueryFor(orgID int64, p loadSettings) ac.GetUserPermissionsQuery {
	q := queryFor(orgID, p)
	// Both old basic-role stores drop this flag; preserve that asymmetry.
	q.ExcludeRedundantManagedPermissions = false
	return q
}

func cachedAssignmentQueryFor(orgID int64, p loadSettings) ac.GetUserPermissionsQuery {
	q := queryFor(orgID, p)
	if p.enforcementEnabled {
		q.ExcludeRedundantManagedPermissions = false
	}
	return q
}

func internalID(user identity.Requester) (int64, error) {
	if user.IsIdentityType(claims.TypeUser, claims.TypeServiceAccount) {
		return user.GetInternalID()
	}
	return 0, nil
}

func sharedWithMe() ac.Permission {
	return ac.Permission{Action: folder.ActionFoldersRead, Scope: folder.ScopeFoldersProvider.GetResourceScopeUID(folder.SharedWithMeFolderUID)}
}

// withoutUniqueID loads identities that have no user row, such as anonymous and
// render. Remote calls cache the result for the permission TTL, as the RBAC
// service's Check does for anonymous users. Embedded calls stay uncached, as in
// local Access Control.
func (l *Loader) withoutUniqueID(ctx context.Context, user identity.Requester, options ac.Options, p loadSettings) ([]ac.Permission, error) {
	load := func(ctx context.Context) ([]ac.Permission, error) { return l.uncached(ctx, user, p) }
	if _, remote := ctx.Value(remoteNamespaceKey{}).(string); !remote || !l.cfg.RBAC.PermissionCache {
		return load(ctx)
	}
	// The remote key hashes the identity type, org, and role that the server set.
	key := ac.ManagedPermissionCacheKey(ac.GetUserDirectPermissionCacheKey(user), p.excludeRedundantManagedPermissions)
	return l.cached(ctx, string(user.GetIdentityType()), key, options, load)
}

func (l *Loader) uncached(ctx context.Context, user identity.Requester, p loadSettings) ([]ac.Permission, error) {
	q := queryFor(user.GetOrgID(), p)
	var err error
	if p.enforcementEnabled {
		q.UserID, err = internalID(user)
	} else {
		// OSS's uncached path intentionally uses the typed identifier, unlike its cached path.
		q.UserID, _ = identity.UserIdentifier(user.GetID())
	}
	if err != nil {
		return nil, err
	}
	q.Roles, q.TeamIDs = ac.GetOrgRoles(user), user.GetTeams()
	permissions, err := l.store.permissions(ctx, q)
	if err != nil {
		return nil, err
	}
	if p.enforcementEnabled {
		return l.actions.ExpandActionSets(append(permissions, sharedWithMe())), nil
	}
	static := append(l.catalog.Permissions(q.Roles...), sharedWithMe())
	return append(static, l.actions.ExpandActionSets(permissions)...), nil
}

func (l *Loader) assemble(ctx context.Context, user identity.Requester, options ac.Options, p loadSettings) (_ []ac.Permission, err error) {
	ctx, span := tracer.Start(ctx, "authz.legacypermissions.assemble")
	defer func() { endPermissionSpan(span, err) }()
	var chunks [][]ac.Permission
	for _, role := range ac.GetOrgRoles(user) {
		load := func(ctx context.Context) ([]ac.Permission, error) {
			q := basicRoleQueryFor(user.GetOrgID(), p)
			q.Roles = []string{role}
			stored, err := l.store.permissions(ctx, q)
			if err != nil {
				return nil, err
			}
			return l.actions.ExpandActionSets(stored), nil
		}
		var basic []ac.Permission
		var err error
		if p.enforcementEnabled {
			basic, err = l.cached(ctx, "basic_role", ac.GetBasicRolePermissionCacheKey(role, user.GetOrgID()), options, load)
		} else {
			// Local readers cache catalog and SQL grants together under this key.
			// This path adds fresh catalog grants separately, so it needs SQL-only
			// grants. The cached value includes catalog grants, and replacing it with
			// SQL-only grants would make local readers lose their catalog grants.
			basic, err = load(ctx)
		}
		if err != nil {
			return nil, err
		}
		chunks = append(chunks, basic)
	}
	teams, err := l.cachedTeams(ctx, user, options, p)
	if err != nil {
		return nil, err
	}
	q := cachedAssignmentQueryFor(user.GetOrgID(), p)
	baseKey := ac.GetUserDirectPermissionCacheKey(user)
	if options.ReloadCache && !shadow.IsShadow(ctx) {
		l.cacheDelete(ctx, tenantCacheKey(ctx, ac.ManagedPermissionCacheKey(baseKey, !q.ExcludeRedundantManagedPermissions)))
	}
	direct, err := l.cached(ctx, "direct", ac.ManagedPermissionCacheKey(baseKey, q.ExcludeRedundantManagedPermissions), options, func(ctx context.Context) ([]ac.Permission, error) {
		var err error
		q.UserID, err = internalID(user)
		if err != nil {
			return nil, err
		}
		stored, err := l.store.permissions(ctx, q)
		if err != nil {
			return nil, err
		}
		if p.enforcementEnabled {
			return l.actions.ExpandActionSets(append(stored, sharedWithMe())), nil
		}
		return append(l.actions.ExpandActionSets(stored), sharedWithMe()), nil
	})
	if err != nil {
		return nil, err
	}
	// Detach from cached slices. The exact capacity also prevents a later
	// Zanzana merge from mutating an assembly shared by concurrent callers.
	chunks = append(chunks, teams...)
	chunks = append(chunks, direct)
	count := 0
	for _, chunk := range chunks {
		count += len(chunk)
	}
	_, copySpan := tracer.Start(ctx, "authz.legacypermissions.assemble.copy")
	snapshot := make([]ac.Permission, 0, count)
	for _, chunk := range chunks {
		snapshot = append(snapshot, chunk...)
	}
	copySpan.SetAttributes(attribute.Int("result_count", count))
	copySpan.End()
	return snapshot, nil
}

func (l *Loader) cachedTeams(ctx context.Context, user identity.Requester, options ac.Options, p loadSettings) (_ [][]ac.Permission, err error) {
	ctx, span := tracer.Start(ctx, "authz.legacypermissions.cache.teams")
	span.SetAttributes(attribute.Bool("cache.reload", options.ReloadCache), attribute.Bool("permission.shadow", shadow.IsShadow(ctx)))
	defer func() { endPermissionSpan(span, err) }()
	if _, remote := ctx.Value(remoteNamespaceKey{}).(string); remote || l.permissionCacheTTL() <= 0 {
		return l.remoteCachedTeams(ctx, user, options, p)
	}
	var permissions [][]ac.Permission
	var missing []int64
	q := cachedAssignmentQueryFor(user.GetOrgID(), p)
	for _, teamID := range user.GetTeams() {
		baseKey := ac.GetTeamPermissionCacheKey(teamID, user.GetOrgID())
		if options.ReloadCache && !shadow.IsShadow(ctx) {
			l.cacheDelete(ctx, tenantCacheKey(ctx, ac.ManagedPermissionCacheKey(baseKey, !q.ExcludeRedundantManagedPermissions)))
		}
		if !options.ReloadCache {
			if value, ok := l.cacheGet(ctx, tenantCacheKey(ctx, ac.ManagedPermissionCacheKey(baseKey, q.ExcludeRedundantManagedPermissions))); ok {
				metrics.MAccessPermissionsCacheUsage.WithLabelValues(ac.CacheHit).Inc()
				permissions = append(permissions, value)
				continue
			}
		}
		missing = append(missing, teamID)
	}
	span.SetAttributes(attribute.Int("cache.hits", len(permissions)), attribute.Int("cache.misses", len(missing)))
	if len(missing) == 0 {
		return permissions, nil
	}
	metrics.MAccessPermissionsCacheUsage.WithLabelValues(ac.CacheMiss).Inc()
	q.TeamIDs = missing
	teams, err := l.store.teams(ctx, q)
	if err != nil {
		return nil, err
	}
	for teamID, grants := range teams {
		grants = l.actions.ExpandActionSets(grants)
		if !shadow.IsShadow(ctx) {
			l.cacheSet(ctx, tenantCacheKey(ctx, ac.ManagedPermissionCacheKey(ac.GetTeamPermissionCacheKey(teamID, user.GetOrgID()), q.ExcludeRedundantManagedPermissions)), grants)
		}
		permissions = append(permissions, grants)
	}
	return permissions, nil
}

func (l *Loader) cached(ctx context.Context, source, key string, options ac.Options, load func(context.Context) ([]ac.Permission, error)) (_ []ac.Permission, err error) {
	key = tenantCacheKey(ctx, key)
	ctx, span := tracer.Start(ctx, "authz.legacypermissions.cache")
	span.SetAttributes(attribute.String("cache.source", source), attribute.Bool("cache.reload", options.ReloadCache), attribute.Bool("permission.shadow", shadow.IsShadow(ctx)), attribute.Bool("cache.load_executed", false))
	defer func() { endPermissionSpan(span, err) }()
	if l.permissionCacheTTL() <= 0 {
		span.SetAttributes(attribute.Bool("cache.load_executed", true))
		return load(ctx)
	}
	if !options.ReloadCache {
		value, ok := l.cacheGet(ctx, key)
		span.SetAttributes(attribute.Bool("cache.hit", ok))
		if ok {
			metrics.MAccessPermissionsCacheUsage.WithLabelValues(ac.CacheHit).Inc()
			return value, nil
		}
	}
	metrics.MAccessPermissionsCacheUsage.WithLabelValues(ac.CacheMiss).Inc()
	// Shadow misses and refreshes must not populate the authoritative cache or join its writes.
	if shadow.IsShadow(ctx) {
		span.SetAttributes(attribute.Bool("cache.load_executed", true))
		return load(ctx)
	}
	unlock := l.cache.lock(key)
	defer unlock()
	// A refresh always loads. Otherwise, reuse an entry that another caller
	// filled while this call waited for the lock.
	if !options.ReloadCache {
		if value, ok := l.cacheGet(ctx, key); ok {
			return value, nil
		}
	}
	span.SetAttributes(attribute.Bool("cache.load_executed", true))
	fresh, err := load(ctx)
	if err != nil {
		return nil, err
	}
	l.cacheSet(ctx, key, fresh)
	return fresh, nil
}

// cacheGet, cacheSet, and cacheDelete treat cache failures as misses because SQL
// stays the source of truth, as in the AuthZ RBAC service. The span records the failure.
func (l *Loader) cacheGet(ctx context.Context, key string) ([]ac.Permission, bool) {
	value, ok, err := l.cache.get(ctx, key)
	if err != nil {
		recordCacheError(ctx, "read", err)
		return nil, false
	}
	return value, ok
}

func (l *Loader) cacheSet(ctx context.Context, key string, value []ac.Permission) {
	if err := l.cache.set(ctx, key, value, l.permissionCacheTTL()); err != nil {
		recordCacheError(ctx, "write", err)
	}
}

func (l *Loader) cacheDelete(ctx context.Context, key string) {
	if err := l.deleteEntry(ctx, key); err != nil {
		recordCacheError(ctx, "delete", err)
	}
}

func (l *Loader) deleteEntry(ctx context.Context, key string) error {
	unlock := l.cache.lock(key)
	defer unlock()
	return l.cache.delete(ctx, key)
}

func recordCacheError(ctx context.Context, operation string, err error) {
	span := trace.SpanFromContext(ctx)
	span.RecordError(err)
	span.SetAttributes(attribute.String("cache.error", operation))
}

// ClearUserPermissionCache removes the direct entries for both filtering policies
// and the Zanzana entry of the user in the tenant of ctx. Remote callers cannot
// reach it; remote entries expire after the TTL.
func (l *Loader) ClearUserPermissionCache(ctx context.Context, user identity.Requester) error {
	var errs []error
	deleteEntry := func(key string) { errs = append(errs, l.deleteEntry(ctx, tenantCacheKey(ctx, key))) }
	ac.ClearManagedPermissionCache(deleteEntry, ac.GetUserDirectPermissionCacheKey(user))
	deleteEntry(ac.GetZanzanaUserPermissionCacheKey(user))
	return errors.Join(errs...)
}
