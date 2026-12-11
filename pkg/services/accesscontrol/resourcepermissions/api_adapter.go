package resourcepermissions

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"golang.org/x/text/cases"
	"golang.org/x/text/language"
	k8serrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/util/retry"

	"github.com/grafana/authlib/types"
	folderv1 "github.com/grafana/grafana/apps/folder/pkg/apis/folder/v1"
	iamv0 "github.com/grafana/grafana/apps/iam/pkg/apis/iam/v0alpha1"
	"github.com/grafana/grafana/pkg/api/dtos"
	"github.com/grafana/grafana/pkg/apimachinery/identity"
	"github.com/grafana/grafana/pkg/infra/log"
	"github.com/grafana/grafana/pkg/services/accesscontrol"
	"github.com/grafana/grafana/pkg/services/apiserver"
	contextmodel "github.com/grafana/grafana/pkg/services/contexthandler/model"
	"github.com/grafana/grafana/pkg/services/org"
	"github.com/grafana/grafana/pkg/services/serviceaccounts"
	"github.com/grafana/grafana/pkg/services/team"
	"github.com/grafana/grafana/pkg/services/user"
	"github.com/grafana/grafana/pkg/web"
)

var ErrRestConfigNotAvailable = errors.New("k8s rest config provider not available")

const subjectKindUser = "User"

func (a *api) getDynamicClient(c *contextmodel.ReqContext) (dynamic.Interface, error) {
	return newDynamicClient(a.restConfigProvider, c)
}

// newDynamicClient builds a K8s dynamic client from the direct (loopback) rest
// config. It's a package helper rather than a method so both the HTTP handlers
// (via api.getDynamicClient) and the service methods invoked by direct in-process
// callers can reach the K8s APIs without one layer reaching into the other.
func newDynamicClient(restConfigProvider apiserver.DirectRestConfigProvider, c *contextmodel.ReqContext) (dynamic.Interface, error) {
	if restConfigProvider == nil {
		return nil, ErrRestConfigNotAvailable
	}

	dynamicClient, err := dynamic.NewForConfig(restConfigProvider.GetDirectRestConfig(c))
	if err != nil {
		return nil, fmt.Errorf("failed to create dynamic client: %w", err)
	}

	return dynamicClient, nil
}

func (a *api) getResourcePermissionsFromK8s(c *contextmodel.ReqContext, namespace string, resourceID string) (getResourcePermissionsResponse, error) {
	ctx := c.Req.Context()
	dynamicClient, err := a.getDynamicClient(c)
	if err != nil {
		return nil, err
	}

	resourcePermName, err := a.buildResourcePermissionName(c.Req, resourceID)
	if err != nil {
		return nil, err
	}
	resourcePermResource := dynamicClient.Resource(iamv0.ResourcePermissionInfo.GroupVersionResource()).Namespace(namespace)
	unstructuredObj, err := resourcePermResource.Get(ctx, resourcePermName, metav1.GetOptions{})

	dto := make(getResourcePermissionsResponse, 0)

	if err != nil && !k8serrors.IsNotFound(err) {
		return nil, fmt.Errorf("failed to get resource permission from k8s: %w", err)
	}

	if unstructuredObj != nil {
		var resourcePerm iamv0.ResourcePermission
		if err := runtime.DefaultUnstructuredConverter.FromUnstructured(unstructuredObj.Object, &resourcePerm); err != nil {
			return nil, fmt.Errorf("failed to convert to typed resource permission: %w", err)
		}

		directDTO, err := a.convertK8sResourcePermissionToDTO(ctx, &resourcePerm, namespace, false)
		if err != nil {
			return nil, err
		}
		dto = append(dto, directDTO...)
	}

	inheritedDTO, err := a.GetInheritedPermissions(ctx, namespace, resourceID, dynamicClient)
	if err != nil {
		a.logger.Warn("Failed to get inherited permissions from k8s API", "error", err, "resourceID", resourceID, "resource", a.service.options.Resource)
	} else {
		dto = append(dto, inheritedDTO...)
	}

	// Get provisioned permissions from legacy API
	provisionedDTO, err := a.getProvisionedPermissions(ctx, namespace, resourceID)
	if err != nil {
		return nil, fmt.Errorf("failed to get provisioned permissions: %w", err)
	}
	dto = append(dto, provisionedDTO...)

	// Add default Admin role when access control enforcement is disabled
	// This maintains parity with the legacy API behavior
	if a.service.options.Assignments.BuiltInRoles && !a.service.license.FeatureEnabled("accesscontrol.enforcement") {
		permission := a.service.MapActions(accesscontrol.ResourcePermission{
			Actions: a.service.actions,
		})
		if permission != "" {
			dto = append(dto, resourcePermissionDTO{
				BuiltInRole: string(org.RoleAdmin),
				Actions:     a.service.actions,
				Permission:  permission,
				IsManaged:   false,
				IsInherited: false,
			})
		}
	}

	return dto, nil
}

