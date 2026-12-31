package resourcepermissions

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sort"
	"strings"

	"github.com/open-feature/go-sdk/openfeature"
	"k8s.io/client-go/dynamic"

	iamv0 "github.com/grafana/grafana/apps/iam/pkg/apis/iam/v0alpha1"
	"github.com/grafana/grafana/pkg/api/routing"
	"github.com/grafana/grafana/pkg/apimachinery/identity"
	"github.com/grafana/grafana/pkg/infra/db"
	"github.com/grafana/grafana/pkg/infra/log"
	"github.com/grafana/grafana/pkg/infra/metrics"
	"github.com/grafana/grafana/pkg/plugins"
	iamapi "github.com/grafana/grafana/pkg/registry/apis/iam"
	"github.com/grafana/grafana/pkg/services/accesscontrol"
	"github.com/grafana/grafana/pkg/services/accesscontrol/pluginutils"
	"github.com/grafana/grafana/pkg/services/apiserver/endpoints/request"
	"github.com/grafana/grafana/pkg/services/contexthandler"
	"github.com/grafana/grafana/pkg/services/dashboards"
	"github.com/grafana/grafana/pkg/services/datasources"
	"github.com/grafana/grafana/pkg/services/featuremgmt"
	"github.com/grafana/grafana/pkg/services/folder"
	"github.com/grafana/grafana/pkg/services/licensing"
	"github.com/grafana/grafana/pkg/services/notebooks"
	"github.com/grafana/grafana/pkg/services/org"
	"github.com/grafana/grafana/pkg/services/pluginsintegration/pluginaccesscontrol"
	"github.com/grafana/grafana/pkg/services/serviceaccounts"
	"github.com/grafana/grafana/pkg/services/sqlstore"
	"github.com/grafana/grafana/pkg/services/team"
	"github.com/grafana/grafana/pkg/services/user"
	"github.com/grafana/grafana/pkg/setting"
	"github.com/grafana/grafana/pkg/storage/legacysql"
)

var _ pluginaccesscontrol.ActionSetRegistry = (ActionSetService)(nil)

type Store interface {
	// SetUserResourcePermission sets permission for managed user role on a resource
	SetUserResourcePermission(
		ctx context.Context, orgID int64,
		user accesscontrol.User,
		cmd SetResourcePermissionCommand,
		hook UserResourceHookFunc,
	) (*accesscontrol.ResourcePermission, error)

	// SetTeamResourcePermission sets permission for managed team role on a resource
	SetTeamResourcePermission(
		ctx context.Context, orgID, teamID int64,
		cmd SetResourcePermissionCommand,
		hook TeamResourceHookFunc,
	) (*accesscontrol.ResourcePermission, error)

	// SetBuiltInResourcePermission sets permissions for managed builtin role on a resource
	SetBuiltInResourcePermission(
		ctx context.Context, orgID int64, builtinRole string,
		cmd SetResourcePermissionCommand,
		hook BuiltinResourceHookFunc,
	) (*accesscontrol.ResourcePermission, error)

	SetResourcePermissions(
		ctx context.Context, orgID int64,
		commands []SetResourcePermissionsCommand,
		hooks ResourceHooks,
	) ([]accesscontrol.ResourcePermission, error)

	// SetUserResourcePermissions sets permissions on one resource for many distinct users in bulk
	SetUserResourcePermissions(
		ctx context.Context, orgID int64,
		commands []SetResourcePermissionsCommand,
		hook UsersResourceHookFunc,
	) ([]accesscontrol.ResourcePermission, error)

	// GetResourcePermissions will return all permission for supplied resource id
	GetResourcePermissions(ctx context.Context, orgID int64, query GetResourcePermissionsQuery) ([]accesscontrol.ResourcePermission, error)

	// DeleteResourcePermissions will delete all permissions for supplied resource id
	DeleteResourcePermissions(ctx context.Context, orgID int64, cmd *DeleteResourcePermissionsCmd) error

	// GetPermissionIDByRoleName returns the permission ID for a given role name and org ID
	GetPermissionIDByRoleName(ctx context.Context, orgID int64, roleName string) (int64, error)

	// GetPermissionIDsByRoleNames returns the permission ID for each of the supplied
	// role names. Names with no permission are omitted from the result.
	GetPermissionIDsByRoleNames(ctx context.Context, orgID int64, scope string, roleNames []string) (map[string]int64, error)
}

// New constructs the permission service and registers its HTTP routes, fixed
// roles, and permission-cache listener for the lifetime of the process.
func New(cfg *setting.Cfg,
	options Options, features featuremgmt.FeatureToggles, router routing.RouteRegister, license licensing.Licensing,
	ac accesscontrol.AccessControl, service accesscontrol.Service, sqlStore *sqlstore.SQLStore,
	teamService team.Service, userService user.Service, serviceAccountRetriever serviceaccounts.ServiceAccountRetriever,
	actionSetService ActionSetService,
	iamFeatures iamapi.Features,
) (*Service, error) {
	if router == nil || service == nil {
		return nil, errors.New("router and access control service are required; use NewInternal for an internal service without a permission cache")
	}
	s, err := newService(cfg, options, features, license, NewStore(cfg, sqlStore, features), teamService, userService, actionSetService, iamFeatures)
	if err != nil {
		return nil, err
	}
	s.permissionCache = service
	s.serviceAccountRetriever = serviceAccountRetriever
	s.api = newApi(cfg, ac, router, s, options.RestConfigProvider, iamFeatures)
	if err := service.DeclareFixedRoles(FixedRoleRegistrations(options)...); err != nil {
		return nil, err
	}
	s.api.registerEndpoints()
	sqlStore.Bus().AddEventListener(s.onPermissionCachesInvalidated)
	return s, nil
}

