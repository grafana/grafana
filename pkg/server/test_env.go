package server

import (
	"net/http"

	"github.com/grafana/authlib/types"
	"github.com/stretchr/testify/mock"

	"github.com/grafana/grafana/apps/provisioning/pkg/connection"
	githubconnection "github.com/grafana/grafana/apps/provisioning/pkg/connection/github"
	"github.com/grafana/grafana/apps/provisioning/pkg/quotas"
	"github.com/grafana/grafana/apps/provisioning/pkg/repository"
	"github.com/grafana/grafana/apps/provisioning/pkg/repository/github"
	"github.com/grafana/grafana/apps/secret/pkg/decrypt"
	"github.com/grafana/grafana/pkg/api"
	"github.com/grafana/grafana/pkg/api/routing"
	"github.com/grafana/grafana/pkg/configprovider"
	"github.com/grafana/grafana/pkg/infra/db"
	"github.com/grafana/grafana/pkg/infra/httpclient"
	infranats "github.com/grafana/grafana/pkg/infra/nats"
	"github.com/grafana/grafana/pkg/infra/remotecache"
	"github.com/grafana/grafana/pkg/infra/tracing"
	"github.com/grafana/grafana/pkg/plugins/manager/registry"
	dashboardapi "github.com/grafana/grafana/pkg/registry/apis/dashboard"
	"github.com/grafana/grafana/pkg/registry/apis/folders"
	iamapi "github.com/grafana/grafana/pkg/registry/apis/iam"
	"github.com/grafana/grafana/pkg/registry/apis/iam/externalgroupmapping"
	"github.com/grafana/grafana/pkg/registry/apis/iam/legacy"
	"github.com/grafana/grafana/pkg/registry/apis/provisioning"
	"github.com/grafana/grafana/pkg/registry/apis/provisioning/resources"
	secret "github.com/grafana/grafana/pkg/registry/apis/secret/contracts"
	"github.com/grafana/grafana/pkg/router"
	"github.com/grafana/grafana/pkg/services/accesscontrol"
	zanzanareconcile "github.com/grafana/grafana/pkg/services/accesscontrol/dualwrite"
	"github.com/grafana/grafana/pkg/services/annotations"
	"github.com/grafana/grafana/pkg/services/apiserver"
	"github.com/grafana/grafana/pkg/services/auth"
	"github.com/grafana/grafana/pkg/services/authn/authnimpl"
	"github.com/grafana/grafana/pkg/services/authz/zanzana"
	"github.com/grafana/grafana/pkg/services/dashboards"
	"github.com/grafana/grafana/pkg/services/dashboardsnapshots"
	"github.com/grafana/grafana/pkg/services/featuremgmt"
	"github.com/grafana/grafana/pkg/services/folder"
	"github.com/grafana/grafana/pkg/services/grpcserver"
	"github.com/grafana/grafana/pkg/services/live"
	"github.com/grafana/grafana/pkg/services/login"
	"github.com/grafana/grafana/pkg/services/login/authinfoimpl"
	"github.com/grafana/grafana/pkg/services/notifications"
	"github.com/grafana/grafana/pkg/services/oauthtoken/oauthtokentest"
	"github.com/grafana/grafana/pkg/services/org"
	"github.com/grafana/grafana/pkg/services/pluginsintegration/pluginauth"
	"github.com/grafana/grafana/pkg/services/publicdashboards"
	"github.com/grafana/grafana/pkg/services/ssosettings"
	"github.com/grafana/grafana/pkg/services/team"
	"github.com/grafana/grafana/pkg/services/user"
	"github.com/grafana/grafana/pkg/setting"
	"github.com/grafana/grafana/pkg/storage/legacysql/dualwrite"
	"github.com/grafana/grafana/pkg/storage/legacysql/legacywatch"
	"github.com/grafana/grafana/pkg/storage/unified/resource"
	"github.com/grafana/grafana/pkg/web"
)

func ProvideTestEnv(
	testingT interface {
		mock.TestingT
		Cleanup(func())
	},
	server *Server,
	db db.DB,
	cfg *setting.Cfg,
	ns *notifications.NotificationServiceMock,
	grpcServer grpcserver.Provider,
	pluginRegistry registry.Service,
	httpClientProvider httpclient.Provider,
	oAuthTokenService *oauthtokentest.Service,
	featureMgmt featuremgmt.FeatureToggles,
	resourceClient resource.ResourceClient,
	idService auth.IDService,
	githubRepoFactory *github.Factory,
	githubConnectionFactory githubconnection.GithubFactory,
	decryptService decrypt.DecryptService,
	quotaGetter quotas.QuotaGetter,
	natsConfig *infranats.Config,
) (*TestEnv, error) {
	return &TestEnv{
		TestingT:                testingT,
		Server:                  server,
		SQLStore:                db,
		Cfg:                     cfg,
		NotificationService:     ns,
		GRPCServer:              grpcServer,
		PluginRegistry:          pluginRegistry,
		HTTPClientProvider:      httpClientProvider,
		OAuthTokenService:       oAuthTokenService,
		FeatureToggles:          featureMgmt,
		ResourceClient:          resourceClient,
		IDService:               idService,
		GithubRepoFactory:       githubRepoFactory,
		GithubConnectionFactory: githubConnectionFactory,
		DecryptService:          decryptService,
		QuotaGetter:             quotaGetter,
		NATSConfig:              natsConfig,
	}, nil
}

