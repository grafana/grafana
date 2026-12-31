package sync

import (
	"context"
	"errors"
	"maps"
	"slices"

	claims "github.com/grafana/authlib/types"
	"github.com/open-feature/go-sdk/openfeature"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/trace"

	"github.com/grafana/grafana/pkg/apimachinery/errutil"
	"github.com/grafana/grafana/pkg/infra/log"
	"github.com/grafana/grafana/pkg/infra/tracing"
	"github.com/grafana/grafana/pkg/services/accesscontrol"
	"github.com/grafana/grafana/pkg/services/accesscontrol/permreg"
	"github.com/grafana/grafana/pkg/services/authn"
	rbac "github.com/grafana/grafana/pkg/services/authz/rbac"
	"github.com/grafana/grafana/pkg/services/featuremgmt"
	"github.com/grafana/grafana/pkg/services/login"
	"github.com/grafana/grafana/pkg/services/org"
	"github.com/grafana/grafana/pkg/setting"
)

var (
	errInvalidCloudRole         = errutil.BadRequest("rbac.sync.invalid-cloud-role")
	errSyncPermissionsForbidden = errutil.Forbidden("permissions.sync.forbidden")
)

// cloudRBACRolesEnabled checks whether support-ticket roles should be
// included in cloud role sync.
func cloudRBACRolesEnabled(ctx context.Context) bool {
	return openfeature.NewDefaultClient().Boolean(
		ctx, featuremgmt.FlagCloudRBACRoles, false, openfeature.TransactionContext(ctx),
	)
}

// resourceAccessMapperEnabled checks whether token permissions are translated
// with the ResourceAccess declarations instead of the mapper.
func resourceAccessMapperEnabled(ctx context.Context) bool {
	return openfeature.NewDefaultClient().Boolean(
		ctx, featuremgmt.FlagAuthzResourceAccessMapper, false, openfeature.TransactionContext(ctx),
	)
}

func ProvideRBACSync(cfg *setting.Cfg, acService accesscontrol.Service, tracer tracing.Tracer, permRegistry permreg.PermissionRegistry) *RBACSync {
	return &RBACSync{
		cfg:                  cfg,
		ac:                   acService,
		log:                  log.New("permissions.sync"),
		permRegistry:         permRegistry,
		tracer:               tracer,
		mapper:               rbac.NewMapperRegistry(),
		resourceAccessMapper: rbac.NewResourceAccessRegistry(),
	}
}

type RBACSync struct {
	cfg          *setting.Cfg
	ac           accesscontrol.Service
	permRegistry permreg.PermissionRegistry
	log          log.Logger
	tracer       tracing.Tracer
	mapper       rbac.MapperRegistry
	// resourceAccessMapper replaces mapper when authz.resourceAccessMapper is on.
	resourceAccessMapper rbac.MapperRegistry
}

func (s *RBACSync) SyncPermissionsHook(ctx context.Context, ident *authn.Identity, _ *authn.Request) error {
	ctx, span := s.tracer.Start(ctx, "rbac.sync.SyncPermissionsHook", trace.WithAttributes(
		attribute.String("ident_uid", ident.UID),
	))
	defer span.End()

	if !ident.ClientParams.SyncPermissions {
		return nil
	}

	// Populate permissions from roles
	permissions, err := s.fetchPermissions(ctx, ident)
	if err != nil {
		return err
	}

	if ident.Permissions == nil {
		ident.Permissions = make(map[int64]map[string][]string, 1)
	}

	grouped := accesscontrol.GroupScopesByActionContext(ctx, permissions)

	// Restrict access to the list of actions
	grafanaRestrictions := ident.ClientParams.FetchPermissionsParams.RestrictedActions
	k8sRestrictions := ident.ClientParams.FetchPermissionsParams.K8sRestrictedActions
	if grafanaRestrictions != nil || k8sRestrictions != nil {
		allowedActions := make([]string, 0, len(grafanaRestrictions)+len(k8sRestrictions))

		// Translate K8s restrictions to Grafana actions
		k8sPermissions := s.translateK8sPermissions(ctx, k8sRestrictions)
		for _, perm := range k8sPermissions {
			allowedActions = append(allowedActions, perm.Action)
		}
		// Plugin app platform actions, such as "assistant.ext.grafana.app/pages:create",
		// are literally named group/resource:verb and have no mapping to translate.
		// Keep each restriction as an action name too, so the identity keeps the
		// ones it holds. It cannot widen access: the map below only keeps actions
		// the identity already has.
		allowedActions = append(allowedActions, k8sRestrictions...)

		// Add Grafana actions directly
		allowedActions = append(allowedActions, grafanaRestrictions...)

		// Filter permissions
		filtered := make(map[string][]string, len(allowedActions))
		for _, action := range allowedActions {
			if scopes, ok := grouped[action]; ok {
				filtered[action] = scopes
			}
		}
		grouped = filtered
	}
	ident.Permissions[ident.OrgID] = grouped

	return nil
}

