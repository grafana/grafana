package apiregistry

import (
	"github.com/google/wire"

	"github.com/grafana/grafana/pkg/apiserver/auditing"
	provisioningoperators "github.com/grafana/grafana/pkg/operators/provisioning"
	"github.com/grafana/grafana/pkg/registry/apis/collections"
	dashboardinternal "github.com/grafana/grafana/pkg/registry/apis/dashboard"
	"github.com/grafana/grafana/pkg/registry/apis/datasource"
	"github.com/grafana/grafana/pkg/registry/apis/folders"
	"github.com/grafana/grafana/pkg/registry/apis/folders/foldercontroller"
	"github.com/grafana/grafana/pkg/registry/apis/iam"
	"github.com/grafana/grafana/pkg/registry/apis/iam/externalgroupmapping"
	inmemory "github.com/grafana/grafana/pkg/registry/apis/iam/globalrole/inmemory"
	"github.com/grafana/grafana/pkg/registry/apis/iam/legacy"
	"github.com/grafana/grafana/pkg/registry/apis/iam/noopstorage"
	"github.com/grafana/grafana/pkg/registry/apis/iam/resourcepermission"
	"github.com/grafana/grafana/pkg/registry/apis/preferences"
	"github.com/grafana/grafana/pkg/registry/apis/provisioning"
	"github.com/grafana/grafana/pkg/registry/apis/provisioning/extras"
	"github.com/grafana/grafana/pkg/registry/apis/provisioning/webhooks"
	"github.com/grafana/grafana/pkg/registry/apis/query"
	"github.com/grafana/grafana/pkg/registry/apis/secret"
	"github.com/grafana/grafana/pkg/registry/apis/service"
	"github.com/grafana/grafana/pkg/registry/apis/userstorage"
	"github.com/grafana/grafana/pkg/registry/operators"
	"github.com/grafana/grafana/pkg/services/folder/cleaner"
	"github.com/grafana/grafana/pkg/services/pluginsintegration/plugincontext"
	"github.com/grafana/grafana/pkg/services/pluginsintegration/pluginroute/appsettings"
)

// WireSetExts is a set of providers that can be overridden by enterprise implementations.
var WireSetExts = wire.NewSet(
	noopstorage.ProvideStorageBackend,
	iam.ProvideNoopRoleApiInstaller,
	inmemory.ProvideInMemoryGlobalRoleApiInstaller,
	iam.ProvideNoopTeamLBACApiInstaller,
	iam.ProvideNoopRoleBindingApiInstaller,

	externalgroupmapping.ProvideNoopTeamGroupsHandlerProvider,

	externalgroupmapping.ProvideNoopSearchREST,
	wire.Bind(new(externalgroupmapping.SearchHandler), new(*externalgroupmapping.NoopSearchREST)),

	wire.InterfaceValue(new(legacy.ExternalGroupReconciler), legacy.NoopExternalGroupReconciler{}),

	dashboardinternal.ProvideNoopDashboardLifecycleExtras,
	dashboardinternal.ProvideNoopNotebookDeleteExtras,

	// Auditing Options
	auditing.ProvideNoopBackend,
	auditing.ProvideNoopPolicyRuleProvider,

	secret.ProvideNoopExtension,
	secret.RegisterAPIService,
)

var provisioningExtras = wire.NewSet(
	provisioning.ProvideSupportedResourceProvider,
	webhooks.ProvideWebhooksWithImages,
	extras.ProvideProvisioningExtraAPIs,
	extras.ProvideQuotaGetter,
)

var WireSet = wire.NewSet(
	ProvideRegistryServiceSink, // dummy background service that forces registration

	// plugin abstractions
	plugincontext.ProvideService,
	wire.Bind(new(datasource.PluginContextWrapper), new(*plugincontext.Provider)),
	wire.Bind(new(appsettings.PluginContextWrapper), new(*plugincontext.Provider)),
	datasource.ProvideDefaultPluginConfigs,
	datasource.ProvideProxyDependencies,

	// Secrets
	secret.ProvideDatabaseMigrated,
	secret.RegisterDependencies,
	// Provisioning
	provisioning.RegisterDependencies,
	provisioningExtras,

	// Resource Permission
	resourcepermission.ProvideMappersRegistry,

	// Each must be added here *and* in the ServiceSink above
	dashboardinternal.RegisterAPIService,
	datasource.RegisterAPIService,
	cleaner.ProvideFolderContentsDeleter,
	wire.Bind(new(folders.FolderContentsDeleter), new(*cleaner.ContentsCleaner)),
	folders.RegisterAPIService,
	foldercontroller.ProvideService,
	iam.RegisterAPIService,
	provisioning.RegisterAPIServer,
	provisioning.ProvideBootstrapService,
	provisioningoperators.ProvideServerHost,
	provisioningoperators.ProvideRepositoryControllerService,
	provisioningoperators.ProvideConnectionControllerService,
	provisioningoperators.ProvideJobQueueService,
	provisioningoperators.ProvideJobsService,
	provisioning.ProvideUsageStatsService,
	provisioning.ProvideInformerMetrics,
	operators.ProvideOperators,
	service.RegisterAPIService,
	query.RegisterAPIService,
	preferences.RegisterAPIService,
	collections.RegisterAPIService,
	userstorage.RegisterAPIService,
)