func (a *api) convertK8sResourcePermissionToDTO(ctx context.Context, resourcePerm *iamv0.ResourcePermission, namespace string, isInherited bool) (getResourcePermissionsResponse, error) {
	namespaceInfo, err := types.ParseNamespace(namespace)
	if err != nil {
		return nil, fmt.Errorf("failed to parse namespace %q: %w", namespace, err)
	}
	orgID := namespaceInfo.OrgID

	// Resolve subject names with a service identity: the caller is already authorized
	// to read this resource's permissions but may lack users:read (e.g. an editor),
	// which would otherwise leave the subject unnamed. Use the resource namespace
	// because team search selects its index from the requester's namespace.
	lookupCtx, serviceIdentity := identity.WithServiceIdentity(ctx, orgID, func(requester *identity.StaticRequester) {
		requester.Namespace = namespaceInfo.Value
	})

	permissions := resourcePerm.Spec.Permissions
	dto := make(getResourcePermissionsResponse, 0, len(permissions))
	scope := accesscontrol.Scope(a.service.scopeResource(), a.service.options.ResourceAttribute, resourcePerm.Spec.Resource.Name)

	subjects, err := a.resolveSubjects(lookupCtx, serviceIdentity, orgID, scope, permissions)
	if err != nil {
		return nil, err
	}

	for _, perm := range permissions {
		kind := perm.Kind
		name := perm.Name
		verb := perm.Verb

		if name == "" || verb == "" {
			continue
		}

		permission := cases.Title(language.Und).String(verb)
		actions, exists := a.service.options.PermissionsToActions[permission]
		if !exists {
			log.New("resource-permissions-api").Warn(
				"Permission not found in PermissionsToActions map",
				"permission", permission,
				"resource", a.service.options.Resource,
				"availablePermissions", fmt.Sprintf("%v", getMapKeys(a.service.options.PermissionsToActions)),
			)
			actions = []string{}
		}

		permDTO := resourcePermissionDTO{
			Permission:  permission,
			Actions:     actions,
			IsManaged:   true,
			IsInherited: isInherited,
		}

		switch kind {
		case iamv0.ResourcePermissionSpecPermissionKindUser:
			userDetails, ok := subjects.users[name]
			if !ok {
				// The subject was deleted, so the assignment is stale. The
				// legacy read path omits these through its INNER JOIN on the
				// user table, and an entry with no subject claims someone has
				// access without saying who.
				continue
			}
			permDTO.UserID = userDetails.ID
			permDTO.UserUID = userDetails.UID
			permDTO.UserLogin = userDetails.Login
			permDTO.UserAvatarUrl = dtos.GetGravatarUrl(a.cfg, userDetails.Email)
			permDTO.RoleName = userManagedRoleName(userDetails.ID)
			permDTO.ID = subjects.permissionIDs[permDTO.RoleName]
		case iamv0.ResourcePermissionSpecPermissionKindServiceAccount:
			serviceAccount, ok := subjects.serviceAccounts[name]
			if !ok {
				// The subject was deleted, so the assignment is stale. The
				// legacy read path omits these through its INNER JOIN on the
				// user table, and an entry with no subject claims someone has
				// access without saying who.
				continue
			}
			permDTO.UserID = serviceAccount.Id
			permDTO.UserUID = serviceAccount.UID
			permDTO.UserLogin = serviceAccount.Login
			permDTO.UserAvatarUrl = dtos.GetGravatarUrl(a.cfg, "")
			permDTO.IsServiceAccount = true
			permDTO.RoleName = userManagedRoleName(serviceAccount.Id)
			permDTO.ID = subjects.permissionIDs[permDTO.RoleName]
		case iamv0.ResourcePermissionSpecPermissionKindTeam:
			teamDetails, ok := subjects.teams[name]
			if !ok {
				continue
			}
			permDTO.Team = teamDetails.Name
			permDTO.TeamID = teamDetails.ID
			permDTO.TeamUID = teamDetails.UID
			permDTO.TeamAvatarUrl = dtos.GetGravatarUrlWithDefault(a.cfg, teamDetails.Email, teamDetails.Name)
			permDTO.RoleName = teamManagedRoleName(teamDetails.ID)
			permDTO.ID = subjects.permissionIDs[permDTO.RoleName]
		case iamv0.ResourcePermissionSpecPermissionKindBasicRole:
			permDTO.BuiltInRole = name
			permDTO.RoleName = basicRoleManagedRoleName(name)
			permDTO.ID = subjects.permissionIDs[permDTO.RoleName]
		}

		dto = append(dto, permDTO)
	}

	return dto, nil
}

func userManagedRoleName(userID int64) string {
	return fmt.Sprintf("managed:users:%d:permissions", userID)
}

func teamManagedRoleName(teamID int64) string {
	return fmt.Sprintf("managed:teams:%d:permissions", teamID)
}

func basicRoleManagedRoleName(role string) string {
	return fmt.Sprintf("managed:builtins:%s:permissions", strings.ToLower(role))
}

// resolvedSubjects holds everything convertK8sResourcePermissionToDTO needs to
// name a subject and attach its managed-role permission ID. A missing key means
// the subject no longer exists and its assignment is dropped; a lookup that
// failed is an error, not a missing key, so the two cannot be confused.
type resolvedSubjects struct {
	users           map[string]*user.User
	serviceAccounts map[string]*serviceaccounts.ServiceAccountProfileDTO
	teams           map[string]*team.TeamDTO
	permissionIDs   map[string]int64
}

// teamBatchSize matches the searchTeams endpoint's maximum number of uid
// filters. This is tighter than the endpoint's general list limit.
const teamBatchSize = 100

