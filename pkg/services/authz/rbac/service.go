package rbac

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/trace"
	"golang.org/x/sync/singleflight"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"k8s.io/apiserver/pkg/endpoints/request"

	authzv1 "github.com/grafana/authlib/authz/proto/v1"
	"github.com/grafana/authlib/cache"
	"github.com/grafana/authlib/types"

	"github.com/grafana/grafana/pkg/apimachinery/identity"
	"github.com/grafana/grafana/pkg/apimachinery/utils"

	"github.com/grafana/grafana/pkg/infra/log"
	"github.com/grafana/grafana/pkg/infra/tracing"
	"github.com/grafana/grafana/pkg/registry/apis/iam/common"
	"github.com/grafana/grafana/pkg/registry/apis/iam/legacy"
	"github.com/grafana/grafana/pkg/services/accesscontrol"
	authzextv1 "github.com/grafana/grafana/pkg/services/authz/proto/v1"
	"github.com/grafana/grafana/pkg/services/authz/rbac/store"
	"github.com/grafana/grafana/pkg/services/folder"
	"github.com/grafana/grafana/pkg/storage/legacysql"
)

const (
	shortCacheTTL = 30 * time.Second
	longCacheTTL  = 2 * time.Minute
)

type Service struct {
	authzv1.UnimplementedAuthzServiceServer
	authzextv1.UnimplementedLegacyAuthzServiceServer

	store                    store.Store
	folderStore              store.FolderStore
	permissionStore          store.PermissionStore
	userPermissionsEvaluator accesscontrol.UserPermissionsEvaluator
	userPermissionsResolver  UserPermissionsResolver
	actionResolver           accesscontrol.ActionResolver
	legacyScopeResolvers     *accesscontrol.ScopeResolverRegistry
	legacyScopeNamespace     types.NamespaceFormatter
	identityStore            legacy.LegacyIdentityStore
	settings                 Settings

	mapper MapperRegistry

	logger  log.Logger
	tracer  tracing.Tracer
	metrics *metrics

	// Deduplication of concurrent requests
	sf *singleflight.Group

	// Cache for user permissions, user team memberships and user basic roles
	idCache         cacheWrap[store.UserIdentifiers]
	permCache       cacheWrap[map[string]bool]
	permDenialCache cacheWrap[bool]
	userTeamCache   cacheWrap[[]int64]
	basicRoleCache  cacheWrap[store.BasicRole]
	folderCache     cacheWrap[folderTree]
	teamIDCache     cacheWrap[map[int64]string]
}

type UserPermissionsResolver interface {
	ResolveCurrentUserPermissions(ctx context.Context, user identity.Requester, skipCache bool) ([]accesscontrol.Permission, error)
	ResolvePermissionScopes(context.Context, identity.Requester, []accesscontrol.Permission) ([]accesscontrol.Permission, error)
}

type Settings struct {
	AnonOrgRole string
	// CacheTTL is the time to live for the permission cache entries.
	// Set to 0 to disable caching.
	CacheTTL time.Duration
	// LocalFolderCacheTTL, when non-zero, adds an in-memory L1 cache in front
	// of the remote folder cache to reduce round-trips and deserialization cost.
	LocalFolderCacheTTL time.Duration
}

func NewService(
	sql legacysql.LegacyDatabaseProvider,
	folderStore store.FolderStore,
	identityStore legacy.LegacyIdentityStore,
	permissionStore store.PermissionStore,
	userPermissionsEvaluator accesscontrol.UserPermissionsEvaluator,
	userPermissionsResolver UserPermissionsResolver,
	actionResolver accesscontrol.ActionResolver,
	logger log.Logger,
	tracer tracing.Tracer,
	reg prometheus.Registerer,
	cache cache.Cache,
	settings Settings,
) *Service {
	if settings.AnonOrgRole == "" {
		settings.AnonOrgRole = "Viewer"
	}
	return &Service{
		store:                    store.NewStore(sql, tracer),
		folderStore:              folderStore,
		permissionStore:          permissionStore,
		actionResolver:           actionResolver,
		identityStore:            identityStore,
		settings:                 settings,
		userPermissionsEvaluator: userPermissionsEvaluator,
		userPermissionsResolver:  userPermissionsResolver,
		logger:                   logger,
		tracer:                   tracer,
		metrics:                  newMetrics(reg),
		mapper:                   NewMapperRegistry(),
		idCache:                  newCacheWrap[store.UserIdentifiers](cache, logger, tracer, longCacheTTL),
		permCache:                newCacheWrap[map[string]bool](cache, logger, tracer, settings.CacheTTL),
		permDenialCache:          newCacheWrap[bool](cache, logger, tracer, settings.CacheTTL),
		userTeamCache:            newCacheWrap[[]int64](cache, logger, tracer, settings.CacheTTL),
		basicRoleCache:           newCacheWrap[store.BasicRole](cache, logger, tracer, settings.CacheTTL),
		folderCache:              newCacheWrap[folderTree](cache, logger, tracer, settings.CacheTTL, settings.LocalFolderCacheTTL),
		teamIDCache:              newCacheWrap[map[int64]string](cache, logger, tracer, longCacheTTL),
		sf:                       new(singleflight.Group),
	}
}

func (s *Service) Check(ctx context.Context, req *authzv1.CheckRequest) (*authzv1.CheckResponse, error) {
	ctx, span := s.tracer.Start(ctx, "authz_direct_db.service.Check")
	defer span.End()
	ctxLogger := s.logger.FromContext(ctx).New(
		"subject", req.GetSubject(),
		"namespace", req.GetNamespace(),
		"group", req.GetGroup(),
		"resource", req.GetResource(),
		"subresource", req.GetSubresource(),
		"verb", req.GetVerb(),
	)
	defer func(start time.Time) {
		ctxLogger.Debug("Check execution time", "duration", time.Since(start).Milliseconds())
	}(time.Now())

	allow := &authzv1.CheckResponse{Allowed: true}
	deny := &authzv1.CheckResponse{Allowed: false}

	checkReq, err := s.validateCheckRequest(ctx, req)
	if err != nil {
		ctxLogger.Error("invalid request", "error", err)
		s.metrics.requestCount.WithLabelValues("true", "false", req.GetVerb(), req.GetGroup(), req.GetResource(), req.GetSubresource()).Inc()
		return deny, err
	}
	ctx = request.WithNamespace(ctx, req.GetNamespace())

	span.SetAttributes(
		attribute.String("subject", req.Subject),
		attribute.String("namespace", checkReq.Namespace.Value),
		attribute.String("action", checkReq.Action),
		attribute.String("name", checkReq.Name),
		attribute.String("folder", checkReq.ParentFolder),
		attribute.Bool("allowed", false),
	)

	permDenialKey := userPermDenialCacheKey(checkReq.Namespace.Value, checkReq.UserUID, checkReq.Action, checkReq.ActionSets, checkReq.Name, checkReq.ParentFolder)
	if _, ok := s.permDenialCache.Get(ctx, permDenialKey); ok {
		s.metrics.permissionCacheUsage.WithLabelValues("true", checkReq.Action).Inc()
		s.metrics.requestCount.WithLabelValues("false", "true", req.GetVerb(), req.GetGroup(), req.GetResource(), req.GetSubresource()).Inc()
		return deny, nil
	}

	getTree := s.newFolderTreeGetter(ctx, checkReq.Namespace, false)

	// Used by checkPermissionsWithFolderAuthZ (mapper miss). In order to fetch folder permissions once.
	getFolderScope := s.newFolderScopeGetter(ctx, checkReq.Namespace, checkReq.IdentityType, checkReq.UserUID, checkReq.Verb, false)

	cachedPerms, err := s.getCachedIdentityPermissions(ctx, checkReq.Namespace, checkReq.IdentityType, checkReq.UserUID, checkReq.Action, checkReq.ActionSets)
	if err == nil {
		allowed, err := s.checkPermission(ctx, cachedPerms, getFolderScope, checkReq, getTree)
		if err != nil {
			ctxLogger.Error("could not check permission", "error", err)
			s.metrics.requestCount.WithLabelValues("true", "true", req.GetVerb(), req.GetGroup(), req.GetResource(), req.GetSubresource()).Inc()
			return deny, err
		}
		if allowed {
			s.metrics.permissionCacheUsage.WithLabelValues("true", checkReq.Action).Inc()
			s.metrics.requestCount.WithLabelValues("false", "true", req.GetVerb(), req.GetGroup(), req.GetResource(), req.GetSubresource()).Inc()
			span.SetAttributes(attribute.Bool("allowed", true))
			return allow, nil
		}
	}
	s.metrics.permissionCacheUsage.WithLabelValues("false", checkReq.Action).Inc()

	permissions, err := s.getIdentityPermissions(ctx, checkReq.Namespace, checkReq.IdentityType, checkReq.UserUID, checkReq.Action, checkReq.ActionSets)
	if err != nil {
		ctxLogger.Error("could not get user permissions", "subject", req.GetSubject(), "error", err)
		s.metrics.requestCount.WithLabelValues("true", "true", req.GetVerb(), req.GetGroup(), req.GetResource(), req.GetSubresource()).Inc()
		return deny, err
	}

	allowed, err := s.checkPermission(ctx, permissions, getFolderScope, checkReq, getTree)
	if err != nil {
		ctxLogger.Error("could not check permission", "error", err)
		s.metrics.requestCount.WithLabelValues("true", "true", req.GetVerb(), req.GetGroup(), req.GetResource(), req.GetSubresource()).Inc()
		return deny, err
	}

	if !allowed {
		s.permDenialCache.Set(ctx, permDenialKey, true)
	}

	s.metrics.requestCount.WithLabelValues("false", "true", req.GetVerb(), req.GetGroup(), req.GetResource(), req.GetSubresource()).Inc()
	span.SetAttributes(attribute.Bool("allowed", allowed))
	return &authzv1.CheckResponse{Allowed: allowed}, nil
}

