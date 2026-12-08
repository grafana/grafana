package iam

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/prometheus/client_golang/prometheus"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apiserver/pkg/admission"
	"k8s.io/apiserver/pkg/authorization/authorizer"
	"k8s.io/apiserver/pkg/registry/generic"
	"k8s.io/apiserver/pkg/registry/generic/registry"
	"k8s.io/apiserver/pkg/registry/rest"
	genericapiserver "k8s.io/apiserver/pkg/server"
	clientrest "k8s.io/client-go/rest"
	common "k8s.io/kube-openapi/pkg/common"
	"k8s.io/kube-openapi/pkg/spec3"
	"k8s.io/kube-openapi/pkg/validation/spec"

	"github.com/grafana/authlib/authn"
	authzlib "github.com/grafana/authlib/authz"
	"github.com/grafana/authlib/types"

	dashboardv1 "github.com/grafana/grafana/apps/dashboard/pkg/apis/dashboard/v1"
	iamv0 "github.com/grafana/grafana/apps/iam/pkg/apis/iam/v0alpha1"
	"github.com/grafana/grafana/pkg/apimachinery/utils"
	legacyiamv0 "github.com/grafana/grafana/pkg/apis/iam/v0alpha1"
	"github.com/grafana/grafana/pkg/apiserver/readonly"
	grafanaregistry "github.com/grafana/grafana/pkg/apiserver/registry/generic"
	grafanarest "github.com/grafana/grafana/pkg/apiserver/rest"
	"github.com/grafana/grafana/pkg/clientauth"
	"github.com/grafana/grafana/pkg/configprovider"
	"github.com/grafana/grafana/pkg/infra/db"
	"github.com/grafana/grafana/pkg/infra/log"
	"github.com/grafana/grafana/pkg/infra/remotecache"
	"github.com/grafana/grafana/pkg/infra/tracing"
	"github.com/grafana/grafana/pkg/registry/apis/iam/authinfo"
	iamauthorizer "github.com/grafana/grafana/pkg/registry/apis/iam/authorizer"
	"github.com/grafana/grafana/pkg/registry/apis/iam/display"
	"github.com/grafana/grafana/pkg/registry/apis/iam/externalgroupmapping"
	"github.com/grafana/grafana/pkg/registry/apis/iam/legacy"
	"github.com/grafana/grafana/pkg/registry/apis/iam/resourcepermission"
	"github.com/grafana/grafana/pkg/registry/apis/iam/serviceaccount"
	"github.com/grafana/grafana/pkg/registry/apis/iam/serviceaccounttoken"
	"github.com/grafana/grafana/pkg/registry/apis/iam/sso"
	"github.com/grafana/grafana/pkg/registry/apis/iam/team"
	"github.com/grafana/grafana/pkg/registry/apis/iam/teambinding"
	teamlbacapi "github.com/grafana/grafana/pkg/registry/apis/iam/teamlbac"
	"github.com/grafana/grafana/pkg/registry/apis/iam/user"
	"github.com/grafana/grafana/pkg/registry/apis/iam/userpermissions"
	"github.com/grafana/grafana/pkg/registry/fieldselectors"
	"github.com/grafana/grafana/pkg/services/accesscontrol"
	"github.com/grafana/grafana/pkg/services/apiserver"
	gfauthorizer "github.com/grafana/grafana/pkg/services/apiserver/auth/authorizer"
	"github.com/grafana/grafana/pkg/services/apiserver/auth/authorizer/storewrapper"
	"github.com/grafana/grafana/pkg/services/apiserver/builder"
	"github.com/grafana/grafana/pkg/services/apiserver/versionpolicy"
	"github.com/grafana/grafana/pkg/services/authz/zanzana"
	"github.com/grafana/grafana/pkg/services/dashboards/dashboardpreferences"
	"github.com/grafana/grafana/pkg/services/login"
	"github.com/grafana/grafana/pkg/services/login/authinfoimpl"
	"github.com/grafana/grafana/pkg/services/org"
	"github.com/grafana/grafana/pkg/services/org/orgimpl"
	settingsvc "github.com/grafana/grafana/pkg/services/setting"
	"github.com/grafana/grafana/pkg/services/ssosettings"
	"github.com/grafana/grafana/pkg/services/ssosettings/ssosettingsimpl"
	teamservice "github.com/grafana/grafana/pkg/services/team"
	legacyuser "github.com/grafana/grafana/pkg/services/user"
	"github.com/grafana/grafana/pkg/setting"
	"github.com/grafana/grafana/pkg/storage/legacysql"
	"github.com/grafana/grafana/pkg/storage/legacysql/dualwrite"
	"github.com/grafana/grafana/pkg/storage/legacysql/legacywatch"
	"github.com/grafana/grafana/pkg/storage/unified/apistore"
	"github.com/grafana/grafana/pkg/storage/unified/resource"
	"github.com/grafana/grafana/pkg/storage/unified/resourcepb"
)

const MaxConcurrentZanzanaWrites = 20

func RegisterAPIService(
	cfg *setting.Cfg,
	features Features,
	cfgProvider configprovider.ConfigProvider,
	apiregistration builder.APIRegistrar,
	ssoService ssosettings.Service,
	sql db.DB,
	ac accesscontrol.AccessControl,
	accessClient types.AccessClient,
	userPermissionsClient types.UserPermissionsClient,
	zClient zanzana.Client,
	reg prometheus.Registerer,
	roleApiInstaller RoleApiInstaller,
	globalRoleApiInstaller GlobalRoleApiInstaller,
	teamLBACApiInstaller TeamLBACApiInstaller,
	tracing *tracing.TracingService,
	roleBindingsApiInstaller RoleBindingApiInstaller,
	teamGroupsHandlerProvider externalgroupmapping.TeamGroupsHandlerProvider,
	externalGroupMappingSearchHandler externalgroupmapping.SearchHandler,
	externalGroupReconciler legacy.ExternalGroupReconciler,
	dual dualwrite.Service,
	unified resource.ResourceClient,
	orgService org.Service,
	userService legacyuser.Service,
	teamService teamservice.Service,
	restConfig apiserver.RestConfigProvider,
	mappers *resourcepermission.MappersRegistry,
	legacyAuthInfoStore *authinfoimpl.Store,
	authInfoStore login.Store,
	remoteCache remotecache.CacheStorage,
	legacyWatch *legacywatch.Publisher,
) (*IdentityAccessManagementAPIBuilder, error) {
	dbProvider := legacysql.NewDatabaseProvider(sql)
	store := legacy.WithWatchNotifications(legacy.NewLegacySQLStores(dbProvider), legacyWatch)
	legacyAccessClient := newLegacyAccessClient(ac, store)
	authorizer := newIAMAuthorizer(
		accessClient,
		legacyAccessClient,
		roleApiInstaller,
		globalRoleApiInstaller,
		teamLBACApiInstaller,
		roleBindingsApiInstaller,
	)
	registerMetrics(reg)

	rpStorage := resourcepermission.ProvideStorageBackend(dbProvider, mappers)

	// When resourcepermissions are in Mode5 (unistore only), search must error; pass nil backend so the handler returns that error.
	resourcePermsSearchBackend := resource.StorageBackend(rpStorage)
	if cfg != nil {
		if resCfg, ok := cfg.UnifiedStorage[iamv0.ResourcePermissionInfo.GroupResource().String()]; ok && resCfg.DualWriterMode == grafanarest.Mode5 {
			resourcePermsSearchBackend = nil
		}
	}

	resourceParentProvider := iamauthorizer.NewApiParentProvider(
		iamauthorizer.NewLocalConfigProvider(restConfig.GetRestConfig),
		iamauthorizer.Versions,
	)

	var resourcePermsSearchAuthorizer *iamauthorizer.ResourcePermissionsAuthorizer
	if resourcePermsSearchBackend != nil {
		resourcePermsSearchAuthorizer = iamauthorizer.NewResourcePermissionsAuthorizer(accessClient, resourceParentProvider)
	}

	// Mode lever for the SSO settings migration: any configured storage mode
	// above 0 builds the MT-Settings client so the SSOSetting kind can ride the
	// dual-writer; the storage mode then routes reads and writes between stores.
	var ssoSettingsClient settingsvc.Service
	if cfg != nil {
		if resCfg, ok := cfg.UnifiedStorage[legacyiamv0.SSOSettingResourceInfo.GroupResource().String()]; ok && resCfg.DualWriterMode > grafanarest.Mode0 {
			c, err := sso.NewSettingsClient(cfg)
			if err != nil {
				log.New("iam.apis").Error("failed to build MT-Settings client for SSOSetting store", "error", err)
			}
			ssoSettingsClient = c
		}
	}

	builder := &IdentityAccessManagementAPIBuilder{
		store:                             store,
		userLegacyStore:                   user.NewLegacyStore(store, accessClient, tracing),
		saLegacyStore:                     serviceaccount.NewLegacyStore(store, accessClient, tracing),
		legacyTeamStore:                   team.NewLegacyStore(store, accessClient, tracing, externalGroupReconciler),
		externalGroupReconciler:           externalGroupReconciler,
		teamBindingLegacyStore:            teambinding.NewLegacyBindingStore(store, tracing),
		authInfoLegacyStore:               authinfo.NewLegacyStore(store, legacyAuthInfoStore, tracing, remoteCache),
		ssoLegacyStore:                    sso.NewLegacyStore(ssoService, tracing),
		ssoSettingsClient:                 ssoSettingsClient,
		roleApiInstaller:                  roleApiInstaller,
		globalRoleApiInstaller:            globalRoleApiInstaller,
		teamLBACApiInstaller:              teamLBACApiInstaller,
		resourcePermissionsStorage:        rpStorage,
		mappers:                           mappers,
		roleBindingsApiInstaller:          roleBindingsApiInstaller,
		teamGroupsHandlerProvider:         teamGroupsHandlerProvider,
		externalGroupMappingSearchHandler: externalGroupMappingSearchHandler,
		sso:                               ssoService,
		resourceParentProvider:            resourceParentProvider,
		authorizer:                        authorizer,
		legacyAccessClient:                legacyAccessClient,
		accessClient:                      accessClient,
		ac:                                ac,
		zClient:                           zClient,
		zTickets:                          make(chan bool, MaxConcurrentZanzanaWrites),
		reg:                               reg,
		logger:                            log.New("iam.apis"),
		dual:                              dual,
		unified:                           unified,
		userSearchClient: dualwrite.NewSelector[user.SearchBackend](dual, iamv0.UserResourceInfo.GroupResource(),
			user.NewUserLegacySearchClient(orgService, tracing, cfg, nil), user.NewUnifiedSearchClient(unified, cfg, nil)),
		teamSearchClient: dualwrite.NewSelector[team.SearchBackend](dual, iamv0.TeamResourceInfo.GroupResource(),
			team.NewLegacyTeamSearchClient(legacyTeamSearchService(teamService), tracing), team.NewUnifiedSearchClient(unified)),
		resourcePermissionsSearchHandler: newResourcePermissionsSearchHandler(resourcePermsSearchBackend, resourcePermsSearchAuthorizer),
		tracing:                          tracing,
		cfgProvider:                      cfgProvider,
		apiConfig: Config{
			SingleOrganization: cfg.RBAC.SingleOrganization,
		},
		display: display.NewDisplayHandler(
			display.NewLegacyDisplayProvider(store),   // Do legacy first
			display.NewSearchDisplayProvider(unified), // then use search index
		),
		ssoLoginConfig:  sso.NewLoginConfigHandler(cfgProvider, ssoService),
		userPermissions: userpermissions.NewHandler(userPermissionsClient, cfg.IDUseExternalGroupsForGroupsClaim),
		features:        features,
		userPreferences: dashboardpreferences.ProvideUserCleaner(restConfig),
	}
	builder.userSearchHandler = user.NewSearchHandler(tracing, builder.userSearchClient, accessClient, authInfoStore)
	builder.teamSearchHandler = team.NewSearchHandler(tracing, builder.teamSearchClient, accessClient)

	apiregistration.RegisterAPI(builder)

	return builder, nil
}

