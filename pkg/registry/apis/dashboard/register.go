package dashboard

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"strconv"
	"strings"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/selection"
	"k8s.io/apiserver/pkg/admission"
	"k8s.io/apiserver/pkg/authorization/authorizer"
	"k8s.io/apiserver/pkg/registry/rest"
	genericapiserver "k8s.io/apiserver/pkg/server"
	"k8s.io/kube-openapi/pkg/common"
	"k8s.io/kube-openapi/pkg/spec3"
	"k8s.io/kube-openapi/pkg/validation/spec"

	authlib "github.com/grafana/authlib/types"
	"github.com/grafana/grafana-app-sdk/logging"
	manifestdata "github.com/grafana/grafana/apps/dashboard/pkg/apis"
	internal "github.com/grafana/grafana/apps/dashboard/pkg/apis/dashboard"
	dashv0 "github.com/grafana/grafana/apps/dashboard/pkg/apis/dashboard/v0alpha1"
	dashv1 "github.com/grafana/grafana/apps/dashboard/pkg/apis/dashboard/v1"
	dashv1beta1 "github.com/grafana/grafana/apps/dashboard/pkg/apis/dashboard/v1beta1"
	dashv2 "github.com/grafana/grafana/apps/dashboard/pkg/apis/dashboard/v2"
	dashv2alpha1 "github.com/grafana/grafana/apps/dashboard/pkg/apis/dashboard/v2alpha1"
	dashv2beta1 "github.com/grafana/grafana/apps/dashboard/pkg/apis/dashboard/v2beta1"
	"github.com/grafana/grafana/apps/dashboard/pkg/migration"
	"github.com/grafana/grafana/apps/dashboard/pkg/migration/conversion"
	"github.com/grafana/grafana/apps/dashboard/pkg/migration/schemaversion"
	folders "github.com/grafana/grafana/apps/folder/pkg/apis/folder/v1"
	iamv0alpha1 "github.com/grafana/grafana/apps/iam/pkg/apis/iam/v0alpha1"
	"github.com/grafana/grafana/pkg/apimachinery/identity"
	"github.com/grafana/grafana/pkg/apimachinery/utils"
	"github.com/grafana/grafana/pkg/apiserver/auditing"
	grafanaregistry "github.com/grafana/grafana/pkg/apiserver/registry/generic"
	"github.com/grafana/grafana/pkg/configprovider"
	"github.com/grafana/grafana/pkg/infra/db"
	"github.com/grafana/grafana/pkg/infra/tracing"
	"github.com/grafana/grafana/pkg/registry/apis/dashboard/home"
	"github.com/grafana/grafana/pkg/registry/apis/dashboard/legacy"
	"github.com/grafana/grafana/pkg/registry/apis/dashboard/snapshot"
	iamapi "github.com/grafana/grafana/pkg/registry/apis/iam"
	"github.com/grafana/grafana/pkg/registry/apis/iam/resourcepermission/rpclient"
	"github.com/grafana/grafana/pkg/services/accesscontrol"
	"github.com/grafana/grafana/pkg/services/apiserver"
	grafanaauthorizer "github.com/grafana/grafana/pkg/services/apiserver/auth/authorizer"
	"github.com/grafana/grafana/pkg/services/apiserver/builder"
	"github.com/grafana/grafana/pkg/services/apiserver/client"
	"github.com/grafana/grafana/pkg/services/apiserver/endpoints/request"
	"github.com/grafana/grafana/pkg/services/dashboards"
	dashsvc "github.com/grafana/grafana/pkg/services/dashboards/service"
	"github.com/grafana/grafana/pkg/services/dashboardsnapshots"
	"github.com/grafana/grafana/pkg/services/datasources"
	"github.com/grafana/grafana/pkg/services/featuremgmt"
	"github.com/grafana/grafana/pkg/services/folder"
	"github.com/grafana/grafana/pkg/services/libraryelements"
	libraryelementsmodel "github.com/grafana/grafana/pkg/services/libraryelements/model"
	"github.com/grafana/grafana/pkg/services/live"
	"github.com/grafana/grafana/pkg/services/provisioning"
	"github.com/grafana/grafana/pkg/services/publicdashboards"
	"github.com/grafana/grafana/pkg/services/quota"
	settingservice "github.com/grafana/grafana/pkg/services/setting"
	"github.com/grafana/grafana/pkg/services/user"
	"github.com/grafana/grafana/pkg/storage/legacysql"
	"github.com/grafana/grafana/pkg/storage/legacysql/dualwrite"
	"github.com/grafana/grafana/pkg/storage/unified/apistore"
	"github.com/grafana/grafana/pkg/storage/unified/resource"
	resourcepb "github.com/grafana/grafana/pkg/storage/unified/resourcepb"
	"github.com/grafana/grafana/pkg/storage/unified/search/builders"
)

var (
	_ builder.APIGroupBuilder          = (*DashboardsAPIBuilder)(nil)
	_ builder.APIGroupVersionsProvider = (*DashboardsAPIBuilder)(nil)
	_ builder.OpenAPIPostProcessor     = (*DashboardsAPIBuilder)(nil)
	_ builder.APIGroupRouteProvider    = (*DashboardsAPIBuilder)(nil)
	_ builder.APIGroupMutation         = (*DashboardsAPIBuilder)(nil)
	_ builder.APIGroupValidation       = (*DashboardsAPIBuilder)(nil)
	_ builder.APIGroupAuditor          = (*DashboardsAPIBuilder)(nil)
	_ prometheus.Collector             = (*DashboardsAPIBuilder)(nil)
)

const (
	dashboardSpecTitle           = "title"
	dashboardSpecRefreshInterval = "refresh"
)

// simpleClientProvider is a K8sHandlerProvider that always returns the same
// pre-built handler regardless of namespace. It is used when a caller has
// already obtained a handler (e.g. folder or variable client) and just needs
// to satisfy the provider interface.
type simpleClientProvider struct {
	handler client.K8sHandler
}

func newSimpleClientProvider(handler client.K8sHandler) client.K8sHandlerProvider {
	return &simpleClientProvider{handler: handler}
}

func (p *simpleClientProvider) GetOrCreateHandler(namespace string) client.K8sHandler {
	return p.handler
}

// This is used just so wire has something unique to return
type DashboardsAPIBuilder struct {
	dashboardService            dashboards.DashboardService
	iamFeatures                 iamapi.Features
	accessControl               accesscontrol.AccessControl
	accessClient                authlib.AccessClient
	legacy                      legacy.DashboardAccessor
	unified                     resource.ResourceClient
	dashboardPermissions        dashboards.PermissionsRegistrationService
	dashboardPermissionsSvc     accesscontrol.DashboardPermissionsService // TODO: once kubernetesAuthzResourcePermissionApis is enabled, rely solely on resourcePermissions and add integration test afterDelete hook
	resourcePermissions         *rpclient.Client
	scheme                      *runtime.Scheme
	search                      *SearchHandler
	QuotaService                quota.Service
	ProvisioningService         provisioning.ProvisioningService
	minRefreshInterval          string
	settingService              settingservice.Service
	dualWriter                  dualwrite.Service
	folderClientProvider        client.K8sHandlerProvider
	libraryPanels               libraryelements.Service // for legacy library panels
	publicDashboardService      publicdashboards.Service
	snapshotService             dashboardsnapshots.Service
	snapshotOptions             dashv0.SnapshotSharingOptions
	snapshotBlobs               resourcepb.BlobStoreClient
	snapshotStorage             rest.Storage                 // for dual-write support in routes
	dashboardPreferencesStorage *dashboardPreferencesStorage // for the merged route
	homeDashboard               home.HomeDashboardGetter     // On-prem home dashboard support
	namespacer                  request.NamespaceMapper
	dashboardActivityChannel    live.DashboardActivityChannel
	isStandalone                bool // skips any handling including anything to do with legacy storage
	lifecycleExtras             DashboardLifecycleExtras
	notebookDeleteExtras        NotebookDeleteExtras
	conversionMetrics           *conversion.Metrics
}