// resolveSubjects looks up the subjects of a whole ResourcePermission spec up
// front. Resolving per entry cost two queries per assignment — an identity
// lookup and a permission-ID lookup — so a folder with several hundred
// assignments issued that many serial round trips, repeated for every ancestor
// folder in the inheritance chain.
//
// requester must be the service identity the caller built, because SearchTeams
// filters on teams:read, which that identity holds with a wildcard scope.
//
// A failed batch is returned as an error rather than logged. Batching widened
// the blast radius: where a per-entry failure cost one subject its details, a
// failed batch costs every subject of that kind, and silently answering with a
// response full of unnamed assignments is worse than failing the request.
func (a *api) resolveSubjects(ctx context.Context, requester identity.Requester, orgID int64, scope string, permissions []iamv0.ResourcePermissionspecPermission) (*resolvedSubjects, error) {
	subjects := &resolvedSubjects{
		users:           make(map[string]*user.User),
		serviceAccounts: make(map[string]*serviceaccounts.ServiceAccountProfileDTO),
		teams:           make(map[string]*team.TeamDTO),
		permissionIDs:   make(map[string]int64),
	}

	userUIDs := make([]string, 0, len(permissions))
	serviceAccountUIDs := make([]string, 0, len(permissions))
	teamUIDs := make([]string, 0, len(permissions))
	roleNames := make([]string, 0, len(permissions))
	seenUser := make(map[string]struct{}, len(permissions))
	seenServiceAccount := make(map[string]struct{})
	seenTeam := make(map[string]struct{})

	for _, perm := range permissions {
		if perm.Name == "" || perm.Verb == "" {
			continue
		}

		switch perm.Kind {
		case iamv0.ResourcePermissionSpecPermissionKindUser:
			if _, ok := seenUser[perm.Name]; ok {
				continue
			}
			seenUser[perm.Name] = struct{}{}
			userUIDs = append(userUIDs, perm.Name)
		case iamv0.ResourcePermissionSpecPermissionKindServiceAccount:
			if _, ok := seenServiceAccount[perm.Name]; ok {
				continue
			}
			seenServiceAccount[perm.Name] = struct{}{}
			serviceAccountUIDs = append(serviceAccountUIDs, perm.Name)
		case iamv0.ResourcePermissionSpecPermissionKindTeam:
			if _, ok := seenTeam[perm.Name]; ok {
				continue
			}
			seenTeam[perm.Name] = struct{}{}
			teamUIDs = append(teamUIDs, perm.Name)
		case iamv0.ResourcePermissionSpecPermissionKindBasicRole:
			roleNames = append(roleNames, basicRoleManagedRoleName(perm.Name))
		}
	}

	if len(userUIDs) > 0 {
		users, err := a.service.userService.ListByIdOrUID(ctx, userUIDs, nil)
		if err != nil {
			return nil, fmt.Errorf("failed to resolve %d users for resource permissions: %w", len(userUIDs), err)
		}
		for _, u := range users {
			subjects.users[u.UID] = u
			roleNames = append(roleNames, userManagedRoleName(u.ID))
		}
	}

	if len(serviceAccountUIDs) > 0 {
		if a.service.serviceAccountRetriever == nil {
			return nil, errors.New("service account retriever is not configured")
		}
		serviceAccounts, err := a.service.serviceAccountRetriever.RetrieveServiceAccountsByUIDs(ctx, orgID, serviceAccountUIDs)
		if err != nil {
			return nil, fmt.Errorf("failed to resolve %d service accounts for resource permissions: %w", len(serviceAccountUIDs), err)
		}
		for _, serviceAccount := range serviceAccounts {
			subjects.serviceAccounts[serviceAccount.UID] = serviceAccount
			roleNames = append(roleNames, userManagedRoleName(serviceAccount.Id))
		}
	}

	for chunk := range slices.Chunk(teamUIDs, teamBatchSize) {
		res, err := a.service.teamService.SearchTeams(ctx, &team.SearchTeamsQuery{
			OrgID:        orgID,
			UIDs:         chunk,
			SignedInUser: requester,
			Limit:        len(chunk),
			// SearchTeams uses one-based page numbers. Page 1 selects the first
			// page in both the legacy and Kubernetes-backed implementations.
			Page: 1,
		})
		if err != nil {
			return nil, fmt.Errorf("failed to resolve %d teams for resource permissions: %w", len(chunk), err)
		}
		for _, teamDetails := range res.Teams {
			subjects.teams[teamDetails.UID] = teamDetails
			roleNames = append(roleNames, teamManagedRoleName(teamDetails.ID))
		}
	}

	if len(roleNames) > 0 && a.service.store != nil {
		permissionIDs, err := a.service.store.GetPermissionIDsByRoleNames(ctx, orgID, scope, roleNames)
		if err != nil {
			return nil, fmt.Errorf("failed to resolve permission IDs for %d managed roles: %w", len(roleNames), err)
		}
		subjects.permissionIDs = permissionIDs
	}

	return subjects, nil
}

func (a *api) getRoleIDFromK8sObject(roleName string, orgID int64) int64 {
	if a.service.store == nil {
		return 0
	}

	permissionID, err := a.service.store.GetPermissionIDByRoleName(context.Background(), orgID, roleName)
	if err != nil {
		a.logger.Debug("Failed to get permission ID from legacy database", "error", err, "roleName", roleName, "orgID", orgID)
		return 0
	}

	return permissionID
}

func (a *api) getAPIGroup() (string, error) {
	if a.service.options.APIGroup == "" {
		return "", fmt.Errorf("APIGroup is not configured for resource %q", a.service.options.Resource)
	}

	return a.service.options.APIGroup, nil
}

func getMapKeys(m map[string][]string) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	return keys
}

func (a *api) GetInheritedPermissions(ctx context.Context, namespace string, resourceID string, dynamicClient dynamic.Interface) (getResourcePermissionsResponse, error) {
	if a.service.options.Resource == folderv1.RESOURCE {
		return a.getFolderHierarchyPermissions(ctx, namespace, resourceID, dynamicClient, true)
	} else {
		if a.service.options.GetParentFolder == nil {
			return getResourcePermissionsResponse{}, nil
		}

		parentFolderUID, err := a.service.options.GetParentFolder(ctx, namespace, resourceID, dynamicClient)
		if err != nil {
			return nil, fmt.Errorf("failed to get parent folder: %w", err)
		}

		if parentFolderUID == "" {
			// Root-level resource, no inherited permissions
			return getResourcePermissionsResponse{}, nil
		}

		return a.getFolderHierarchyPermissions(ctx, namespace, parentFolderUID, dynamicClient, false)
	}
}