// NewAPIService builds the standalone IAM apiserver.
func NewAPIService(
	accessClient types.AccessClient,
	userPermissionsClient types.UserPermissionsClient,
	dbProvider legacysql.LegacyDatabaseProvider,
	roleBindingsApiInstaller RoleBindingApiInstaller,
	roleApiInstaller RoleApiInstaller,
	globalRoleApiInstaller GlobalRoleApiInstaller,
	teamLBACApiInstaller TeamLBACApiInstaller,
	zClient zanzana.Client,
	reg prometheus.Registerer,
	tokenExchanger authn.TokenExchanger,
	authorizerDialConfigs map[schema.GroupResource]iamauthorizer.DialConfig,
	tracingService tracing.Tracer,
	mappers *resourcepermission.MappersRegistry,
	settingService settingsvc.Service,
	features Features,
) *IdentityAccessManagementAPIBuilder {
	store := legacy.NewLegacySQLStores(dbProvider)
	resourcePermissionsStorage := resourcepermission.ProvideStorageBackend(dbProvider, mappers)
	registerMetrics(reg)

	globalRoleAuthorizer := globalRoleApiInstaller.GetAuthorizer()
	roleAuthorizer := roleApiInstaller.GetAuthorizer()
	roleBindingsAuthorizer := roleBindingsApiInstaller.GetAuthorizer()
	serviceAccountAuthorizer := newServiceAccountAuthorizer(accessClient)
	teamLBACAuthorizer := newTeamLBACRuleAuthorizer(teamLBACApiInstaller.GetAuthorizer())
	teamLBACUsageAuthorizer := teamLBACApiInstaller.GetTeamLBACUsageAuthorizer()
	resourceAuthorizer := gfauthorizer.NewResourceAuthorizer(accessClient)
	userAuthorizer := newUserAuthorizer(accessClient)
	searchUsersAuthorizer := newSearchUsersAuthorizer(accessClient)
	whoamiAuthorizer := newWhoamiAuthorizer()

	resourceParentProvider := iamauthorizer.NewApiParentProvider(
		iamauthorizer.NewRemoteConfigProvider(authorizerDialConfigs, tokenExchanger),
		iamauthorizer.Versions,
	)

	var ssoCfgProvider configprovider.ConfigProvider
	if features.SSOSettingsAPI && settingService != nil {
		ssoCfgProvider = sso.NewTenantConfigProvider(settingService)
	}
	ssoReadService := ssosettingsimpl.ProvideReadOnlyDBService(dbProvider, ssoCfgProvider)

	builder := &IdentityAccessManagementAPIBuilder{
		standalone:              true,
		store:                   store,
		userLegacyStore:         user.NewLegacyStore(store, accessClient, tracingService),
		saLegacyStore:           serviceaccount.NewLegacyStore(store, accessClient, tracingService),
		legacyTeamStore:         team.NewLegacyStore(store, accessClient, tracingService, nil),
		externalGroupReconciler: legacy.NoopExternalGroupReconciler{},
		teamBindingLegacyStore:  teambinding.NewLegacyBindingStore(store, tracingService),
		display: display.NewDisplayHandler(
			display.NewLegacyDisplayProvider(store),
			// TODO: include the search client here
		),
		// Standalone AuthInfo already carries the selected groups claim from its signed token.
		userPermissions:                  userpermissions.NewHandler(userPermissionsClient, false),
		tracing:                          tracingService,
		resourcePermissionsStorage:       resourcePermissionsStorage,
		resourcePermissionsSearchHandler: newResourcePermissionsSearchHandler(resourcePermissionsStorage, iamauthorizer.NewResourcePermissionsAuthorizer(accessClient, resourceParentProvider)),
		mappers:                          mappers,
		roleBindingsApiInstaller:         roleBindingsApiInstaller,
		logger:                           log.New("iam.apis"),
		accessClient:                     accessClient,
		resourceParentProvider:           resourceParentProvider,
		zClient:                          zClient,
		zTickets:                         make(chan bool, MaxConcurrentZanzanaWrites),
		reg:                              reg,
		roleApiInstaller:                 roleApiInstaller,
		globalRoleApiInstaller:           globalRoleApiInstaller,
		apiConfig:                        Config{SingleOrganization: true},
		teamLBACApiInstaller:             teamLBACApiInstaller,
		settingService:                   settingService,
		features:                         features,
		userPreferences:                  newRemoteUserPreferencesCleaner(authorizerDialConfigs, tokenExchanger),
		// Serve the SSOSetting kind read-only in standalone, gated by kubernetesSsoSettingsApi.
		ssoLegacyStore: sso.NewLegacyStore(ssoReadService, tracingService),
		authorizer: authorizer.AuthorizerFunc(
			func(ctx context.Context, a authorizer.Attributes) (authorizer.Decision, string, error) {
				user, ok := types.AuthInfoFrom(ctx)
				if !ok {
					return authorizer.DecisionDeny, "no identity found", apierrors.NewUnauthorized("no identity found in context")
				}

				if a.GetResource() == "whoami" {
					return whoamiAuthorizer.Authorize(ctx, a)
				}

				if a.GetResource() == "display" {
					if user.GetIdentityType() == types.TypeAnonymous {
						return authorizer.DecisionDeny, "anonymous identities cannot resolve display names", nil
					}
					switch a.GetVerb() {
					case "get", "list":
						return authorizer.DecisionAllow, "", nil
					default:
						return authorizer.DecisionDeny, "display is read-only", nil
					}
				}

				if a.GetResource() == "globalroles" {
					if user.GetIdentityType() != types.TypeAccessPolicy {
						return authorizer.DecisionDeny, "only access policy identities have access for now", nil
					}
					return globalRoleAuthorizer.Authorize(ctx, a)
				}

				// For now only authorize resourcepermissions resource
				if a.GetResource() == "resourcepermissions" {
					// Authorization is handled by the backend wrapper
					return authorizer.DecisionAllow, "", nil
				}

				if a.GetResource() == "teamlbacrules" {
					return teamLBACAuthorizer.Authorize(ctx, a)
				}
				if a.GetResource() == "teamlbacusage" {
					return teamLBACUsageAuthorizer.Authorize(ctx, a)
				}

				if a.GetResource() == iamv0.AuthInfoResourceInfo.GetName() {
					return authorizeStandaloneAuthInfo(ctx, a)
				}

				if a.GetResource() == "roles" {
					if user.GetIdentityType() != types.TypeAccessPolicy {
						return authorizer.DecisionDeny, "only access policy identities have access for now", nil
					}
					return roleAuthorizer.Authorize(ctx, a)
				}

				if a.GetResource() == "rolebindings" {
					if user.GetIdentityType() != types.TypeAccessPolicy {
						return authorizer.DecisionDeny, "only access policy identities have access for now", nil
					}
					return roleBindingsAuthorizer.Authorize(ctx, a)
				}

				if a.GetResource() == "teambindings" {
					if user.GetIdentityType() != types.TypeAccessPolicy {
						return authorizer.DecisionDeny, "only access policy identities have access for now", nil
					}
					return authorizer.DecisionAllow, "", nil
				}

				if a.GetResource() == iamv0.TeamResourceInfo.GetName() {
					if user.GetIdentityType() != types.TypeAccessPolicy {
						return authorizer.DecisionDeny, "only access policy identities have access for now", nil
					}
					return resourceAuthorizer.Authorize(ctx, a)
				}

				if a.GetResource() == "users" {
					return userAuthorizer.Authorize(ctx, a)
				}

				if a.GetResource() == "searchUsers" {
					return searchUsersAuthorizer.Authorize(ctx, a)
				}

				if a.GetResource() == iamv0.ServiceAccountResourceInfo.GetName() {
					if user.GetIdentityType() != types.TypeAccessPolicy {
						return authorizer.DecisionDeny, "only access policy identities have access for now", nil
					}
					return serviceAccountAuthorizer.Authorize(ctx, a)
				}

				if a.GetResource() == legacyiamv0.SSOSettingResourceInfo.GetName() {
					// The LoginConfig endpoint is public because it's read before sign-in
					if a.GetVerb() == utils.VerbGet && a.GetName() == sso.LoginConfigName {
						return authorizer.DecisionAllow, "", nil
					}
					return authorizer.DecisionDeny, "only the login config is served in this apiserver for now", nil
				}

				return authorizer.DecisionDeny, "access denied", nil
			}),
	}
	if ssoCfgProvider != nil {
		builder.ssoLoginConfig = sso.NewLoginConfigHandler(ssoCfgProvider, ssoReadService)
	}
	// Like the legacy user store, the legacy search reads through the database provider.
	builder.standaloneUserSearchLegacy = user.NewNamespaceScopedLegacySearchClient(orgimpl.NewOrgUserSearcher(dbProvider, &setting.Cfg{}), tracingService, builder.hiddenUsers)
	return builder
}