func RegisterAPIService(
	features featuremgmt.FeatureToggles,
	iamFeatures iamapi.Features,
	apiregistration builder.APIRegistrar,
	dashboardService dashboards.DashboardService,
	datasourceService datasources.DataSourceService,
	dashboardPermissions dashboards.PermissionsRegistrationService,
	dashboardPermissionsSvc accesscontrol.DashboardPermissionsService,
	accessControl accesscontrol.AccessControl,
	accessClient authlib.AccessClient,
	provisioning provisioning.ProvisioningService,
	reg prometheus.Registerer,
	sql db.DB,
	tracing *tracing.TracingService,
	unified resource.ResourceClient,
	dual dualwrite.Service,
	quotaService quota.Service,
	restConfigProvider apiserver.RestConfigProvider,
	userService user.Service,
	libraryPanels libraryelements.Service,
	publicDashboardService publicdashboards.Service,
	snapshotService dashboardsnapshots.Service,
	dashboardActivityChannel live.DashboardActivityChannel,
	configProvider configprovider.ConfigProvider,
	folderService folder.Service,
	lifecycleExtras DashboardLifecycleExtras,
	notebookDeleteExtras NotebookDeleteExtras,
) *DashboardsAPIBuilder {
	cfg, err := configProvider.Get(context.Background())
	if err != nil {
		logging.DefaultLogger.Error("failed to load settings configuration instance", "stackId", cfg.StackID, "err", err)
		return nil
	}

	dbp := legacysql.NewDatabaseProvider(sql)
	namespacer := request.GetNamespaceMapper(cfg)
	folderClient := client.NewK8sHandler(request.GetNamespaceMapper(cfg), folders.FolderResourceInfo.GroupVersionResource(), restConfigProvider.GetRestConfig, userService, unified)

	snapshotOptions := dashv0.SnapshotSharingOptions{
		SnapshotsEnabled:      cfg.SnapshotEnabled,
		ExternalSnapshotURL:   cfg.ExternalSnapshotUrl,
		ExternalSnapshotName:  cfg.ExternalSnapshotName,
		ExternalEnabled:       cfg.ExternalEnabled,
		ExternalSnapshotToken: cfg.ExternalSnapshotToken,
		PublicMode:            cfg.SnapshotPublicMode,
	}

	builder := &DashboardsAPIBuilder{
		dashboardService:         dashboardService,
		iamFeatures:              iamFeatures,
		dashboardPermissions:     dashboardPermissions,
		dashboardPermissionsSvc:  dashboardPermissionsSvc,
		accessControl:            accessControl,
		accessClient:             accessClient,
		unified:                  unified,
		search:                   NewSearchHandler(tracing, unified, features),
		QuotaService:             quotaService,
		ProvisioningService:      provisioning,
		minRefreshInterval:       cfg.MinRefreshInterval,
		dualWriter:               dual,
		folderClientProvider:     newSimpleClientProvider(folderClient),
		libraryPanels:            libraryPanels,
		publicDashboardService:   publicDashboardService,
		snapshotService:          snapshotService,
		snapshotOptions:          snapshotOptions,
		namespacer:               namespacer,
		dashboardActivityChannel: dashboardActivityChannel,
		legacy:                   legacy.NewDashboardSQLAccess(dbp, namespacer, provisioning, accessControl),
		homeDashboard:            home.NewHomeDashboardSupport(cfg),
		conversionMetrics:        conversion.NewMetrics(),
		lifecycleExtras:          lifecycleExtras,
		notebookDeleteExtras:     notebookDeleteExtras,
	}

	builder.search.lifecycleExtras = lifecycleExtras

	accessControl.RegisterScopeAttributeResolver(VariableUIDScopeResolver(folderService))

	// Opt into the App Platform permission path (lazy ResourcePermission client) when the flag is on.
	if iamFeatures.ResourcePermissionsAPI {
		if restConfigProvider != nil {
			builder.resourcePermissions = rpclient.New(rpclient.FromRestConfig(restConfigProvider), dashv1.DashboardResourceInfo.GroupVersionResource().GroupResource())
		}
	}

	if reg != nil {
		reg.MustRegister(builder)
	}
	migration.Initialize(&datasourceIndexProvider{
		datasourceService: datasourceService,
	}, &libraryElementIndexProvider{
		libraryElementService: libraryPanels,
	}, cfg.DashboardSchemaMigrationCacheTTL)

	// For single-tenant deployments (indicated by StackID), preload the cache in the background
	if cfg.StackID != "" {
		// Single namespace for cloud stack
		stackID, err := strconv.ParseInt(cfg.StackID, 10, 64)
		if err == nil {
			var nsInfo authlib.NamespaceInfo
			nsInfo, err = authlib.ParseNamespace(authlib.CloudNamespaceFormatter(stackID))
			if err == nil {
				migration.PreloadCacheInBackground([]authlib.NamespaceInfo{nsInfo})
			}
		}
		if err != nil {
			logging.DefaultLogger.Error("failed to parse namespace for cache preloading", "stackId", cfg.StackID, "err", err)
		}
	}

	apiregistration.RegisterAPI(builder)
	return builder
}

func NewAPIService(ac authlib.AccessClient, folderClientProvider client.K8sHandlerProvider, datasourceProvider schemaversion.DataSourceIndexProvider, libraryElementProvider schemaversion.LibraryElementIndexProvider, resourcePermissions *rpclient.Client, search *SearchHandler, unified resource.ResourceClient, settingService settingservice.Service, lifecycleExtras DashboardLifecycleExtras, notebookDeleteExtras NotebookDeleteExtras) *DashboardsAPIBuilder {
	migration.Initialize(datasourceProvider, libraryElementProvider, migration.DefaultCacheTTL)
	// The handler is built by the caller, so the standalone path has to wire the lifecycle in as well.
	if search != nil {
		search.lifecycleExtras = lifecycleExtras
	}
	b := &DashboardsAPIBuilder{
		minRefreshInterval:   defaultMinRefreshInterval,
		settingService:       settingService,
		accessClient:         ac,
		lifecycleExtras:      lifecycleExtras,
		notebookDeleteExtras: notebookDeleteExtras,
		dashboardService:     &dashsvc.DashboardServiceImpl{}, // for validation helpers only
		folderClientProvider: folderClientProvider,
		resourcePermissions:  resourcePermissions,
		search:               search,
		// The resource client doubles as the search index client used to enforce
		// deprecatedInternalID uniqueness (StorageOptions.Index). Without it,
		// ensureSingleDeprecatedInternalID is skipped and duplicate IDs slip through.
		unified:           unified,
		isStandalone:      true,
		conversionMetrics: conversion.NewMetrics(),
	}
	return b
}

func (b *DashboardsAPIBuilder) Describe(ch chan<- *prometheus.Desc) {
	b.conversionMetrics.Describe(ch)
}

func (b *DashboardsAPIBuilder) Collect(ch chan<- prometheus.Metric) {
	b.conversionMetrics.Collect(ch)
}

func (b *DashboardsAPIBuilder) GetGroupVersions() []schema.GroupVersion {
	return []schema.GroupVersion{
		dashv2.DashboardResourceInfo.GroupVersion(),
		dashv2beta1.DashboardResourceInfo.GroupVersion(),
		dashv2alpha1.DashboardResourceInfo.GroupVersion(),
		dashv0.DashboardResourceInfo.GroupVersion(),
		dashv1.DashboardResourceInfo.GroupVersion(),
		dashv1beta1.DashboardResourceInfo.GroupVersion(),
	}
}

func (b *DashboardsAPIBuilder) InstallSchema(scheme *runtime.Scheme) error {
	if b.homeDashboard != nil {
		b.homeDashboard.RegisterSchema(scheme)
	}
	b.scheme = scheme
	if err := dashv0.AddToScheme(scheme); err != nil {
		return err
	}
	if err := dashv1beta1.AddToScheme(scheme); err != nil {
		return err
	}
	if err := dashv1.AddToScheme(scheme); err != nil {
		return err
	}
	if err := dashv2alpha1.AddToScheme(scheme); err != nil {
		return err
	}

	if err := dashv2beta1.AddToScheme(scheme); err != nil {
		return err
	}

	if err := dashv2.AddToScheme(scheme); err != nil {
		return err
	}

	hub := schema.GroupVersion{Group: dashv0.GROUP, Version: runtime.APIVersionInternal}
	for _, info := range []utils.ResourceInfo{
		dashv0.DashboardResourceInfo,
		dashv0.LibraryPanelResourceInfo,
		dashv1.DashboardResourceInfo,
		dashv2alpha1.DashboardResourceInfo,
		dashv2beta1.DashboardResourceInfo,
		dashv2beta1.VariableResourceInfo,
		dashv2beta1.NotebookResourceInfo,
		dashv2beta1.DashboardPreferencesResourceInfo,
		dashv2.DashboardResourceInfo,
		dashv2.VariableResourceInfo,
	} {
		gvk := info.GroupVersionKind()
		scheme.AddKnownTypeWithName(hub.WithKind(gvk.Kind+gvk.Version), info.NewFunc())
	}

	for _, gvk := range []schema.GroupVersionKind{
		dashv2beta1.VariableResourceInfo.GroupVersionKind(),
		dashv2.VariableResourceInfo.GroupVersionKind(),
	} {
		if err := scheme.AddFieldLabelConversionFunc(gvk, variableFieldLabelConversion); err != nil {
			return err
		}
	}

	// Register the explicit conversions
	if err := conversion.RegisterConversions(scheme, migration.GetDataSourceIndexProvider(), migration.GetLibraryElementIndexProvider(), b.conversionMetrics); err != nil {
		return err
	}
	if err := registerLibraryPanelConversions(scheme); err != nil {
		return err
	}

	// Register field label conversion for Snapshot to enable spec.deleteKey field selector
	if err := scheme.AddFieldLabelConversionFunc(
		dashv0.SnapshotResourceInfo.GroupVersion().WithKind("Snapshot"),
		func(label, value string) (string, string, error) {
			switch label {
			case "metadata.name", "metadata.namespace", "spec.deleteKey":
				return label, value, nil
			default:
				return "", "", fmt.Errorf("field label not supported for Snapshot: %s", label)
			}
		},
	); err != nil {
		return err
	}

	return scheme.SetVersionPriority(b.GetGroupVersions()...)
}

func (b *DashboardsAPIBuilder) AllowedV0Alpha1Resources() []string {
	return []string{
		dashv0.DashboardKind().Plural(),
		dashv0.LIBRARY_PANEL_RESOURCE,
		dashv0.SNAPSHOT_RESOURCE,
	}
}

// Validate validates dashboard operations for the apiserver
func (b *DashboardsAPIBuilder) Validate(ctx context.Context, a admission.Attributes, o admission.ObjectInterfaces) (err error) {
	op := a.GetOperation()

	switch a.GetResource().Resource {
	case dashv0.DASHBOARD_RESOURCE:
		if a.GetName() == home.DASHBOARD_NAME && op != admission.Connect {
			return fmt.Errorf("no operations are allowed on the home dashboard")
		}

		if op == admission.Create || op == admission.Update {
			if err := b.lifecycle().Validate(ctx, a); err != nil {
				return err
			}
		}

		// Handle different operations
		switch op {
		case admission.Delete:
			return b.validateDelete(ctx, a)
		case admission.Create:
			return b.validateCreate(ctx, a, o)
		case admission.Update:
			return b.validateUpdate(ctx, a, o)
		case admission.Connect:
			return nil
		}

	case dashv0.LIBRARY_PANEL_RESOURCE:
		switch op {
		case admission.Create, admission.Update, admission.Delete:
			return b.validateLibraryPanelAccess(ctx, a)
		default:
			return nil
		}
	case dashv0.SNAPSHOT_RESOURCE:
		return nil // OK for now
	// Reachability invariant: variable storage is always registered, but
	// FlagGrafanaDashboardGlobalVariables is gated per request in GetAuthorizer.
	// When the feature is disabled the authorizer denies the request (403)
	// before admission runs, so this case only fires when global variables
	// are enabled.
	case dashv2beta1.VariableResourceInfo.GroupVersionResource().Resource:
		switch op {
		case admission.Create:
			return b.validateVariableCreate(ctx, a)
		case admission.Update:
			return b.validateVariableUpdate(ctx, a)
		case admission.Delete:
			return b.validateVariableDelete(ctx, a)
		case admission.Connect:
			return nil
		}
	// Reachability invariant: notebook storage is always registered, but
	// FlagDashboardNotebooks is gated per request in GetAuthorizer. When the
	// feature is disabled the authorizer denies the request (403) before
	// admission runs, so this case only fires when notebooks are enabled.
	// Create/Update enforce the notebook-only layout, and Update refuses user
	// edits to a notebook being deleted; delete/connect need no validation.
	case dashv2beta1.NotebookResourceInfo.GroupVersionResource().Resource:
		switch op {
		case admission.Create, admission.Update:
			notebook, ok := a.GetObject().(*dashv2beta1.Notebook)
			if !ok {
				return fmt.Errorf("expected notebook")
			}
			if old, ok := a.GetOldObject().(*dashv2beta1.Notebook); ok && op == admission.Update {
				if err := validateTerminatingNotebookUpdate(ctx, old); err != nil {
					return err
				}
			}
			return validateNotebook(notebook)
		default:
			return nil // delete/connect need no validation
		}
	// Reachability invariant: dashboard preferences storage is always registered, but
	// FlagGrafanaDashboardPreferences is enforced per request in GetAuthorizer. With
	// the flag off no identity may create or update, so the create and update
	// checks only run when the feature is enabled. A delete is not checked: it
	// must still work once the folder is gone, and for the service identities
	// that clean up folder and user preferences.
	case dashv2beta1.DashboardPreferencesResourceInfo.GroupVersionResource().Resource:
		switch op {
		case admission.Create:
			return b.validateDashboardPreferencesCreate(ctx, a)
		case admission.Update:
			return b.validateDashboardPreferencesUpdate(ctx, a)
		default:
			return nil
		}
	}

	return fmt.Errorf("unsupported validation: %+v", a.GetResource())
}