// NewInternal constructs a permission writer for trusted in-process callers.
// The helper resolves table names on its pool. The caller owns the service
// lifetime and can build it per request without registering routes or listeners.
func NewInternal(cfg *setting.Cfg, options Options, features featuremgmt.FeatureToggles,
	license licensing.Licensing, helper *legacysql.LegacyDatabaseHelper, teamService team.Service, userService user.Service,
	actionSetService ActionSetService,
) (*Service, error) {
	if helper == nil || helper.DB == nil || helper.Table == nil {
		return nil, errors.New("database and table resolver are required")
	}
	store := &store{cfg: cfg, sql: helper.DB, features: features, table: helper.Table}
	return newService(cfg, options, features, license, store, teamService, userService, actionSetService, iamapi.Features{})
}

func newService(cfg *setting.Cfg, options Options, features featuremgmt.FeatureToggles,
	license licensing.Licensing, store *store, teamService team.Service, userService user.Service,
	actionSetService ActionSetService, iamFeatures iamapi.Features,
) (*Service, error) {
	// Fail fast at startup if a Kubernetes-native flow needs an APIGroup but none
	// is configured.
	if options.APIGroup == "" && requiresAPIGroup(options.Resource, options.K8sActionFormat, iamFeatures) {
		return nil, fmt.Errorf("APIGroup is required for resource %q when Kubernetes-native permissions are enabled (K8sActionFormat or the resource-permission API)", options.Resource)
	}

	permissions := make([]string, 0, len(options.PermissionsToActions))
	actionSet := make(map[string]struct{})
	for permission, actions := range options.PermissionsToActions {
		permissions = append(permissions, permission)
		for _, a := range actions {
			actionSet[a] = struct{}{}
		}
		actionSetService.StoreActionSet(options.GetActionSetName(permission), actions)
	}

	// Sort all permissions based on action length. Will be used when mapping between actions to permissions
	sort.Slice(permissions, func(i, j int) bool {
		return len(options.PermissionsToActions[permissions[i]]) > len(options.PermissionsToActions[permissions[j]])
	})

	actions := make([]string, 0, len(actionSet))
	for action := range actionSet {
		actions = append(actions, action)
	}

	s := &Service{
		features:     features,
		cfg:          cfg,
		store:        store,
		options:      options,
		license:      license,
		log:          log.New("resourcepermissions"),
		permissions:  permissions,
		actions:      actions,
		sqlStore:     store.sql,
		teamService:  teamService,
		userService:  userService,
		actionSetSvc: actionSetService,
	}
	s.dynamicClient = s.dynamicClientForContext

	return s, nil
}

type permissionCache interface {
	ClearUserPermissionCache(identity.Requester)
}

// Service is used to create access control sub system including api / and service for managed resource permission
type Service struct {
	features        featuremgmt.FeatureToggles
	permissionCache permissionCache
	store           Store
	api             *api
	license         licensing.Licensing

	cfg                     *setting.Cfg
	log                     log.Logger
	options                 Options
	permissions             []string
	actions                 []string
	sqlStore                db.DB
	teamService             team.Service
	userService             user.Service
	serviceAccountRetriever serviceaccounts.ServiceAccountRetriever
	actionSetSvc            ActionSetService

	// dynamicClient builds the K8s client the teams membership redirect writes
	// through. A field rather than a direct call so tests can inject a fake client.
	dynamicClient func(ctx context.Context) (dynamic.Interface, error)
}

func (s *Service) GetPermissions(ctx context.Context, user identity.Requester, resourceID string) ([]accesscontrol.ResourcePermission, error) {
	ctx, span := tracer.Start(ctx, "accesscontrol.resourcepermissions.GetPermissions")
	defer span.End()

	var inheritedScopes []string
	if s.options.InheritedScopesSolver != nil {
		var err error
		inheritedScopes, err = s.options.InheritedScopesSolver(ctx, user.GetOrgID(), resourceID)
		if err != nil {
			return nil, err
		}
	}

	actions := s.actions
	for _, action := range s.actions {
		actionSets := s.actionSetSvc.ResolveAction(action)
		for _, actionSet := range actionSets {
			if !slices.Contains(actions, actionSet) {
				actions = append(actions, actionSet)
			}
		}
	}

	resourcePermissions, err := s.store.GetResourcePermissions(ctx, user.GetOrgID(), GetResourcePermissionsQuery{
		User:                 user,
		Actions:              actions,
		Resource:             s.scopeResource(),
		ResourceID:           resourceID,
		ResourceAttribute:    s.options.ResourceAttribute,
		InheritedScopes:      inheritedScopes,
		OnlyManaged:          s.options.OnlyManaged,
		EnforceAccessControl: s.license.FeatureEnabled("accesscontrol.enforcement"),
	})
	if err != nil {
		return nil, err
	}

	for i := range resourcePermissions {
		actions := resourcePermissions[i].Actions
		var expandedActions []string
		for _, action := range actions {
			if isActionSetEnabledResource(action) {
				actionSetActions := s.actionSetSvc.ResolveActionSet(action)
				if len(actionSetActions) > 0 {
					// Folders and routes: expand all actions unconditionally (no inherited scope filtering needed).
					if s.options.Resource == folder.ScopeFoldersRoot || s.options.Resource == accesscontrol.AlertingRoutesResource {
						expandedActions = append(expandedActions, actionSetActions...)
						continue
					}
					// Dashboards: filter to only include actions relevant to the resource
					// to avoid leaking inherited folder actions.
					for _, actionSetAction := range actionSetActions {
						if slices.Contains(s.actions, actionSetAction) {
							expandedActions = append(expandedActions, actionSetAction)
						}
					}
					continue
				}
			}
			expandedActions = append(expandedActions, action)
		}
		resourcePermissions[i].Actions = expandedActions
	}

	return resourcePermissions, nil
}