// getFolderHierarchyPermissions gets permissions from a folder and all its parents
// skipSelf: if true, skips the permissions of the folder itself (used for folders to avoid inheriting their own permissions)
func (a *api) getFolderHierarchyPermissions(ctx context.Context, namespace string, folderUID string, dynamicClient dynamic.Interface, skipSelf bool) (getResourcePermissionsResponse, error) {
	// Read inherited permissions with a service identity: the caller is authorized to read this
	// resource's permissions but may lack permissions:read on ancestor folders, which would otherwise
	// drop inherited assignments. Mirrors the subject lookup in convertK8sResourcePermissionToDTO.
	ctx = identity.WithServiceIdentityForSingleNamespaceContext(ctx, namespace)

	foldersGVR := schema.GroupVersionResource{
		Group:    folderv1.APIGroup,
		Version:  folderv1.APIVersion,
		Resource: folderv1.RESOURCE,
	}

	// GET /apis/folder.grafana.app/v1beta1/namespaces/{namespace}/folders/{folderUID}/parents
	parentsResource := dynamicClient.Resource(foldersGVR).Namespace(namespace)
	unstructuredResult, err := parentsResource.Get(ctx, folderUID, metav1.GetOptions{}, "parents")
	if err != nil {
		if k8serrors.IsNotFound(err) {
			// Folder not found or no parents
			return getResourcePermissionsResponse{}, nil
		}
		return nil, fmt.Errorf("failed to get folder parents from k8s: %w", err)
	}

	var folderInfoList folderv1.FolderInfoList
	if err := runtime.DefaultUnstructuredConverter.FromUnstructured(unstructuredResult.Object, &folderInfoList); err != nil {
		return nil, fmt.Errorf("failed to convert folder parents response: %w", err)
	}

	if len(folderInfoList.Items) == 0 {
		return getResourcePermissionsResponse{}, nil
	}

	allInheritedPermissions := make(getResourcePermissionsResponse, 0)
	resourcePermResource := dynamicClient.Resource(iamv0.ResourcePermissionInfo.GroupVersionResource()).Namespace(namespace)

	for _, parentFolder := range folderInfoList.Items {
		if skipSelf && parentFolder.Name == folderUID {
			continue
		}

		parentPermName := fmt.Sprintf("%s-folders-%s", folderv1.APIGroup, parentFolder.Name)

		unstructuredObj, err := resourcePermResource.Get(ctx, parentPermName, metav1.GetOptions{})
		if err != nil {
			if k8serrors.IsNotFound(err) {
				continue
			}
			a.logger.Warn("Failed to get parent folder permission from k8s", "error", err, "parentFolder", parentFolder.Name)
			continue
		}

		var parentResourcePerm iamv0.ResourcePermission
		if err := runtime.DefaultUnstructuredConverter.FromUnstructured(unstructuredObj.Object, &parentResourcePerm); err != nil {
			a.logger.Warn("Failed to convert parent folder permission", "error", err, "parentFolder", parentFolder.Name)
			continue
		}

		inheritedDTO, err := a.convertK8sResourcePermissionToDTO(ctx, &parentResourcePerm, namespace, true)
		if err != nil {
			a.logger.Warn("Failed to convert parent folder permissions to DTO", "error", err, "parentFolder", parentFolder.Name)
			continue
		}

		allInheritedPermissions = append(allInheritedPermissions, inheritedDTO...)
	}

	return allInheritedPermissions, nil
}

// getProvisionedPermissions retrieves provisioned permissions from the legacy SQL database
// These are permissions that are neither managed (from K8s) nor inherited
func (a *api) getProvisionedPermissions(ctx context.Context, namespace string, resourceID string) (getResourcePermissionsResponse, error) {
	namespaceInfo, err := types.ParseNamespace(namespace)
	if err != nil {
		return nil, fmt.Errorf("failed to parse namespace %q: %w", namespace, err)
	}
	orgID := namespaceInfo.OrgID

	var inheritedScopes []string
	if a.service.options.InheritedScopesSolver != nil {
		var err error
		inheritedScopes, err = a.service.options.InheritedScopesSolver(ctx, orgID, resourceID)
		if err != nil {
			return nil, fmt.Errorf("failed to get inherited scopes for provisioned permissions: %w", err)
		}
	}

	legacyPermissions, err := a.service.store.GetResourcePermissions(ctx, orgID, GetResourcePermissionsQuery{
		Actions:              a.service.actions,
		Resource:             a.service.options.Resource,
		ResourceID:           resourceID,
		ResourceAttribute:    a.service.options.ResourceAttribute,
		OnlyManaged:          false,
		ExcludeManaged:       true, // SQL-level filter: exclude "managed:" roles to get only provisioned
		InheritedScopes:      inheritedScopes,
		EnforceAccessControl: false,
		User:                 nil,
	})
	if err != nil {
		return nil, fmt.Errorf("failed to get legacy permissions: %w", err)
	}

	// Convert to DTOs
	dto := make(getResourcePermissionsResponse, 0, len(legacyPermissions))
	for _, p := range legacyPermissions {
		if permission := a.service.MapActions(p); permission != "" {
			teamAvatarUrl := ""
			if p.TeamID != 0 {
				teamAvatarUrl = dtos.GetGravatarUrlWithDefault(a.cfg, p.TeamEmail, p.Team)
			}

			dto = append(dto, resourcePermissionDTO{
				ID:               p.ID,
				RoleName:         p.RoleName,
				UserID:           p.UserID,
				UserUID:          p.UserUID,
				UserLogin:        p.UserLogin,
				UserAvatarUrl:    dtos.GetGravatarUrl(a.cfg, p.UserEmail),
				Team:             p.Team,
				TeamID:           p.TeamID,
				TeamUID:          p.TeamUID,
				TeamAvatarUrl:    teamAvatarUrl,
				BuiltInRole:      p.BuiltInRole,
				Actions:          p.Actions,
				Permission:       permission,
				IsManaged:        false,
				IsInherited:      p.IsInherited,
				IsServiceAccount: p.IsServiceAccount,
			})
		}
	}

	return dto, nil
}