func (b *DashboardsAPIBuilder) validateLibraryPanelAccess(ctx context.Context, a admission.Attributes) error {
	var obj runtime.Object
	var verb string
	switch a.GetOperation() {
	case admission.Create:
		obj = a.GetObject()
		verb = utils.VerbCreate
	case admission.Update:
		oldObj := a.GetOldObject()
		if oldObj == nil {
			return fmt.Errorf("existing library panel object is required for %s authorization", utils.VerbUpdate)
		}
		return b.authorizeLibraryPanelUpdate(ctx, oldObj, a.GetObject(), a.GetNamespace())
	case admission.Delete:
		obj = a.GetOldObject()
		verb = utils.VerbDelete
	default:
		return nil
	}
	if obj == nil {
		return fmt.Errorf("library panel object is required for %s authorization", verb)
	}
	return b.authorizeLibraryPanel(ctx, obj, verb, a.GetNamespace())
}

// authorizeLibraryPanelUpdate requires write access to the existing panel and,
// when an update changes its name or folder, create access to the destination.
// Keeping this in one helper lets admission and the standalone storage boundary
// enforce identical move semantics.
func (b *DashboardsAPIBuilder) authorizeLibraryPanelUpdate(ctx context.Context, oldObj, newObj runtime.Object, namespace string) error {
	if oldObj == nil || newObj == nil {
		return fmt.Errorf("both existing and updated library panel objects are required for %s authorization", utils.VerbUpdate)
	}
	if err := b.authorizeLibraryPanel(ctx, oldObj, utils.VerbUpdate, namespace); err != nil {
		return err
	}

	oldName, oldFolder, err := libraryPanelAuthorizationTarget(oldObj)
	if err != nil {
		return err
	}
	newName, newFolder, err := libraryPanelAuthorizationTarget(newObj)
	if err != nil {
		return err
	}
	if oldName == newName && oldFolder == newFolder {
		return nil
	}
	return b.authorizeLibraryPanel(ctx, newObj, utils.VerbCreate, namespace)
}

func (b *DashboardsAPIBuilder) authorizeLibraryPanel(ctx context.Context, obj runtime.Object, verb, namespace string) error {
	name, folderUID, err := libraryPanelAuthorizationTarget(obj)
	if err != nil {
		return err
	}

	user, err := identity.GetRequester(ctx)
	if err != nil {
		return fmt.Errorf("get requester for library panel authorization: %w", err)
	}
	gvr := dashv0.LibraryPanelResourceInfo.GroupVersionResource()
	resp, err := b.accessClient.Check(ctx, user, authlib.CheckRequest{
		Verb:      verb,
		Group:     gvr.Group,
		Resource:  gvr.Resource,
		Namespace: namespace,
		Name:      name,
	}, folderUID)
	if err != nil {
		return err
	}
	if !resp.Allowed {
		return apierrors.NewForbidden(gvr.GroupResource(), name, errors.New("access denied"))
	}
	return nil
}

func libraryPanelAuthorizationTarget(obj runtime.Object) (string, string, error) {
	accessor, err := utils.MetaAccessor(obj)
	if err != nil {
		return "", "", fmt.Errorf("get library panel metadata for authorization: %w", err)
	}
	folderUID := accessor.GetFolder()
	if folderUID == "" {
		folderUID = accesscontrol.GeneralFolderUID
	}
	return accessor.GetName(), folderUID, nil
}

// validateLibraryPanelDelete keeps the direct App Platform API consistent with
// the legacy API: dashboards must not be left with a dangling library-panel
// reference. The standalone service has no legacy DashboardService, so query the
// unified search index at the storage boundary before deleting.
func (b *DashboardsAPIBuilder) validateLibraryPanelDelete(ctx context.Context, name, namespace string) error {
	if b.unified == nil {
		return fmt.Errorf("unified resource client is required for library panel delete validation")
	}
	key, err := resource.AsResourceKey(namespace, dashv0.DASHBOARD_RESOURCE)
	if err != nil {
		return apierrors.NewBadRequest(err.Error())
	}
	// This referential-integrity check must include dashboards the requester
	// cannot list; otherwise deleting a panel could leave hidden dashboards with
	// dangling references.
	searchCtx := identity.WithServiceIdentityForSingleNamespaceContext(ctx, namespace)
	result, err := b.unified.Search(searchCtx, &resourcepb.ResourceSearchRequest{
		Options: &resourcepb.ListOptions{
			Key: key,
			Fields: []*resourcepb.Requirement{{
				Key:      builders.DASHBOARD_LIBRARY_PANEL_REFERENCE,
				Operator: string(selection.Equals),
				Values:   []string{name},
			}},
		},
		Fields:       []string{resource.SEARCH_FIELD_NAME}, // Avoid default fields; only TotalHits is used.
		Limit:        1,
		ResultFormat: resourcepb.ResourceSearchRequest_FIELD_VALUES,
	})
	if err != nil {
		return resource.StatusErrorFromGRPC(err)
	}
	if result.GetTotalHits() > 0 {
		return apierrors.NewForbidden(
			dashv0.LibraryPanelResourceInfo.GroupVersionResource().GroupResource(),
			name,
			libraryelementsmodel.ErrLibraryElementHasConnections,
		)
	}
	return nil
}

func (b *DashboardsAPIBuilder) validateLibraryPanelFolder(ctx context.Context, obj runtime.Object) error {
	if auth, ok := authlib.AuthInfoFrom(ctx); ok && identity.IsProvisioningServiceIdentity(auth) {
		accessor, err := utils.MetaAccessor(obj)
		if err != nil {
			return err
		}
		manager, managed := accessor.GetManagerProperties()
		// Provisioning creates repository folders before their resources, but its folder client
		// can use a different storage view than this validation hook. Avoid rejecting a managed
		// resource when the newly created folder is not visible here yet.
		if managed && manager.Kind == utils.ManagerKindRepo && manager.Identity != "" {
			return nil
		}
	}
	_, folderUID, err := libraryPanelAuthorizationTarget(obj)
	if err != nil {
		return err
	}
	if folderUID == accesscontrol.GeneralFolderUID {
		return nil
	}
	ns, err := request.NamespaceInfoFrom(ctx, false)
	if err != nil {
		return err
	}
	_, err = b.validateFolderExists(ctx, folderUID, ns.OrgID)
	return err
}

// validateDelete checks if a dashboard can be deleted
func (b *DashboardsAPIBuilder) validateDelete(ctx context.Context, a admission.Attributes) error {
	obj := a.GetOperationOptions()
	deleteOptions, ok := obj.(*metav1.DeleteOptions)
	if !ok {
		return fmt.Errorf("expected v1.DeleteOptions")
	}

	// Skip validation for forced deletions (grace period = 0)
	if deleteOptions.GracePeriodSeconds != nil && *deleteOptions.GracePeriodSeconds == 0 {
		return nil
	}
	// Skip validation for DeleteCollection requests (DELETE .../dashboards)
	if a.GetName() == "" {
		return nil
	}

	accessor, err := utils.MetaAccessor(a.GetOldObject())
	if err != nil {
		return fmt.Errorf("delete hook failed to get meta accessor: %w", err)
	}

	mgr, managed := accessor.GetManagerProperties()
	if managed && mgr.Kind == utils.ManagerKindClassicFP { //nolint:staticcheck
		return apierrors.NewBadRequest(dashboards.ErrDashboardCannotDeleteProvisionedDashboard.Reason)
	}

	if identity.IsRegisteredManagerKind(mgr.Kind) {
		auth, _ := authlib.AuthInfoFrom(ctx)
		if err := identity.CheckRegisteredKindAssignment(auth, accessor); err != nil {
			return apierrors.NewBadRequest(dashboards.ErrDashboardCannotDeleteProvisionedDashboard.Reason)
		}
	}

	return nil
}