// batchCheckGroup represents a group of checks that share the same action,
// allowing them to share a single permission lookup.
type batchCheckGroup struct {
	action            string
	actionSets        []string
	items             []*authzv1.BatchCheckItem
	checkReqs         []*checkRequest
	requiresFreshData bool // true if any item in the group requires fresh data
}

func (s *Service) BatchCheck(ctx context.Context, req *authzv1.BatchCheckRequest) (*authzv1.BatchCheckResponse, error) {
	ctx, span := s.tracer.Start(ctx, "authz_direct_db.service.BatchCheck")
	defer span.End()

	checks := req.GetChecks()
	span.SetAttributes(
		attribute.String("namespace", req.GetNamespace()),
		attribute.String("subject", req.GetSubject()),
		attribute.Int("check_count", len(checks)),
	)

	ctxLogger := s.logger.FromContext(ctx).New(
		"subject", req.GetSubject(),
		"namespace", req.GetNamespace(),
		"check_count", len(checks),
	)
	defer func(start time.Time) {
		ctxLogger.Debug("BatchCheck execution time", "duration", time.Since(start).Milliseconds())
	}(time.Now())

	if _, has := types.AuthInfoFrom(ctx); !has {
		return nil, status.Error(codes.Internal, "could not get auth info from context")
	}

	if len(checks) == 0 {
		return &authzv1.BatchCheckResponse{
			Results: make(map[string]*authzv1.BatchCheckResult),
		}, nil
	}

	if len(checks) > types.MaxBatchCheckItems {
		return nil, status.Errorf(codes.InvalidArgument, "batch check exceeds maximum of %d items", types.MaxBatchCheckItems)
	}

	results := make(map[string]*authzv1.BatchCheckResult, len(checks))

	// Validate namespace
	ns, err := validateNamespace(ctx, req.GetNamespace())
	if err != nil {
		ctxLogger.Error("invalid namespace", "error", err)
		return s.batchCheckErrorResponse(checks, err), nil
	}
	ctx = request.WithNamespace(ctx, ns.Value)

	// Validate subject
	userUID, idType, err := s.validateSubject(ctx, req.GetSubject())
	if err != nil {
		ctxLogger.Error("invalid subject", "error", err)
		return s.batchCheckErrorResponse(checks, err), nil
	}

	// Group checks by action and process each group.
	// Share a single folder tree getter across all groups to avoid redundant folder list calls.
	// If any group requires fresh data, skip the cache for everyone — the fresh tree is
	// at least as recent as what the cache would return.
	groups := s.groupBatchCheckItems(ctx, checks, ns, userUID, idType, results)
	var skipCache bool
	for _, g := range groups {
		if g.requiresFreshData {
			skipCache = true
			break
		}
	}
	getTree := s.newFolderTreeGetter(ctx, ns, skipCache)
	for _, group := range groups {
		s.processBatchCheckGroup(ctx, ctxLogger, group, ns, idType, userUID, getTree, results)
	}

	// Verify all checks have a result (defensive check)
	if len(results) != len(checks) {
		return nil, status.Errorf(codes.Internal, "batch check failed: expected %d results, got %d", len(checks), len(results))
	}
	for _, item := range checks {
		if _, ok := results[item.GetCorrelationId()]; !ok {
			return nil, status.Errorf(codes.Internal, "batch check failed: missing result for correlation_id %q", item.GetCorrelationId())
		}
	}

	span.SetAttributes(attribute.Int("groups_processed", len(groups)))

	return &authzv1.BatchCheckResponse{Results: results}, nil
}

// batchCheckErrorResponse creates an error response for all checks in a batch.
func (s *Service) batchCheckErrorResponse(checks []*authzv1.BatchCheckItem, err error) *authzv1.BatchCheckResponse {
	results := make(map[string]*authzv1.BatchCheckResult, len(checks))
	for _, item := range checks {
		results[item.GetCorrelationId()] = &authzv1.BatchCheckResult{Allowed: false, Error: err.Error()}
	}
	return &authzv1.BatchCheckResponse{Results: results}
}

// groupBatchCheckItems validates and groups batch check items by action and
// action-set shape, so items in a group can share a single permission lookup.
// Items that fail validation are added directly to results with an error.
func (s *Service) groupBatchCheckItems(
	ctx context.Context,
	checks []*authzv1.BatchCheckItem,
	ns types.NamespaceInfo,
	userUID string,
	idType types.IdentityType,
	results map[string]*authzv1.BatchCheckResult,
) map[string]*batchCheckGroup {
	groups := make(map[string]*batchCheckGroup)

	for _, item := range checks {
		action, actionSets, err := s.validateAction(ctx, item.GetGroup(), item.GetResource(), item.GetSubresource(), item.GetVerb())
		if err != nil {
			results[item.GetCorrelationId()] = &authzv1.BatchCheckResult{Allowed: false, Error: err.Error()}
			continue
		}

		checkReq := &checkRequest{
			Namespace:    ns,
			UserUID:      userUID,
			IdentityType: idType,
			Action:       action,
			ActionSets:   actionSets,
			Group:        item.GetGroup(),
			Resource:     item.GetResource(),
			Subresource:  item.GetSubresource(),
			Verb:         item.GetVerb(),
			Name:         item.GetName(),
			ParentFolder: item.GetFolder(),
		}

		requiresFresh := s.requiresFreshData(item.GetFreshnessTimestamp())

		// Group by the same identity as the permission cache (action + action-set shape).
		groupKey := permCacheActionPart(action, actionSets)
		if g, ok := groups[groupKey]; ok {
			g.items = append(g.items, item)
			g.checkReqs = append(g.checkReqs, checkReq)
			// Bypass the cache for the entire group as soon as one check requires fresh data
			if requiresFresh {
				g.requiresFreshData = true
			}
		} else {
			groups[groupKey] = &batchCheckGroup{
				action:            action,
				actionSets:        actionSets,
				items:             []*authzv1.BatchCheckItem{item},
				checkReqs:         []*checkRequest{checkReq},
				requiresFreshData: requiresFresh,
			}
		}
	}

	return groups
}