func (s *RBACSync) fetchPermissions(ctx context.Context, ident *authn.Identity) ([]accesscontrol.Permission, error) {
	ctx, span := s.tracer.Start(ctx, "rbac.sync.fetchPermissions")
	defer span.End()

	permissions := make([]accesscontrol.Permission, 0, 8)
	roles := ident.ClientParams.FetchPermissionsParams.Roles
	actions := ident.ClientParams.FetchPermissionsParams.AllowedActions
	k8s := ident.ClientParams.FetchPermissionsParams.K8s
	// These identities are token-defined (e.g. Extended JWT access policies / service identities):
	// their permission set is enumerated in the token by the issuing authz server, so we build it
	// directly from the token claims and skip GetUserPermissions. This deliberately bypasses the
	// Zanzana merge for migrated resources: the token is authoritative (including k8s-style grants
	// via the K8s field), and unioning local Zanzana permissions here could grant access beyond
	// what the token delegated. If migrated resources for these identities ever need to be sourced
	// from local Zanzana, the merge would have to happen here and be reconciled against the token's
	// delegated scope.
	if len(roles) > 0 || len(actions) > 0 || len(k8s) > 0 {
		permissions, err := s.tokenPermissionExpander(ctx).Expand(ctx, ident.GetOrgID(), roles, actions, k8s)
		if err != nil {
			return nil, errSyncPermissionsForbidden
		}
		return permissions, nil
	}

	// Access policy subjects derive permissions entirely from their token claims.
	// When the token carried no permissions, the identity simply has none —
	// falling through to GetUserPermissions would fail because access policies
	// have no corresponding Grafana user in the database.
	if ident.IsIdentityType(claims.TypeAccessPolicy) {
		return permissions, nil
	}

	permissions, err := s.ac.GetUserPermissions(ctx, ident, accesscontrol.Options{ReloadCache: false})
	if err != nil {
		s.log.FromContext(ctx).Error("Failed to fetch permissions from db", "error", err, "id", ident.ID)
		return nil, errSyncPermissionsForbidden
	}
	return permissions, nil
}

func (s *RBACSync) tokenPermissionExpander(ctx context.Context) *rbac.TokenPermissionExpander {
	mapper := s.mapper
	if s.resourceAccessMapper != nil && resourceAccessMapperEnabled(ctx) {
		mapper = s.resourceAccessMapper
	}
	return rbac.NewTokenPermissionExpander(s.ac, s.permRegistry, mapper, s.log)
}

func (s *RBACSync) translateK8sPermissions(ctx context.Context, permissions []string) []accesscontrol.Permission {
	return s.tokenPermissionExpander(ctx).TranslateK8sPermissions(ctx, permissions)
}