// validateCreate validates dashboard creation
func (b *DashboardsAPIBuilder) validateCreate(ctx context.Context, a admission.Attributes, o admission.ObjectInterfaces) error {
	// Get the dashboard object
	dashObj := a.GetObject()

	title, refresh, err := getDashboardProperties(dashObj)
	if err != nil {
		return fmt.Errorf("error extracting dashboard properties: %w", err)
	}

	accessor, err := utils.MetaAccessor(dashObj)
	if err != nil {
		return fmt.Errorf("error getting meta accessor: %w", err)
	}

	// Basic validations
	if err := b.dashboardService.ValidateBasicDashboardProperties(title, accessor.GetName(), accessor.GetMessage()); err != nil {
		return apierrors.NewBadRequest(err.Error())
	}

	// Validate refresh interval
	if err := b.validateRefreshInterval(ctx, a.GetNamespace(), refresh); err != nil {
		return apierrors.NewBadRequest(err.Error())
	}

	// Validate tags
	if err := validateDashboardTags(dashObj); err != nil {
		return apierrors.NewBadRequest(err.Error())
	}

	// Check that the we are not sending v2 objects to v0|v1
	if err := validateNotV2Object(dashObj); err != nil {
		return apierrors.NewBadRequest(err.Error())
	}

	id, err := identity.GetRequester(ctx)
	if err != nil {
		return fmt.Errorf("error getting requester: %w", err)
	}

	// Validate folder access permissions and existence if specified
	if !a.IsDryRun() {
		if !folder.IsRootFolderUID(accessor.GetFolder()) {
			if err := b.verifyFolderAccessPermissions(ctx, id, accessor.GetFolder()); err != nil {
				return err
			}
			if _, err := b.validateFolderExists(ctx, accessor.GetFolder(), id.GetOrgID()); err != nil {
				return err
			}
		} else if isV2Dashboard(dashObj) && b.accessClient != nil {
			// The root folder has no folder object to verify, so otherwise only storage rejects a root
			// create, with a 403 that carries no reason or message. v2 is what the dashboard editor
			// saves through, so check it here and give it the same Forbidden as any other folder.
			if err := b.checkDashboardCreateInFolder(ctx, id, a.GetNamespace(), accessor.GetFolder()); err != nil {
				return err
			}
		}
	}

	// Validate quota
	if !b.isStandalone && !a.IsDryRun() {
		params := &quota.ScopeParameters{}
		params.OrgID = id.GetOrgID()
		internalId, err := id.GetInternalID()
		if err == nil {
			params.UserID = internalId
		}

		quotaReached, err := b.QuotaService.CheckQuotaReached(ctx, dashboards.QuotaTargetSrv, params)
		if err != nil && !errors.Is(err, quota.ErrDisabled) {
			return err
		}
		if quotaReached {
			return apierrors.NewForbidden(dashv1.DashboardResourceInfo.GroupResource(), a.GetName(), dashboards.ErrQuotaReached)
		}
	}

	return nil
}

// validateUpdate validates dashboard updates
func (b *DashboardsAPIBuilder) validateUpdate(ctx context.Context, a admission.Attributes, o admission.ObjectInterfaces) error {
	// Get the new and old dashboards
	newDashObj := a.GetObject()
	oldDashObj := a.GetOldObject()

	title, refresh, err := getDashboardProperties(newDashObj)
	if err != nil {
		return fmt.Errorf("error extracting dashboard properties: %w", err)
	}

	oldAccessor, err := utils.MetaAccessor(oldDashObj)
	if err != nil {
		return fmt.Errorf("error getting old dash meta accessor: %w", err)
	}

	newAccessor, err := utils.MetaAccessor(newDashObj)
	if err != nil {
		return fmt.Errorf("error getting new dash meta accessor: %w", err)
	}

	// storage will set it to the previous value if not set
	id := newAccessor.GetDeprecatedInternalID()                 // nolint:staticcheck
	if id != 0 && oldAccessor.GetDeprecatedInternalID() != id { // nolint:staticcheck
		return apierrors.NewBadRequest("cannot change the ID of a dashboard. set the label grafana.app/deprecatedInternalID to the previous value")
	}

	// Parse namespace for old dashboard
	nsInfo, err := authlib.ParseNamespace(oldAccessor.GetNamespace())
	if err != nil {
		return fmt.Errorf("failed to parse namespace: %w", err)
	}

	// Basic validations
	if err := b.dashboardService.ValidateBasicDashboardProperties(title, newAccessor.GetName(), newAccessor.GetMessage()); err != nil {
		return apierrors.NewBadRequest(err.Error())
	}

	// Validate tags
	if err := validateDashboardTags(newDashObj); err != nil {
		return apierrors.NewBadRequest(err.Error())
	}

	// Without this, an update stores a v2 spec as a v1 dashboard with no panels, which renders blank
	if err := validateNotV2Object(newDashObj); err != nil {
		return apierrors.NewBadRequest(err.Error())
	}

	// Validate folder existence if specified and changed
	if !a.IsDryRun() && newAccessor.GetFolder() != oldAccessor.GetFolder() && !folder.IsRootFolderUID(newAccessor.GetFolder()) {
		id, err := identity.GetRequester(ctx)
		if err != nil {
			return fmt.Errorf("error getting requester: %w", err)
		}

		if err := b.verifyFolderAccessPermissions(ctx, id, newAccessor.GetFolder()); err != nil {
			return err
		}

		if _, err := b.validateFolderExists(ctx, newAccessor.GetFolder(), nsInfo.OrgID); err != nil {
			return apierrors.NewNotFound(folders.FolderResourceInfo.GroupResource(), newAccessor.GetFolder())
		}
	}

	// Storage writes the root folder as "general", so normalize it before the access checks as well.
	oldFolderUID := folder.ToLegacyFolderUID(oldAccessor.GetFolder())
	newFolderUID := folder.ToLegacyFolderUID(newAccessor.GetFolder())
	// Validate that a move between folders does not raise user's permission on the dashboard.
	if newFolderUID != oldFolderUID {
		if err := b.checkMoveAccess(ctx, a.GetNamespace(), newAccessor.GetName(), oldFolderUID, newFolderUID); err != nil {
			return err
		}
	}

	// Validate refresh interval
	if err := b.validateRefreshInterval(ctx, a.GetNamespace(), refresh); err != nil {
		return apierrors.NewBadRequest(err.Error())
	}

	return nil
}

func (b *DashboardsAPIBuilder) validateVariableCreate(ctx context.Context, a admission.Attributes) error {
	spec, err := variableSpecOf(a.GetObject())
	if err != nil {
		return err
	}

	if err := validateVariable(spec); err != nil {
		return apierrors.NewBadRequest(err.Error())
	}

	accessor, err := utils.MetaAccessor(a.GetObject())
	if err != nil {
		return fmt.Errorf("error getting variable meta accessor: %w", err)
	}

	folderUID := accessor.GetFolder()
	if err := validateVariableMetadataName(accessor.GetName(), getVariableName(spec), folderUID); err != nil {
		return apierrors.NewBadRequest(err.Error())
	}

	if err := b.validateVariableMutationPermissions(ctx, a, folderUID, ActionVariablesCreate); err != nil {
		return err
	}

	if !a.IsDryRun() && !folder.IsRootFolderUID(folderUID) {
		id, err := identity.GetRequester(ctx)
		if err != nil {
			return fmt.Errorf("error getting requester: %w", err)
		}

		if _, err := b.validateFolderExists(ctx, folderUID, id.GetOrgID()); err != nil {
			return err
		}
	}

	return nil
}

func (b *DashboardsAPIBuilder) validateVariableUpdate(ctx context.Context, a admission.Attributes) error {
	newSpec, err := variableSpecOf(a.GetObject())
	if err != nil {
		return err
	}

	oldSpec, err := variableSpecOf(a.GetOldObject())
	if err != nil {
		return fmt.Errorf("old variable: %w", err)
	}

	if err := validateVariable(newSpec); err != nil {
		return apierrors.NewBadRequest(err.Error())
	}

	oldAccessor, err := utils.MetaAccessor(a.GetOldObject())
	if err != nil {
		return fmt.Errorf("error getting old variable meta accessor: %w", err)
	}

	newAccessor, err := utils.MetaAccessor(a.GetObject())
	if err != nil {
		return fmt.Errorf("error getting new variable meta accessor: %w", err)
	}

	if getVariableName(newSpec) != getVariableName(oldSpec) {
		return apierrors.NewBadRequest("spec.spec.name cannot be changed; delete the variable and create a new one")
	}

	if folder.ToLegacyFolderUID(newAccessor.GetFolder()) != folder.ToLegacyFolderUID(oldAccessor.GetFolder()) {
		return apierrors.NewBadRequest("folder scope cannot be changed; delete the variable and create a new one")
	}

	return b.validateVariableMutationPermissions(ctx, a, oldAccessor.GetFolder(), ActionVariablesWrite)
}

func (b *DashboardsAPIBuilder) validateVariableDelete(ctx context.Context, a admission.Attributes) error {
	obj := a.GetOldObject()
	if obj == nil {
		obj = a.GetObject()
	}
	if _, err := variableSpecOf(obj); err != nil {
		return err
	}

	accessor, err := utils.MetaAccessor(obj)
	if err != nil {
		return fmt.Errorf("error getting variable meta accessor: %w", err)
	}

	return b.validateVariableMutationPermissions(ctx, a, accessor.GetFolder(), ActionVariablesDelete)
}

// validateVariableMutationPermissions authorizes variable create/update/delete via
// variables:* RBAC actions scoped to the target folder (general/root when empty).
// Embedded Grafana uses classic Evaluate. Standalone uses accessClient.Check
// (same pattern as library panels); user variables:* still map through the
// authz mapper.
func (b *DashboardsAPIBuilder) validateVariableMutationPermissions(ctx context.Context, a admission.Attributes, folderUID string, action string) error {
	requester, err := identity.GetRequester(ctx)
	if err != nil {
		return apierrors.NewForbidden(dashv2beta1.VariableResourceInfo.GroupResource(), "", fmt.Errorf("valid user is required"))
	}

	if b.accessControl != nil {
		folderScope := variableFolderScope(folderUID)
		ok, err := b.accessControl.Evaluate(ctx, requester, accesscontrol.EvalPermission(action, folderScope))
		if err != nil {
			// FolderUIDScopeResolver errors when the parent is gone. Treat that as
			// a failed scope check rather than leaking a resolver error.
			if !isFolderNotFound(err) {
				return err
			}
			ok = false
		}
		if ok {
			return nil
		}

		return apierrors.NewForbidden(dashv2beta1.VariableResourceInfo.GroupResource(), "", fmt.Errorf("access denied to %s variables", action))
	}

	if b.accessClient == nil {
		return apierrors.NewForbidden(dashv2beta1.VariableResourceInfo.GroupResource(), "", fmt.Errorf("access control is not configured"))
	}

	verb := variableMutationVerb(action)
	if verb == "" {
		return apierrors.NewForbidden(dashv2beta1.VariableResourceInfo.GroupResource(), "", fmt.Errorf("unsupported action %s", action))
	}

	checkFolder := folderUID
	if checkFolder == "" {
		checkFolder = accesscontrol.GeneralFolderUID
	}

	gvr := dashv2beta1.VariableResourceInfo.GroupVersionResource()
	resp, err := b.accessClient.Check(ctx, requester, authlib.CheckRequest{
		Verb:      verb,
		Group:     gvr.Group,
		Resource:  gvr.Resource,
		Namespace: a.GetNamespace(),
		Name:      a.GetName(),
	}, checkFolder)
	if err != nil {
		return err
	}
	if !resp.Allowed {
		return apierrors.NewForbidden(dashv2beta1.VariableResourceInfo.GroupResource(), a.GetName(), fmt.Errorf("access denied to %s variables", action))
	}
	return nil
}