// authorizeStandaloneAuthInfo authorizes AuthInfo reads in the standalone
// apiserver. AuthInfo exposes credentials metadata, so only direct
// access-policy service calls with the authinfos read permission may get, list
// or watch it, and only within their own namespace. Wildcard-namespace
// (platform) tokens keep access to every tenant, as in the namespace
// authorizer's treatment of "*". Writes and all other callers stay denied.
func authorizeStandaloneAuthInfo(ctx context.Context, a authorizer.Attributes) (authorizer.Decision, string, error) {
	user, ok := types.AuthInfoFrom(ctx)
	if !ok {
		return authorizer.DecisionDeny, "no identity found", nil
	}
	if a.GetVerb() != utils.VerbGet && a.GetVerb() != utils.VerbList && a.GetVerb() != utils.VerbWatch {
		return authorizer.DecisionDeny, "authinfos is read-only", nil
	}
	if user.GetIdentityType() != types.TypeAccessPolicy {
		return authorizer.DecisionDeny, "only access policy identities have access for now", nil
	}
	if !types.NamespaceMatches(user.GetNamespace(), a.GetNamespace()) {
		return authorizer.DecisionDeny, "authinfos can only be read from the caller's namespace", nil
	}
	// get, list and watch all require the authinfos get permission; list is
	// mapped to get in the check, and a list-only or watch-only grant is denied.
	if !authzlib.CheckServicePermissions(user, a.GetAPIGroup(), a.GetResource(), utils.VerbGet).Allowed {
		return authorizer.DecisionDeny, "calling service lacks authinfos read permission", nil
	}
	return authorizer.DecisionAllow, "", nil
}

func (b *IdentityAccessManagementAPIBuilder) GetGroupVersion() schema.GroupVersion {
	return legacyiamv0.SchemeGroupVersion
}

func (b *IdentityAccessManagementAPIBuilder) InstallSchema(scheme *runtime.Scheme) error {
	// Check if any of the AuthZ APIs are enabled
	enableRolesApi := b.features.RolesAPI
	enableRoleBindingsApi := b.features.RoleBindingsAPI
	enableGlobalRolesApi := b.features.GlobalRolesAPI
	enableTeamLBACRuleApi := b.features.TeamLBACRulesAPI
	enableResourcePermissionsApi := b.features.ResourcePermissionsAPI

	if enableRolesApi || enableRoleBindingsApi {
		if err := iamv0.AddAuthZKnownTypes(scheme); err != nil {
			return err
		}
	}

	if enableGlobalRolesApi {
		if err := iamv0.AddGlobalRoleKnownTypes(scheme); err != nil {
			return err
		}
	}

	if enableTeamLBACRuleApi {
		if err := iamv0.AddTeamLBACRuleTypes(scheme); err != nil {
			return err
		}
	}

	if enableResourcePermissionsApi {
		if err := iamv0.AddResourcePermissionKnownTypes(scheme, iamv0.SchemeGroupVersion); err != nil {
			return err
		}
	}

	if err := iamv0.AddAuthNKnownTypes(scheme); err != nil {
		return err
	}

	legacyiamv0.AddKnownTypes(scheme, legacyiamv0.VERSION)

	// Link this version to the internal representation.
	// This is used for server-side-apply (PATCH), and avoids the error:
	// "no kind is registered for the type"
	legacyiamv0.AddKnownTypes(scheme, runtime.APIVersionInternal)

	metav1.AddToGroupVersion(scheme, iamv0.SchemeGroupVersion)
	return scheme.SetVersionPriority(iamv0.SchemeGroupVersion)
}

func (b *IdentityAccessManagementAPIBuilder) AllowedV0Alpha1Resources() []string {
	return []string{builder.AllResourcesAllowed}
}

func (b *IdentityAccessManagementAPIBuilder) UpdateAPIGroupInfo(apiGroupInfo *genericapiserver.APIGroupInfo, opts builder.APIGroupOptions) error {
	storage := map[string]rest.Storage{}

	enableZanzanaSync := b.features.ZanzanaSync

	enableRolesApi := b.features.RolesAPI
	enableRoleBindingsApi := b.features.RoleBindingsAPI
	enableGlobalRolesApi := b.features.GlobalRolesAPI
	enableTeamLBACRuleApi := b.features.TeamLBACRulesAPI
	enableTeamsApi := b.features.TeamsAPI
	enableUserApi := b.isSingleOrgSetup() && b.features.UsersAPI
	enableServiceAccountsApi := b.features.ServiceAccountsAPI
	enableServiceAccountTokensApi := b.features.ServiceAccountTokensAPI
	enableSsoSettingsApi := b.features.SSOSettingsAPI
	enableSaResourcePermissions := b.features.ServiceAccountResourcePermissions
	enableResourcePermissionsApi := b.features.ResourcePermissionsAPI
	enableAuthInfoApi := b.features.AuthInfoAPI

	if err := b.configureStandaloneAdmissionSearch(opts, enableTeamsApi, enableUserApi); err != nil {
		return err
	}

	// teams + users must have shorter names because they are often used as part of another name
	opts.StorageOptsRegister(iamv0.TeamResourceInfo.GroupResource(), apistore.StorageOptions{
		MaximumNameLength:    80,
		Index:                b.unified,
		DeprecatedInternalID: apistore.DeprecatedID_Required,
	})
	opts.StorageOptsRegister(iamv0.UserResourceInfo.GroupResource(), apistore.StorageOptions{
		MaximumNameLength:    80,
		Index:                b.unified,
		DeprecatedInternalID: apistore.DeprecatedID_Required,
	})
	opts.StorageOptsRegister(iamv0.ServiceAccountResourceInfo.GroupResource(), apistore.StorageOptions{
		Index:                b.unified,
		DeprecatedInternalID: apistore.DeprecatedID_Required,
	})
	opts.StorageOptsRegister(iamv0.AuthInfoResourceInfo.GroupResource(), apistore.StorageOptions{
		Index:                b.unified,
		DeprecatedInternalID: apistore.DeprecatedID_Required,
	})
	// Cap the apiserver name at 253 characters so callers get a clear
	// validation error instead of a silent truncation/error at the storage
	// layer. 253 is the Kubernetes DNS-1123 subdomain limit for metadata.name
	// and also matches the size of the `name` column in the unified storage
	// `resource`/`resource_history` tables, as well as the `role.uid` column
	// expansion done by the legacy migration in this PR.
	opts.StorageOptsRegister(iamv0.RoleInfo.GroupResource(), apistore.StorageOptions{
		MaximumNameLength: 253,
	})
	opts.StorageOptsRegister(iamv0.GlobalRoleInfo.GroupResource(), apistore.StorageOptions{
		MaximumNameLength: 253,
	})

	if enableTeamsApi {
		if err := b.UpdateTeamsAPIGroup(opts, storage, enableZanzanaSync); err != nil {
			return err
		}
	}

	if enableAuthInfoApi {
		if err := b.UpdateAuthInfoAPIGroup(opts, storage); err != nil {
			return err
		}
	}

	if enableUserApi {
		b.initStandaloneUserSearch(opts)
		if err := b.UpdateUsersAPIGroup(opts, storage, enableZanzanaSync, enableTeamsApi); err != nil {
			return err
		}
	}

	if enableServiceAccountsApi {
		if err := b.UpdateServiceAccountsAPIGroup(opts, storage, enableZanzanaSync, enableServiceAccountTokensApi); err != nil {
			return err
		}
	}

	// SSO settings apis
	if enableSsoSettingsApi && b.ssoLegacyStore != nil {
		ssoResource := legacyiamv0.SSOSettingResourceInfo
		// The standalone apiserver (b.sso == nil) defers per-provider settings RBAC to
		// its access-policy authorizer, so it must not run the redacting store's
		// per-provider List filter — otherwise List would filter while Get does not.
		listAccessClient := b.accessClient
		if b.sso == nil {
			listAccessClient = nil
		}
		// With an MT-Settings client the SSOSetting kind rides the dual-writer (mode-gated
		// reads/writes); without it (on-prem) the legacy store serves alone.
		if b.ssoSettingsClient != nil && opts.DualWriteBuilder != nil {
			writer, _ := b.ssoSettingsClient.(settingsvc.Writer)
			mtStore := sso.NewMTSettingsStore(b.ssoSettingsClient, writer, b.sso)
			dw, err := opts.DualWriteBuilder(ssoResource.GroupResource(), b.ssoLegacyStore, mtStore)
			if err != nil {
				return err
			}
			// The legacy adapter returns the raw secret on Create so the dual-writer
			// forwards it to MT-Settings; redact it back out of the client response.
			redacted, err := sso.NewRedactingStore(dw, listAccessClient)
			if err != nil {
				return err
			}
			storage[ssoResource.StoragePath()] = redacted
		} else {
			// Legacy serves alone, but its Create still returns the raw input, so
			// redact the response here too.
			redacted, err := sso.NewRedactingStore(b.ssoLegacyStore, listAccessClient)
			if err != nil {
				return err
			}
			storage[ssoResource.StoragePath()] = redacted
		}
	}

	if enableRolesApi {
		// Role registration is delegated to the RoleApiInstaller
		if err := b.roleApiInstaller.RegisterStorage(apiGroupInfo, &opts, storage); err != nil {
			return err
		}
	}

	if enableGlobalRolesApi {
		if err := b.globalRoleApiInstaller.RegisterStorage(apiGroupInfo, &opts, storage); err != nil {
			return err
		}
	}

	if enableTeamLBACRuleApi {
		if err := b.UpdateTeamLBACRulesAPIGroup(apiGroupInfo, opts, storage); err != nil {
			return err
		}
	}

	if enableRoleBindingsApi {
		if err := b.roleBindingsApiInstaller.RegisterStorage(apiGroupInfo, &opts, storage); err != nil {
			return err
		}
	}

	if enableResourcePermissionsApi {
		if enableSaResourcePermissions {
			// BasicRole is excluded: built-in roles already cover all service accounts globally,
			// so granting a ResourcePermission to a BasicRole on a specific SA is not permitted.
			b.mappers.RegisterMapper(
				schema.GroupResource{Group: "iam.grafana.app", Resource: "serviceaccounts"},
				resourcepermission.NewMapperWithAttribute("serviceaccounts", []string{"Edit", "Admin"}, resourcepermission.ScopeAttributeID,
					[]iamv0.ResourcePermissionSpecPermissionKind{
						iamv0.ResourcePermissionSpecPermissionKindUser,
						iamv0.ResourcePermissionSpecPermissionKindServiceAccount,
						iamv0.ResourcePermissionSpecPermissionKindTeam,
					}), nil,
			)
		}
		if err := b.UpdateResourcePermissionsAPIGroup(apiGroupInfo, opts, storage, enableZanzanaSync); err != nil {
			return err
		}
	}

	apiGroupInfo.VersionedResourcesStorageMap[legacyiamv0.VERSION] = storage
	return nil
}