// resourceNameFromRequest returns the UID stored by the resource translator when present
// (":resourceUID"), falling back to the (possibly numeric) resourceID for resources
// that don't perform UID→ID translation.
func resourceNameFromRequest(r *http.Request, resourceID string) string {
	if uid := web.Params(r)[":resourceUID"]; uid != "" {
		return uid
	}
	return resourceID
}

func (a *api) buildResourcePermissionName(r *http.Request, resourceID string) (string, error) {
	apiGroup, err := a.getAPIGroup()
	if err != nil {
		return "", err
	}

	return fmt.Sprintf("%s-%s-%s", apiGroup, a.service.options.Resource, resourceNameFromRequest(r, resourceID)), nil
}

// Write operations

func (a *api) setResourcePermissionsToK8s(c *contextmodel.ReqContext, namespace string, resourceID string, permissions []accesscontrol.SetResourcePermissionCommand) error {
	if len(permissions) == 0 {
		return nil
	}

	ctx := c.Req.Context()
	type permissionChange struct {
		kind       iamv0.ResourcePermissionSpecPermissionKind
		name       string
		permission string
	}
	changes := make([]permissionChange, 0, len(permissions))
	for _, perm := range permissions {
		kind, name, err := a.getPermissionSubject(ctx, c.GetOrgID(), perm)
		if err != nil {
			return fmt.Errorf("failed to get permission subject: %w", err)
		}
		changes = append(changes, permissionChange{
			kind:       kind,
			name:       name,
			permission: perm.Permission,
		})
	}

	dynamicClient, err := a.getDynamicClient(c)
	if err != nil {
		return err
	}

	resourcePermName, err := a.buildResourcePermissionName(c.Req, resourceID)
	if err != nil {
		return err
	}
	resourcePermResource := dynamicClient.Resource(iamv0.ResourcePermissionInfo.GroupVersionResource()).Namespace(namespace)

	apiGroup, err := a.getAPIGroup()
	if err != nil {
		return err
	}

	// The legacy endpoint applies commands incrementally, while the K8s object
	// replaces its permissions slice. Re-read on conflicts so this translation
	// preserves both the legacy contract and concurrent writers' changes.
	return retry.RetryOnConflict(retry.DefaultRetry, func() error {
		existingResourcePerm, existingResourceVersion, err := a.getExistingResourcePermission(ctx, resourcePermResource, resourcePermName)
		if err != nil {
			return err
		}

		k8sPermissions := slices.Clone(existingResourcePerm.Spec.Permissions)
		changed := false
		for _, change := range changes {
			idx := slices.IndexFunc(k8sPermissions, func(existing iamv0.ResourcePermissionspecPermission) bool {
				return existing.Kind == change.kind && existing.Name == change.name
			})
			if change.permission == "" {
				if idx >= 0 {
					// Remove every entry of the subject, not only the first: a leftover one would keep the access.
					k8sPermissions = slices.DeleteFunc(k8sPermissions, func(existing iamv0.ResourcePermissionspecPermission) bool {
						return existing.Kind == change.kind && existing.Name == change.name
					})
					changed = true
				}
				continue
			}

			updatedPermission := iamv0.ResourcePermissionspecPermission{
				Kind: change.kind,
				Name: change.name,
				Verb: cases.Lower(language.Und).String(change.permission),
			}
			if idx >= 0 {
				if k8sPermissions[idx] != updatedPermission {
					k8sPermissions[idx] = updatedPermission
					changed = true
				}
			} else {
				k8sPermissions = append(k8sPermissions, updatedPermission)
				changed = true
			}
		}

		if !changed {
			return nil
		}

		if len(k8sPermissions) == 0 {
			if existingResourceVersion == "" {
				return nil
			}
			err = resourcePermResource.Delete(ctx, resourcePermName, metav1.DeleteOptions{
				Preconditions: &metav1.Preconditions{ResourceVersion: &existingResourceVersion},
			})
			if err != nil && !k8serrors.IsNotFound(err) {
				return fmt.Errorf("failed to delete resource permission in k8s: %w", err)
			}
			return nil
		}

		resourcePerm := existingResourcePerm.DeepCopy()
		if existingResourceVersion == "" {
			resourcePerm = &iamv0.ResourcePermission{
				TypeMeta: metav1.TypeMeta{
					APIVersion: iamv0.ResourcePermissionInfo.GroupVersion().String(),
					Kind:       iamv0.ResourcePermissionInfo.TypeMeta().Kind,
				},
				ObjectMeta: metav1.ObjectMeta{Name: resourcePermName, Namespace: namespace},
				Spec: iamv0.ResourcePermissionSpec{
					Resource: iamv0.ResourcePermissionspecResource{
						ApiGroup: apiGroup,
						Resource: a.service.options.Resource,
						Name:     resourceNameFromRequest(c.Req, resourceID),
					},
				},
			}
		}
		resourcePerm.Spec.Permissions = k8sPermissions

		err = a.createOrUpdateResourcePermission(ctx, resourcePermResource, resourcePerm, existingResourceVersion != "")
		if k8serrors.IsAlreadyExists(err) {
			return k8serrors.NewConflict(iamv0.ResourcePermissionInfo.GroupResource(), resourcePermName, err)
		}
		return err
	})
}

func (a *api) setUserPermissionToK8s(c *contextmodel.ReqContext, namespace string, resourceID string, userID int64, permission string) error {
	ctx := c.Req.Context()
	kind, name, err := a.getPermissionSubject(ctx, c.GetOrgID(), accesscontrol.SetResourcePermissionCommand{UserID: userID})
	if err != nil {
		return fmt.Errorf("failed to get user permission subject: %w", err)
	}

	return a.setSinglePermissionToK8s(c, namespace, resourceID, string(kind), name, permission)
}