func variableMutationVerb(action string) string {
	switch action {
	case ActionVariablesCreate:
		return utils.VerbCreate
	case ActionVariablesWrite:
		return utils.VerbUpdate
	case ActionVariablesDelete:
		return utils.VerbDelete
	default:
		return ""
	}
}

// validateFolderExists checks if a folder exists
func (b *DashboardsAPIBuilder) validateFolderExists(ctx context.Context, folderUID string, orgID int64) (*unstructured.Unstructured, error) {
	ns, err := request.NamespaceInfoFrom(ctx, false)
	if err != nil {
		return nil, err
	}
	if b.folderClientProvider == nil {
		return nil, fmt.Errorf("folder client provider is not configured")
	}
	folderClient := b.folderClientProvider.GetOrCreateHandler(ns.Value)
	if folderClient == nil {
		return nil, fmt.Errorf("folder client handler is not configured for namespace %q", ns.Value)
	}
	folder, err := folderClient.Get(ctx, folderUID, orgID, metav1.GetOptions{})
	// Check if the error is a context deadline exceeded error
	if err != nil {
		// historically, we returned a more verbose error with folder name when its not found, below just keeps that behavior
		if apierrors.IsNotFound(err) {
			return nil, apierrors.NewNotFound(folders.FolderResourceInfo.GroupResource(), folderUID)
		}

		return nil, err
	}

	return folder, nil
}

// getDashboardProperties extracts title and refresh interval from any dashboard version
func getDashboardProperties(obj runtime.Object) (string, string, error) {
	var title, refresh string

	// Extract properties based on the object's type
	switch d := obj.(type) {
	case *dashv0.Dashboard:
		title = d.Spec.GetNestedString(dashboardSpecTitle)
		refresh = d.Spec.GetNestedString(dashboardSpecRefreshInterval)
	case *dashv1.Dashboard:
		title = d.Spec.GetNestedString(dashboardSpecTitle)
		refresh = d.Spec.GetNestedString(dashboardSpecRefreshInterval)
	case *dashv2alpha1.Dashboard:
		title = d.Spec.Title
		refresh = d.Spec.TimeSettings.AutoRefresh
	case *dashv2beta1.Dashboard:
		title = d.Spec.Title
		refresh = d.Spec.TimeSettings.AutoRefresh
	case *dashv2.Dashboard:
		title = d.Spec.Title
		refresh = d.Spec.TimeSettings.AutoRefresh
	default:
		return "", "", fmt.Errorf("unsupported dashboard version: %T", obj)
	}

	return title, refresh, nil
}

func isV2Dashboard(obj runtime.Object) bool {
	switch obj.(type) {
	case *dashv2alpha1.Dashboard, *dashv2beta1.Dashboard, *dashv2.Dashboard:
		return true
	default:
		return false
	}
}

// validateNotV2Object rejects v0 and v1 dashboards whose spec has v2 top-level fields (elements, layout)
func validateNotV2Object(obj runtime.Object) error {
	var spec map[string]any

	switch d := obj.(type) {
	case *dashv0.Dashboard:
		spec = d.Spec.Object
	case *dashv1.Dashboard:
		spec = d.Spec.Object
	default:
		return nil
	}

	if dashboards.LooksLikeV2Spec(spec) {
		// nolint:staticcheck ST1005
		return fmt.Errorf(dashboards.LooksLikeV2SpecMessage)
	}
	return nil
}

// validateDashboardTags validates that all dashboard tags are within the maximum length
func validateDashboardTags(obj runtime.Object) error {
	var tags []string

	switch d := obj.(type) {
	case *dashv0.Dashboard:
		tags = d.Spec.GetNestedStringSlice("tags")
	case *dashv1.Dashboard:
		tags = d.Spec.GetNestedStringSlice("tags")
	case *dashv2alpha1.Dashboard:
		tags = d.Spec.Tags
	case *dashv2beta1.Dashboard:
		tags = d.Spec.Tags
	case *dashv2.Dashboard:
		tags = d.Spec.Tags
	default:
		return fmt.Errorf("unsupported dashboard version: %T", obj)
	}

	for _, tag := range tags {
		if len(tag) > 50 {
			return dashboards.ErrDashboardTagTooLong
		}
	}

	return nil
}

// dashboardStorageOpts are the unified storage options every dashboard version
// shares. storageForVersion pairs them with the GVK of the version it installs,
// so each version persists as itself rather than as whichever registration the
// scheme happened to report first (v1beta1 and v1 share one Go type).
func (b *DashboardsAPIBuilder) dashboardStorageOpts() apistore.StorageOptions {
	storageOpts := apistore.StorageOptions{
		Index:                b.unified,
		DeprecatedInternalID: apistore.DeprecatedID_Required,
		EnableFolderSupport:  true,
	}

	// Standalone, or embedded with the flag on, uses the App Platform setter; else the legacy one.
	if b.isStandalone || b.iamFeatures.ResourcePermissionsAPI {
		storageOpts.Permissions = b.setDefaultDashboardPermissions
	} else {
		storageOpts.Permissions = b.dashboardPermissions.SetDefaultPermissionsAfterCreate
	}
	return storageOpts
}

// libraryPanelStorageOpts configures library panel storage.
//
// Library panels live inside folders, so the unified storage backend must accept the
// grafana.app/folder annotation. Without it they default to EnableFolderSupport=false
// and any folder-scoped write (e.g. provisioning syncing a panel into a managed folder)
// is rejected with "folders are not supported". The folder is optional (panels may live
// at the root), so RequireFolder stays false.
func (b *DashboardsAPIBuilder) libraryPanelStorageOpts() apistore.StorageOptions {
	deprecatedID := apistore.DeprecatedID_None
	if !b.isStandalone {
		// The embedded dual writer copies the legacy SQL ID into unified storage.
		deprecatedID = apistore.DeprecatedID_Optional
	}
	return apistore.StorageOptions{
		Index:                b.unified,
		EnableFolderSupport:  true,
		DeprecatedInternalID: deprecatedID,
	}
}

// variableStorageOpts configures global variable storage: the folder annotation
// is accepted but not required, so a variable may sit in a folder or at the root.
func variableStorageOpts() apistore.StorageOptions {
	return apistore.StorageOptions{
		EnableFolderSupport: true,
	}
}

// notebookStorageOpts configures notebook storage.
//
// EnableFolderSupport is deliberately OFF for the MVP: notebook RBAC is a flat, org-wide
// grant (fixed:notebooks:reader/writer on notebooks:*, see pkg/api/accesscontrol.go), and
// there is no folder UI. If folder-scoped notebooks could exist (e.g. created via API or
// provisioning with a grafana.app/folder annotation), that wildcard would let every Viewer
// read them regardless of the folder's permissions. Forbidding a folder annotation keeps
// every notebook folderless, so the wildcard cannot bypass any folder ACL. Flip this back to
// true at GA, when a folder UI and folder-scoped notebook RBAC replace the flat grants.
func notebookStorageOpts() apistore.StorageOptions {
	return apistore.StorageOptions{
		EnableFolderSupport: false,
	}
}

// dashboardPreferencesStorageOpts configures dashboard preferences storage.
//
// EnableFolderSupport is off because the folder tier is not content of its folder: it names the folder
// (folder-<uid>) instead of carrying the grafana.app/folder annotation. Storage would hold an annotated
// object to its folder's rules, and a folder synced from a repository takes only that repository's
// objects, which dashboard preferences never are.
func dashboardPreferencesStorageOpts() apistore.StorageOptions {
	return apistore.StorageOptions{
		EnableFolderSupport: false,
	}
}

func snapshotStorageOpts() apistore.StorageOptions {
	return apistore.StorageOptions{EnableInlineBlobs: true}
}