func (s *Service) SetUserPermission(ctx context.Context, orgID int64, user accesscontrol.User, resourceID, permission string) (*accesscontrol.ResourcePermission, error) {
	ctx, span := tracer.Start(ctx, "accesscontrol.resourcepermissions.SetUserPermission")
	defer span.End()

	actions, err := s.mapPermission(permission)
	if err != nil {
		return nil, err
	}

	if err := s.validateResource(ctx, orgID, resourceID); err != nil {
		return nil, err
	}

	if err := s.validateUser(ctx, orgID, user.ID); err != nil {
		return nil, err
	}

	// Teams-specific redirect: write the membership to Team.Spec.Members via the
	// K8s API. It lives here rather than in api.setUserPermission so that every
	// caller shares it — HTTP requests reach it through this method, and so do the
	// in-process callers (SCIM, team-sync, the team-members API) that never touch the
	// handler. In unified-authoritative modes (Mode4/5) the legacy team_member table
	// has no row to write, so we must not fall back to it.
	redirectRemovedMember := false
	if s.teamsMembershipRedirectEnabled(ctx) {
		removed, k8sErr := s.setTeamMemberViaK8s(ctx, orgID, resourceID, user.ID, permission, user.IsExternal)
		if errors.Is(k8sErr, ErrExternalTeamMember) {
			return nil, k8sErr
		}
		if k8sErr == nil {
			metrics.MAccessResourcePermissionsBackend.WithLabelValues("k8s", "set_user", s.options.Resource, "success").Inc()
		}
		if unifiedStorageIsAuthoritative(s.cfg, iamv0.TeamResourceInfo.GroupResource().String()) {
			if k8sErr != nil {
				metrics.MAccessResourcePermissionsBackend.WithLabelValues("k8s", "set_user", s.options.Resource, "error").Inc()
				return nil, k8sErr
			}
			s.clearUserPermissionCache(orgID, user.ID)
			return &accesscontrol.ResourcePermission{Actions: actions, UserID: user.ID}, nil
		}
		if k8sErr != nil {
			s.log.Warn("Failed to set team member via k8s API, falling back to legacy", "error", k8sErr, "resourceID", resourceID)
		} else {
			redirectRemovedMember = removed
		}
	}

	var datasourceType string
	if s.options.DatasourceTypeResolver != nil && resourceID != "*" {
		if t, err := s.options.DatasourceTypeResolver(ctx, orgID, resourceID); err == nil {
			datasourceType = t
		}
	}

	// When the redirect already removed the member, it also removed the legacy
	// team_member row (dual-write). Skip the legacy membership hook: re-running it
	// would fail with ErrTeamMemberNotFound and roll back the RBAC permission write
	// in the same transaction, leaving the user with stale permissions. Adds and
	// no-op removals keep the hook, so a genuinely-absent member still surfaces the
	// not-found error.
	onSetUser := s.options.OnSetUser
	if redirectRemovedMember {
		onSetUser = nil
	}

	result, err := s.store.SetUserResourcePermission(ctx, orgID, user, SetResourcePermissionCommand{
		Actions:           actions,
		Permission:        permission,
		Resource:          s.scopeResource(),
		ResourceID:        resourceID,
		ResourceAttribute: s.options.ResourceAttribute,
		DatasourceType:    datasourceType,
	}, onSetUser)
	if err != nil {
		return nil, err
	}

	// A concurrent reader can repopulate stale permissions if we clear before commit.
	s.invalidatePermissionCachesAfterCommit(ctx, orgID, []int64{user.ID})

	return result, nil
}

func (s *Service) SetTeamPermission(ctx context.Context, orgID, teamID int64, resourceID, permission string) (*accesscontrol.ResourcePermission, error) {
	ctx, span := tracer.Start(ctx, "accesscontrol.resourcepermissions.SetTeamPermission")
	defer span.End()

	actions, err := s.mapPermission(permission)
	if err != nil {
		return nil, err
	}

	if err := s.validateTeam(ctx, orgID, teamID); err != nil {
		return nil, err
	}

	if err := s.validateResource(ctx, orgID, resourceID); err != nil {
		return nil, err
	}

	var datasourceType string
	if s.options.DatasourceTypeResolver != nil && resourceID != "*" {
		if t, err := s.options.DatasourceTypeResolver(ctx, orgID, resourceID); err == nil {
			datasourceType = t
		}
	}

	return s.store.SetTeamResourcePermission(ctx, orgID, teamID, SetResourcePermissionCommand{
		Actions:           actions,
		Permission:        permission,
		Resource:          s.scopeResource(),
		ResourceID:        resourceID,
		ResourceAttribute: s.options.ResourceAttribute,
		DatasourceType:    datasourceType,
	}, s.options.OnSetTeam)
}

func (s *Service) SetBuiltInRolePermission(ctx context.Context, orgID int64, builtInRole, resourceID, permission string) (*accesscontrol.ResourcePermission, error) {
	ctx, span := tracer.Start(ctx, "accesscontrol.resourcepermissions.SetBuiltInRolePermission")
	defer span.End()

	actions, err := s.mapPermission(permission)
	if err != nil {
		return nil, err
	}

	if err := s.validateBuiltinRole(ctx, builtInRole); err != nil {
		return nil, err
	}

	if err := s.validateResource(ctx, orgID, resourceID); err != nil {
		return nil, err
	}

	var datasourceType string
	if s.options.DatasourceTypeResolver != nil && resourceID != "*" {
		if t, err := s.options.DatasourceTypeResolver(ctx, orgID, resourceID); err == nil {
			datasourceType = t
		}
	}

	return s.store.SetBuiltInResourcePermission(ctx, orgID, builtInRole, SetResourcePermissionCommand{
		Actions:           actions,
		Permission:        permission,
		Resource:          s.scopeResource(),
		ResourceID:        resourceID,
		ResourceAttribute: s.options.ResourceAttribute,
		DatasourceType:    datasourceType,
	}, s.options.OnSetBuiltInRole)
}