// requiresFreshData checks if a freshness timestamp indicates that fresh data is needed.
// Returns true if the timestamp is more recent than (now - cache TTL).
func (s *Service) requiresFreshData(freshnessTimestamp int64) bool {
	if freshnessTimestamp <= 0 {
		return false
	}
	freshnessTime := time.UnixMilli(freshnessTimestamp)
	cacheExpiryTime := time.Now().Add(-s.settings.CacheTTL)
	return freshnessTime.After(cacheExpiryTime)
}

// processBatchCheckGroup processes a single group of checks that share the same action.
// It fetches permissions once and evaluates all checks in the group against them.
// A single folderTreeGetter is shared across all items so the tree is fetched at most once.
func (s *Service) processBatchCheckGroup(
	ctx context.Context,
	ctxLogger log.Logger,
	group *batchCheckGroup,
	ns types.NamespaceInfo,
	idType types.IdentityType,
	userUID string,
	getTree folderTreeGetter,
	results map[string]*authzv1.BatchCheckResult,
) {
	permissions, err := s.getPermissionsForGroup(ctx, group, ns, idType, userUID)
	if err != nil {
		ctxLogger.Error("could not get permissions", "namespace", ns.Value, "action", group.action, "error", err)
		for _, item := range group.items {
			results[item.GetCorrelationId()] = &authzv1.BatchCheckResult{Allowed: false, Error: err.Error()}
		}
		return
	}

	// Used by checkPermissionsWithFolderAuthZ (mapper miss cas). In order to fetch folder permissions once.
	var folderScopeGetter = make(map[string]folderScopeGetter)

	for i, item := range group.items {
		checkReq := group.checkReqs[i]

		if _, ok := folderScopeGetter[checkReq.Verb]; !ok {
			folderScopeGetter[checkReq.Verb] = s.newFolderScopeGetter(ctx, ns, idType, userUID, checkReq.Verb, group.requiresFreshData)
		}

		allowed, err := s.checkPermission(ctx, permissions, folderScopeGetter[checkReq.Verb], checkReq, getTree)
		if err != nil {
			results[item.GetCorrelationId()] = &authzv1.BatchCheckResult{Allowed: false, Error: err.Error()}
			continue
		}
		results[item.GetCorrelationId()] = &authzv1.BatchCheckResult{Allowed: allowed}
	}
}

// getPermissionsForGroup fetches permissions for a batch check group,
// either from cache or from the store depending on freshness requirements.
func (s *Service) getPermissionsForGroup(
	ctx context.Context,
	group *batchCheckGroup,
	ns types.NamespaceInfo,
	idType types.IdentityType,
	userUID string,
) (map[string]bool, error) {
	if group.requiresFreshData {
		return s.getIdentityPermissions(ctx, ns, idType, userUID, group.action, group.actionSets)
	}

	// Try cache first, then fall back to store
	permissions, err := s.getCachedIdentityPermissions(ctx, ns, idType, userUID, group.action, group.actionSets)
	if err != nil {
		return s.getIdentityPermissions(ctx, ns, idType, userUID, group.action, group.actionSets)
	}
	return permissions, nil
}

// folderScopeGetter is a lazily-evaluated, memoized function that returns the
// folder scope map for an identity/verb. Create one instance per logical
// call-site (e.g. per batch group or per single Check) so the folder
// permission lookup happens at most once, and only when an item actually
// reaches the folder branch.
type folderScopeGetter func() (map[string]bool, error)

// newFolderScopeGetter returns a folderScopeGetter that resolves the folder
// scope map at most once. Items that short-circuit before the folder branch
// (no stack role, capabilities probe) never trigger the lookup.
func (s *Service) newFolderScopeGetter(ctx context.Context, ns types.NamespaceInfo, idType types.IdentityType, userUID, verb string, requiresFresh bool) folderScopeGetter {
	var (
		result   map[string]bool
		fetchErr error
		fetched  bool
	)
	return func() (map[string]bool, error) {
		if fetched {
			return result, fetchErr
		}
		fetched = true
		result, _, fetchErr = s.resolveFolderScopeMap(ctx, ns, idType, userUID, verb, requiresFresh)
		return result, fetchErr
	}
}

// resolveFolderScopeMap returns the folder scope map for the given verb/identity,
// plus whether it came from cache.
func (s *Service) resolveFolderScopeMap(ctx context.Context, ns types.NamespaceInfo, idType types.IdentityType, userUID, verb string, requiresFresh bool) (map[string]bool, bool, error) {
	folderAction, folderActionSets := dualCheckFolderAuthz(verb)
	if requiresFresh {
		perms, err := s.getIdentityPermissions(ctx, ns, idType, userUID, folderAction, folderActionSets)
		return perms, false, err
	}

	perms, err := s.getCachedIdentityPermissions(ctx, ns, idType, userUID, folderAction, folderActionSets)
	if err != nil {
		perms, err = s.getIdentityPermissions(ctx, ns, idType, userUID, folderAction, folderActionSets)
		return perms, false, err
	}
	return perms, true, nil
}

func (s *Service) List(ctx context.Context, req *authzv1.ListRequest) (*authzv1.ListResponse, error) {
	ctx, span := s.tracer.Start(ctx, "authz_direct_db.service.List")
	defer span.End()
	ctxLogger := s.logger.FromContext(ctx).New(
		"subject", req.GetSubject(),
		"namespace", req.GetNamespace(),
		"group", req.GetGroup(),
		"resource", req.GetResource(),
		"subresource", req.GetSubresource(),
		"verb", req.GetVerb(),
	)
	defer func(start time.Time) {
		ctxLogger.Debug("List execution time", "duration", time.Since(start).Milliseconds())
	}(time.Now())

	listReq, err := s.validateListRequest(ctx, req)
	if err != nil {
		ctxLogger.Error("invalid request", "error", err)
		s.metrics.requestCount.WithLabelValues("true", "false", req.GetVerb(), req.GetGroup(), req.GetResource(), req.GetSubresource()).Inc()
		return &authzv1.ListResponse{}, err
	}
	ctx = request.WithNamespace(ctx, req.GetNamespace())

	span.SetAttributes(
		attribute.String("subject", req.Subject),
		attribute.String("namespace", listReq.Namespace.Value),
		attribute.String("action", listReq.Action),
	)

	var permissions map[string]bool
	cacheHit := false

	if !listReq.Options.SkipCache {
		permissions, err = s.getCachedIdentityPermissions(ctx, listReq.Namespace, listReq.IdentityType, listReq.UserUID, listReq.Action, listReq.ActionSets)
		if err == nil {
			s.metrics.permissionCacheUsage.WithLabelValues("true", listReq.Action).Inc()
			cacheHit = true
		}
	}
	if err != nil || listReq.Options.SkipCache {
		s.metrics.permissionCacheUsage.WithLabelValues("false", listReq.Action).Inc()

		permissions, err = s.getIdentityPermissions(ctx, listReq.Namespace, listReq.IdentityType, listReq.UserUID, listReq.Action, listReq.ActionSets)
		if err != nil {
			ctxLogger.Error("could not get user permissions", "subject", req.GetSubject(), "error", err)
			s.metrics.requestCount.WithLabelValues("true", "true", req.GetVerb(), req.GetGroup(), req.GetResource(), req.GetSubresource()).Inc()
			return nil, err
		}
	}

	resp, err := s.listPermission(ctx, permissions, listReq)
	s.metrics.requestCount.WithLabelValues(strconv.FormatBool(err != nil), "true", req.GetVerb(), req.GetGroup(), req.GetResource(), req.GetSubresource()).Inc()
	if err != nil {
		return nil, err
	}

	if resp != nil && resp.Zookie != nil {
		if cacheHit && time.Duration(time.Now().Unix()-resp.Zookie.Timestamp) < s.settings.CacheTTL {
			resp.Zookie = &authzv1.Zookie{Timestamp: time.Now().Add(-s.settings.CacheTTL).Unix()}
		}
	}

	return resp, nil
}