func (b *DashboardsAPIBuilder) UpdateAPIGroupInfo(apiGroupInfo *genericapiserver.APIGroupInfo, opts builder.APIGroupOptions) error {
	// v0alpha1
	if err := b.storageForVersion(apiGroupInfo, opts,
		dashv0.DashboardResourceInfo,
		&dashv0.LibraryPanelResourceInfo,
		&dashv0.SnapshotResourceInfo,
		func(obj runtime.Object, access *internal.DashboardAccess) (v runtime.Object, err error) {
			dto := &dashv0.DashboardWithAccessInfo{}
			dash, ok := obj.(*dashv0.Dashboard)
			if ok {
				dto.Dashboard = *dash
			}
			if access != nil {
				err = b.scheme.Convert(access, &dto.Access, nil)
			}
			return dto, err
		}); err != nil {
		return err
	}

	// v1beta1
	if err := b.storageForVersion(apiGroupInfo, opts,
		dashv1beta1.DashboardResourceInfo,
		nil, // do not register library panel
		nil,
		func(obj runtime.Object, access *internal.DashboardAccess) (v runtime.Object, err error) {
			dto := &dashv1beta1.DashboardWithAccessInfo{}
			dash, ok := obj.(*dashv1beta1.Dashboard)
			if ok {
				dto.Dashboard = *dash
			}
			if access != nil {
				err = b.scheme.Convert(access, &dto.Access, nil)
			}
			return dto, err
		}); err != nil {
		return err
	}

	alphaLibraryPanels := apiGroupInfo.VersionedResourcesStorageMap[dashv0.VERSION][dashv0.LIBRARY_PANEL_RESOURCE].(libraryPanelStorage)
	betaLibraryPanels := &libraryPanelBetaStorage{alpha: alphaLibraryPanels}
	var betaStorage rest.Storage = betaLibraryPanels
	if watcher, ok := alphaLibraryPanels.(rest.Watcher); ok {
		betaStorage = &libraryPanelBetaWatchStorage{libraryPanelBetaStorage: betaLibraryPanels, watcher: watcher}
	}
	apiGroupInfo.VersionedResourcesStorageMap[dashv1beta1.VERSION][dashv1beta1.LIBRARY_PANEL_RESOURCE] = betaStorage

	// v1 (identical schema to v1beta1, thin wrapper)
	if err := b.storageForVersion(apiGroupInfo, opts,
		dashv1.DashboardResourceInfo,
		nil, // do not register library panel
		nil,
		func(obj runtime.Object, access *internal.DashboardAccess) (v runtime.Object, err error) {
			dto := &dashv1.DashboardWithAccessInfo{}
			dash, ok := obj.(*dashv1.Dashboard)
			if ok {
				dto.Dashboard = *dash
			}
			if access != nil {
				err = b.scheme.Convert(access, &dto.Access, nil)
			}
			return dto, err
		}); err != nil {
		return err
	}

	// v2alpha1
	if err := b.storageForVersion(apiGroupInfo, opts,
		dashv2alpha1.DashboardResourceInfo,
		nil, // do not register library panel
		nil,
		func(obj runtime.Object, access *internal.DashboardAccess) (v runtime.Object, err error) {
			dto := &dashv2alpha1.DashboardWithAccessInfo{}
			dash, ok := obj.(*dashv2alpha1.Dashboard)
			if ok {
				dto.Dashboard = *dash
			}
			if access != nil {
				err = b.scheme.Convert(access, &dto.Access, nil)
			}
			return dto, err
		}); err != nil {
		return err
	}

	if err := b.storageForVersion(apiGroupInfo, opts,
		dashv2beta1.DashboardResourceInfo,
		nil, // do not register library panel
		nil,
		func(obj runtime.Object, access *internal.DashboardAccess) (v runtime.Object, err error) {
			dto := &dashv2beta1.DashboardWithAccessInfo{}
			dash, ok := obj.(*dashv2beta1.Dashboard)
			if ok {
				dto.Dashboard = *dash
			}
			if access != nil {
				err = b.scheme.Convert(access, &dto.Access, nil)
			}
			return dto, err
		}); err != nil {
		return err
	}

	// v2
	if err := b.storageForVersion(apiGroupInfo, opts,
		dashv2.DashboardResourceInfo,
		nil, // do not register library panel
		nil,
		func(obj runtime.Object, access *internal.DashboardAccess) (v runtime.Object, err error) {
			dto := &dashv2.DashboardWithAccessInfo{}
			dash, ok := obj.(*dashv2.Dashboard)
			if ok {
				dto.Dashboard = *dash
			}
			if access != nil {
				err = b.scheme.Convert(access, &dto.Access, nil)
			}
			return dto, err
		}); err != nil {
		return err
	}

	// Variable storage is always registered so FlagGrafanaDashboardGlobalVariables
	// can be evaluated per request (and targeted per tenant) via OpenFeature in the
	// authorizer, without requiring a restart. See GetAuthorizer.
	for _, info := range []utils.ResourceInfo{dashv2beta1.VariableResourceInfo, dashv2.VariableResourceInfo} {
		if err := registerVariableStorage(apiGroupInfo, opts, info); err != nil {
			return err
		}
	}

	// Notebook storage is always registered so FlagDashboardNotebooks can be
	// evaluated per request (and targeted per tenant) via OpenFeature in the
	// authorizer, without requiring a restart. See GetAuthorizer.
	nbStore, err := grafanaregistry.NewRegistryStore(opts.Scheme, dashv2beta1.NotebookResourceInfo,
		opts.StorageOptsGetterFor(dashv2beta1.NotebookResourceInfo, notebookStorageOpts()))
	if err != nil {
		return err
	}
	nbStore.DeleteStrategy = notebookDeleteStrategy{RESTDeleteStrategy: nbStore.DeleteStrategy}

	notebookStorage := apiGroupInfo.VersionedResourcesStorageMap[dashv2beta1.VERSION]
	notebookStorage[dashv2beta1.NotebookResourceInfo.StoragePath()] = newNotebookStore(nbStore, b.notebookDeleteExtras, b.accessClient)

	// Dashboard preferences storage is always registered so FlagGrafanaDashboardPreferences can be
	// evaluated per request; see GetAuthorizer.
	if err := b.registerDashboardPreferencesStorage(apiGroupInfo, opts); err != nil {
		return err
	}

	return nil
}

// registerVariableStorage serves Variable at one version. Every version shares the
// same objects in unified storage: each object keeps the version it was written
// in, and reading it at another version converts it through the scheme.
func registerVariableStorage(apiGroupInfo *genericapiserver.APIGroupInfo, opts builder.APIGroupOptions, info utils.ResourceInfo) error {
	store, err := grafanaregistry.NewRegistryStoreWithSelectableFields(
		opts.Scheme,
		info,
		opts.StorageOptsGetterFor(info, variableStorageOpts()),
		grafanaregistry.SelectableFieldsOptions{
			GetAttrs: VariableGetAttrs,
		},
	)
	if err != nil {
		return err
	}
	apiGroupInfo.VersionedResourcesStorageMap[info.GroupVersion().Version][info.StoragePath()] = store
	return nil
}

// Mirrors the notebook block; StorageOptsGetterFor stamps the GVK so objects aren't persisted as another kind.
func (b *DashboardsAPIBuilder) registerDashboardPreferencesStorage(apiGroupInfo *genericapiserver.APIGroupInfo, opts builder.APIGroupOptions) error {
	store, err := grafanaregistry.NewRegistryStore(opts.Scheme, dashv2beta1.DashboardPreferencesResourceInfo,
		opts.StorageOptsGetterFor(dashv2beta1.DashboardPreferencesResourceInfo, dashboardPreferencesStorageOpts()))
	if err != nil {
		return err
	}
	preferencesStorage := newDashboardPreferencesStorage(store, dashv2beta1.DashboardPreferencesResourceInfo.GroupVersionKind(), b.accessClient, b.accessControl, b.folderClientProvider)
	apiGroupInfo.VersionedResourcesStorageMap[dashv2beta1.VERSION][dashv2beta1.DashboardPreferencesResourceInfo.StoragePath()] = preferencesStorage
	b.dashboardPreferencesStorage = preferencesStorage
	return nil
}

func (b *DashboardsAPIBuilder) storageForVersion(
	apiGroupInfo *genericapiserver.APIGroupInfo,
	opts builder.APIGroupOptions,
	dashboards utils.ResourceInfo,
	libraryPanels *utils.ResourceInfo,
	snapshots *utils.ResourceInfo,
	newDTOFunc dtoBuilder,
) error {
	// Register the versioned storage
	storage := map[string]rest.Storage{}

	apiVersion := dashboards.GroupVersion().Version
	apiGroupInfo.VersionedResourcesStorageMap[apiVersion] = storage

	unified, err := grafanaregistry.NewRegistryStore(opts.Scheme, dashboards,
		opts.StorageOptsGetterFor(dashboards, b.dashboardStorageOpts()))
	if err != nil {
		return err
	}
	unified.AfterDelete = b.afterDelete
	unified.UpdateStrategy = dashboardUpdateStrategy{unified.UpdateStrategy, dashboards.GroupVersion().String()}

	if b.isStandalone {
		storage[dashboards.StoragePath()] = draftHidingStorage{Store: unified, lifecycleExtras: b.lifecycleExtras}
		storage[dashboards.StoragePath("dto")], err = NewDTOConnector(
			unified,
			b.unified,
			b.accessClient,
			newDTOFunc,
			nil, // no publicDashboardService in standalone mode
		)
		if err != nil {
			return err
		}

		// Standalone mode has no legacy SQL, so library panels are served from
		// unified storage directly (no dual writer).
		if libraryPanels != nil {
			// status.missing preserves legacy model fields that have no typed spec field.
			unifiedLibraryStore, storeErr := grafanaregistry.NewCompleteRegistryStore(opts.Scheme, *libraryPanels,
				opts.StorageOptsGetterFor(*libraryPanels, b.libraryPanelStorageOpts()))
			if storeErr != nil {
				return storeErr
			}
			storage[libraryPanels.StoragePath()] = newLibraryPanelAccessStorage(
				unifiedLibraryStore,
				b.authorizeLibraryPanel,
				b.authorizeLibraryPanelUpdate,
				b.validateLibraryPanelDelete,
				b.validateLibraryPanelFolder,
			)
		}

		return nil
	}

	storage[dashboards.StoragePath()] = dashboardStorageWrapper{
		Storage:                 unified,
		homeDashboard:           b.homeDashboard,
		apiVersion:              apiVersion,
		dashboardPermissionsSvc: b.dashboardPermissionsSvc,
		live:                    b.dashboardActivityChannel,
		iamFeatures:             b.iamFeatures,
		lifecycleExtras:         b.lifecycleExtras,
	}

	// Register the DTO endpoint that will consolidate all dashboard bits
	storage[dashboards.StoragePath("dto")], err = NewDTOConnector(
		storage[dashboards.StoragePath()].(rest.Getter),
		b.unified,
		b.accessClient,
		newDTOFunc,
		b.publicDashboardService,
	)
	if err != nil {
		return err
	}

	// Library panels - only v0alpha1
	if libraryPanels != nil {
		legacyLibraryStore := &LibraryPanelStore{
			Access:       b.legacy,
			ResourceInfo: *libraryPanels,
			service:      b.libraryPanels,
		}

		// status.missing preserves legacy model fields that have no typed spec field.
		unifiedLibraryStore, err := grafanaregistry.NewCompleteRegistryStore(opts.Scheme, *libraryPanels,
			opts.StorageOptsGetterFor(*libraryPanels, b.libraryPanelStorageOpts()))
		if err != nil {
			return err
		}
		libraryGr := libraryPanels.GroupResource()
		libraryStorage, err := opts.DualWriteBuilder(libraryGr, legacyLibraryStore, unifiedLibraryStore)
		if err != nil {
			return err
		}
		// The Kubernetes API bypasses the legacy HTTP route's write guard. Wrap the
		// mode-selected store so authorization remains enforced in every migration mode.
		storage[libraryPanels.StoragePath()] = newLibraryPanelAccessStorage(
			libraryStorage,
			b.authorizeLibraryPanel,
			b.authorizeLibraryPanelUpdate,
			b.validateLibraryPanelDelete,
			b.validateLibraryPanelFolder,
		)
	}

	// Snapshots - only v0alpha1
	if snapshots != nil && dashboards.GroupVersion().Version == "v0alpha1" {
		snapshotLegacyStore := &snapshot.SnapshotLegacyStore{
			ResourceInfo:          *snapshots,
			Service:               b.snapshotService,
			Namespacer:            b.namespacer,
			ExternalSnapshotToken: b.snapshotOptions.ExternalSnapshotToken,
			Blobs:                 b.unified,
		}

		selectableFieldsOpts := grafanaregistry.SelectableFieldsOptions{
			GetAttrs: snapshot.SnapshotGetAttrs,
		}
		unifiedSnapshotStore, err := grafanaregistry.NewRegistryStoreWithSelectableFields(
			opts.Scheme, *snapshots,
			opts.StorageOptsGetterFor(*snapshots, snapshotStorageOpts()),
			selectableFieldsOpts,
		)
		if err != nil {
			return err
		}
		snapshotGr := snapshots.GroupResource()
		snapshotDualWrite, err := opts.DualWriteBuilder(snapshotGr, snapshotLegacyStore, snapshot.NewUnifiedBlobStorage(unifiedSnapshotStore))
		if err != nil {
			return err
		}
		b.snapshotBlobs = b.unified
		snapshotWrapper := snapshot.NewStorageWrapper(snapshotDualWrite, b.snapshotOptions, b.accessControl, b.snapshotBlobs)
		storage[snapshots.StoragePath()] = snapshotWrapper
		b.snapshotStorage = snapshotDualWrite // for use in routes (needs rest.Creater)
		storage[snapshots.StoragePath("dashboard")], err = snapshot.NewDashboardREST(snapshotDualWrite, b.snapshotBlobs)
		if err != nil {
			return err
		}
		storage[snapshots.StoragePath("deletekey")], err = snapshot.NewDeleteKeyREST(snapshotDualWrite, b.accessControl, b.snapshotBlobs)
		if err != nil {
			return err
		}
	}
	return nil
}