func (s *Service) SetPermissions(
	ctx context.Context, orgID int64, resourceID string,
	commands ...accesscontrol.SetResourcePermissionCommand,
) ([]accesscontrol.ResourcePermission, error) {
	ctx, span := tracer.Start(ctx, "accesscontrol.resourcepermissions.SetPermissions")
	defer span.End()

	if err := s.validateResource(ctx, orgID, resourceID); err != nil {
		return nil, err
	}

	var datasourceType string
	if s.options.DatasourceTypeResolver != nil && resourceID != "*" {
		if t, err := s.options.DatasourceTypeResolver(ctx, orgID, resourceID); err == nil {
			datasourceType = t
		}
	}

	if err := s.validateUsers(ctx, orgID, commands); err != nil {
		return nil, err
	}

	dbCommands := make([]SetResourcePermissionsCommand, 0, len(commands))
	for _, cmd := range commands {
		switch {
		case cmd.UserID != 0:
			// Users are validated in bulk by validateUsers.
		case cmd.TeamID != 0:
			if err := s.validateTeam(ctx, orgID, cmd.TeamID); err != nil {
				return nil, err
			}
		default:
			if err := s.validateBuiltinRole(ctx, cmd.BuiltinRole); err != nil {
				return nil, err
			}
		}

		actions, err := s.mapPermission(cmd.Permission)
		if err != nil {
			return nil, err
		}

		dbCommands = append(dbCommands, SetResourcePermissionsCommand{
			User:        accesscontrol.User{ID: cmd.UserID},
			TeamID:      cmd.TeamID,
			BuiltinRole: cmd.BuiltinRole,
			SetResourcePermissionCommand: SetResourcePermissionCommand{
				Actions:           actions,
				Resource:          s.scopeResource(),
				ResourceID:        resourceID,
				ResourceAttribute: s.options.ResourceAttribute,
				Permission:        cmd.Permission,
				DatasourceType:    datasourceType,
			},
		})
	}

	// Teams-specific redirect: reconcile the batch of memberships through
	// Team.Spec.Members via the K8s API (see SetUserPermission for the rationale).
	// Team permissions only support user assignments (see Assignments in
	// ProvideTeamPermissions), so only user commands are routed. The batch is
	// applied in a single Team update so it succeeds or fails atomically, matching
	// the all-or-nothing semantics of the legacy SQL transaction below.
	redirectRemovedMember := false
	if s.teamsMembershipRedirectEnabled(ctx) {
		removed, k8sErr := s.setTeamMembersViaK8s(ctx, orgID, resourceID, commands)
		if errors.Is(k8sErr, ErrExternalTeamMember) {
			return nil, k8sErr
		}
		if k8sErr == nil {
			metrics.MAccessResourcePermissionsBackend.WithLabelValues("k8s", "set_bulk", s.options.Resource, "success").Inc()
		}
		if unifiedStorageIsAuthoritative(s.cfg, iamv0.TeamResourceInfo.GroupResource().String()) {
			if k8sErr != nil {
				metrics.MAccessResourcePermissionsBackend.WithLabelValues("k8s", "set_bulk", s.options.Resource, "error").Inc()
				return nil, k8sErr
			}
			s.clearUserPermissionCaches(orgID, commands)
			return []accesscontrol.ResourcePermission{}, nil
		}
		if k8sErr != nil {
			s.log.Warn("Failed to set team members via k8s API, falling back to legacy", "error", k8sErr, "resourceID", resourceID)
		} else {
			redirectRemovedMember = removed
		}
	}

	// See SetUserPermission: when the redirect removed a member it also removed the
	// legacy team_member row, so skip the membership hook to avoid rolling back the
	// RBAC permission writes. The batch is all-or-nothing, so this covers the whole
	// batch; the adds in it already have their team_member row from the dual-write.
	userHook := s.options.OnSetUser
	usersHook := s.options.OnSetUsers
	if redirectRemovedMember {
		userHook = nil
		usersHook = nil
	}

	var result []accesscontrol.ResourcePermission
	var err error
	if s.useBulkUserWrites(ctx, dbCommands) {
		result, err = s.store.SetUserResourcePermissions(ctx, orgID, dbCommands, usersHook)
	} else {
		result, err = s.store.SetResourcePermissions(ctx, orgID, dbCommands, ResourceHooks{
			User:        userHook,
			Team:        s.options.OnSetTeam,
			BuiltInRole: s.options.OnSetBuiltInRole,
		})
	}
	if err != nil {
		return nil, err
	}

	// Capture IDs before the caller can reuse its command slice.
	userIDs := make([]int64, 0, len(commands))
	for _, cmd := range commands {
		userIDs = append(userIDs, cmd.UserID)
	}
	s.invalidatePermissionCachesAfterCommit(ctx, orgID, userIDs)

	return result, nil
}

// getUserUIDs returns the UID of each user the commands assign, keyed by user ID.
// It looks the users up in bulk when the resourcePermissionsBulkUserWrites feature
// flag is enabled, and one at a time otherwise.
func (s *Service) getUserUIDs(ctx context.Context, commands []accesscontrol.SetResourcePermissionCommand) (map[int64]string, error) {
	userIDs := make([]int64, 0, len(commands))
	seen := make(map[int64]struct{}, len(commands))
	for _, cmd := range commands {
		if cmd.UserID == 0 {
			continue
		}
		if _, ok := seen[cmd.UserID]; ok {
			continue
		}
		seen[cmd.UserID] = struct{}{}
		userIDs = append(userIDs, cmd.UserID)
	}

	uids := make(map[int64]string, len(userIDs))

	if len(userIDs) < 2 || !ofClient.Boolean(ctx, featuremgmt.FlagResourcePermissionsBulkUserWrites, false, openfeature.TransactionContext(ctx)) {
		for _, id := range userIDs {
			u, err := s.userService.GetByID(ctx, &user.GetUserByIDQuery{ID: id})
			if err != nil {
				return nil, err
			}
			uids[id] = u.UID
		}
		return uids, nil
	}

	for chunk := range slices.Chunk(userIDs, bulkLookupChunkSize) {
		users, err := s.userService.ListByIdOrUID(ctx, nil, chunk)
		if err != nil {
			return nil, err
		}
		for _, u := range users {
			uids[u.ID] = u.UID
		}
	}
	if len(uids) != len(userIDs) {
		return nil, user.ErrUserNotFound
	}

	return uids, nil
}