func (b *IdentityAccessManagementAPIBuilder) UpdateTeamLBACRulesAPIGroup(
	apiGroupInfo *genericapiserver.APIGroupInfo,
	opts builder.APIGroupOptions,
	storage map[string]rest.Storage,
) error {
	// TeamLBACRule registration is delegated to the TeamLBACApiInstaller.
	if err := b.teamLBACApiInstaller.RegisterStorage(apiGroupInfo, &opts, storage); err != nil {
		return err
	}

	teamLBACRuleGetter := b.teamLBACApiInstaller.GetRulesForSubjectGetter()
	if teamLBACRuleGetter == nil {
		return fmt.Errorf("TeamLBACRule for-subject subresource requires rule getter storage")
	}

	userTeams, err := b.newSubjectMemberships(opts)
	if err != nil {
		return err
	}
	// Kubernetes requires a separate storage-map entry for each named
	// subresource. Its value is a Connect handler, not another persistence
	// store: the handler delegates rule reads to the mode-aware getter retained
	// by the installer. The base "teamlbacrules" entry is wrapped separately to
	// enforce datasource CRUD permissions; using it here would incorrectly make
	// a service authorized for for-subject also require datasource:get.
	// Team's addmember/removemember subresources use the same pattern. This
	// entry therefore adds only GET
	// /teamlbacrules/{name}/for-subject/{type}/{uid}.
	storage[iamv0.TeamLBACRuleInfo.StoragePath("for-subject")] = teamlbacapi.NewRulesForSubjectREST(
		teamLBACRuleGetter,
		userTeams,
		b.tracing,
		b.reg,
	)
	return nil
}

func (b *IdentityAccessManagementAPIBuilder) newSubjectMemberships(opts builder.APIGroupOptions) (*dualwrite.Selector[teamlbacapi.MembershipBackend], error) {
	mode := b.dual
	if mode == nil {
		mode = opts.DualWriteService
	}
	if mode == nil {
		return nil, fmt.Errorf("storage-mode selection is required for Team LBAC membership reads")
	}
	// Standalone IAM gets its storage dependencies from the API installer.
	var index resourcepb.ResourceIndexClient = b.unified
	if index == nil {
		if getter, ok := opts.OptsGetter.(*apistore.RESTOptionsGetter); ok {
			index = getter.ResourceIndexClient()
		}
	}
	unified, err := b.newUnifiedUserTeamsBackend(opts, index)
	if err != nil {
		return nil, err
	}
	return dualwrite.NewSelector(mode, iamv0.TeamResourceInfo.GroupResource(),
		teamlbacapi.MembershipBackend{UserTeamsBackend: user.NewLegacyUserTeamsBackend(b.store, b.tracing), AllowNumericTeamKeys: true},
		teamlbacapi.MembershipBackend{UserTeamsBackend: unified}), nil
}

func (b *IdentityAccessManagementAPIBuilder) newUnifiedUserTeamsBackend(opts builder.APIGroupOptions, index resourcepb.ResourceIndexClient) (user.UserTeamsBackend, error) {
	if index == nil {
		return nil, nil
	}
	// Use the internal getter so directory redaction can't hide memberships.
	// LBAC can be enabled without publishing the Team API.
	var getter rest.Getter = b.teamStorage
	if getter == nil {
		var err error
		getter, err = grafanaregistry.NewRegistryStore(opts.Scheme, iamv0.TeamResourceInfo, opts.OptsGetter)
		if err != nil {
			return nil, err
		}
	}
	return user.NewUnifiedUserTeamsBackend(index, getter), nil
}

func (b *IdentityAccessManagementAPIBuilder) UpdateTeamsAPIGroup(opts builder.APIGroupOptions, storage map[string]rest.Storage, enableZanzanaSync bool) error {
	teamResource := iamv0.TeamResourceInfo
	teamUniStore, err := grafanaregistry.NewRegistryStore(opts.Scheme, teamResource, opts.OptsGetter)
	if err != nil {
		return err
	}

	// Team membership is sourced from team.spec.members; sync those changes
	// to Zanzana from the Team hooks (TeamBinding is deprecated).
	if enableZanzanaSync {
		b.logger.Info("Enabling hooks for Team to sync members to Zanzana")
		teamUniStore.AfterCreate = b.AfterTeamCreate
		teamUniStore.AfterDelete = b.AfterTeamDelete
		teamUniStore.BeginUpdate = b.BeginTeamUpdate
	}

	var teamStorage grafanarest.Storage = teamUniStore
	if b.legacyTeamStore != nil {
		teamStorage, err = opts.DualWriteBuilder(teamResource.GroupResource(), b.legacyTeamStore, teamUniStore)
		if err != nil {
			return err
		}
	}
	b.teamStorage = teamStorage
	hiddenUsers := func(ctx context.Context) (map[string]struct{}, error) {
		return user.ReadHiddenUsers(ctx, b.cfgProvider, b.settingService)
	}
	storage[teamResource.StoragePath()] = team.NewRosterStore(teamStorage, b.accessClient, b.store, hiddenUsers)
	storage[teamResource.StoragePath("members")] = team.NewTeamMembersREST(b.teamStorage, b.tracing)

	if b.teamSearchHandler != nil {
		b.teamSearchHandler.SetTeamGetter(b.teamStorage)
	}

	// addmember / removemember mutate a single Spec.Members entry through
	// the dual-writer storage, so they work uniformly across all modes.
	storage[teamResource.StoragePath("addmember")] = team.NewTeamAddMemberREST(teamStorage, b.tracing)
	storage[teamResource.StoragePath("removemember")] = team.NewTeamRemoveMemberREST(teamStorage, b.tracing)

	if b.teamGroupsHandlerProvider != nil {
		storage[teamResource.StoragePath("groups")] = b.teamGroupsHandlerProvider(b.teamStorage)
	}

	return nil
}