func (a *api) setTeamPermissionToK8s(c *contextmodel.ReqContext, namespace string, resourceID string, teamID int64, permission string) error {
	ctx := c.Req.Context()
	teamDetails, err := a.service.teamService.GetTeamByID(ctx, &team.GetTeamByIDQuery{OrgID: c.GetOrgID(), ID: teamID})
	if err != nil {
		return fmt.Errorf("failed to get team details: %w", err)
	}

	return a.setSinglePermissionToK8s(c, namespace, resourceID, string(iamv0.ResourcePermissionSpecPermissionKindTeam), teamDetails.UID, permission)
}

func (a *api) setBuiltInRolePermissionToK8s(c *contextmodel.ReqContext, namespace string, resourceID string, builtInRole string, permission string) error {
	return a.setSinglePermissionToK8s(c, namespace, resourceID, string(iamv0.ResourcePermissionSpecPermissionKindBasicRole), builtInRole, permission)
}

func (a *api) setSinglePermissionToK8s(c *contextmodel.ReqContext, namespace string, resourceID string, kind string, name string, permission string) error {
	ctx := c.Req.Context()
	dynamicClient, err := a.getDynamicClient(c)
	if err != nil {
		return err
	}

	resourcePermName, err := a.buildResourcePermissionName(c.Req, resourceID)
	if err != nil {
		return err
	}
	resourcePermResource := dynamicClient.Resource(iamv0.ResourcePermissionInfo.GroupVersionResource()).Namespace(namespace)

	existingResourcePerm, existingResourceVersion, err := a.getExistingResourcePermission(ctx, resourcePermResource, resourcePermName)
	if err != nil {
		return err
	}

	newPermissions := make([]iamv0.ResourcePermissionspecPermission, 0)
	for _, perm := range existingResourcePerm.Spec.Permissions {
		if string(perm.Kind) == kind && perm.Name == name {
			continue
		}
		newPermissions = append(newPermissions, perm)
	}

	if permission != "" {
		newPermissions = append(newPermissions, iamv0.ResourcePermissionspecPermission{
			Kind: iamv0.ResourcePermissionSpecPermissionKind(kind),
			Name: name,
			Verb: cases.Lower(language.Und).String(permission),
		})
	}

	if len(newPermissions) == 0 {
		if existingResourceVersion != "" {
			err = resourcePermResource.Delete(ctx, resourcePermName, metav1.DeleteOptions{})
			if err != nil && !k8serrors.IsNotFound(err) {
				return fmt.Errorf("failed to delete resource permission in k8s: %w", err)
			}
		}
		return nil
	}

	apiGroup, err := a.getAPIGroup()
	if err != nil {
		return err
	}

	resourcePerm := &iamv0.ResourcePermission{
		TypeMeta: metav1.TypeMeta{
			APIVersion: iamv0.ResourcePermissionInfo.GroupVersion().String(),
			Kind:       iamv0.ResourcePermissionInfo.TypeMeta().Kind,
		},
		ObjectMeta: metav1.ObjectMeta{
			Name:            resourcePermName,
			Namespace:       namespace,
			ResourceVersion: existingResourceVersion,
		},
		Spec: iamv0.ResourcePermissionSpec{
			Resource: iamv0.ResourcePermissionspecResource{
				ApiGroup: apiGroup,
				Resource: a.service.options.Resource,
				Name:     resourceNameFromRequest(c.Req, resourceID),
			},
			Permissions: newPermissions,
		},
	}

	return a.createOrUpdateResourcePermission(ctx, resourcePermResource, resourcePerm, existingResourceVersion != "")
}

func (a *api) getPermissionKind(perm accesscontrol.SetResourcePermissionCommand) string {
	if perm.UserID != 0 {
		return string(iamv0.ResourcePermissionSpecPermissionKindUser)
	}
	if perm.TeamID != 0 {
		return string(iamv0.ResourcePermissionSpecPermissionKindTeam)
	}
	if perm.BuiltinRole != "" {
		return string(iamv0.ResourcePermissionSpecPermissionKindBasicRole)
	}
	return ""
}

func (a *api) getExistingResourcePermission(ctx context.Context, resourcePermResource dynamic.ResourceInterface, resourcePermName string) (*iamv0.ResourcePermission, string, error) {
	unstructuredObj, err := resourcePermResource.Get(ctx, resourcePermName, metav1.GetOptions{})
	if err != nil {
		if k8serrors.IsNotFound(err) {
			return &iamv0.ResourcePermission{}, "", nil
		}
		return nil, "", fmt.Errorf("failed to get existing resource permission: %w", err)
	}

	var resourcePerm iamv0.ResourcePermission
	if err := runtime.DefaultUnstructuredConverter.FromUnstructured(unstructuredObj.Object, &resourcePerm); err != nil {
		return nil, "", fmt.Errorf("failed to convert existing resource permission: %w", err)
	}

	return &resourcePerm, unstructuredObj.GetResourceVersion(), nil
}

func (a *api) createOrUpdateResourcePermission(ctx context.Context, resourcePermResource dynamic.ResourceInterface, resourcePerm *iamv0.ResourcePermission, isUpdate bool) error {
	unstructuredObj, err := runtime.DefaultUnstructuredConverter.ToUnstructured(resourcePerm)
	if err != nil {
		return fmt.Errorf("failed to convert resource permission to unstructured: %w", err)
	}
	unstructuredPerm := &unstructured.Unstructured{Object: unstructuredObj}

	if isUpdate {
		_, err = resourcePermResource.Update(ctx, unstructuredPerm, metav1.UpdateOptions{})
		if err != nil {
			return fmt.Errorf("failed to update resource permission in k8s: %w", err)
		}
	} else {
		_, err = resourcePermResource.Create(ctx, unstructuredPerm, metav1.CreateOptions{})
		if err != nil {
			return fmt.Errorf("failed to create resource permission in k8s: %w", err)
		}
	}

	return nil
}