// afterDelete runs inside the delete request, which the apiserver times out at 34 s.
const afterDeleteTimeout = 5 * time.Second

func (b *DashboardsAPIBuilder) afterDelete(obj runtime.Object, _ *metav1.DeleteOptions) {
	ctx, cancel := context.WithTimeout(context.Background(), afterDeleteTimeout)
	defer cancel()

	log := logging.DefaultLogger

	if b.resourcePermissions == nil {
		return
	}

	meta, err := utils.MetaAccessor(obj)
	if err != nil {
		log.Error("Failed to access deleted dashboard object metadata", "error", err)
		return
	}

	log.Debug("deleting dashboard permissions", "uid", meta.GetName(), "namespace", meta.GetNamespace())
	err = b.resourcePermissions.DeletePermissions(ctx, meta.GetNamespace(), meta.GetName())
	if err != nil {
		log.Error("failed to delete dashboard permissions", "error", err)
	}
}

var defaultDashboardPermissions = []iamv0alpha1.ResourcePermissionspecPermission{
	{Kind: iamv0alpha1.ResourcePermissionSpecPermissionKindBasicRole, Name: "Editor", Verb: "edit"},
	{Kind: iamv0alpha1.ResourcePermissionSpecPermissionKindBasicRole, Name: "Viewer", Verb: "view"},
}

// buildDefaultDashboardPermissions returns the permission list applied to a newly created
// root dashboard. The creator (a user or service account) is granted admin so they can
// manage the dashboard they just created, mirroring the legacy SetDefaultPermissionsAfterCreate.
func buildDefaultDashboardPermissions(id authlib.AuthInfo) []iamv0alpha1.ResourcePermissionspecPermission {
	var creatorKind string
	switch id.GetIdentityType() {
	case authlib.TypeUser:
		creatorKind = string(iamv0alpha1.ResourcePermissionSpecPermissionKindUser)
	case authlib.TypeServiceAccount:
		creatorKind = string(iamv0alpha1.ResourcePermissionSpecPermissionKindServiceAccount)
	default:
		// Other identity types (API keys, anonymous, render service, etc.) do not get
		// creator-admin permissions; they fall back to the default permission set.
	}

	if creatorKind == "" {
		return defaultDashboardPermissions
	}

	permissions := make([]iamv0alpha1.ResourcePermissionspecPermission, 0, len(defaultDashboardPermissions)+1)
	permissions = append(permissions, iamv0alpha1.ResourcePermissionspecPermission{
		Kind: iamv0alpha1.ResourcePermissionSpecPermissionKind(creatorKind),
		Name: id.GetIdentifier(),
		Verb: "admin",
	})
	return append(permissions, defaultDashboardPermissions...)
}

func (b *DashboardsAPIBuilder) setDefaultDashboardPermissions(ctx context.Context, key *resourcepb.ResourceKey, id authlib.AuthInfo, obj utils.GrafanaMetaAccessor) error {
	if b.resourcePermissions == nil {
		return nil
	}

	if !folder.IsRootFolderUID(obj.GetFolder()) {
		return nil
	}

	log := logging.FromContext(ctx)
	log.Debug("setting default dashboard permissions", "uid", obj.GetName(), "namespace", obj.GetNamespace())

	permissions := buildDefaultDashboardPermissions(id)
	err := b.resourcePermissions.SetDefault(ctx, obj.GetNamespace(), obj.GetName(), permissions)
	if err != nil {
		log.Error("failed to set dashboard permissions", "error", err)
		return fmt.Errorf("set dashboard permissions: %w", err)
	}

	return nil
}

func (b *DashboardsAPIBuilder) GetOpenAPIDefinitions() common.GetOpenAPIDefinitions {
	return func(ref common.ReferenceCallback) map[string]common.OpenAPIDefinition {
		defs := dashv0.GetOpenAPIDefinitions(ref)
		maps.Copy(defs, dashv1.GetOpenAPIDefinitions(ref))
		maps.Copy(defs, dashv1beta1.GetOpenAPIDefinitions(ref))
		maps.Copy(defs, dashv2alpha1.GetOpenAPIDefinitions(ref))
		maps.Copy(defs, dashv2beta1.GetOpenAPIDefinitions(ref))
		maps.Copy(defs, dashv2.GetOpenAPIDefinitions(ref))
		md := manifestdata.LocalManifest().ManifestData
		// Overwrite the OpenAPI generated from kubernetes (sourced from the go types) with the OpenAPI generated by grafana-app-sdk
		// from the manifest CUE, as it correctly handles the CUE disjunctions in the dashboard spec.
		// We don't touch any types which were not specified in the manifest CUE (such as custom route types).
		for _, version := range md.Versions {
			for _, kind := range version.Kinds {
				// Older dashboard specs are unstructured. Use the manifest for beta
				// library panels so OpenAPI describes panel as an open object.
				isBetaLibraryPanel := version.Name == dashv1beta1.VERSION && kind.Kind == "LibraryPanel"
				if len(version.Name) > 1 && (version.Name[1] == '0' || version.Name[1] == '1') && !isBetaLibraryPanel {
					continue
				}
				pkgPrefix := fmt.Sprintf("com.github.grafana.grafana.apps.dashboard.pkg.apis.dashboard.%s", version.Name)
				if isBetaLibraryPanel {
					pkgPrefix = strings.TrimSuffix(dashv1beta1.LibraryPanel{}.OpenAPIModelName(), ".LibraryPanel")
				}
				oapi, err := kind.Schema.AsKubeOpenAPI(schema.GroupVersionKind{
					Group:   md.Group,
					Version: version.Name,
					Kind:    kind.Kind,
				}, ref, pkgPrefix)
				if err != nil {
					logging.DefaultLogger.Error("unable to generate openAPI for kind", "version", version.Name, "kind", kind.Kind, "err", err)
					continue
				}
				maps.Copy(defs, oapi)
			}
		}

		// The SDK's OpenAPI conversion drops the open-object marker. Keep the
		// published panel map open even though writes use the shared CUE schema.
		panelSpecKey := dashv1beta1.LibraryPanelSpec{}.OpenAPIModelName()
		if def, ok := defs[panelSpecKey]; ok {
			if panel, ok := def.Schema.Properties["panel"]; ok {
				panel.AdditionalProperties = &spec.SchemaOrBool{Allows: true}
				def.Schema.Properties["panel"] = panel
				defs[panelSpecKey] = def
			}
		}

		// Fix legacyOptions schema for v2alpha1, v2beta1, and v2 to allow any value type
		// The generated schema incorrectly restricts values to objects, but map[string]interface{} can hold any type
		// This fix must be applied here so structured-merge-diff uses the correct schema
		// For some reason this issue occurs with both the kubernetes-generated openAPI sourced from go, _and_ the OpenAPI from the AppManifest
		// TODO: @IfSentient this should really be addressed in the app-sdk's generation, or work out what about this particular CUE value is broken
		for _, defKey := range []string{
			dashv2alpha1.DashboardAnnotationQuerySpec{}.OpenAPIModelName(),
			dashv2beta1.DashboardAnnotationQuerySpec{}.OpenAPIModelName(),
			dashv2.DashboardAnnotationQuerySpec{}.OpenAPIModelName(),
		} {
			if def, ok := defs[defKey]; ok {
				if legacyOptions, ok := def.Schema.Properties["legacyOptions"]; ok {
					// Fix: Use additionalProperties: true to allow any value type (string, number, boolean, array, object, etc.)
					// instead of restricting to objects only. This must match map[string]interface{} semantics.
					legacyOptions.AdditionalProperties = &spec.SchemaOrBool{Allows: true}
					def.Schema.Properties["legacyOptions"] = legacyOptions
					defs[defKey] = def
				}
			}
		}

		// VariableSpec inlines DashboardVariableKind, but the manifest describes a spec that is a CUE disjunction as an
		// empty object, so give it the union's schema.
		for _, specKey := range []string{dashv2beta1.VariableSpec{}.OpenAPIModelName(), dashv2.VariableSpec{}.OpenAPIModelName()} {
			if union, ok := defs[strings.TrimSuffix(specKey, "VariableSpec")+"DashboardVariableKind"]; ok {
				defs[specKey] = union
			}
		}

		// The manifest emits a CUE alias such as DashboardControlSourceRef as a definition that is only a $ref. The type
		// converter skips those, so every field of that type fails the managedFields conversion. Inline the target.
		for key, def := range defs {
			for range 5 {
				ref := def.Schema.Ref.String()
				if ref == "" || len(def.Schema.Type) > 0 || len(def.Schema.Properties) > 0 {
					break
				}
				target, ok := defs[ref[strings.LastIndex(ref, "/")+1:]]
				if !ok {
					break
				}
				def = target
			}
			defs[key] = def
		}

		return defs
	}
}