func (b *IdentityAccessManagementAPIBuilder) UpdateTeamBindingsAPIGroup(opts builder.APIGroupOptions, storage map[string]rest.Storage) error {
	teamBindingResource := iamv0.TeamBindingResourceInfo

	selectableFieldsOpts := grafanaregistry.SelectableFieldsOptions{
		GetAttrs: fieldselectors.BuildGetAttrsFn(iamv0.TeamBindingKind()),
	}
	teamBindingUniStore, err := grafanaregistry.NewRegistryStoreWithSelectableFields(opts.Scheme,
		teamBindingResource, opts.OptsGetter, selectableFieldsOpts)
	if err != nil {
		return err
	}

	// Zanzana sync for team membership lives on the Team hooks now;
	// team.spec.members is the source of truth.
	var teamBindingStore storewrapper.K8sStorage = teamBindingUniStore

	if b.teamBindingLegacyStore != nil {
		dw, err := opts.DualWriteBuilder(teamBindingResource.GroupResource(), b.teamBindingLegacyStore, teamBindingUniStore)
		if err != nil {
			return err
		}

		var ok bool
		teamBindingStore, ok = dw.(storewrapper.K8sStorage)
		if !ok {
			return fmt.Errorf("expected storewrapper.K8sStorage, got %T", dw)
		}
	}

	authzWrapper := storewrapper.New(
		teamBindingStore,
		teamBindingResource.GroupResource(),
		iamauthorizer.NewTeamBindingAuthorizer(b.accessClient),
		storewrapper.WithObserver(storageObserver{}),
	)
	storage[teamBindingResource.StoragePath()] = authzWrapper
	return nil
}

func (b *IdentityAccessManagementAPIBuilder) UpdateAuthInfoAPIGroup(opts builder.APIGroupOptions, storage map[string]rest.Storage) error {
	authInfoResource := iamv0.AuthInfoResourceInfo

	selectableFieldsOpts := grafanaregistry.SelectableFieldsOptions{
		GetAttrs: fieldselectors.BuildGetAttrsFn(iamv0.AuthInfoKind()),
	}
	authInfoUniStore, err := grafanaregistry.NewRegistryStoreWithSelectableFields(opts.Scheme,
		authInfoResource, opts.OptsGetter, selectableFieldsOpts)
	if err != nil {
		return err
	}

	guardedUniStore := authinfo.NewGuardedStore(authInfoUniStore)
	authInfoStore := rest.Storage(guardedUniStore)

	if b.authInfoLegacyStore != nil {
		dw, err := opts.DualWriteBuilder(authInfoResource.GroupResource(), b.authInfoLegacyStore, guardedUniStore)
		if err != nil {
			return err
		}
		authInfoStore = dw
	}

	storage[authInfoResource.StoragePath()] = authInfoStore
	b.authInfoStorage = authInfoStore
	return nil
}

func (b *IdentityAccessManagementAPIBuilder) UpdateUsersAPIGroup(opts builder.APIGroupOptions, storage map[string]rest.Storage, enableZanzanaSync, enableTeamsAPI bool) error {
	userResource := iamv0.UserResourceInfo

	userSelectableFieldsOpts := grafanaregistry.SelectableFieldsOptions{
		GetAttrs: fieldselectors.BuildGetAttrsFn(iamv0.UserKind()),
	}
	userUniStore, err := grafanaregistry.NewRegistryStoreWithSelectableFields(opts.Scheme, userResource, opts.OptsGetter, userSelectableFieldsOpts)
	if err != nil {
		return err
	}

	readOnly := b.features.UsersAPIReadOnly

	if enableZanzanaSync && !readOnly {
		b.logger.Info("Enabling hooks for User to sync basic role assignments to Zanzana")
		userUniStore.AfterCreate = b.AfterUserCreate
		userUniStore.BeginUpdate = b.BeginUserUpdate
		userUniStore.AfterDelete = b.AfterUserDelete
	}

	var userStore storewrapper.K8sStorage = userUniStore

	if b.userLegacyStore != nil {
		dw, err := opts.DualWriteBuilder(userResource.GroupResource(), b.userLegacyStore, userUniStore)
		if err != nil {
			return err
		}

		var ok bool
		userStore, ok = dw.(storewrapper.K8sStorage)
		if !ok {
			return fmt.Errorf("expected storewrapper.K8sStorage, got %T", dw)
		}
	}

	b.userGetter = userStore
	userStore = newUserDeleteCascade(userStore, b.authInfoStorage, b.userPreferences, readOnly)
	var userAPIStore rest.Storage = storewrapper.New(
		userStore,
		iamv0.UserResourceInfo.GroupResource(),
		user.NewStoreWrapper(b.cfgProvider, b.settingService),
		storewrapper.WithPreserveIdentity(),
		storewrapper.WithObserver(storageObserver{}),
	)
	if readOnly {
		b.logger.Info("Registering the User API as read-only")
		userAPIStore = readonly.Wrap(userAPIStore)
	}
	storage[userResource.StoragePath()] = userAPIStore

	if b.dual != nil && b.unified != nil {
		// status only supports updates, so it is left out of the read-only API.
		if !readOnly {
			statusStore := grafanaregistry.NewRegistryStatusStore(opts.Scheme, userUniStore)
			storage[userResource.StoragePath("status")] = statusStore

			if b.userLegacyStore != nil && b.useStatusDualWriter(userResource) {
				storage[userResource.StoragePath("status")] = user.NewStatusDualWriter(
					userResource.GroupVersion(),
					b.tracing,
					statusStore,
					b.userLegacyStore,
					b.store,
				)
			}
		}
		if enableTeamsAPI {
			unified, err := b.newUnifiedUserTeamsBackend(opts, b.unified)
			if err != nil {
				return err
			}
			backends := dualwrite.NewSelector(b.dual, iamv0.TeamResourceInfo.GroupResource(),
				user.UserTeamsBackend(user.NewLegacyUserTeamsBackend(b.store, b.tracing)), unified)
			storage[userResource.StoragePath("teams")] = user.NewUserTeamREST(backends, b.tracing)
		}
	}

	return nil
}

// newUserDeleteCascade wraps userStore in a CascadeDeleter when the API can delete and there is something to cascade to.
func newUserDeleteCascade(userStore storewrapper.K8sStorage, authInfoStorage rest.Storage, preferences dashboardpreferences.UserCleaner, readOnly bool) storewrapper.K8sStorage {
	authInfos, _ := authInfoStorage.(user.AuthInfoStorage)
	if readOnly || (authInfos == nil && preferences == nil) {
		return userStore
	}
	return user.NewCascadeDeleter(userStore, authInfos, preferences)
}

// newRemoteUserPreferencesCleaner returns nil without a dial config for {dashboard.grafana.app, dashboards}.
func newRemoteUserPreferencesCleaner(dialConfigs map[schema.GroupResource]iamauthorizer.DialConfig, tokenExchanger authn.TokenExchanger) dashboardpreferences.UserCleaner {
	// One API server serves the whole dashboard.grafana.app group, so the dashboards dial config
	// also reaches dashboardpreferences.
	cfg, ok := dialConfigs[schema.GroupResource{Group: dashboardv1.GROUP, Resource: dashboardv1.DASHBOARD_RESOURCE}]
	if !ok {
		return nil
	}
	return dashboardpreferences.NewUserCleaner(func(_ context.Context, namespace string) (*clientrest.Config, error) {
		return &clientrest.Config{
			Host: cfg.Host,
			// Each delete is in one namespace, so its token is exchanged for that namespace.
			WrapTransport: clientauth.NewStaticTokenExchangeTransportWrapper(tokenExchanger, cfg.Audience, namespace),
			TLSClientConfig: clientrest.TLSClientConfig{
				Insecure: cfg.Insecure,
				CAFile:   cfg.CAFile,
			},
		}, nil
	})
}

// useStatusDualWriter returns true when the user resource is in Mode 0-3 (legacy is still
// the primary or co-primary store), meaning status updates must go through the legacy path.
// In Mode 4/5 the unified store is the sole source of truth so the plain StatusREST suffices.
func (b *IdentityAccessManagementAPIBuilder) useStatusDualWriter(resourceInfo utils.ResourceInfo) bool {
	// cfgProvider is only registered in single-tenant (ST) mode. In multi-tenant (MT) mode
	// there is no legacy SQL store, so status updates always go through unified storage.
	if b.cfgProvider == nil {
		return false
	}
	cfg, err := b.cfgProvider.Get(context.Background())
	if err != nil {
		b.logger.Warn("unable to read config, defaulting to legacy status dual writer", "error", err)
		return true
	}
	if resCfg, ok := cfg.UnifiedStorage[resourceInfo.GroupResource().String()]; ok {
		return resCfg.DualWriterMode < grafanarest.Mode4
	}
	// Mode 0 (default) — legacy is primary
	return true
}

func (b *IdentityAccessManagementAPIBuilder) UpdateServiceAccountsAPIGroup(opts builder.APIGroupOptions, storage map[string]rest.Storage, enableZanzanaSync bool, enableServiceAccountTokensApi bool) error {
	saResource := iamv0.ServiceAccountResourceInfo
	saUniStore, err := grafanaregistry.NewRegistryStore(opts.Scheme, saResource, opts.OptsGetter)
	if err != nil {
		return err
	}

	if enableZanzanaSync {
		b.logger.Info("Enabling hooks for ServiceAccount to sync basic role assignments to Zanzana")
		saUniStore.AfterCreate = b.AfterServiceAccountCreate
		saUniStore.BeginUpdate = b.BeginServiceAccountUpdate
		saUniStore.AfterDelete = b.AfterServiceAccountDelete
	}

	storage[saResource.StoragePath()] = saUniStore

	var saStore storewrapper.K8sStorage = saUniStore

	if b.saLegacyStore != nil {
		dw, err := opts.DualWriteBuilder(saResource.GroupResource(), b.saLegacyStore, saUniStore)
		if err != nil {
			return err
		}
		storage[saResource.StoragePath()] = dw
		saStore = dw
	}

	if enableServiceAccountTokensApi {
		storage[saResource.StoragePath("tokens")] = serviceaccounttoken.NewTokensREST(
			saStore,
			b.store,
			b.tracing,
			b.cfgProvider,
			b.settingService,
		)
	}

	return nil
}