func (s *Service) validateCheckRequest(ctx context.Context, req *authzv1.CheckRequest) (*checkRequest, error) {
	ctx, span := s.tracer.Start(ctx, "authz_direct_db.service.validateCheckRequest")
	defer span.End()

	ns, err := validateNamespace(ctx, req.GetNamespace())
	if err != nil {
		return nil, err
	}

	userUID, idType, err := s.validateSubject(ctx, req.GetSubject())
	if err != nil {
		return nil, err
	}

	action, actionSets, err := s.validateAction(ctx, req.GetGroup(), req.GetResource(), req.GetSubresource(), req.GetVerb())
	if err != nil {
		return nil, err
	}

	if req.GetResource() == "" && req.GetSubresource() != "" {
		return nil, status.Error(codes.InvalidArgument, "resource is required when subresource is provided")
	}

	checkReq := &checkRequest{
		Namespace:    ns,
		UserUID:      userUID,
		IdentityType: idType,
		Action:       action,
		ActionSets:   actionSets,
		Group:        req.GetGroup(),
		Resource:     req.GetResource(),
		Subresource:  req.GetSubresource(),
		Verb:         req.GetVerb(),
		Name:         req.GetName(),
		ParentFolder: req.GetFolder(),
	}
	return checkReq, nil
}

func (s *Service) validateListRequest(ctx context.Context, req *authzv1.ListRequest) (*listRequest, error) {
	ctx, span := s.tracer.Start(ctx, "authz_direct_db.service.validateListRequest")
	defer span.End()

	ns, err := validateNamespace(ctx, req.GetNamespace())
	if err != nil {
		return nil, err
	}

	userUID, idType, err := s.validateSubject(ctx, req.GetSubject())
	if err != nil {
		return nil, err
	}

	action, actionSets, err := s.validateAction(ctx, req.GetGroup(), req.GetResource(), req.GetSubresource(), req.GetVerb())
	if err != nil {
		return nil, err
	}

	authzOptions := req.GetOptions()
	if authzOptions == nil {
		authzOptions = &authzv1.ListRequestOptions{}
	}
	options := &ListRequestOptions{
		SkipCache: authzOptions.Skipcache,
	}

	listReq := &listRequest{
		Namespace:    ns,
		UserUID:      userUID,
		IdentityType: idType,
		Action:       action,
		ActionSets:   actionSets,
		Group:        req.GetGroup(),
		Resource:     req.GetResource(),
		Subresource:  req.GetSubresource(),
		Verb:         req.GetVerb(),
		Options:      options,
	}
	return listReq, nil
}

func validateNamespace(ctx context.Context, nameSpace string) (types.NamespaceInfo, error) {
	if nameSpace == "" {
		return types.NamespaceInfo{}, status.Error(codes.InvalidArgument, "namespace is required")
	}

	authInfo, has := types.AuthInfoFrom(ctx)
	if !has {
		return types.NamespaceInfo{}, status.Error(codes.Internal, "could not get auth info from context")
	}

	if !types.NamespaceMatches(authInfo.GetNamespace(), nameSpace) {
		return types.NamespaceInfo{}, status.Error(codes.PermissionDenied, "namespace does not match")
	}

	ns, err := types.ParseNamespace(nameSpace)
	if err != nil {
		return types.NamespaceInfo{}, fmt.Errorf("could not parse namespace: %w", err)
	}

	return ns, nil
}

func (s *Service) validateSubject(ctx context.Context, subject string) (string, types.IdentityType, error) {
	if subject == "" {
		return "", "", status.Error(codes.InvalidArgument, "subject is required")
	}

	ctxLogger := s.logger.FromContext(ctx)
	identityType, userUID, err := types.ParseTypeID(subject)
	if err != nil {
		return "", "", err
	}

	// Permission check currently only checks user, anonymous user, service account and renderer permissions
	if !types.IsIdentityType(identityType, types.TypeUser, types.TypeServiceAccount, types.TypeAnonymous, types.TypeRenderService) {
		ctxLogger.Error("unsupported identity type", "type", identityType)
		return "", "", status.Error(codes.PermissionDenied, "unsupported identity type")
	}

	return userUID, identityType, nil
}

// Find the action for a selected verb
func (s *Service) validateAction(ctx context.Context, group, resource, subresource, verb string) (string, []string, error) {
	ctxLogger := s.logger.FromContext(ctx)

	t, ok := s.mapper.Get(group, resource, subresource)
	if !ok {
		ctxLogger.Debug("resource not in mapper, using K8s-native fallback", "group", group, "resource", resource, "subresource", subresource)
		t = newK8sNativeMapping(group, resource, subresource)
	}

	action, ok := t.Action(verb)
	if !ok {
		ctxLogger.Error("unsupported verb", "group", group, "resource", resource, "subresource", subresource, "verb", verb)
		return "", nil, status.Error(codes.NotFound, "unsupported verb")
	}

	actionSets := t.ActionSets(verb)

	return action, actionSets, nil
}

func (s *Service) getIdentityPermissions(ctx context.Context, ns types.NamespaceInfo, idType types.IdentityType, userID, action string, actionSets []string) (map[string]bool, error) {
	ctx, span := s.tracer.Start(ctx, "authz_direct_db.service.getIdentityPermissions")
	defer span.End()

	switch idType {
	case types.TypeAnonymous:
		return s.getAnonymousPermissions(ctx, ns, action, actionSets)
	case types.TypeRenderService:
		return s.getRendererPermissions(ctx, action)
	case types.TypeUser, types.TypeServiceAccount:
		return s.getUserPermissions(ctx, ns, userID, action, actionSets)
	default:
		return nil, fmt.Errorf("unsupported identity type: %s", idType)
	}
}

func (s *Service) getCachedIdentityPermissions(ctx context.Context, ns types.NamespaceInfo, idType types.IdentityType, userID, action string, actionSets []string) (map[string]bool, error) {
	ctx, span := s.tracer.Start(ctx, "authz_direct_db.service.getCachedIdentityPermissions")
	defer span.End()

	switch idType {
	case types.TypeAnonymous:
		anonPermKey := anonymousPermCacheKey(ns.Value, action, actionSets)
		if cached, ok := s.permCache.Get(ctx, anonPermKey); ok {
			return cached, nil
		}
		return nil, cache.ErrNotFound
	case types.TypeRenderService:
		return nil, cache.ErrNotFound
	case types.TypeUser, types.TypeServiceAccount:
		userIdentifiers, err := s.GetUserIdentifiers(ctx, ns, userID)
		if err != nil {
			return nil, err
		}
		userPermKey := userPermCacheKey(ns.Value, userIdentifiers.UID, action, actionSets)
		if cached, ok := s.permCache.Get(ctx, userPermKey); ok {
			return cached, nil
		}
		return nil, cache.ErrNotFound
	default:
		return nil, fmt.Errorf("unsupported identity type: %s", idType)
	}
}