func (s *RBACSync) cloudRolesToAddAndRemove(ctx context.Context, ident *authn.Identity) ([]string, []string, error) {
	// Since Cloud Admin/Editor/Viewer roles are not yet implemented one-to-one in the Grafana, it becomes a confusing experience for users,
	// therefore we are doing granular mapping of all available functionality in the Grafana temporary.
	var fixedCloudRoles = map[org.RoleType][]string{
		// A user with no basic role (None) maps to no cloud roles. It is still a
		// valid role, so login must not be blocked; any previously assigned cloud
		// roles are removed below.
		org.RoleNone:   {},
		org.RoleViewer: {accesscontrol.FixedCloudViewerRole},
		org.RoleEditor: {accesscontrol.FixedCloudEditorRole},
		org.RoleAdmin:  {accesscontrol.FixedCloudAdminRole},
	}

	// The support-ticket roles remain gated behind the cloudRBACRoles feature
	// flag. When disabled, they are left out of both the add and remove sets
	// so any pre-existing assignments are not touched.
	if cloudRBACRolesEnabled(ctx) {
		fixedCloudRoles[org.RoleViewer] = append(fixedCloudRoles[org.RoleViewer], accesscontrol.FixedCloudSupportTicketReader)
		fixedCloudRoles[org.RoleEditor] = append(fixedCloudRoles[org.RoleEditor], accesscontrol.FixedCloudSupportTicketAdmin)
		fixedCloudRoles[org.RoleAdmin] = append(fixedCloudRoles[org.RoleAdmin], accesscontrol.FixedCloudSupportTicketAdmin)
	}

	rolesToAdd := make(map[string]bool)
	rolesToRemove := make([]string, 0, 4)

	currentRole := ident.GetOrgRole()
	_, validRole := fixedCloudRoles[currentRole]

	if !validRole {
		return nil, nil, errInvalidCloudRole.Errorf("invalid role: %s", currentRole)
	}

	// Add roles for the current role and track them
	for _, fixedRole := range fixedCloudRoles[currentRole] {
		rolesToAdd[fixedRole] = true
	}

	// Add roles to remove, ensuring we don't remove any that have been added
	for role, fixedRoles := range fixedCloudRoles {
		if role == currentRole {
			continue
		}
		for _, fixedRole := range fixedRoles {
			if _, ok := rolesToAdd[fixedRole]; !ok {
				rolesToRemove = append(rolesToRemove, fixedRole)
			}
		}
	}

	return slices.Collect(maps.Keys(rolesToAdd)), rolesToRemove, nil
}

func (s *RBACSync) SyncCloudRoles(ctx context.Context, ident *authn.Identity, r *authn.Request) error {
	ctx, span := s.tracer.Start(ctx, "rbac.sync.SyncCloudRoles")
	defer span.End()

	// The cloud roles only make sense when running in Grafana Cloud (StackID set).
	if s.cfg.StackID == "" {
		return nil
	}

	// we only want to run this hook during login and if the module used is grafana com
	if r.GetMeta(authn.MetaKeyAuthModule) != login.GrafanaComAuthModule {
		return nil
	}

	if !ident.IsIdentityType(claims.TypeUser) {
		s.log.FromContext(ctx).Debug("Skip syncing cloud role", "id", ident.ID)
		return nil
	}

	userID, err := ident.GetInternalID()
	if err != nil {
		return err
	}

	rolesToAdd, rolesToRemove, err := s.cloudRolesToAddAndRemove(ctx, ident)
	if errors.Is(err, errInvalidCloudRole) {
		// We have no cloud-role mapping for this org role (e.g. a newly
		// introduced basic role). Skip syncing rather than blocking login; the
		// mapping can be added later without causing an outage.
		s.log.FromContext(ctx).Warn("Skipping cloud role sync; no mapping for org role", "role", ident.GetOrgRole(), "error", err)
		return nil
	}
	if err != nil {
		return err
	}

	err = s.ac.SyncUserRoles(ctx, ident.GetOrgID(), accesscontrol.SyncUserRolesCommand{
		UserID:        userID,
		RolesToAdd:    rolesToAdd,
		RolesToRemove: rolesToRemove,
	})
	if errors.Is(err, accesscontrol.ErrRoleNotFound) {
		// A cloud role may not be registered yet when the enterprise build has
		// not caught up with the role definitions. Skip this login's sync rather
		// than blocking login; the roles apply once the definitions land.
		s.log.FromContext(ctx).Warn("Skipping cloud role sync; role not registered", "error", err)
		return nil
	}

	return err
}

// ClearUserPermissionCacheHook clears a user's permission cache if user Login succeeded. Necessary so that if a user logs in
// through different SSO providers with different roles assigned in each, they do not get the wrong permissions.
func (s *RBACSync) ClearUserPermissionCacheHook(ctx context.Context, ident *authn.Identity, r *authn.Request, err error) {
	ctx, span := s.tracer.Start(ctx, "rbac.sync.ClearUserPermissionCacheHook")
	defer span.End()

	if err != nil || ident == nil {
		return
	}

	ctxLogger := s.log.FromContext(ctx)
	if !ident.IsIdentityType(claims.TypeUser) {
		ctxLogger.Debug("Skipping user permission cache clear, not a user", "type", ident.GetIdentityType())
		return
	}

	s.ac.ClearUserPermissionCache(ident)
}