func (b *IdentityAccessManagementAPIBuilder) UpdateResourcePermissionsAPIGroup(
	apiGroupInfo *genericapiserver.APIGroupInfo,
	opts builder.APIGroupOptions,
	storage map[string]rest.Storage,
	enableZanzanaSync bool,
) error {
	uniStore, err := grafanaregistry.NewRegistryStore(opts.Scheme, iamv0.ResourcePermissionInfo, opts.OptsGetter)
	if err != nil {
		return err
	}

	// trigger zanzana hooks on unistore writes
	if enableZanzanaSync {
		b.logger.Info("Enabling AfterCreate, BeginUpdate, and AfterDelete hooks for ResourcePermission to sync to Zanzana")
		uniStore.AfterCreate = b.AfterResourcePermissionCreate
		uniStore.BeginUpdate = b.BeginResourcePermissionUpdate
		uniStore.AfterDelete = b.AfterResourcePermissionDelete
	}

	var regStoreDW storewrapper.K8sStorage = uniStore

	if b.resourcePermissionsStorage != nil {
		legacyStore, err := NewLocalStore(iamv0.ResourcePermissionInfo, apiGroupInfo.Scheme, opts.OptsGetter, b.reg, b.accessClient, b.resourcePermissionsStorage, grafanaregistry.SelectableFieldsOptions{})
		if err != nil {
			return err
		}

		dw, err := opts.DualWriteBuilder(iamv0.ResourcePermissionInfo.GroupResource(), legacyStore, uniStore)
		if err != nil {
			return err
		}

		var ok bool
		regStoreDW, ok = dw.(storewrapper.K8sStorage)
		if !ok {
			return fmt.Errorf("expected storewrapper.K8sStorage, got %T", dw)
		}
	}

	authzWrapper := storewrapper.New(
		regStoreDW,
		iamv0.ResourcePermissionInfo.GroupResource(),
		iamauthorizer.NewResourcePermissionsAuthorizer(b.accessClient, b.resourceParentProvider),
		storewrapper.WithObserver(storageObserver{}),
	)

	storage[iamv0.ResourcePermissionInfo.StoragePath()] = authzWrapper

	return nil
}

func (b *IdentityAccessManagementAPIBuilder) GetOpenAPIDefinitions() common.GetOpenAPIDefinitions {
	return func(rc common.ReferenceCallback) map[string]common.OpenAPIDefinition {
		dst := legacyiamv0.GetOpenAPIDefinitions(rc)
		maps.Copy(dst, iamv0.GetOpenAPIDefinitions(rc))

		return dst
	}
}

func (b *IdentityAccessManagementAPIBuilder) PostProcessOpenAPI(oas *spec3.OpenAPI) (*spec3.OpenAPI, error) {
	oas.Info.Description = "Identity and Access Management"

	defs := b.GetOpenAPIDefinitions()(func(path string) spec.Ref { return spec.Ref{} })
	defsBase := "github.com/grafana/grafana/pkg/apis/iam/v0alpha1."

	// Add missing schemas
	for k, v := range defs {
		clean := strings.Replace(k, defsBase, "com.github.grafana.grafana.pkg.apis.iam.v0alpha1.", 1)
		if oas.Components.Schemas[clean] == nil {
			oas.Components.Schemas[clean] = &v.Schema
		}
	}
	compBase := "com.github.grafana.grafana.pkg.apis.iam.v0alpha1."
	schema := oas.Components.Schemas[compBase+"DisplayList"].Properties["display"]
	schema.Items = &spec.SchemaOrArray{
		Schema: &spec.Schema{
			SchemaProps: spec.SchemaProps{
				AllOf: []spec.Schema{
					{
						SchemaProps: spec.SchemaProps{
							Ref: spec.MustCreateRef("#/components/schemas/" + compBase + "Display"),
						},
					},
				},
			},
		},
	}
	oas.Components.Schemas[compBase+"DisplayList"].Properties["display"] = schema

	schema = oas.Components.Schemas[compBase+"UserPermissions"].Properties["permissions"]
	schema.Items = &spec.SchemaOrArray{
		Schema: &spec.Schema{
			SchemaProps: spec.SchemaProps{
				Ref: spec.MustCreateRef("#/components/schemas/" + compBase + "UserPermission"),
			},
		},
	}
	oas.Components.Schemas[compBase+"UserPermissions"].Properties["permissions"] = schema

	// The search hit refs are lost when the definitions are built without a ref resolver.
	for _, p := range []struct{ response, hit string }{
		{iamv0.GetSearchUsersResponse{}.OpenAPIModelName(), iamv0.GetSearchUsersUserHit{}.OpenAPIModelName()},
		{iamv0.GetSearchTeamsResponse{}.OpenAPIModelName(), iamv0.GetSearchTeamsTeamHit{}.OpenAPIModelName()},
	} {
		resp := oas.Components.Schemas[p.response]
		if resp == nil {
			continue
		}
		hits := resp.Properties["hits"]
		hits.Items = &spec.SchemaOrArray{
			Schema: &spec.Schema{
				SchemaProps: spec.SchemaProps{Ref: spec.MustCreateRef("#/components/schemas/" + p.hit)},
			},
		}
		resp.Properties["hits"] = hits
	}

	oas.Components.Schemas[compBase+"DisplayList"].Properties["metadata"] = spec.Schema{
		SchemaProps: spec.SchemaProps{
			AllOf: []spec.Schema{
				{
					SchemaProps: spec.SchemaProps{
						Ref: spec.MustCreateRef("#/components/schemas/io.k8s.apimachinery.pkg.apis.meta.v1.ListMeta"),
					},
				},
			}},
	}
	oas.Components.Schemas[compBase+"Display"].Properties["identity"] = spec.Schema{
		SchemaProps: spec.SchemaProps{
			AllOf: []spec.Schema{
				{
					SchemaProps: spec.SchemaProps{
						Ref: spec.MustCreateRef("#/components/schemas/" + compBase + "IdentityRef"),
					},
				},
			}},
	}

	oas.Components.Schemas[compBase+"CurrentUserInfo"].Properties["identity"] = oas.Components.Schemas[compBase+"Display"].Properties["identity"]

	// Patch /tokens endpoints: wire request/response schemas, rename {path} to {tokenName}.
	serviceaccounttoken.PostProcessOpenAPI(oas)

	if oas.Paths != nil && oas.Paths.Paths != nil {
		// Team subresources still expose offset/page pagination.
		offsetPagedPaths := []string{
			"/apis/iam.grafana.app/v0alpha1/namespaces/{namespace}/teams/{name}/groups",
			"/apis/iam.grafana.app/v0alpha1/namespaces/{namespace}/teams/{name}/members",
		}
		for _, path := range offsetPagedPaths {
			p, ok := oas.Paths.Paths[path]
			if !ok || p.Get == nil {
				continue
			}
			p.Get.Parameters = append(p.Get.Parameters,
				&spec3.Parameter{
					ParameterProps: spec3.ParameterProps{
						Name:        "limit",
						In:          "query",
						Description: "number of results to return",
						Example:     30,
						Required:    false,
						Schema:      spec.Int64Property(),
					},
				},
				&spec3.Parameter{
					ParameterProps: spec3.ParameterProps{
						Name:        "page",
						In:          "query",
						Description: "page number (starting from 1)",
						Example:     1,
						Required:    false,
						Schema:      spec.Int64Property(),
					},
				},
				&spec3.Parameter{
					ParameterProps: spec3.ParameterProps{
						Name:        "offset",
						In:          "query",
						Description: "number of results to skip",
						Example:     0,
						Required:    false,
						Schema:      spec.Int64Property(),
					},
				},
			)
		}

		// /users/{name}/teams uses keyset pagination: limit + opaque continue
		// token returned in metadata.continue. offset/page are not honored.
		userTeamsPath := "/apis/iam.grafana.app/v0alpha1/namespaces/{namespace}/users/{name}/teams"
		if p, ok := oas.Paths.Paths[userTeamsPath]; ok && p.Get != nil {
			p.Get.Parameters = append(p.Get.Parameters,
				&spec3.Parameter{
					ParameterProps: spec3.ParameterProps{
						Name:        "limit",
						In:          "query",
						Description: "maximum number of results to return per page",
						Example:     30,
						Required:    false,
						Schema:      spec.Int64Property(),
					},
				},
				&spec3.Parameter{
					ParameterProps: spec3.ParameterProps{
						Name: "continue",
						In:   "query",
						Description: "Opaque token from a previous response's metadata.continue; resumes listing after the last team returned. " +
							"The token is base64 ('+', '/', '=' may appear) — clients MUST URL-encode it when appending to the query string, " +
							"otherwise '+' will silently decode to a space on the server and pagination will fail.",
						Required: false,
						Schema:   spec.StringProperty(),
					},
				},
			)

			// Wire the 200 response to the generated GetUserTeamsResponse
			// schema (embeds metav1.ListMeta, so metadata.continue is part
			// of the documented contract).
			if p.Get.Responses != nil && p.Get.Responses.StatusCodeResponses != nil {
				if r200, ok := p.Get.Responses.StatusCodeResponses[200]; ok && r200.Content != nil {
					ref := spec.MustCreateRef("#/components/schemas/" + iamv0.GetUserTeamsResponse{}.OpenAPIModelName())
					for ct, mt := range r200.Content {
						mt.Schema = &spec.Schema{SchemaProps: spec.SchemaProps{Ref: ref}}
						r200.Content[ct] = mt
					}
					p.Get.Responses.StatusCodeResponses[200] = r200
				}
			}
		}
	}

	return oas, nil
}