type TestEnv struct {
	TestingT interface {
		mock.TestingT
		Cleanup(func())
	}
	Server                  *Server
	SQLStore                db.DB
	Cfg                     *setting.Cfg
	NotificationService     *notifications.NotificationServiceMock
	GRPCServer              grpcserver.Provider
	PluginRegistry          registry.Service
	HTTPClientProvider      httpclient.Provider
	OAuthTokenService       *oauthtokentest.Service
	RequestMiddleware       web.Middleware
	FeatureToggles          featuremgmt.FeatureToggles
	ResourceClient          resource.ResourceClient
	IDService               auth.IDService
	GithubRepoFactory       *github.Factory
	GithubConnectionFactory githubconnection.GithubFactory
	DecryptService          decrypt.DecryptService
	QuotaGetter             quotas.QuotaGetter
	// NATSConfig lets a test dial its own client to the embedded NATS server.
	NATSConfig *infranats.Config
}

// APIServerHandler lets tests exercise the configured router with an in-process identity.
func (env TestEnv) APIServerHandler() http.HandlerFunc {
	for _, service := range env.Server.backgroundServiceRegistry.GetServices() {
		if api, ok := service.(apiserver.DirectRestConfigProvider); ok {
			return api.DirectlyServeHTTP
		}
	}
	return nil
}

// ProvisioningAPIDependencies contains the edition-specific provisioning providers for API tests.
type ProvisioningAPIDependencies struct {
	RepositoryFactory  repository.Factory
	ConnectionFactory  connection.Factory
	ExtraBuilders      []provisioning.ExtraBuilder
	QuotaGetter        quotas.QuotaGetter
	SupportedResources resources.SupportedResourceProvider
	GithubRepoFactory  *github.Factory
}

// APIServices exposes the production dependencies used by isolated API tests.
// The normal server sets own their construction and authentication registration.
type APIServices struct {
	HTTPServer                   *api.HTTPServer
	DualWriter                   dualwrite.Service
	ResourceClient               resource.ResourceClient
	InlineSecrets                secret.InlineSecureValueSupport
	ConfigProvider               configprovider.ConfigProvider
	Users                        user.Service
	Organizations                org.Service
	Teams                        team.Service
	AccessControl                accesscontrol.AccessControl
	Permissions                  accesscontrol.Service
	RoleRegistry                 accesscontrol.RoleRegistry
	DashboardPermissions         accesscontrol.DashboardPermissionsService
	DashboardPermissionsRegistry dashboards.PermissionsRegistrationService
	DashboardActivity            live.DashboardActivityChannel
	DashboardLifecycle           dashboardapi.DashboardLifecycleExtras
	NotebookDelete               dashboardapi.NotebookDeleteExtras
	AnnotationRepository         annotations.Repository
	AnnotationCleaner            annotations.Cleaner
	DashboardSnapshots           dashboardsnapshots.Service
	PublicDashboards             publicdashboards.Service
	Folders                      folder.Service
	FolderPermissions            accesscontrol.FolderPermissionsService
	FolderContents               folders.FolderContentsDeleter
	IAMFeatures                  iamapi.Features
	Zanzana                      zanzana.Client
	ZanzanaServer                zanzana.Server
	ZanzanaReconciler            *zanzanareconcile.ZanzanaReconciler
	UserPermissions              types.UserPermissionsClient
	SSOSettings                  ssosettings.Service
	RoleAPI                      iamapi.RoleApiInstaller
	RoleBindingAPI               iamapi.RoleBindingApiInstaller
	GlobalRoleAPI                iamapi.GlobalRoleApiInstaller
	TeamLBACAPI                  iamapi.TeamLBACApiInstaller
	TeamGroups                   externalgroupmapping.TeamGroupsHandlerProvider
	ExternalGroupSearch          externalgroupmapping.SearchHandler
	ExternalGroupReconciler      legacy.ExternalGroupReconciler
	LegacyWatch                  *legacywatch.Publisher
	AccessClient                 types.AccessClient
	RemoteCache                  *remotecache.RemoteCache
	LegacyAuthInfoStore          *authinfoimpl.Store
	AuthInfoStore                login.Store
	Router                       *router.GrafanaRouter
	PluginAuth                   *pluginauth.Config
	Provisioning                 ProvisioningAPIDependencies
	Registration                 authnimpl.Registration
	Features                     featuremgmt.FeatureToggles
	Tracer                       *tracing.TracingService
	Routes                       routing.RouteRegister
	RestConfigProvider           *apiserver.EventualRestConfigProvider
	EventualResource             *resource.EventualClient
	GRPCServer                   grpcserver.Provider
}