func (s *Service) getUserPermissions(ctx context.Context, ns types.NamespaceInfo, userID, action string, actionSets []string) (map[string]bool, error) {
	ctx, span := s.tracer.Start(ctx, "authz_direct_db.service.getUserPermissions")
	defer span.End()

	userIdentifiers, err := s.GetUserIdentifiers(ctx, ns, userID)
	if err != nil {
		return nil, err
	}

	userPermKey := userPermCacheKey(ns.Value, userIdentifiers.UID, action, actionSets)
	res, err, _ := s.sf.Do(userPermKey+"_getUserPermissions", func() (interface{}, error) {
		basicRoles, err := s.getUserBasicRole(ctx, ns, userIdentifiers)
		if err != nil {
			return nil, err
		}

		teamIDs, err := s.getUserTeams(ctx, ns, userIdentifiers)
		if err != nil {
			return nil, err
		}

		userPermQuery := store.PermissionsQuery{
			UserID:        userIdentifiers.ID,
			Action:        action,
			ActionSets:    actionSets,
			TeamIDs:       teamIDs,
			Role:          basicRoles.Role,
			IsServerAdmin: basicRoles.IsAdmin,
		}

		hasWildcard, err := s.hasWildcardPermission(ctx, ns, userPermQuery)
		if err != nil {
			return nil, err
		}
		span.SetAttributes(attribute.Bool("wildcard_probe_hit", hasWildcard))
		if hasWildcard {
			scopeMap := map[string]bool{"*": true}
			s.permCache.Set(ctx, userPermKey, scopeMap)
			return scopeMap, nil
		}

		permissions, err := s.permissionStore.GetUserPermissions(ctx, ns, userPermQuery)
		if err != nil {
			return nil, err
		}
		scopeMap := s.getScopeMap(permissions)

		scopeMap, err = s.resolveScopeMap(ctx, ns, action, scopeMap)
		if err != nil {
			return nil, fmt.Errorf("could not resolve scope map: %w", err)
		}

		s.permCache.Set(ctx, userPermKey, scopeMap)
		span.SetAttributes(attribute.Int("num_permissions_fetched", len(permissions)))

		return scopeMap, nil
	})

	if err != nil {
		return nil, err
	}

	return res.(map[string]bool), nil
}

// hasWildcardPermission reports whether the query matches a permission with a
// wildcard scope from wildcardScopes. getScopeMap collapses the full permission
// list to {"*": true} when it contains such a row, so a hit gives the same
// result as the full fetch without loading every row. Identities with one
// managed grant per resource can have more than 100k rows for one action.
func (s *Service) hasWildcardPermission(ctx context.Context, ns types.NamespaceInfo, query store.PermissionsQuery) (bool, error) {
	scopes := wildcardScopes(query.Action)
	if len(scopes) == 0 {
		return false, nil
	}
	query.Scopes = scopes
	return s.permissionStore.HasUserPermissions(ctx, ns, query)
}

// wildcardScopes returns wildcard scopes that getScopeMap collapses to "*"
// for the kind of the action and for folders, which grant access to the
// resources they contain. The list does not need to be complete: a scope
// that is not in the list only causes the full fetch.
func wildcardScopes(action string) []string {
	kind, _, ok := strings.Cut(action, ":")
	if !ok || kind == "" {
		return nil
	}
	kinds := []string{kind}
	if kind != "folders" {
		kinds = append(kinds, "folders")
	}
	scopes := []string{"*"}
	for _, k := range kinds {
		scopes = append(scopes, k+":*")
		// getScopeMap maps settings:<section>:* to one section, not to "*".
		if k != "settings" {
			scopes = append(scopes, k+":uid:*", k+":id:*")
		}
	}
	return scopes
}

func (s *Service) getAnonymousPermissions(ctx context.Context, ns types.NamespaceInfo, action string, actionSets []string) (map[string]bool, error) {
	ctx, span := s.tracer.Start(ctx, "authz_direct_db.service.getAnonymousPermissions")
	defer span.End()

	anonPermKey := anonymousPermCacheKey(ns.Value, action, actionSets)
	res, err, _ := s.sf.Do(anonPermKey+"_getAnonymousPermissions", func() (interface{}, error) {
		permissions, err := s.permissionStore.GetUserPermissions(ctx, ns, store.PermissionsQuery{Action: action, ActionSets: actionSets, Role: s.settings.AnonOrgRole})
		if err != nil {
			return nil, err
		}
		scopeMap := s.getScopeMap(permissions)
		s.permCache.Set(ctx, anonPermKey, scopeMap)
		return scopeMap, nil
	})

	if err != nil {
		return nil, err
	}

	return res.(map[string]bool), nil
}

// Renderer permissions are not stored in the database and are instead derived from the action being checked.
func (s *Service) getRendererPermissions(ctx context.Context, action string) (map[string]bool, error) {
	_, span := s.tracer.Start(ctx, "authz_direct_db.service.getRendererPermissions")
	defer span.End()

	if action == "dashboards:read" || action == "folders:read" || action == "variables:read" ||
		action == "datasources:read" || action == "datasources:query" || action == "plugins.metas:read" {
		return map[string]bool{"*": true}, nil
	}
	return map[string]bool{}, nil
}

func (s *Service) GetUserIdentifiers(ctx context.Context, ns types.NamespaceInfo, userUID string) (*store.UserIdentifiers, error) {
	return s.getUserIdentifiers(ctx, ns, userUID, false)
}

func (s *Service) getUserIdentifiers(ctx context.Context, ns types.NamespaceInfo, userUID string, skipCache bool) (*store.UserIdentifiers, error) {
	uidCacheKey := userIdentifierCacheKey(ns.Value, userUID)
	if !skipCache {
		if cached, ok := s.idCache.Get(ctx, uidCacheKey); ok {
			return &cached, nil
		}
	}

	idCacheKey := userIdentifierCacheKeyById(ns.Value, userUID)
	if !skipCache {
		if cached, ok := s.idCache.Get(ctx, idCacheKey); ok {
			return &cached, nil
		}
	}

	var userIDQuery store.UserIdentifierQuery
	// Assume that numeric UID is user ID
	if userID, err := strconv.Atoi(userUID); err == nil {
		userIDQuery = store.UserIdentifierQuery{UserID: int64(userID)}
	} else {
		userIDQuery = store.UserIdentifierQuery{UserUID: userUID}
	}
	userIdentifiers, err := s.store.GetUserIdentifiers(ctx, userIDQuery)
	if err != nil {
		return nil, fmt.Errorf("could not get user internal id: %w", err)
	}

	s.idCache.Set(ctx, uidCacheKey, *userIdentifiers)
	s.idCache.Set(ctx, idCacheKey, *userIdentifiers)

	return userIdentifiers, nil
}

func (s *Service) getUserTeams(ctx context.Context, ns types.NamespaceInfo, userIdentifiers *store.UserIdentifiers) ([]int64, error) {
	return s.getUserTeamsWithCache(ctx, ns, userIdentifiers, false)
}

func (s *Service) getUserTeamsWithCache(ctx context.Context, ns types.NamespaceInfo, userIdentifiers *store.UserIdentifiers, skipCache bool) ([]int64, error) {
	ctx, span := s.tracer.Start(ctx, "authz_direct_db.service.getUserTeams")
	defer span.End()

	teamIDs := make([]int64, 0, 50)
	teamsCacheKey := userTeamCacheKey(ns.Value, userIdentifiers.UID)
	if !skipCache {
		if cached, ok := s.userTeamCache.Get(ctx, teamsCacheKey); ok {
			return cached, nil
		}
	}

	teamQuery := legacy.ListUserTeamsQuery{
		UserUID:    userIdentifiers.UID,
		Pagination: common.Pagination{Limit: 50},
	}

	for {
		teams, err := s.identityStore.ListUserTeams(ctx, ns, teamQuery)
		if err != nil {
			return nil, fmt.Errorf("could not get user teams: %w", err)
		}
		for _, team := range teams.Items {
			teamIDs = append(teamIDs, team.ID)
		}
		teamQuery.Pagination.Continue = teams.Continue
		if teams.Continue == 0 {
			break
		}
	}
	s.userTeamCache.Set(ctx, teamsCacheKey, teamIDs)
	span.SetAttributes(attribute.Int("num_user_teams", len(teamIDs)))

	return teamIDs, nil
}

func (s *Service) getUserBasicRole(ctx context.Context, ns types.NamespaceInfo, userIdentifiers *store.UserIdentifiers) (store.BasicRole, error) {
	return s.getUserBasicRoleWithCache(ctx, ns, userIdentifiers, false)
}