func (a *api) getPermissionSubject(ctx context.Context, orgID int64, perm accesscontrol.SetResourcePermissionCommand) (iamv0.ResourcePermissionSpecPermissionKind, string, error) {
	kind := iamv0.ResourcePermissionSpecPermissionKind(a.getPermissionKind(perm))
	if perm.UserID != 0 {
		userDetails, err := a.service.userService.GetSignedInUser(ctx, &user.GetSignedInUserQuery{
			OrgID:          orgID,
			UserID:         perm.UserID,
			SkipTeamLookup: true,
		})
		if err != nil {
			return "", "", fmt.Errorf("failed to get user details for user ID %d: %w", perm.UserID, err)
		}
		if userDetails.IsServiceAccount {
			kind = iamv0.ResourcePermissionSpecPermissionKindServiceAccount
		}
		return kind, userDetails.UserUID, nil
	}
	if perm.TeamID != 0 {
		teamDetails, err := a.service.teamService.GetTeamByID(ctx, &team.GetTeamByIDQuery{
			OrgID: orgID,
			ID:    perm.TeamID,
		})
		if err != nil {
			return "", "", fmt.Errorf("failed to get team details for team ID %d: %w", perm.TeamID, err)
		}
		return kind, teamDetails.UID, nil
	}
	if perm.BuiltinRole != "" {
		return kind, perm.BuiltinRole, nil
	}
	return "", "", fmt.Errorf("no valid permission subject found")
}

// Teams-specific redirect functions reading and writing Team.Spec.Members.

func (a *api) getTeamPermissionsFromMembers(c *contextmodel.ReqContext, namespace string, resourceID string) (getResourcePermissionsResponse, error) {
	dynamicClient, err := a.getDynamicClient(c)
	if err != nil {
		return nil, err
	}
	return a.listTeamMemberPermissions(c, dynamicClient, namespace, resourceID)
}

func (a *api) listTeamMemberPermissions(c *contextmodel.ReqContext, dynamicClient dynamic.Interface, namespace string, resourceID string) (getResourcePermissionsResponse, error) {
	ctx := c.Req.Context()

	teamID, err := strconv.ParseInt(resourceID, 10, 64)
	if err != nil {
		return nil, fmt.Errorf("invalid team resource ID: %w", err)
	}

	teamDetails, err := a.service.teamService.GetTeamByID(ctx, &team.GetTeamByIDQuery{
		OrgID: c.GetOrgID(),
		ID:    teamID,
	})
	if err != nil {
		return nil, fmt.Errorf("failed to get team details: %w", err)
	}

	teamResource := dynamicClient.Resource(iamv0.TeamResourceInfo.GroupVersionResource()).Namespace(namespace)
	teamObj, err := teamResource.Get(ctx, teamDetails.UID, metav1.GetOptions{})
	if err != nil {
		return nil, fmt.Errorf("failed to get team from k8s: %w", err)
	}

	var t iamv0.Team
	if err := runtime.DefaultUnstructuredConverter.FromUnstructured(teamObj.Object, &t); err != nil {
		return nil, fmt.Errorf("failed to decode team: %w", err)
	}

	dto := make(getResourcePermissionsResponse, 0, len(t.Spec.Members))
	for _, member := range t.Spec.Members {
		if member.Kind != subjectKindUser {
			continue
		}

		permission, err := teamMemberPermissionToString(member.Permission)
		if err != nil {
			a.logger.Warn("Skipping team member with unknown permission", "error", err, "resource", a.service.options.Resource)
			continue
		}
		// Capitalize for legacy clients and PermissionsToActions, which still
		// key on "Admin"/"Member" rather than the lowercase schema form.
		legacyLabel := cases.Title(language.Und).String(permission)
		actions, exists := a.service.options.PermissionsToActions[legacyLabel]
		if !exists {
			a.logger.Warn("Permission not found in PermissionsToActions map", "permission", legacyLabel, "resource", a.service.options.Resource)
			actions = []string{}
		}

		permDTO := resourcePermissionDTO{
			Permission: legacyLabel,
			Actions:    actions,
			IsManaged:  true,
		}

		userDetails, err := a.service.userService.GetByUID(ctx, &user.GetUserByUIDQuery{UID: member.Name})
		if err != nil {
			return nil, fmt.Errorf("failed to get user details for UID %s: %w", member.Name, err)
		}

		permDTO.UserID = userDetails.ID
		permDTO.UserUID = userDetails.UID
		permDTO.UserLogin = userDetails.Login
		permDTO.UserAvatarUrl = dtos.GetGravatarUrl(a.cfg, userDetails.Email)
		permDTO.IsServiceAccount = userDetails.IsServiceAccount
		permDTO.RoleName = fmt.Sprintf("managed:users:%d:permissions", userDetails.ID)
		permDTO.ID = a.getRoleIDFromK8sObject(permDTO.RoleName, c.GetOrgID())

		dto = append(dto, permDTO)
	}

	return dto, nil
}

// setTeamMember reconciles a single team membership in Team.Spec.Members via the
// K8s API. It's a thin wrapper over setTeamMembers so the single-member path and the
// batch path share one read-modify-write implementation. The bool reports whether an
// existing member was removed.
func (s *Service) setTeamMember(ctx context.Context, dynamicClient dynamic.Interface, orgID int64, namespace string, resourceID string, userID int64, permission string, external bool) (bool, error) {
	return s.setTeamMembers(ctx, dynamicClient, orgID, namespace, resourceID, []accesscontrol.SetResourcePermissionCommand{
		{UserID: userID, Permission: permission},
	}, external)
}