// useBulkUserWrites reports whether commands can be written with
// SetUserResourcePermissions instead of one user at a time. That needs every
// command to target a distinct user, so that applying them together gives the
// same result as applying them in order, and a bulk hook wherever the
// resource has a per-user hook.
func (s *Service) useBulkUserWrites(ctx context.Context, commands []SetResourcePermissionsCommand) bool {
	if len(commands) < 2 {
		return false
	}
	if s.options.OnSetUser != nil && s.options.OnSetUsers == nil {
		return false
	}

	seen := make(map[int64]struct{}, len(commands))
	for _, cmd := range commands {
		if cmd.User.ID == 0 {
			return false
		}
		if _, ok := seen[cmd.User.ID]; ok {
			return false
		}
		seen[cmd.User.ID] = struct{}{}
	}

	return ofClient.Boolean(ctx, featuremgmt.FlagResourcePermissionsBulkUserWrites, false, openfeature.TransactionContext(ctx))
}

// Each resource provider registers a listener on the same bus. The owner limits
// this in-process event to the service that performed the permission write.
type resourcePermissionCachesInvalidated struct {
	owner   *Service
	orgID   int64
	userIDs []int64
}

func (s *Service) invalidatePermissionCachesAfterCommit(ctx context.Context, orgID int64, userIDs []int64) {
	if s.permissionCache == nil {
		return
	}
	event := &resourcePermissionCachesInvalidated{owner: s, orgID: orgID, userIDs: slices.Clone(userIDs)}
	if sess := sqlstore.SessionFromContext(ctx); sess != nil {
		sess.PublishAfterCommit(event)
		return
	}
	_ = s.onPermissionCachesInvalidated(ctx, event)
}

func (s *Service) onPermissionCachesInvalidated(_ context.Context, event *resourcePermissionCachesInvalidated) error {
	if event.owner != s {
		return nil
	}
	seen := make(map[int64]bool, len(event.userIDs))
	for _, id := range event.userIDs {
		if id != 0 && !seen[id] {
			s.clearUserPermissionCache(event.orgID, id)
			seen[id] = true
		}
	}
	return nil
}

// clearUserPermissionCaches clears the permission cache of every user assigned by
// the given commands.
func (s *Service) clearUserPermissionCaches(orgID int64, commands []accesscontrol.SetResourcePermissionCommand) {
	clearedUsers := make(map[int64]bool)
	for _, cmd := range commands {
		if cmd.UserID != 0 && !clearedUsers[cmd.UserID] {
			s.clearUserPermissionCache(orgID, cmd.UserID)
			clearedUsers[cmd.UserID] = true
		}
	}
}

// teamsMembershipRedirectEnabled reports whether team membership writes for this
// service should be routed to Team.Spec.Members via the K8s API instead of the
// legacy team_member table. It is the only gate on that redirect: the HTTP handlers
// no longer check the toggle themselves, so every caller enters through here.
func (s *Service) teamsMembershipRedirectEnabled(ctx context.Context) bool {
	return s.options.Resource == "teams" &&
		ofClient.Boolean(ctx, featuremgmt.FlagKubernetesTeamsRedirect, false, openfeature.TransactionContext(ctx))
}

// teamsRedirectOwnsWrites reports whether the teams membership redirect is the sole
// writer (redirect enabled and unified storage authoritative). When true the legacy
// store is never written, so handlers must not count a legacy write in the metrics.
func (s *Service) teamsRedirectOwnsWrites(ctx context.Context) bool {
	return s.teamsMembershipRedirectEnabled(ctx) &&
		unifiedStorageIsAuthoritative(s.cfg, iamv0.TeamResourceInfo.GroupResource().String())
}

// dynamicClientForContext builds the K8s client the teams membership redirect
// writes through, using the ReqContext the contexthandler middleware stored on
// ctx. Callers with no request context (background jobs) cannot reach the K8s
// APIs, so they get ErrRestConfigNotAvailable and fall back to legacy wherever
// that is still allowed. Mirrors teamk8s.TeamK8sService.getDynamicClient.
func (s *Service) dynamicClientForContext(ctx context.Context) (dynamic.Interface, error) {
	reqCtx := contexthandler.FromContext(ctx)
	if reqCtx == nil {
		return nil, ErrRestConfigNotAvailable
	}
	return newDynamicClient(s.options.RestConfigProvider, reqCtx)
}

// setTeamMemberViaK8s writes a single team membership to Team.Spec.Members via the
// K8s API, deriving the namespace from orgID the same way the team K8s service does.
// external marks the caller as team-sync. The bool reports whether an existing member
// was removed.
func (s *Service) setTeamMemberViaK8s(ctx context.Context, orgID int64, resourceID string, userID int64, permission string, external bool) (bool, error) {
	dynamicClient, err := s.dynamicClient(ctx)
	if err != nil {
		return false, err
	}
	namespace := request.GetNamespaceMapper(s.cfg)(orgID)
	return s.setTeamMember(ctx, dynamicClient, orgID, namespace, resourceID, userID, permission, external)
}

// setTeamMembersViaK8s is the batch counterpart of setTeamMemberViaK8s: it applies
// every user command in the batch to Team.Spec.Members in one read-modify-write. Only
// the single-member path has a team-sync caller, so the batch is never external.
// The bool reports whether any existing member was removed.
func (s *Service) setTeamMembersViaK8s(ctx context.Context, orgID int64, resourceID string, commands []accesscontrol.SetResourcePermissionCommand) (bool, error) {
	dynamicClient, err := s.dynamicClient(ctx)
	if err != nil {
		return false, err
	}
	namespace := request.GetNamespaceMapper(s.cfg)(orgID)
	return s.setTeamMembers(ctx, dynamicClient, orgID, namespace, resourceID, commands, false)
}