func (b *IdentityAccessManagementAPIBuilder) GetAPIRoutes(gv schema.GroupVersion) *builder.APIRoutes {
	defs := b.GetOpenAPIDefinitions()(func(path string) spec.Ref { return spec.Ref{} })

	enableTeamsApi := b.features.TeamsAPI
	enableUserApi := b.isSingleOrgSetup() && b.features.UsersAPI
	enableResourcePermissionsApi := b.features.ResourcePermissionsAPI
	enableUserPermissionsApi := b.features.UserPermissionsAPI
	enableSsoSettingsApi := b.features.SSOSettingsAPI

	searchRoutes := make([]*builder.APIRoutes, 0, 4)
	if enableUserApi && b.userSearchHandler != nil {
		searchRoutes = append(searchRoutes, b.userSearchHandler.GetAPIRoutes(defs))
	}

	if enableTeamsApi && b.teamSearchHandler != nil {
		searchRoutes = append(searchRoutes, b.teamSearchHandler.GetAPIRoutes(defs))
	}

	if enableResourcePermissionsApi && b.resourcePermissionsSearchHandler != nil {
		searchRoutes = append(searchRoutes, b.resourcePermissionsSearchHandler.GetAPIRoutes(defs))
	}

	if enableTeamsApi && b.externalGroupMappingSearchHandler != nil {
		searchRoutes = append(searchRoutes, b.externalGroupMappingSearchHandler.GetAPIRoutes(defs))
	}

	routes := make([]*builder.APIRoutes, 0, 2+len(searchRoutes))
	routes = append(routes, b.display.GetAPIRoutes(defs))
	if enableUserPermissionsApi && b.userPermissions != nil {
		routes = append(routes, b.userPermissions.GetAPIRoutes(defs))
	}
	if enableSsoSettingsApi && b.ssoLoginConfig != nil {
		routes = append(routes, b.ssoLoginConfig.GetAPIRoutes(defs))
	}
	routes = append(routes, searchRoutes...)
	if b.features.TeamLBACRulesAPI {
		routes = append(routes, b.teamLBACApiInstaller.GetTeamLBACUsageRoutes(defs))
	}
	return mergeAPIRoutes(routes...)
}

func (b *IdentityAccessManagementAPIBuilder) GetAuthorizer() authorizer.Authorizer {
	return b.authorizer
}

// Validate implements builder.APIGroupValidation.
// TODO: Move this to the ValidateFunc of the user resource after moving the APIs to use the app-platofrm-sdk.
// TODO: https://github.com/grafana/grafana/blob/main/apps/playlist/pkg/app/app.go#L62
func (b *IdentityAccessManagementAPIBuilder) Validate(ctx context.Context, a admission.Attributes, o admission.ObjectInterfaces) (err error) {
	switch a.GetOperation() {
	case admission.Create:
		return b.validateCreate(ctx, a)
	case admission.Update:
		return b.validateUpdate(ctx, a)
	case admission.Delete:
		return b.validateDelete(ctx, a)
	case admission.Connect:
		return b.validateConnect(ctx, a)
	}
	return nil
}

func (b *IdentityAccessManagementAPIBuilder) requireTeamMembershipWrite(ctx context.Context, namespace, name string) error {
	ident, ok := types.AuthInfoFrom(ctx)
	if !ok {
		return apierrors.NewUnauthorized("no identity found")
	}
	res, err := b.accessClient.Check(ctx, ident, types.CheckRequest{
		Verb:      utils.VerbSetPermissions,
		Group:     iamv0.GROUP,
		Resource:  iamv0.TeamResourceInfo.GetName(),
		Namespace: namespace,
		Name:      name,
	}, "")
	if err != nil {
		return err
	}
	if !res.Allowed {
		return apierrors.NewForbidden(iamv0.TeamResourceInfo.GroupResource(), name, fmt.Errorf("changing team members requires teams.permissions:write"))
	}
	return nil
}

func (b *IdentityAccessManagementAPIBuilder) validateCreate(ctx context.Context, a admission.Attributes) error {
	switch typedObj := a.GetObject().(type) {
	case *iamv0.User:
		return user.ValidateOnCreate(ctx, b.userSearchClient, typedObj)
	case *iamv0.ServiceAccount:
		return serviceaccount.ValidateOnCreate(ctx, typedObj)
	case *iamv0.Team:
		if len(typedObj.Spec.Members) > 0 {
			if err := b.requireTeamMembershipWrite(ctx, a.GetNamespace(), typedObj.Name); err != nil {
				return err
			}
		}
		return team.ValidateOnCreate(ctx, b.teamSearchClient, typedObj, b.externalGroupReconciler)
	case *iamv0.TeamBinding:
		return teambinding.ValidateOnCreate(ctx, typedObj, b.teamStorage, b.userGetter)
	case *iamv0.AuthInfo:
		return authinfo.ValidateOnCreate(ctx, typedObj, b.userGetter)
	case *iamv0.ResourcePermission:
		return resourcepermission.ValidateCreateAndUpdateInput(ctx, typedObj, b.mappers)
	case *iamv0.Role:
		return b.roleApiInstaller.ValidateOnCreate(ctx, typedObj)
	case *iamv0.RoleBinding:
		return b.roleBindingsApiInstaller.ValidateOnCreate(ctx, typedObj)
	case *iamv0.GlobalRole:
		return b.globalRoleApiInstaller.ValidateOnCreate(ctx, typedObj)
	case *iamv0.TeamLBACRule:
		return b.teamLBACApiInstaller.ValidateOnCreate(ctx, typedObj)
	}
	return nil
}

func (b *IdentityAccessManagementAPIBuilder) validateUpdate(ctx context.Context, a admission.Attributes) error {
	oldObj := a.GetOldObject()
	switch typedObj := a.GetObject().(type) {
	case *iamv0.User:
		// Skip spec validation for status subresource updates because the generated
		// UpdateStatus client only sends the status (spec fields are empty).
		if a.GetSubresource() == "status" {
			return nil
		}
		oldUserObj, ok := oldObj.(*iamv0.User)
		if !ok {
			return fmt.Errorf("expected old object to be a User, got %T", oldObj)
		}
		return user.ValidateOnUpdate(ctx, b.userSearchClient, oldUserObj, typedObj)
	case *iamv0.ServiceAccount:
		oldSAObj, ok := oldObj.(*iamv0.ServiceAccount)
		if !ok {
			return fmt.Errorf("expected old object to be a ServiceAccount, got %T", oldObj)
		}
		return serviceaccount.ValidateOnUpdate(ctx, typedObj, oldSAObj)
	case *iamv0.ResourcePermission:
		return resourcepermission.ValidateCreateAndUpdateInput(ctx, typedObj, b.mappers)
	case *iamv0.Team:
		oldTeamObj, ok := oldObj.(*iamv0.Team)
		if !ok {
			return fmt.Errorf("expected old object to be a Team, got %T", oldObj)
		}
		if !slices.Equal(oldTeamObj.Spec.Members, typedObj.Spec.Members) {
			if err := b.requireTeamMembershipWrite(ctx, a.GetNamespace(), typedObj.Name); err != nil {
				return err
			}
		}
		return team.ValidateOnUpdate(ctx, b.teamSearchClient, typedObj, oldTeamObj, b.externalGroupReconciler)
	case *iamv0.TeamBinding:
		oldTeamBindingObj, ok := oldObj.(*iamv0.TeamBinding)
		if !ok {
			return fmt.Errorf("expected old object to be a TeamBinding, got %T", oldObj)
		}
		return teambinding.ValidateOnUpdate(ctx, typedObj, oldTeamBindingObj)
	case *iamv0.AuthInfo:
		oldAuthInfoObj, ok := oldObj.(*iamv0.AuthInfo)
		if !ok {
			return fmt.Errorf("expected old object to be an AuthInfo, got %T", oldObj)
		}
		return authinfo.ValidateOnUpdate(ctx, typedObj, oldAuthInfoObj)
	case *iamv0.Role:
		oldRoleObj, ok := oldObj.(*iamv0.Role)
		if !ok {
			return fmt.Errorf("expected old object to be a Role, got %T", oldObj)
		}
		return b.roleApiInstaller.ValidateOnUpdate(ctx, oldRoleObj, typedObj)
	case *iamv0.GlobalRole:
		oldGlobalRoleObj, ok := oldObj.(*iamv0.GlobalRole)
		if !ok {
			return fmt.Errorf("expected old object to be a GlobalRole, got %T", oldObj)
		}
		return b.globalRoleApiInstaller.ValidateOnUpdate(ctx, oldGlobalRoleObj, typedObj)
	case *iamv0.RoleBinding:
		oldRoleBindingObj, ok := oldObj.(*iamv0.RoleBinding)
		if !ok {
			return fmt.Errorf("expected old object to be a RoleBinding, got %T", oldObj)
		}
		return b.roleBindingsApiInstaller.ValidateOnUpdate(ctx, oldRoleBindingObj, typedObj)
	case *iamv0.TeamLBACRule:
		oldTeamLBACRuleObj, ok := oldObj.(*iamv0.TeamLBACRule)
		if !ok {
			return fmt.Errorf("expected old object to be a TeamLBACRule, got %T", oldObj)
		}
		return b.teamLBACApiInstaller.ValidateOnUpdate(ctx, oldTeamLBACRuleObj, typedObj)
	}
	return nil
}