// setTeamMembers reconciles a batch of user membership changes in Team.Spec.Members
// via the K8s API in a single read-modify-write, so the whole batch commits or fails
// atomically. It's a service method (not an api method) because every caller now
// reaches it through the service rather than the handler, and the deps it needs
// (team/user services) live there. Only user commands are applied; non-user commands are
// ignored. External members are owned by team-sync, so external marks the caller as
// team-sync: every other caller aborts the batch with ErrExternalTeamMember, without
// persisting a partial update, as soon as a command targets one. The bool reports
// whether any existing member was removed.
func (s *Service) setTeamMembers(ctx context.Context, dynamicClient dynamic.Interface, orgID int64, namespace string, resourceID string, commands []accesscontrol.SetResourcePermissionCommand, external bool) (bool, error) {
	teamID, err := strconv.ParseInt(resourceID, 10, 64)
	if err != nil {
		return false, fmt.Errorf("invalid team resource ID: %w", err)
	}

	teamDetails, err := s.teamService.GetTeamByID(ctx, &team.GetTeamByIDQuery{
		OrgID: orgID,
		ID:    teamID,
	})
	if err != nil {
		return false, fmt.Errorf("failed to get team details: %w", err)
	}

	// Resolve each user command to its target member state once; neither the UID
	// nor the permission changes across read-modify-write retries.
	type memberChange struct {
		uid        string
		permission iamv0.TeamTeamPermission
		remove     bool
	}
	userUIDs, err := s.getUserUIDs(ctx, commands)
	if err != nil {
		return false, fmt.Errorf("failed to get user details: %w", err)
	}

	changes := make([]memberChange, 0, len(commands))
	for _, cmd := range commands {
		if cmd.UserID == 0 {
			continue
		}
		mc := memberChange{uid: userUIDs[cmd.UserID], remove: cmd.Permission == ""}
		if !mc.remove {
			mp, err := stringToTeamMemberPermission(cmd.Permission)
			if err != nil {
				return false, err
			}
			mc.permission = mp
		}
		changes = append(changes, mc)
	}

	if len(changes) == 0 {
		return false, nil
	}

	hasAdds := slices.ContainsFunc(changes, func(mc memberChange) bool { return !mc.remove })

	teamResource := dynamicClient.Resource(iamv0.TeamResourceInfo.GroupVersionResource()).Namespace(namespace)

	var removedAny bool
	// Read-modify-write: spec.members is a slice on the Team object so a
	// concurrent writer can lose updates if we don't refetch on conflict.
	err = retry.RetryOnConflict(retry.DefaultRetry, func() error {
		removedAny = false
		teamObj, err := teamResource.Get(ctx, teamDetails.UID, metav1.GetOptions{})
		if err != nil {
			// Removing members from a team that no longer exists is a no-op.
			if k8serrors.IsNotFound(err) && !hasAdds {
				return nil
			}
			return fmt.Errorf("failed to get team: %w", err)
		}

		var t iamv0.Team
		if err := runtime.DefaultUnstructuredConverter.FromUnstructured(teamObj.Object, &t); err != nil {
			return fmt.Errorf("failed to decode team: %w", err)
		}

		changed := false
		for _, mc := range changes {
			idx := slices.IndexFunc(t.Spec.Members, func(m iamv0.TeamTeamMember) bool {
				return m.Kind == subjectKindUser && m.Name == mc.uid
			})

			// External members are owned by team-sync, so only team-sync itself may
			// mutate them. Abort the whole batch (before any Update) rather than
			// partially applying it.
			if idx >= 0 && t.Spec.Members[idx].External && !external {
				return ErrExternalTeamMember.Errorf("user %q is externally-synced", mc.uid)
			}

			switch {
			case mc.remove && idx < 0:
				// Nothing to remove.
			case mc.remove:
				t.Spec.Members = slices.Delete(t.Spec.Members, idx, idx+1)
				removedAny = true
				changed = true
			case idx >= 0:
				// External is immutable on update (see the Team admission validation),
				// so an existing member keeps whichever flag it was created with.
				if t.Spec.Members[idx].Permission != mc.permission {
					t.Spec.Members[idx].Permission = mc.permission
					changed = true
				}
			default:
				t.Spec.Members = append(t.Spec.Members, iamv0.TeamTeamMember{
					Kind:       subjectKindUser,
					Name:       mc.uid,
					Permission: mc.permission,
					External:   external,
				})
				changed = true
			}
		}

		if !changed {
			return nil
		}

		updatedObj, err := runtime.DefaultUnstructuredConverter.ToUnstructured(&t)
		if err != nil {
			return fmt.Errorf("failed to encode team: %w", err)
		}

		if _, err := teamResource.Update(ctx, &unstructured.Unstructured{Object: updatedObj}, metav1.UpdateOptions{}); err != nil {
			return fmt.Errorf("failed to update team members: %w", err)
		}
		return nil
	})
	return removedAny, err
}

// teamMemberPermissionToString returns the lowercase schema value ("admin",
// "member") that matches teammember.cue.
func teamMemberPermissionToString(p iamv0.TeamTeamPermission) (string, error) {
	switch p {
	case iamv0.TeamTeamPermissionAdmin:
		return "admin", nil
	case iamv0.TeamTeamPermissionMember:
		return "member", nil
	default:
		return "", fmt.Errorf("unhandled TeamTeamPermission %q", p)
	}
}

func stringToTeamMemberPermission(s string) (iamv0.TeamTeamPermission, error) {
	switch strings.ToLower(s) {
	case "admin":
		return iamv0.TeamTeamPermissionAdmin, nil
	case "member":
		return iamv0.TeamTeamPermissionMember, nil
	default:
		return "", fmt.Errorf("unsupported team permission %q", s)
	}
}