// dashboardSearchResultsSchema is the published name for dashv0.SearchResults. The Go
// type and the kind on the wire are unchanged.
const dashboardSearchResultsSchema = "DashboardSearchResults"

func (b *DashboardsAPIBuilder) PostProcessOpenAPI(oas *spec3.OpenAPI) (*spec3.OpenAPI, error) {
	oas.Info.Description = "Grafana dashboards as resources"

	// Add dashboard hits manually
	if oas.Info.Title == "dashboard.grafana.app/v0alpha1" {
		defs := b.GetOpenAPIDefinitions()(func(path string) spec.Ref { return spec.Ref{} })
		refsBase := dashv0.OpenAPIPrefix

		kinds := []string{"SearchResults", "DashboardHit", "ManagedBy", "FacetResult", "TermFacet", "SortBy"}

		// The per-resource search endpoints publish a SearchResults of their own, and the
		// API client generator keys components by the segment after the version, so the two
		// cannot share a name.
		published := func(k string) string {
			if k == "SearchResults" {
				return dashboardSearchResultsSchema
			}
			return k
		}

		// Add any missing definitions
		//-----------------------------
		for _, k := range kinds {
			key := refsBase + k
			v := defs[key]
			if oas.Components.Schemas[key] == nil {
				switch k {
				case "SearchResults":
					v.Schema.Properties["sortBy"] = *spec.RefProperty(
						"#/components/schemas/SortBy")
					v.Schema.Properties["hits"] = *spec.ArrayProperty(
						spec.RefProperty("#/components/schemas/DashboardHit"),
					)
					v.Schema.Properties["facets"] = *spec.MapProperty(
						spec.RefProperty("#/components/schemas/FacetResult"),
					)
				case "DashboardHit":
					v.Schema.Properties["managedBy"] = *spec.RefProperty(
						"#/components/schemas/ManagedBy")
				case "FacetResult":
					v.Schema.Properties["terms"] = *spec.ArrayProperty(
						spec.RefProperty("#/components/schemas/TermFacet"),
					)
				}
				oas.Components.Schemas[published(k)] = &v.Schema // use the short key (without the full package path)
			}
		}

		p := oas.Paths.Paths["/apis/dashboard.grafana.app/v0alpha1/namespaces/{namespace}/search"]
		p.Get.Responses.StatusCodeResponses[200] = &spec3.Response{
			ResponseProps: spec3.ResponseProps{
				Content: map[string]*spec3.MediaType{
					"application/json": {
						MediaTypeProps: spec3.MediaTypeProps{
							Schema: spec.RefSchema("#/components/schemas/" + dashboardSearchResultsSchema),
						},
					},
				},
			},
		}
	}

	return oas, nil
}

func (b *DashboardsAPIBuilder) GetAPIRoutes(gv schema.GroupVersion) *builder.APIRoutes {
	routes := &builder.APIRoutes{}

	if gv.Version == dashv0.VERSION {
		defs := b.GetOpenAPIDefinitions()(func(path string) spec.Ref { return spec.Ref{} })
		legacySearchRoutes := b.search.GetAPIRoutes(defs)
		snapshotAPIRoutes := snapshot.GetRoutes(b.snapshotOptions, b.accessControl, defs,
			func() rest.Storage { return b.snapshotStorage }, b.dashboardService, b.snapshotBlobs, b.snapshotReadFromUnified)
		routes.Namespace = append(routes.Namespace, legacySearchRoutes.Namespace...)
		routes.Namespace = append(routes.Namespace, snapshotAPIRoutes.Namespace...)
	}

	if gv.Version == dashv2beta1.VERSION {
		routes.Namespace = append(routes.Namespace, b.dashboardPreferencesMergedRoute())
	}

	if len(routes.Namespace) == 0 {
		return nil
	}
	return routes
}

func (b *DashboardsAPIBuilder) snapshotReadFromUnified(ctx context.Context) (bool, error) {
	if b.isStandalone {
		return true, nil
	}
	// A legacy-only instance retains its initial store even after migration changes the mode.
	if _, legacyOnly := b.snapshotStorage.(*snapshot.SnapshotLegacyStore); legacyOnly {
		return false, nil
	}
	return b.dualWriter.ReadFromUnified(ctx, dashv0.SnapshotResourceInfo.GroupResource())
}

// GetPolicyRuleEvaluator defines the rules for logging auditing events from the API server.
func (b *DashboardsAPIBuilder) GetPolicyRuleEvaluator() auditing.PolicyRuleEvaluator {
	return auditing.NewDefaultGrafanaPolicyRuleEvaluator()
}

// GetAuthorizer returns a composite authorizer that dispatches by resource type.
// Notebooks, snapshots, variables, dashboard preferences, and namespace search use dedicated
// authorizers; other resources fall back to ServiceAuthorizer. Variables with no classic
// accessControl (standalone) fall through to ServiceAuthorizer after the feature flag.
func (b *DashboardsAPIBuilder) GetAuthorizer() authorizer.Authorizer {
	serviceAuthorizer := grafanaauthorizer.NewServiceAuthorizer()
	snapshotAuthorizer := snapshot.NewSnapshotAuthorizer(b.accessControl)
	// Notebooks use classic notebooks:* when accessControl is wired; otherwise
	// they fall through to the service authorizer (standalone / Cloud).
	notebookAuthorizer := newNotebookAuthorizer(b.accessControl, serviceAuthorizer)
	// Variables use classic variables:* when accessControl is wired; otherwise
	// they fall through to the service authorizer (standalone / Cloud).
	variableAuthorizer := newVariableAuthorizer(b.accessControl, serviceAuthorizer)
	// Dashboard preferences have no RBAC actions of their own: the org preferences
	// permission, folder access, and ownership decide each tier.
	dashboardPreferencesAuthorizer := newDashboardPreferencesAuthorizer(b.accessClient, b.accessControl, serviceAuthorizer)
	// Namespace search is allowed with a read of dashboards and folders or with
	// the existing grant on the search resource.
	searchAuthorizer := newSearchAuthorizer(serviceAuthorizer)

	return authorizer.AuthorizerFunc(
		func(ctx context.Context, attr authorizer.Attributes) (authorizer.Decision, string, error) {
			if attr.IsResourceRequest() {
				switch attr.GetResource() {
				case dashv2beta1.NotebookResourceInfo.GetName():
					return notebookAuthorizer.Authorize(ctx, attr)
				case dashv2beta1.VariableResourceInfo.GetName():
					return variableAuthorizer.Authorize(ctx, attr)
				case dashv2beta1.DashboardPreferencesResourceInfo.GetName():
					return dashboardPreferencesAuthorizer.Authorize(ctx, attr)
				case dashv0.SnapshotResourceInfo.GetName():
					return snapshotAuthorizer.Authorize(ctx, attr)
				case searchResource:
					return searchAuthorizer.Authorize(ctx, attr)
				}
			}
			return serviceAuthorizer.Authorize(ctx, attr)
		})
}

// checkDashboardCreateInFolder runs the create check storage runs for a dashboard in folderID.
func (b *DashboardsAPIBuilder) checkDashboardCreateInFolder(ctx context.Context, user identity.Requester, namespace, folderID string) error {
	gvr := dashv1.DashboardResourceInfo.GroupVersionResource()
	resp, err := b.accessClient.Check(ctx, user, authlib.CheckRequest{
		Verb:      utils.VerbCreate,
		Group:     gvr.Group,
		Resource:  gvr.Resource,
		Namespace: namespace,
	}, folderID)
	if err != nil {
		return err
	}
	if !resp.Allowed {
		return apierrors.NewForbidden(folders.FolderResourceInfo.GroupResource(), folderID, folder.ErrAccessDenied)
	}
	return nil
}

func (b *DashboardsAPIBuilder) verifyFolderAccessPermissions(ctx context.Context, user identity.Requester, folderID string) error {
	ns, err := request.NamespaceInfoFrom(ctx, false)
	if err != nil {
		return err
	}
	if b.folderClientProvider == nil {
		return fmt.Errorf("folder client provider is not configured")
	}
	folderClient := b.folderClientProvider.GetOrCreateHandler(ns.Value)
	if folderClient == nil {
		return fmt.Errorf("folder client handler is not configured for namespace %q", ns.Value)
	}

	if b.accessClient == nil {
		resp, err := folderClient.Get(ctx, folderID, ns.OrgID, metav1.GetOptions{}, "access")
		if err != nil {
			if apierrors.IsNotFound(err) {
				return apierrors.NewNotFound(folders.FolderResourceInfo.GroupResource(), folderID)
			}
			if apierrors.IsForbidden(err) {
				return apierrors.NewForbidden(folders.FolderResourceInfo.GroupResource(), folderID, folder.ErrAccessDenied)
			}
			return err
		}
		if resp == nil {
			return fmt.Errorf("folder access response is empty for folder %q", folderID)
		}

		var accessInfo folders.FolderAccessInfo
		if err := runtime.DefaultUnstructuredConverter.FromUnstructured(resp.Object, &accessInfo); err == nil {
			if !accessInfo.CanEdit {
				return apierrors.NewForbidden(folders.FolderResourceInfo.GroupResource(), folderID, folder.ErrAccessDenied)
			}
			return nil
		}

		canEdit, found, nestedErr := unstructured.NestedBool(resp.Object, "spec", "canEdit")
		if nestedErr != nil {
			return nestedErr
		}
		if !found || !canEdit {
			return apierrors.NewForbidden(folders.FolderResourceInfo.GroupResource(), folderID, folder.ErrAccessDenied)
		}
		return nil
	}

	return b.checkDashboardCreateInFolder(ctx, user, ns.Value, folderID)
}