func (s *Service) MapActions(permission accesscontrol.ResourcePermission) string {
	for _, p := range s.permissions {
		if permission.Contains(s.options.PermissionsToActions[p]) {
			return p
		}
	}
	return ""
}

func (s *Service) DeleteResourcePermissions(ctx context.Context, orgID int64, resourceID string) error {
	return s.store.DeleteResourcePermissions(ctx, orgID, &DeleteResourcePermissionsCmd{
		Resource:          s.scopeResource(),
		ResourceAttribute: s.options.ResourceAttribute,
		ResourceID:        resourceID,
	})
}

// clearUserPermissionCache invalidates the RBAC permission cache for a user.
// It clears both regular user and service account cache keys since we don't
// know the identity type from just the user ID.
func (s *Service) clearUserPermissionCache(orgID int64, userID int64) {
	if s.permissionCache == nil {
		return
	}
	s.permissionCache.ClearUserPermissionCache(&user.SignedInUser{
		OrgID:  orgID,
		UserID: userID,
	})
	s.permissionCache.ClearUserPermissionCache(&user.SignedInUser{
		OrgID:            orgID,
		UserID:           userID,
		IsServiceAccount: true,
	})
}

func (s *Service) mapPermission(permission string) ([]string, error) {
	if permission == "" {
		return []string{}, nil
	}

	var actions []string

	// Write action sets for folders and dashboards
	if s.options.Resource == folder.ScopeFoldersRoot || s.options.Resource == dashboards.ScopeDashboardsRoot {
		actions = append(actions, s.options.GetActionSetName(permission))

		// If we only want to store action sets, return now
		//nolint:staticcheck // not yet migrated to OpenFeature
		if s.features.IsEnabledGlobally(featuremgmt.FlagOnlyStoreActionSets) {
			return actions, nil
		}
	}

	// Write action set token for service accounts. Granular actions are also written until
	// FlagOnlyStoreServiceAccountActionSets is enabled (after the backfill migration has run).
	if s.options.Resource == serviceaccounts.ScopeServiceAccountRoot {
		actions = append(actions, s.options.GetActionSetName(permission))

		onlyActionSets, _ := openfeature.NewDefaultClient().BooleanValue(context.Background(), featuremgmt.FlagOnlyStoreServiceAccountActionSets, false, openfeature.EvaluationContext{})
		if onlyActionSets {
			return actions, nil
		}
	}

	// Write action set token for datasources. Granular actions are also written until
	// FlagIamOnlyStoreDatasourceActionSets is enabled (after the backfill migration has run).
	if s.options.Resource == datasources.ScopeRoot {
		actions = append(actions, s.options.GetActionSetName(permission))

		onlyActionSets, _ := openfeature.NewDefaultClient().BooleanValue(context.Background(), featuremgmt.FlagIamOnlyStoreDatasourceActionSets, false, openfeature.EvaluationContext{})
		if onlyActionSets {
			return actions, nil
		}
	}

	// New resources with no legacy granular data go straight to action-set-only.
	if s.options.Resource == accesscontrol.AlertingRoutesResource {
		return []string{s.options.GetActionSetName(permission)}, nil
	}

	for k, v := range s.options.PermissionsToActions {
		if permission == k {
			actions = append(actions, v...)
			return actions, nil
		}
	}
	return nil, ErrInvalidPermission.Build(ErrInvalidPermissionData(permission))
}

func (s *Service) validateResource(ctx context.Context, orgID int64, resourceID string) error {
	ctx, span := tracer.Start(ctx, "accesscontrol.resourcepermissions.validateResource")
	defer span.End()

	if resourceID == "*" {
		return ErrInvalidResourceID.Build(ErrInvalidResourceIDData(resourceID))
	}

	if s.options.ResourceValidator != nil {
		return s.options.ResourceValidator(ctx, orgID, resourceID)
	}
	return nil
}

func (s *Service) validateUser(ctx context.Context, orgID, userID int64) error {
	ctx, span := tracer.Start(ctx, "accesscontrol.resourcepermissions.validateUser")
	defer span.End()

	if !s.options.Assignments.Users {
		return ErrInvalidAssignment.Build(ErrInvalidAssignmentData("users"))
	}

	_, err := s.userService.GetSignedInUser(ctx, &user.GetSignedInUserQuery{OrgID: orgID, UserID: userID})
	switch {
	case errors.Is(err, user.ErrUserNotFound):
		return accesscontrol.ErrAssignmentEntityNotFound.Build(accesscontrol.ErrAssignmentEntityNotFoundData("user"))
	default:
		return err
	}
}

// userValidationChunkSize bounds the number of user IDs per lookup, keeping it
// under the bind parameter limits of the supported databases.
const userValidationChunkSize = 500