func (s *Service) getUserBasicRoleWithCache(ctx context.Context, ns types.NamespaceInfo, userIdentifiers *store.UserIdentifiers, skipCache bool) (store.BasicRole, error) {
	ctx, span := s.tracer.Start(ctx, "authz_direct_db.service.getUserBasicRole")
	defer span.End()

	basicRoleKey := userBasicRoleCacheKey(ns.Value, userIdentifiers.UID)
	if !skipCache {
		if cached, ok := s.basicRoleCache.Get(ctx, basicRoleKey); ok {
			return cached, nil
		}
	}

	basicRole, err := s.store.GetBasicRoles(ctx, ns, store.BasicRoleQuery{UserID: userIdentifiers.ID})
	if err != nil {
		return store.BasicRole{}, fmt.Errorf("could not get basic roles: %w", err)
	}
	if basicRole == nil {
		basicRole = &store.BasicRole{}
	}
	s.basicRoleCache.Set(ctx, basicRoleKey, *basicRole)

	return *basicRole, nil
}

// folderTreeGetter is a lazily-evaluated, memoized function that returns the folder tree for a namespace.
// Create one instance per logical call-site (e.g. per batch group or per single Check) so that the tree
// is fetched at most once even when multiple items share the same getter.
//
// Pass refresh to ask for a tree built from storage, which a caller does when the
// folder it is checking is missing from the tree it was given. That rebuild is
// memoized too: a batch where many folders are missing would otherwise list every
// folder in the namespace once per item.
type folderTreeGetter func(refresh bool) (*folderTree, error)

// newFolderTreeGetter returns a folderTreeGetter that fetches the folder tree at most once,
// and rebuilds it at most once more.
// If skipCache is false it tries the cache first before calling buildFolderTree.
func (s *Service) newFolderTreeGetter(ctx context.Context, ns types.NamespaceInfo, skipCache bool) folderTreeGetter {
	var (
		result    *folderTree
		fetchErr  error
		fetched   bool
		refreshed bool
	)
	return func(refresh bool) (*folderTree, error) {
		if refresh && !refreshed {
			refreshed = true
			tree, err := s.buildFolderTree(ctx, ns)
			if err != nil {
				// Keep whatever the earlier fetch returned: one caller's failed rebuild
				// should not turn every later check in the batch into an error.
				return nil, err
			}
			result, fetchErr, fetched = &tree, nil, true
			return result, nil
		}
		if fetched {
			return result, fetchErr
		}
		fetched = true
		if !skipCache {
			if tree, ok := s.getCachedFolderTree(ctx, ns); ok {
				result = &tree
				return result, nil
			}
		}
		tree, err := s.buildFolderTree(ctx, ns)
		fetchErr = err
		if err == nil {
			result = &tree
		}
		return result, fetchErr
	}
}

// checkPermission dispatches to one of two checks based on mapper presence:
//
//   - mapper hit (legacy registrations like dashboards, folders, librarypanels,
//     serviceaccounts, alerting, …) → checkPermissionWithMapping preserves the
//     existing HasFolderSupport / SkipScope / GeneralFolderUID inheritance
//     behaviour.
//   - mapper miss → checkPermissionWithFolderAuthz enforces the "stack role AND
//     folder permission" model for K8s-native resources.
//
// The fork is intentionally explicit so the folder-authz behaviour is easy to
// read and easy to retire once all resources move to the mapper.
func (s *Service) checkPermission(ctx context.Context, scopeMap map[string]bool, getFolderScope folderScopeGetter, req *checkRequest, getTree folderTreeGetter) (bool, error) {
	ctx, span := s.tracer.Start(ctx, "authz_direct_db.service.checkPermission", trace.WithAttributes(
		attribute.Int("scope_count", len(scopeMap)),
		attribute.String("group", req.Group),
		attribute.String("resource", req.Resource),
		attribute.String("subresource", req.Subresource)))
	defer span.End()
	ctxLogger := s.logger.FromContext(ctx)

	if t, ok := s.mapper.Get(req.Group, req.Resource, req.Subresource); ok {
		ctxLogger.Debug("resource in mapper, using checkPermissionWithMapping", "group", req.Group, "resource", req.Resource, "subresource", req.Subresource)
		return s.checkPermissionWithMapping(ctx, scopeMap, req, t, getTree)
	}

	ctxLogger.Debug("checkPermission: mapper miss, using checkPermissionWithFolderAuthz",
		"group", req.Group, "resource", req.Resource, "subresource", req.Subresource,
		"verb", req.Verb, "name", req.Name, "parent_folder", req.ParentFolder,
		"scope_count", len(scopeMap))
	return s.checkPermissionWithFolderAuthz(ctx, scopeMap, getFolderScope, req, getTree)
}

// checkPermissionWithMapping runs the default check for resources that have a
// translation registered in mapper.go. Behaviour is preserved verbatim from the
// pre-fork checkPermission.
func (s *Service) checkPermissionWithMapping(ctx context.Context, scopeMap map[string]bool, req *checkRequest, t Mapping, getTree folderTreeGetter) (bool, error) {
	// A request with a folder but no name is a folder-scoped question, not a capabilities probe.
	folderScoped := req.ParentFolder != "" && t.HasFolderSupport()
	if req.Name == "" && req.Verb != utils.VerbCreate && !folderScoped {
		// For resources that require a wildcard scope, we can perform the check immediately
		if t.Scope("") == "*" {
			return scopeMap["*"], nil
		}
		// Otherwise, only check action if the request doesn't specify scope
		return len(scopeMap) > 0, nil
	}

	if t.SkipScope(req.Verb) {
		// Resource doesn't require scope on this verb, so allow if the user has the action
		return scopeMap[""] || scopeMap["*"], nil
	}

	// Create maps empty parent to general for every folder-capable resource
	// (the create target is folders:uid:general). GET/LIST/update/delete must
	// not: Viewer holds folders:read on general, and treating that as the parent
	// of every root-parented object would list folders the user cannot access.
	//
	// Variables and library panels use root-folder grants on every verb,
	// so both root representations must resolve to folders:uid:general.
	if t.HasFolderSupport() && req.ParentFolder == "" &&
		(req.Verb == utils.VerbCreate || usesRootFolderPermissions(req.Group, req.Resource)) {
		req.ParentFolder = accesscontrol.GeneralFolderUID
	}

	if !t.SkipWildcard() && scopeMap["*"] {
		return true, nil
	}

	if req.Name != "" && scopeMap[t.Scope(req.Name)] {
		return true, nil
	}

	if !t.HasFolderSupport() {
		return false, nil
	}

	return s.checkInheritedPermissions(ctx, scopeMap, req, getTree)
}

// checkPermissionWithFolderAuthz implements the "stack role AND folder
// permission" model for K8s-native (mapper-miss) resources.
// Apiextensions configures storage to check folder-scoped objects carry a non-root folder
// annotation (see apistore.StorageOptions.RequireFolder), so the check here
// treats both root representations as no parent, without a HasFolderSupport
// gate or a General-folder permission default.
//
// Stack-role interpretation:
//
// Grafana RBAC's getScopeMap collapses any wildcard scope (`*`, `widgets:*`,
// etc.) into scopeMap["*"]; permissions granted with an empty scope land in
// scopeMap[""]. In the folder-authz model both signal the same thing — "the
// user holds the stack role for this action" — and neither is allowed to
// auto-allow when the request targets an object in a folder. The folder
// branch is always consulted whenever req.ParentFolder identifies a real folder.
//
// Service identities / true admins bypass this function entirely via the
// authz client's identity-type guard, so removing the wildcard auto-allow
// here only affects user identities that hold a resource-type wildcard
// without a matching folder grant.
func (s *Service) checkPermissionWithFolderAuthz(ctx context.Context, scopeMap map[string]bool, getFolderScope folderScopeGetter, req *checkRequest, getTree folderTreeGetter) (bool, error) {
	ctxLogger := s.logger.FromContext(ctx).New("namespace", req.Namespace.Value, "group", req.Group, "resource", req.Resource, "verb", req.Verb, "name", req.Name, "parent_folder", req.ParentFolder)

	hasStackRole := scopeMap[""]

	// No stack role at all (can't proceed regardless of folder grants).
	if !hasStackRole {
		return false, nil
	}

	// Capabilities check: no specific object named and no folder context, so the
	// caller is only asking whether the user could ever perform this action. The
	// stack role alone answers that.
	if folder.IsRootFolderUID(req.ParentFolder) && req.Name == "" {
		ctxLogger.Debug("folderAuthz: no parent folder provided, capabilities check")
		return true, nil
	}

	// Both root representations mean no real parent. Match the empty-parent
	// stack-role decision even when a caller supplies the canonical sentinel.
	if folder.IsRootFolderUID(req.ParentFolder) {
		ctxLogger.Debug("folderAuthz: named object without parent folder, stack role decides")
		return true, nil
	}

	// The stack-role grant lives under the resource-type action
	// (e.g. customcrdtest.ext.grafana.app/widgets:create), so the scopeMap
	// passed in here only ever contains widget scopes. To enforce the folder
	// half of the AND we have to issue a second permission query for the
	// corresponding folder action (folders:read for reads, folders:write for
	// writes, folders.permissions:write for permission verbs), include the
	// action-set names so users granted via managed roles like "folders:edit"
	// are matched, and finally run inheritance against the resulting scopeMap.
	folderScopeMap, err := getFolderScope()
	if err != nil {
		return false, err
	}

	// Wildcard folder grant (Folder admin / `folders:write` scope=*) → allow
	// without walking the tree.
	if folderScopeMap["*"] {
		return true, nil
	}

	// Global access check failed, return early
	if req.ParentFolder == "*" {
		return false, nil
	}

	ctxLogger.Debug("folderAuthz: walking folder inheritance",
		"request_verb", req.Verb,
		"folder_scope_count", len(folderScopeMap))
	allowed, err := s.checkInheritedPermissions(ctx, folderScopeMap, req, getTree)
	return allowed, err
}