func (b *IdentityAccessManagementAPIBuilder) validateDelete(ctx context.Context, a admission.Attributes) error {
	switch oldObj := a.GetOldObject().(type) {
	case *iamv0.Team:
		return team.ValidateOnDelete(ctx, b.unified, oldObj)
	case *iamv0.Role:
		return b.roleApiInstaller.ValidateOnDelete(ctx, oldObj)
	case *iamv0.GlobalRole:
		return b.globalRoleApiInstaller.ValidateOnDelete(ctx, oldObj)
	case *iamv0.RoleBinding:
		return b.roleBindingsApiInstaller.ValidateOnDelete(ctx, oldObj)
	case *iamv0.TeamLBACRule:
		if b.teamLBACApiInstaller != nil {
			return b.teamLBACApiInstaller.ValidateOnDelete(ctx, oldObj)
		}
		return nil
	case *iamv0.ResourcePermission:
		return resourcepermission.ValidateDeleteInput(ctx, oldObj.Name, b.mappers)
	}
	return nil
}

func (b *IdentityAccessManagementAPIBuilder) validateConnect(ctx context.Context, a admission.Attributes) error {
	return nil
}

// Mutate implements builder.APIGroupMutation.
// TODO: Move this to the MutateFunc of the user resource after moving the APIs to use the app-platofrm-sdk.
// TODO: https://github.com/grafana/grafana/blob/main/apps/playlist/pkg/app/app.go#L62
func (b *IdentityAccessManagementAPIBuilder) Mutate(ctx context.Context, a admission.Attributes, o admission.ObjectInterfaces) (err error) {
	switch a.GetOperation() {
	case admission.Create:
		switch typedObj := a.GetObject().(type) {
		case *iamv0.User:
			return user.MutateOnCreateAndUpdate(ctx, typedObj)
		case *iamv0.ServiceAccount:
			return serviceaccount.MutateOnCreateAndUpdate(ctx, typedObj)
		case *iamv0.Team:
			return team.MutateOnCreateAndUpdate(ctx, typedObj)
		case *iamv0.Role:
			return b.roleApiInstaller.MutateOnCreate(ctx, typedObj)
		case *iamv0.GlobalRole:
			return b.globalRoleApiInstaller.MutateOnCreate(ctx, typedObj)
		case *iamv0.RoleBinding:
			return b.roleBindingsApiInstaller.MutateOnCreate(ctx, typedObj)
		case *iamv0.TeamLBACRule:
			return b.teamLBACApiInstaller.MutateOnCreate(ctx, typedObj)
		}
	case admission.Update:
		switch typedObj := a.GetObject().(type) {
		case *iamv0.User:
			// Skip spec mutation for status subresource updates because the generated
			// UpdateStatus client only sends the status (spec fields are empty).
			if a.GetSubresource() != "status" {
				return user.MutateOnCreateAndUpdate(ctx, typedObj)
			}
		case *iamv0.ServiceAccount:
			return serviceaccount.MutateOnCreateAndUpdate(ctx, typedObj)
		case *iamv0.Team:
			return team.MutateOnCreateAndUpdate(ctx, typedObj)
		case *iamv0.Role:
			oldObj, ok := a.GetOldObject().(*iamv0.Role)
			if !ok {
				return fmt.Errorf("old object is not a Role")
			}
			return b.roleApiInstaller.MutateOnUpdate(ctx, oldObj, typedObj)
		case *iamv0.GlobalRole:
			oldObj, ok := a.GetOldObject().(*iamv0.GlobalRole)
			if !ok {
				return fmt.Errorf("old object is not a GlobalRole")
			}
			return b.globalRoleApiInstaller.MutateOnUpdate(ctx, oldObj, typedObj)
		case *iamv0.RoleBinding:
			oldObj, ok := a.GetOldObject().(*iamv0.RoleBinding)
			if !ok {
				return fmt.Errorf("old object is not a RoleBinding")
			}
			return b.roleBindingsApiInstaller.MutateOnUpdate(ctx, oldObj, typedObj)
		case *iamv0.TeamLBACRule:
			oldObj, ok := a.GetOldObject().(*iamv0.TeamLBACRule)
			if !ok {
				return fmt.Errorf("old object is not a TeamLBACRule")
			}
			return b.teamLBACApiInstaller.MutateOnUpdate(ctx, oldObj, typedObj)
		}
	case admission.Delete:
		switch oldObj := a.GetOldObject().(type) {
		case *iamv0.Role:
			return b.roleApiInstaller.MutateOnDelete(ctx, oldObj)
		case *iamv0.GlobalRole:
			return b.globalRoleApiInstaller.MutateOnDelete(ctx, oldObj)
		case *iamv0.RoleBinding:
			return b.roleBindingsApiInstaller.MutateOnDelete(ctx, oldObj)
		}
	case admission.Connect:
		switch typedObj := a.GetObject().(type) {
		case *iamv0.Role:
			return b.roleApiInstaller.MutateOnConnect(ctx, typedObj)
		case *iamv0.GlobalRole:
			return b.globalRoleApiInstaller.MutateOnConnect(ctx, typedObj)
		case *iamv0.RoleBinding:
			return b.roleBindingsApiInstaller.MutateOnConnect(ctx, typedObj)
		}
	}

	return nil
}

func NewLocalStore(resourceInfo utils.ResourceInfo, scheme *runtime.Scheme, defaultOptsGetter generic.RESTOptionsGetter,
	reg prometheus.Registerer, ac types.AccessClient, storageBackend resource.StorageBackend, selectableFieldsOpts grafanaregistry.SelectableFieldsOptions) (*registry.Store, error) {
	server, err := resource.NewResourceServer(resource.ResourceServerOptions{
		Backend:      storageBackend,
		Reg:          reg,
		AccessClient: ac,
	})
	if err != nil {
		return nil, err
	}
	defaultOpts, err := defaultOptsGetter.GetRESTOptions(resourceInfo.GroupResource(), nil)
	if err != nil {
		return nil, err
	}

	var vp *versionpolicy.VersionPolicyRegistry
	if g, ok := defaultOptsGetter.(*apistore.RESTOptionsGetter); ok {
		vp = g.VersionPolicy()
	}

	client := resource.NewLocalResourceClient(server)
	optsGetter := apistore.NewRESTOptionsGetterForClient(client, nil, defaultOpts.StorageConfig.Config, nil, vp)

	store, err := grafanaregistry.NewRegistryStoreWithSelectableFields(scheme, resourceInfo, optsGetter, selectableFieldsOpts)
	return store, err
}

// initStandaloneUserSearch builds the searchUsers handler for the standalone
// apiserver, whose storage dependencies only exist at install time.
func (b *IdentityAccessManagementAPIBuilder) initStandaloneUserSearch(opts builder.APIGroupOptions) {
	if b.userSearchHandler != nil || opts.DualWriteService == nil {
		return
	}
	// Legacy modes only need the database, so no index client is required.
	unified := user.SearchBackend(unavailableUserSearch{})
	if getter, ok := opts.OptsGetter.(*apistore.RESTOptionsGetter); ok && getter.ResourceIndexClient() != nil {
		unified = user.NewUnifiedSearchClient(getter.ResourceIndexClient(), nil, b.hiddenUsers)
	}
	b.userSearchClient = dualwrite.NewSelector[user.SearchBackend](opts.DualWriteService, iamv0.UserResourceInfo.GroupResource(), b.standaloneUserSearchLegacy, unified)
	b.userSearchHandler = user.NewSearchHandler(b.tracing, b.userSearchClient, b.accessClient, nil).FilterByReadScope()
}

type unavailableUserSearch struct{}

func (unavailableUserSearch) Search(context.Context, user.SearchQuery) (*iamv0.GetSearchUsersResponse, error) {
	return nil, errors.New("user search index is not available in this server")
}

func (b *IdentityAccessManagementAPIBuilder) hiddenUsers(ctx context.Context) (map[string]struct{}, error) {
	return user.ReadHiddenUsers(ctx, b.cfgProvider, b.settingService)
}

func (b *IdentityAccessManagementAPIBuilder) isSingleOrgSetup() bool {
	return b.apiConfig.SingleOrganization
}

func newResourcePermissionsSearchHandler(backend resource.StorageBackend, authorizer *iamauthorizer.ResourcePermissionsAuthorizer) *resourcepermission.ResourcePermissionsSearchHandler {
	var sqlBackend *resourcepermission.ResourcePermSqlBackend
	if backend != nil {
		sqlBackend, _ = backend.(*resourcepermission.ResourcePermSqlBackend)
	}
	return resourcepermission.NewResourcePermissionsSearchHandler(sqlBackend, authorizer)
}

func mergeAPIRoutes(routes ...*builder.APIRoutes) *builder.APIRoutes {
	merged := &builder.APIRoutes{}
	for _, r := range routes {
		if r == nil {
			continue
		}
		merged.Root = append(merged.Root, r.Root...)
		merged.Namespace = append(merged.Namespace, r.Namespace...)
	}
	return merged
}

type legacySearchServiceProvider interface {
	LegacySearchService() teamservice.Service
}

func legacyTeamSearchService(svc teamservice.Service) teamservice.Service {
	if p, ok := svc.(legacySearchServiceProvider); ok {
		return p.LegacySearchService()
	}
	return svc
}