// validateUsers validates the users assigned by commands. Large batches, such as
// a team membership sync, would otherwise cost a query per user, so the users are
// looked up in bulk first. Users the bulk lookup doesn't return go through
// validateUser, which keeps its fallback behaviour and error.
func (s *Service) validateUsers(ctx context.Context, orgID int64, commands []accesscontrol.SetResourcePermissionCommand) error {
	ctx, span := tracer.Start(ctx, "accesscontrol.resourcepermissions.validateUsers")
	defer span.End()

	userIDs := make([]int64, 0, len(commands))
	seen := make(map[int64]struct{}, len(commands))
	for _, cmd := range commands {
		if cmd.UserID == 0 {
			continue
		}
		if _, ok := seen[cmd.UserID]; ok {
			continue
		}
		seen[cmd.UserID] = struct{}{}
		userIDs = append(userIDs, cmd.UserID)
	}

	if len(userIDs) == 1 || !ofClient.Boolean(ctx, featuremgmt.FlagResourcePermissionsBulkUserValidation, false, openfeature.TransactionContext(ctx)) {
		for _, id := range userIDs {
			if err := s.validateUser(ctx, orgID, id); err != nil {
				return err
			}
		}
		return nil
	}

	if !s.options.Assignments.Users {
		return ErrInvalidAssignment.Build(ErrInvalidAssignmentData("users"))
	}

	// Validation resolves identities for the system rather than serving a
	// user-facing read, so look users up as the service identity, as
	// GetSignedInUser does.
	svcCtx := identity.WithServiceIdentityContext(ctx, orgID)
	found := make(map[int64]struct{}, len(userIDs))
	for chunk := range slices.Chunk(userIDs, userValidationChunkSize) {
		users, err := s.userService.ListByIdOrUID(svcCtx, nil, chunk)
		if err != nil {
			return err
		}
		for _, u := range users {
			found[u.ID] = struct{}{}
		}
	}

	for _, id := range userIDs {
		if _, ok := found[id]; ok {
			continue
		}
		if err := s.validateUser(ctx, orgID, id); err != nil {
			return err
		}
	}

	return nil
}

func (s *Service) validateTeam(ctx context.Context, orgID, teamID int64) error {
	ctx, span := tracer.Start(ctx, "accesscontrol.resourcepermissions.validateTeam")
	defer span.End()

	if !s.options.Assignments.Teams {
		return ErrInvalidAssignment.Build(ErrInvalidAssignmentData("teams"))
	}

	if _, err := s.teamService.GetTeamByID(ctx, &team.GetTeamByIDQuery{OrgID: orgID, ID: teamID}); err != nil {
		switch {
		case errors.Is(err, team.ErrTeamNotFound):
			return accesscontrol.ErrAssignmentEntityNotFound.Build(accesscontrol.ErrAssignmentEntityNotFoundData("team"))
		default:
			return err
		}
	}
	return nil
}

func (s *Service) validateBuiltinRole(ctx context.Context, builtinRole string) error {
	_, span := tracer.Start(ctx, "accesscontrol.resourcepermissions.validateBuiltinRole")
	defer span.End()

	if !s.options.Assignments.BuiltInRoles {
		return ErrInvalidAssignment.Build(ErrInvalidAssignmentData("builtInRoles"))
	}

	if err := accesscontrol.ValidateBuiltInRoles([]string{builtinRole}); err != nil {
		return err
	}
	return nil
}

// FixedRoleRegistrations returns the templated reader/writer fixed-role
// registrations derived from the given Options (fixed:{resource}.permissions:reader
// and :writer). It is the single source of truth for how per-resource permission
// management roles are generated, shared by the live service ([New])
// and the GlobalRole seeder aggregation so the two cannot drift. Only the
// role-identity fields of Options are read (Resource, APIGroup, K8sActionFormat,
// ReaderRoleName, WriterRoleName, RoleGroup); the runtime closures are ignored.
func FixedRoleRegistrations(o Options) []accesscontrol.RoleRegistration {
	scopeAll := o.GetScope("*")
	readerRole := accesscontrol.RoleRegistration{
		Role: accesscontrol.RoleDTO{
			Name:        o.GetRoleName("reader"),
			DisplayName: o.ReaderRoleName,
			Group:       o.RoleGroup,
			Permissions: []accesscontrol.Permission{
				{Action: o.GetAction("read"), Scope: scopeAll},
			},
		},
		Grants: []string{string(org.RoleAdmin)},
	}

	writerRole := accesscontrol.RoleRegistration{
		Role: accesscontrol.RoleDTO{
			Name:        o.GetRoleName("writer"),
			DisplayName: o.WriterRoleName,
			Group:       o.RoleGroup,
			Permissions: accesscontrol.ConcatPermissions(readerRole.Role.Permissions, []accesscontrol.Permission{
				{Action: o.GetAction("write"), Scope: scopeAll},
			}),
		},
		Grants: []string{string(org.RoleAdmin)},
	}

	return []accesscontrol.RoleRegistration{readerRole, writerRole}
}

type ActionSetService interface {
	// ActionResolver defines method for expanding permissions from permissions with action sets to fine-grained permissions.
	// We use an ActionResolver interface to avoid circular dependencies
	accesscontrol.ActionResolver

	// ResolveAction returns all the action sets that the action belongs to.
	ResolveAction(action string) []string
	// ResolveActionSet resolves an action set to a list of corresponding actions.
	ResolveActionSet(actionSet string) []string
	// StoreActionSet stores action set. If a set with the given name has already been stored, the new actions will be appended to the existing actions.
	StoreActionSet(name string, actions []string)

	pluginaccesscontrol.ActionSetRegistry
}

// ActionSet is a struct that represents a set of actions that can be performed on a resource.
// An example of an action set is "folders:edit" which represents the set of RBAC actions that are granted by edit access to a folder.
type ActionSet struct {
	Action  string   `json:"action"`
	Actions []string `json:"actions"`
}

type ActionSetStore interface {
	// StoreActionSet stores action set. If a set with the given name has already been stored, the new actions will be appended to the existing actions.
	StoreActionSet(name string, actions []string)
	// ResolveActionSet resolves an action set to a list of corresponding actions.
	ResolveActionSet(actionSet string) []string
	// ResolveAction returns all the action sets that the action belongs to.
	ResolveAction(action string) []string
	// ResolveActionPrefix returns all action sets that include at least one action with the specified prefix
	ResolveActionPrefix(prefix string) []string
	// ExpandActionSetsWithFilter takes a set of permissions that might include some action set permissions, and returns a set of permissions with action sets expanded into underlying permissions.
	// When action sets are expanded into the underlying permissions only those permissions whose action is matched by actionMatcher are included.
	ExpandActionSetsWithFilter(permissions []accesscontrol.Permission, actionMatcher func(action string) bool) []accesscontrol.Permission
}