// dualCheckFolderAuthz returns the legacy folder action plus the action-set
// names that gate folder-scoped CRD access in the dual-check model.
//
//   - Read verbs (get/list/watch) require folders:read on the parent, or
//     equivalently any of the folders:view / folders:edit / folders:admin
//     action sets.
//   - Write verbs (create/update/patch/delete/deletecollection) require
//     folders:write on the parent, or equivalently folders:edit / folders:admin.
//   - Permission verbs (get/set permissions) require folder admin, so they map
//     to folders.permissions:write, or equivalently the folders:admin action set.
//
// Including the action-set names mirrors how the legacy folder mapper in
// newFolderTranslation() resolves permissions, so users granted via managed
// roles (which write the action-set name into the permissions table instead
// of every individual action) are correctly matched.
//
// Unknown verbs fall through to the permission-management set so that anything
// not explicitly classified still has to clear the folder-admin bar.
func dualCheckFolderAuthz(verb string) (string, []string) {
	switch verb {
	case utils.VerbGet, utils.VerbList, utils.VerbWatch:
		return "folders:read", []string{"folders:view", "folders:edit", "folders:admin"}
	case utils.VerbCreate, utils.VerbUpdate, utils.VerbPatch, utils.VerbDelete, utils.VerbDeleteCollection:
		return "folders:write", []string{"folders:edit", "folders:admin"}
	default:
		return "folders.permissions:write", []string{"folders:admin"}
	}
}

func (s *Service) getScopeMap(permissions []accesscontrol.Permission) map[string]bool {
	permMap := make(map[string]bool, len(permissions))
	for _, perm := range permissions {
		// We've had cases where the scope wasn't split properly,
		// failing wildcard checks. This is a recovery mechanism.
		if perm.Kind == "" && perm.Scope != "" {
			s.logger.Warn("found unsplit permission scope", "scope", perm.Scope)
			perm.Kind, perm.Attribute, perm.Identifier = accesscontrol.SplitScope(perm.Scope)
		}
		// Collapse per-section grants (settings:<section>:*) to settings:uid:<section>.
		// Handled here—before generic wildcards—to prevent section wildcards from
		// escalating into global grants. True globals and per-key grants fall through.
		if perm.Kind == "settings" && perm.Attribute != "*" {
			if perm.Identifier == "*" {
				permMap["settings:uid:"+perm.Attribute] = true
			}
			continue
		}
		// If has any wildcard, return immediately
		if perm.Kind == "*" || perm.Attribute == "*" || perm.Identifier == "*" {
			return map[string]bool{"*": true}
		}
		permMap[perm.Scope] = true
	}
	return permMap
}

// Variables and library panels use folder permissions even at root. Dashboards
// and folders have their own permissions and must not inherit synthetic-root grants.
func usesRootFolderPermissions(group, resource string) bool {
	return group == "dashboard.grafana.app" && (resource == "variables" || resource == "librarypanels")
}

func (s *Service) checkInheritedPermissions(ctx context.Context, scopeMap map[string]bool, req *checkRequest, getTree folderTreeGetter) (bool, error) {
	// Root grants target creation, global variables, and library panels.
	if req.ParentFolder == "" || (folder.IsRootFolderUID(req.ParentFolder) && req.Verb != utils.VerbCreate && !usesRootFolderPermissions(req.Group, req.Resource)) {
		return false, nil
	}

	ctx, span := s.tracer.Start(ctx, "authz_direct_db.service.checkInheritedPermissions")
	defer span.End()
	ctxLogger := s.logger.FromContext(ctx)

	tree, err := getTree(false)
	if err != nil {
		ctxLogger.Error("could not get folder tree", "error", err)
		return false, err
	}

	// If the folder is missing from the tree, try a fresh build to recover from a stale cache.
	if tree == nil || !s.isFolderInTree(*tree, req.ParentFolder) {
		fresh, err := getTree(true)
		if err != nil {
			ctxLogger.Error("could not build folder and dashboard tree", "error", err)
			return false, err
		}
		tree = fresh
		if tree == nil || !s.isFolderInTree(*tree, req.ParentFolder) {
			// Not erroring here as the permission might exist but the folder wasn't synchronized yet
			// Once in mode 5 we can deny access here
			ctxLogger.Error("parent folder not found in folder tree", "folder", req.ParentFolder)
		}
	}

	if scopeMap["folders:uid:"+req.ParentFolder] {
		return true, nil
	}

	for n := range tree.Ancestors(req.ParentFolder) {
		if scopeMap["folders:uid:"+n.UID] {
			return true, nil
		}
	}

	return false, nil
}

// getCachedFolderTree returns the cached folder tree for the given namespace.
func (s *Service) getCachedFolderTree(ctx context.Context, ns types.NamespaceInfo) (folderTree, bool) {
	ctx, span := s.tracer.Start(ctx, "authz_direct_db.service.getCachedFolderTree")
	defer span.End()
	key := folderCacheKey(ns.Value)
	return s.folderCache.Get(ctx, key)
}

// isFolderInTree checks if the given parent folder exists in the folder tree.
func (s *Service) isFolderInTree(tree folderTree, folder string) bool {
	// Special case for general folder, which is technically not in the tree
	if folder == accesscontrol.GeneralFolderUID {
		return true
	}
	_, exists := tree.Index[folder]
	return exists
}

// buildFolderTree builds the folder tree for the given namespace and caches it.
func (s *Service) buildFolderTree(ctx context.Context, ns types.NamespaceInfo) (folderTree, error) {
	ctx, span := s.tracer.Start(ctx, "authz_direct_db.service.buildFolderTree")
	defer span.End()

	res, err, _ := s.sf.Do(ns.Value+"_buildFolderTree", func() (interface{}, error) {
		folders, err := s.folderStore.ListFolders(ctx, ns)
		if err != nil {
			return nil, fmt.Errorf("could not get folders: %w", err)
		}
		span.SetAttributes(attribute.Int("num_folders", len(folders)))

		tree := newFolderTree(folders)
		if len(tree.Nodes) != len(folders) {
			s.logger.FromContext(ctx).Warn("mismatched folder count when building tree", "namespace", ns.Value, "expected", len(folders), "got", len(tree.Nodes))
		}

		s.folderCache.Set(ctx, folderCacheKey(ns.Value), tree)
		return tree, nil
	})

	if err != nil {
		return folderTree{}, err
	}

	return res.(folderTree), nil
}