type ActionSetSvc struct {
	store ActionSetStore
}

// NewActionSetService returns a new instance of InMemoryActionSetService.
func NewActionSetService() ActionSetService {
	return &ActionSetSvc{
		store: NewInMemoryActionSetStore(),
	}
}

// ResolveAction returns all the action sets that the action belongs to.
func (a *ActionSetSvc) ResolveAction(action string) []string {
	sets := a.store.ResolveAction(action)
	filteredSets := make([]string, 0, len(sets))
	for _, set := range sets {
		if !isActionSetEnabledResource(set) {
			continue
		}
		filteredSets = append(filteredSets, set)
	}

	return filteredSets
}

// ResolveActionPrefix returns all action sets that include at least one action with the specified prefix
func (a *ActionSetSvc) ResolveActionPrefix(actionPrefix string) []string {
	sets := a.store.ResolveActionPrefix(actionPrefix)
	filteredSets := make([]string, 0, len(sets))
	for _, set := range sets {
		if !isActionSetEnabledResource(set) {
			continue
		}
		filteredSets = append(filteredSets, set)
	}

	return filteredSets
}

// ResolveActionSet resolves an action set to a list of corresponding actions.
func (a *ActionSetSvc) ResolveActionSet(actionSet string) []string {
	if !isActionSetEnabledResource(actionSet) {
		return nil
	}
	return a.store.ResolveActionSet(actionSet)
}

// StoreActionSet stores action set. If a set with the given name has already been stored, the new actions will be appended to the existing actions.
func (a *ActionSetSvc) StoreActionSet(name string, actions []string) {
	// To avoid backwards incompatible changes, we don't want to store these actions in the DB
	// Once action sets are fully enabled, we can include folder.ActionFoldersCreate in the list of other folder edit/admin actions
	// Tracked in https://github.com/grafana/identity-access-team/issues/794
	if name == "folders:edit" || name == "folders:admin" {
		if !slices.Contains(a.ResolveActionSet(name), folder.ActionFoldersCreate) {
			actions = append(actions, folder.ActionFoldersCreate)
		}
	}

	a.store.StoreActionSet(name, actions)
}

// ExpandActionSets takes a set of permissions that might include some action set permissions, and returns a set of permissions with action sets expanded into underlying permissions
func (a *ActionSetSvc) ExpandActionSets(permissions []accesscontrol.Permission) []accesscontrol.Permission {
	actionMatcher := func(_ string) bool {
		return true
	}
	return a.ExpandActionSetsWithFilter(permissions, actionMatcher)
}

// ExpandActionSetsWithFilter works like ExpandActionSets, but it also takes a function for action filtering. When action sets are expanded into the underlying permissions,
// only those permissions whose action is matched by actionMatcher are included.
func (a *ActionSetSvc) ExpandActionSetsWithFilter(permissions []accesscontrol.Permission, actionMatcher func(action string) bool) []accesscontrol.Permission {
	return a.store.ExpandActionSetsWithFilter(permissions, actionMatcher)
}

// RegisterActionSets allow the caller to expand the existing action sets with additional permissions
// This is intended to be used by plugins, and currently supports extending folder and dashboard action sets
func (a *ActionSetSvc) RegisterActionSets(ctx context.Context, pluginID string, registrations []plugins.ActionSet) error {
	_, span := tracer.Start(ctx, "accesscontrol.resourcepermissions.RegisterActionSets")
	defer span.End()

	for _, reg := range registrations {
		if err := pluginutils.ValidatePluginActionSet(pluginID, reg); err != nil {
			return err
		}
		a.StoreActionSet(reg.Action, reg.Actions)
	}
	return nil
}

func isActionSetEnabledResource(action string) bool {
	return strings.HasPrefix(action, "secret.securevalues:") ||
		strings.HasPrefix(action, dashboards.ScopeDashboardsRoot) ||
		strings.HasPrefix(action, notebooks.ScopeNotebooksRoot) ||
		strings.HasPrefix(action, folder.ScopeFoldersRoot) ||
		strings.HasPrefix(action, accesscontrol.AlertingRoutesKind) ||
		strings.HasPrefix(action, serviceaccounts.ScopeServiceAccountRoot) ||
		strings.HasPrefix(action, datasources.ScopeRoot)
}

// scopeResource returns the resource prefix used for Resource fields in commands/queries.
// K8s:    "dashboard.grafana.app/dashboards"
// Legacy: "dashboards"
func (s *Service) scopeResource() string {
	if s.options.K8sActionFormat {
		return fmt.Sprintf("%s/%s", s.options.APIGroup, s.options.Resource)
	}
	return s.options.Resource
}

// requiresAPIGroup reports whether a resource-permission service must have an
// APIGroup configured, since it can no longer be guessed (see getAPIGroup). It is
// required for any Kubernetes-native flow:
//   - K8sActionFormat is enabled (K8s-format actions/scopes), or
//   - the resource-permission API is available for a resource that can route
//     through the generic K8s adapter. The redirect is request-scoped and may be
//     enabled later, so construction cannot use its current value for validation.
func requiresAPIGroup(resource string, k8sActionFormat bool, iamFeatures iamapi.Features) bool {
	if k8sActionFormat {
		return true
	}

	// These resources never resolve a single static APIGroup via getAPIGroup, so
	// they are exempt from the redirect requirement:
	//   - teams use the Team.Spec.Members path: the `Resource != "teams"` guards in
	//     api.go dispatch to the member helpers in api_adapter.go, which never
	//     resolve an APIGroup.
	//   - datasources resolve a per-plugin group at request time (the group is a
	//     wildcard, e.g. loki.datasource.grafana.app, configured in
	//     pkg/extensions/accesscontrol/permission_services.go), so there is no
	//     single value.
	switch resource {
	case iamv0.TeamResourceInfo.GetName(), datasources.ScopeRoot:
		return false
	}

	return iamFeatures.ResourcePermissionsAPI
}