func (s *Service) listPermission(ctx context.Context, scopeMap map[string]bool, req *listRequest) (*authzv1.ListResponse, error) {
	// Mapper-miss resources (folder-scoped CRDs, *.ext.grafana.app) use the
	// dual-check folder-authz model. Fork here before the scopeMap["*"] early
	// return so a resource-type wildcard does not auto-allow all objects for
	// folder-scoped CRDs (consistent with checkPermissionWithFolderAuthz).
	t, mapperFound := s.mapper.Get(req.Group, req.Resource, req.Subresource)
	if !mapperFound {
		return s.listPermissionWithFolderAuthz(ctx, scopeMap, req)
	}

	if scopeMap["*"] || (t.SkipScope(req.Verb) && scopeMap[""]) {
		return &authzv1.ListResponse{
			All:    true,
			Zookie: &authzv1.Zookie{Timestamp: time.Now().Unix()},
		}, nil
	}

	ctx, span := s.tracer.Start(ctx, "authz_direct_db.service.listPermission")
	defer span.End()
	ctxLogger := s.logger.FromContext(ctx)

	var tree folderTree
	cacheHit := false
	if t.HasFolderSupport() {
		var err error
		if !req.Options.SkipCache {
			tree, cacheHit = s.getCachedFolderTree(ctx, req.Namespace)
		}
		if !cacheHit {
			tree, err = s.buildFolderTree(ctx, req.Namespace)
			if err != nil {
				ctxLogger.Error("could not build folder and dashboard tree", "error", err)
				return nil, err
			}
		}
	}

	var res *authzv1.ListResponse
	if strings.HasPrefix(req.Action, "folders:") || strings.HasPrefix(req.Action, "folders.permissions:") {
		res = buildFolderList(scopeMap, tree)
	} else {
		res = buildItemList(scopeMap, tree, t.Prefix(), usesRootFolderPermissions(req.Group, req.Resource), req.Verb == utils.VerbCreate)
	}

	if cacheHit {
		res.Zookie = &authzv1.Zookie{Timestamp: time.Now().Add(-s.settings.CacheTTL).Unix()}
	} else {
		res.Zookie = &authzv1.Zookie{Timestamp: time.Now().Unix()}
	}

	span.SetAttributes(attribute.Int("num_folders", len(res.Folders)), attribute.Int("num_items", len(res.Items)))
	return res, nil
}

// listPermissionWithFolderAuthz implements the "stack role AND folder
// permission" model for the List/Compile path of K8s-native (mapper-miss)
// resources, mirroring checkPermissionWithFolderAuthz.
//
// The stack-role grant lives under the resource-type action with an empty
// scope (scopeMap[""]). A resource-type wildcard (scopeMap["*"]) is
// deliberately not treated as the stack role and must not auto-allow, which is
// why the caller forks here before listPermission's scopeMap["*"] early
// return. Once the stack role is established we issue a second query for the
// user's folder grants and return the set of readable folders, so the compiled
// ItemChecker allows any object whose parent folder is readable.
func (s *Service) listPermissionWithFolderAuthz(ctx context.Context, scopeMap map[string]bool, req *listRequest) (*authzv1.ListResponse, error) {
	ctx, span := s.tracer.Start(ctx, "authz_direct_db.service.listPermissionWithFolderAuthz")
	defer span.End()
	ctxLogger := s.logger.FromContext(ctx).New("namespace", req.Namespace.Value, "group", req.Group, "resource", req.Resource, "verb", req.Verb)

	// No stack role at all (can't proceed regardless of folder grants).
	// Gate on scopeMap[""] only: a resource-type wildcard must not be treated
	// as the stack role nor auto-allow.
	if !scopeMap[""] {
		ctxLogger.Debug("folderAuthz: no stack role, returning empty list response")
		return &authzv1.ListResponse{Zookie: &authzv1.Zookie{Timestamp: time.Now().Unix()}}, nil
	}

	// Issue a second permission query for the corresponding folder action
	// (folders:read for reads), including the action-set names so users granted
	// via managed roles like "folders:edit" are matched.
	folderScopeMap, permsFromCache, err := s.resolveFolderScopeMap(ctx, req.Namespace, req.IdentityType, req.UserUID, req.Verb, false)
	if err != nil {
		return nil, err
	}

	// Wildcard folder grant (Folder admin / folders:read scope=*) → allow all.
	if folderScopeMap["*"] {
		timestamp := time.Now()
		if permsFromCache {
			timestamp = timestamp.Add(-s.settings.CacheTTL)
		}
		return &authzv1.ListResponse{
			All:    true,
			Zookie: &authzv1.Zookie{Timestamp: timestamp.Unix()},
		}, nil
	}

	var tree folderTree
	cacheHit := false
	if !req.Options.SkipCache {
		tree, cacheHit = s.getCachedFolderTree(ctx, req.Namespace)
	}
	if !cacheHit {
		tree, err = s.buildFolderTree(ctx, req.Namespace)
		if err != nil {
			ctxLogger.Error("could not build folder tree", "error", err)
			return nil, err
		}
	}

	// Feed the folder scopeMap to buildItemList: folder scopes (folders:uid:*)
	// land in the Folders field (expanded to descendants), Items stays empty.
	// The prefix is irrelevant here since the folder scopeMap has no resource
	// scopes. Do not use buildFolderList — it puts folder UIDs in the Items
	// field, which would deny every real object.
	res := buildItemList(folderScopeMap, tree, "", false, req.Verb == utils.VerbCreate)

	if cacheHit {
		res.Zookie = &authzv1.Zookie{Timestamp: time.Now().Add(-s.settings.CacheTTL).Unix()}
	} else {
		res.Zookie = &authzv1.Zookie{Timestamp: time.Now().Unix()}
	}

	span.SetAttributes(attribute.Int("num_folders", len(res.Folders)), attribute.Int("num_items", len(res.Items)))
	return res, nil
}

func buildFolderList(scopes map[string]bool, tree folderTree) *authzv1.ListResponse {
	itemSet := make(map[string]struct{}, len(scopes))

	for scope := range scopes {
		identifier := strings.TrimPrefix(scope, "folders:uid:")
		if _, ok := itemSet[identifier]; ok {
			continue
		}

		itemSet[identifier] = struct{}{}
		for n := range tree.Children(identifier) {
			itemSet[n.UID] = struct{}{}
		}
	}

	itemList := make([]string, 0, len(itemSet))
	for item := range itemSet {
		itemList = append(itemList, item)
	}

	return &authzv1.ListResponse{Items: itemList}
}

func buildItemList(scopes map[string]bool, tree folderTree, prefix string, aliasRootFolderSentinels bool, allowRootFolder bool) *authzv1.ListResponse {
	folderSet := make(map[string]struct{}, len(scopes))
	itemSet := make(map[string]struct{}, len(scopes))

	for scope := range scopes {
		if identifier, ok := strings.CutPrefix(scope, "folders:uid:"); ok {
			if folder.IsRootFolderUID(identifier) && !aliasRootFolderSentinels && !allowRootFolder {
				continue
			}
			if _, ok := folderSet[identifier]; ok {
				continue
			}
			folderSet[identifier] = struct{}{}
			// Variables and library panels can persist either root representation.
			// Do not alias for dashboards/folders: Folders[""] would match
			// every root-parented object for anyone with a general grant.
			if aliasRootFolderSentinels && folder.IsRootFolderUID(identifier) {
				folderSet[accesscontrol.GeneralFolderUID] = struct{}{}
				folderSet[""] = struct{}{}
			}
			for n := range tree.Children(identifier) {
				folderSet[n.UID] = struct{}{}
			}
		} else {
			identifier := strings.TrimPrefix(scope, prefix)
			itemSet[identifier] = struct{}{}
		}
	}
	folderList := make([]string, 0, len(folderSet))
	for folder := range folderSet {
		folderList = append(folderList, folder)
	}
	itemList := make([]string, 0, len(itemSet))
	for item := range itemSet {
		itemList = append(itemList, item)
	}

	return &authzv1.ListResponse{Folders: folderList, Items: itemList}
}
