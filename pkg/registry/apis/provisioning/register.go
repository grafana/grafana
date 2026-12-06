package provisioning

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/open-feature/go-sdk/openfeature"
	"github.com/prometheus/client_golang/prometheus"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apiserver/pkg/admission"
	"k8s.io/apiserver/pkg/authorization/authorizer"
	"k8s.io/apiserver/pkg/registry/rest"
	genericapiserver "k8s.io/apiserver/pkg/server"
	"k8s.io/apiserver/pkg/server/healthz"
	clientrest "k8s.io/client-go/rest"
	"k8s.io/kube-openapi/pkg/common"
	"k8s.io/kube-openapi/pkg/spec3"
	"k8s.io/kube-openapi/pkg/validation/spec"

	authlib "github.com/grafana/authlib/types"
	"github.com/grafana/grafana-app-sdk/logging"
	appadmission "github.com/grafana/grafana/apps/provisioning/pkg/apis/admission"
	"github.com/grafana/grafana/apps/provisioning/pkg/apis/auth"
	provisioning "github.com/grafana/grafana/apps/provisioning/pkg/apis/provisioning/v0alpha1"
	"github.com/grafana/grafana/apps/provisioning/pkg/connection"
	appcontroller "github.com/grafana/grafana/apps/provisioning/pkg/controller"
	clientset "github.com/grafana/grafana/apps/provisioning/pkg/generated/clientset/versioned"
	client "github.com/grafana/grafana/apps/provisioning/pkg/generated/clientset/versioned/typed/provisioning/v0alpha1"
	appjobs "github.com/grafana/grafana/apps/provisioning/pkg/jobs"
	"github.com/grafana/grafana/apps/provisioning/pkg/loki"
	"github.com/grafana/grafana/apps/provisioning/pkg/quotas"
	"github.com/grafana/grafana/apps/provisioning/pkg/repository"
	repogithub "github.com/grafana/grafana/apps/provisioning/pkg/repository/github"
	"github.com/grafana/grafana/pkg/apimachinery/identity"
	apiutils "github.com/grafana/grafana/pkg/apimachinery/utils"
	"github.com/grafana/grafana/pkg/apiserver/auditing"
	grafanaregistry "github.com/grafana/grafana/pkg/apiserver/registry/generic"
	grafanarest "github.com/grafana/grafana/pkg/apiserver/rest"
	"github.com/grafana/grafana/pkg/infra/nats"
	"github.com/grafana/grafana/pkg/infra/tracing"
	"github.com/grafana/grafana/pkg/infra/usagestats"
	"github.com/grafana/grafana/pkg/registry/apis/provisioning/bootstrap"
	"github.com/grafana/grafana/pkg/registry/apis/provisioning/controller"
	"github.com/grafana/grafana/pkg/registry/apis/provisioning/jobs"
	"github.com/grafana/grafana/pkg/registry/apis/provisioning/resources"
	"github.com/grafana/grafana/pkg/router"
	"github.com/grafana/grafana/pkg/services/apiserver"
	"github.com/grafana/grafana/pkg/services/apiserver/builder"
	"github.com/grafana/grafana/pkg/services/apiserver/endpoints/request"
	"github.com/grafana/grafana/pkg/services/featuremgmt"
	"github.com/grafana/grafana/pkg/services/org"
	"github.com/grafana/grafana/pkg/setting"
	"github.com/grafana/grafana/pkg/storage/legacysql/dualwrite"
	"github.com/grafana/grafana/pkg/storage/unified/resource"
)

var (
	_ builder.APIGroupBuilder               = (*APIBuilder)(nil)
	_ builder.APIGroupMutation              = (*APIBuilder)(nil)
	_ builder.APIGroupValidation            = (*APIBuilder)(nil)
	_ builder.APIGroupRouteProvider         = (*APIBuilder)(nil)
	_ builder.APIGroupResourceProvider      = (*APIBuilder)(nil)
	_ builder.APIGroupPostStartHookProvider = (*APIBuilder)(nil)
	_ builder.OpenAPIPostProcessor          = (*APIBuilder)(nil)
)

// JobHistoryConfig holds configuration for job history backends
type JobHistoryConfig struct {
	Loki *loki.Config `json:"loki,omitempty"`
}

type APIBuilder struct {
	gv schema.GroupVersion

	isPreferredVersion bool

	allowedTargets            []provisioning.SyncTargetType
	supportedResourceProvider resources.SupportedResourceProvider
	allowImageRendering       bool
	folderCountsEnabled       bool
	minSyncInterval           time.Duration

	repoStore           grafanarest.Storage
	repoLister          repository.RepositoryByConnectionLister
	repoValidator       repository.Validator
	urlValidator        *repository.URLValidator
	connectionStore     grafanarest.Storage
	parsers             resources.ParserFactory
	repositoryResources resources.RepositoryResourcesFactory
	clients             resources.ClientFactory
	jobs                interface {
		jobs.Queue
		jobs.Store
	}
	jobHistoryConfig  *JobHistoryConfig
	jobHistoryLoki    *jobs.LokiJobHistory
	resourceLister    resources.ResourceLister
	namespaceStats    resources.NamespaceStatsReader
	unified           resource.ResourceClient
	repoFactory       repository.Factory
	connectionFactory connection.Factory
	client            client.ProvisioningV0alpha1Interface
	access            auth.AccessChecker
	accessWithAdmin   auth.AccessChecker
	accessWithEditor  auth.AccessChecker
	accessWithViewer  auth.AccessChecker
	statusPatcher     *appcontroller.RepositoryStatusPatcher
	healthChecker     *controller.RepositoryHealthChecker
	admissionHandler  *appadmission.Handler
	// Extras provides additional functionality to the API.
	extras []Extra

	registry          prometheus.Registerer
	quotaGetter       quotas.QuotaGetter
	maxFileSize       int64
	maxJobBodySize    int64
	incrementalPolicy repository.IncrementalSyncPolicy
	// changeSets is what the shadow mode of provisioning.changeSetAuthz needs;
	// nil without an access client.
	changeSets *filesChangeSetShadow

	// changeSetAuthzModes counts the mode of provisioning.changeSetAuthz that
	// each files request and job admission runs in.
	changeSetAuthzModes *changeSetAuthzModes

	// loopbackConfig is the rest config the post-start hook resolved, set
	// before loopbackReady is closed.
	loopbackConfig *clientrest.Config
	loopbackReady  chan struct{}

	// bootstrapDone is [BootstrapService.Done], set before the API server is
	// built; nil when no bootstrap service runs, as in the standalone API server.
	bootstrapDone <-chan struct{}
}

// NewAPIBuilder creates an API builder for the provisioning API.
//
// Deprecated: use [NewAPIServerBuilder]. HACK: kept with its old signature
// only so backports and security patches still apply. onlyApiServer,
// features, storageStatus, usageStats, tracer and extraWorkers are ignored:
// the controllers and usage stats are separate services. A non-nil restConfigGetter is rejected; the post-start hook
// always uses its loopback config.
func NewAPIBuilder(
	gv schema.GroupVersion,
	isPreferredVersion bool,
	onlyApiServer bool,
	repoFactory repository.Factory,
	connectionFactory connection.Factory,
	features featuremgmt.FeatureToggles,
	unified resource.ResourceClient,
	configProvider apiserver.RestConfigProvider,
	storageStatus dualwrite.Service,
	usageStats usagestats.Service,
	access authlib.AccessChecker,
	tracer tracing.Tracer,
	extraBuilders []ExtraBuilder,
	extraWorkers []jobs.Worker,
	jobHistoryConfig *JobHistoryConfig,
	allowedTargets []provisioning.SyncTargetType,
	supportedResourceProvider resources.SupportedResourceProvider,
	restConfigGetter func(context.Context) (*clientrest.Config, error),
	allowImageRendering bool,
	minSyncInterval time.Duration,
	registry prometheus.Registerer,
	newStandaloneClientFactoryFunc func(loopbackConfigProvider apiserver.RestConfigProvider) resources.ClientFactory,
	useExclusivelyAccessCheckerForAuthz bool,
	quotaGetter quotas.QuotaGetter,
	incrementalPolicy repository.IncrementalSyncPolicy,
	maxFileSize int64,
	maxJobBodySize int64,
) (*APIBuilder, error) {
	if restConfigGetter != nil {
		return nil, errors.New("provisioning: restConfigGetter is no longer supported")
	}
	return NewAPIServerBuilder(APIServerDeps{
		GroupVersion:                        gv,
		IsPreferredVersion:                  isPreferredVersion,
		RepoFactory:                         repoFactory,
		ConnectionFactory:                   connectionFactory,
		ResourceClient:                      unified,
		ConfigProvider:                      configProvider,
		Access:                              access,
		ExtraBuilders:                       extraBuilders,
		JobHistoryConfig:                    jobHistoryConfig,
		AllowedTargets:                      allowedTargets,
		SupportedResourceProvider:           supportedResourceProvider,
		AllowImageRendering:                 allowImageRendering,
		MinSyncInterval:                     minSyncInterval,
		Registry:                            registry,
		NewStandaloneClientFactory:          newStandaloneClientFactoryFunc,
		UseExclusivelyAccessCheckerForAuthz: useExclusivelyAccessCheckerForAuthz,
		QuotaGetter:                         quotaGetter,
		IncrementalPolicy:                   incrementalPolicy,
		MaxFileSize:                         maxFileSize,
		MaxJobBodySize:                      maxJobBodySize,
	})
}

// APIServerDeps is everything needed to build an [APIBuilder] that serves the
// provisioning API. It avoids anything that is core to Grafana, such as
// *setting.Cfg, so the multi-tenant API server can use it too.
type APIServerDeps struct {
	// GroupVersion is the version this builder serves, such as
	// provisioning.grafana.app/v1beta1. Each version gets its own builder;
	// OpenAPI schemas are rewritten to match it.
	GroupVersion schema.GroupVersion
	// IsPreferredVersion marks the version clients get when they don't name
	// one. Exactly one registered version must set it.
	IsPreferredVersion bool

	RepoFactory       repository.Factory
	ConnectionFactory connection.Factory
	// ResourceClient is the unified storage client the resource lister reads.
	ResourceClient resource.ResourceClient
	ConfigProvider apiserver.RestConfigProvider
	Access         authlib.AccessChecker
	// AccessClient is the access client behind Access. The change set authorizer
	// needs it for BatchCheck; when it is nil, the shadow mode of
	// provisioning.changeSetAuthz is skipped.
	AccessClient authlib.AccessClient
	// UseExclusivelyAccessCheckerForAuthz authorizes with the token access
	// checker only, instead of falling back to the session's role.
	UseExclusivelyAccessCheckerForAuthz bool
	// NewStandaloneClientFactory replaces the default client factory; nil uses
	// the loopback ConfigProvider.
	NewStandaloneClientFactory func(loopbackConfigProvider apiserver.RestConfigProvider) resources.ClientFactory
	ExtraBuilders              []ExtraBuilder
	SupportedResourceProvider  resources.SupportedResourceProvider
	RepoValidatorOptions       []repository.ValidatorOption
	// URLValidator checks connection URLs at admission; nil skips the check.
	URLValidator     *repository.URLValidator
	JobHistoryConfig *JobHistoryConfig
	QuotaGetter      quotas.QuotaGetter
	Registry         prometheus.Registerer

	AllowedTargets      []provisioning.SyncTargetType
	AllowImageRendering bool
	// FolderCountsEnabled tells the frontend whether it may call the folder /counts API.
	FolderCountsEnabled bool
	MinSyncInterval     time.Duration
	IncrementalPolicy   repository.IncrementalSyncPolicy
	// MaxFileSize caps files written through the files API; non-positive
	// disables the cap.
	MaxFileSize int64
	// MaxJobBodySize caps job creation request bodies; non-positive uses the
	// default.
	MaxJobBodySize int64
}

// NewAPIServerBuilder creates an API builder for one version of the
// provisioning API. It serves the API only: the controllers are separate
// services.
func NewAPIServerBuilder(deps APIServerDeps) (*APIBuilder, error) {
	if deps.GroupVersion.Version == "" {
		return nil, fmt.Errorf("invalid provisioning group/version")
	}

	var clients resources.ClientFactory
	if deps.NewStandaloneClientFactory != nil {
		clients = deps.NewStandaloneClientFactory(deps.ConfigProvider)
	} else {
		clients = resources.NewClientFactory(deps.ConfigProvider, deps.SupportedResourceProvider)
	}

	var accessChecker auth.AccessChecker
	if deps.UseExclusivelyAccessCheckerForAuthz {
		accessChecker = auth.NewTokenAccessChecker(deps.Access)
	} else {
		accessChecker = auth.NewSessionAccessChecker(deps.Access)
	}

	b := &APIBuilder{
		gv:                        deps.GroupVersion,
		isPreferredVersion:        deps.IsPreferredVersion,
		minSyncInterval:           deps.MinSyncInterval,
		repoFactory:               deps.RepoFactory,
		connectionFactory:         deps.ConnectionFactory,
		clients:                   clients,
		supportedResourceProvider: deps.SupportedResourceProvider,
		parsers:                   resources.NewParserFactory(clients),
		unified:                   deps.ResourceClient,
		access:                    accessChecker,
		accessWithAdmin:           accessChecker.WithFallbackRole(authlib.RoleAdmin),
		accessWithEditor:          accessChecker.WithFallbackRole(authlib.RoleEditor),
		accessWithViewer:          accessChecker.WithFallbackRole(authlib.RoleViewer),
		urlValidator:              deps.URLValidator,
		jobHistoryConfig:          deps.JobHistoryConfig,
		allowedTargets:            deps.AllowedTargets,
		allowImageRendering:       deps.AllowImageRendering,
		folderCountsEnabled:       deps.FolderCountsEnabled,
		registry:                  deps.Registry,
		quotaGetter:               deps.QuotaGetter,
		incrementalPolicy:         deps.IncrementalPolicy,
		maxFileSize:               deps.MaxFileSize,
		maxJobBodySize:            deps.MaxJobBodySize,
		loopbackReady:             make(chan struct{}),
		changeSets:                newFilesChangeSetShadow(deps),
	}
	// Every registered version builds its own collectors on the shared registry.
	b.changeSetAuthzModes = newChangeSetAuthzModes(prometheus.WrapRegistererWith(prometheus.Labels{"api_version": deps.GroupVersion.Version}, deps.Registry))

	b.setResourceLister(resources.NewResourceLister(deps.ResourceClient, clients, deps.SupportedResourceProvider.Get()))
	// The API group and the in-process operators share these, so they are built
	// before Wire hands the builder to the operators.
	b.repoValidator = repository.NewValidator(b.allowImageRendering, b.repoFactory, deps.RepoValidatorOptions...)
	if b.jobHistoryConfig != nil && b.jobHistoryConfig.Loki != nil {
		b.jobHistoryLoki = jobs.NewLokiJobHistory(*b.jobHistoryConfig.Loki)
	}

	for _, builder := range deps.ExtraBuilders {
		b.extras = append(b.extras, builder(b))
	}

	return b, nil
}

func (b *APIBuilder) publishLoopbackConfig(config *clientrest.Config) {
	b.loopbackConfig = config
	close(b.loopbackReady)
}

// AwaitLoopbackConfig blocks until the post-start hook has run, which is when
// the provisioning API is served, and returns the rest config it resolved.
func (b *APIBuilder) AwaitLoopbackConfig(ctx context.Context) (*clientrest.Config, error) {
	select {
	case <-b.loopbackReady:
		return b.loopbackConfig, nil
	case <-ctx.Done():
		return nil, context.Cause(ctx)
	}
}

// GetReadyzChecks keeps /readyz failing until the bootstrap repository has been
// reconciled, so clients that wait for readiness see the configured repository.
func (b *APIBuilder) GetReadyzChecks() []healthz.HealthChecker {
	done := b.bootstrapDone
	if done == nil {
		return nil
	}
	return []healthz.HealthChecker{healthz.NamedCheck(BootstrapServiceName, func(*http.Request) error {
		select {
		case <-done:
			return nil
		default:
			return errors.New("bootstrap repository not reconciled yet")
		}
	})}
}

// SetRepoValidatorOptions sets the repository validator options.
//
// Deprecated: set [APIServerDeps.RepoValidatorOptions]. HACK: kept for callers
// of [NewAPIBuilder], which has no way to pass them.
func (b *APIBuilder) SetRepoValidatorOptions(opts ...repository.ValidatorOption) {
	b.repoValidator = repository.NewValidator(b.allowImageRendering, b.repoFactory, opts...)
}

// setResourceLister points the lister, the namespace-wide stats route and the factory that captures
// the lister at the same reader.
func (b *APIBuilder) setResourceLister(lister *resources.ResourceListerFromSearch) {
	b.resourceLister = lister
	b.namespaceStats = lister
	b.repositoryResources = resources.NewRepositoryResourcesFactory(b.parsers, b.clients, lister)
}

// createJobHistoryConfigFromSettings creates JobHistoryConfig from Grafana settings
func createJobHistoryConfigFromSettings(cfg *setting.Cfg) *JobHistoryConfig {
	// If LokiURL is defined, use Loki
	if cfg.ProvisioningLokiURL != "" {
		parsedURL, err := url.Parse(cfg.ProvisioningLokiURL)
		if err != nil {
			logging.DefaultLogger.Error("Invalid Loki URL in provisioning config", "url", cfg.ProvisioningLokiURL, "error", err)
			return &JobHistoryConfig{}
		}

		lokiCfg := &loki.Config{
			ReadPathURL:       parsedURL,
			WritePathURL:      parsedURL,
			BasicAuthUser:     cfg.ProvisioningLokiUser,
			BasicAuthPassword: cfg.ProvisioningLokiPassword,
			TenantID:          cfg.ProvisioningLokiTenantID,
			ExternalLabels: map[string]string{
				"source":       "grafana-provisioning",
				"service_name": "grafana-provisioning",
			},
			MaxQuerySize: 5000, // Default query size
		}

		return &JobHistoryConfig{
			Loki: lokiCfg,
		}
	}

	// Default to memory backend
	return &JobHistoryConfig{}
}

func ProvideSupportedResourceProvider(cfg *setting.Cfg) (resources.SupportedResourceProvider, error) {
	if !cfg.ProvisioningEnabled {
		return resources.NewSupportedResourceProvider(nil), nil
	}
	configured, err := resources.ParseSupportedResources(cfg.ProvisioningResources)
	if err != nil {
		return nil, fmt.Errorf("invalid [provisioning] resources configuration: %w", err)
	}
	return resources.NewSupportedResourceProvider(configured), nil
}

// RegisterAPIService registers the provisioning API.
//
// Deprecated: use [RegisterAPIServer]. HACK: kept with its old signature only
// so backports and security patches still apply; natsSubscriber,
// storageStatus, usageStats, orgSvc and tracer are ignored: usage stats are
// registered by [UsageStatsService].
func RegisterAPIService(
	ctx context.Context,
	cfg *setting.Cfg,
	features featuremgmt.FeatureToggles,
	apiregistration builder.APIRegistrar,
	reg prometheus.Registerer,
	client resource.ResourceClient,
	configProvider apiserver.RestConfigProvider,
	access authlib.AccessClient,
	storageStatus dualwrite.Service,
	usageStats usagestats.Service,
	orgSvc org.Service,
	tracer tracing.Tracer,
	extraBuilders []ExtraBuilder,
	repoFactory repository.Factory,
	connectionFactory connection.Factory,
	quotaGetter quotas.QuotaGetter,
	natsSubscriber nats.Subscriber,
	manifests resource.ManifestDiscovery,
	supportedResourceProvider resources.SupportedResourceProvider,
) (*APIBuilder, error) {
	return RegisterAPIServer(ctx, cfg, features, apiregistration, reg, client, configProvider, access,
		extraBuilders, repoFactory, connectionFactory, quotaGetter,
		manifests, supportedResourceProvider)
}

// RegisterAPIServer registers the provisioning API, both v0alpha1 and
// v1beta1, and returns the preferred (v0alpha1) builder the controller
// services run on. It configures the API only; whether the controllers run is
// up to their own services.
func RegisterAPIServer(
	ctx context.Context,
	// It is OK to use setting.Cfg here -- this is only used when running single tenant with a full setup
	cfg *setting.Cfg,
	features featuremgmt.FeatureToggles,
	apiregistration builder.APIRegistrar,
	reg prometheus.Registerer,
	client resource.ResourceClient, // implements resource.RepositoryClient
	configProvider apiserver.RestConfigProvider,
	access authlib.AccessClient,
	extraBuilders []ExtraBuilder,
	repoFactory repository.Factory,
	connectionFactory connection.Factory,
	quotaGetter quotas.QuotaGetter,
	manifests resource.ManifestDiscovery,
	supportedResourceProvider resources.SupportedResourceProvider,
) (*APIBuilder, error) {
	if !cfg.ProvisioningEnabled {
		return nil, nil
	}

	bootstrapConfig, err := bootstrapConfigFromSettings(cfg)
	if err != nil {
		return nil, err
	}
	allowedTargets := allowedSyncTargets(cfg.ProvisioningAllowedTargets, bootstrapConfig.Enabled())

	// The router always publishes the manifests, but it serves their groups only as middleware.
	if router.MiddlewareEnabled(cfg, features) {
		watcherReg := prometheus.WrapRegistererWith(prometheus.Labels{"component": "provisioning"}, reg)
		manifestWatcher := resource.NewLocalManifestWatcher(manifests, watcherReg, supportedResourceProvider.Update, cfg.Logger)
		if err := manifestWatcher.StartAsync(ctx); err != nil {
			return nil, fmt.Errorf("failed to start manifest watcher: %w", err)
		}
	}

	jobHistoryConfig := createJobHistoryConfigFromSettings(cfg)
	incrementalPolicy := repository.NewIncrementalSyncPolicy(cfg.ProvisioningMaxIncrementalChanges)
	provisioningSec := cfg.SectionWithEnvOverrides("provisioning")

	// allowed_git_urls contain an allowlist of Git URLs that are allowed to be used for Git repositories.
	// It should contain enpoints that otherwise would be blocked by the URL validator.
	allowListConfig := provisioningSec.Key("allowed_git_urls").Strings(",")
	allowlist, err := repository.NewAllowlist(allowListConfig)
	if err != nil {
		return nil, fmt.Errorf("invalid allowed_git_urls configuration: %w", err)
	}
	urlValidator := repository.NewURLValidator(allowlist, net.DefaultResolver.LookupIPAddr)
	repoValidatorOpts := []repository.ValidatorOption{repository.WithURLValidator(urlValidator)}

	registerVersion := func(version string, isPreferredVersion bool) (*APIBuilder, error) {
		b, err := NewAPIServerBuilder(APIServerDeps{
			GroupVersion:              schema.GroupVersion{Group: provisioning.GROUP, Version: version},
			IsPreferredVersion:        isPreferredVersion,
			RepoFactory:               repoFactory,
			ConnectionFactory:         connectionFactory,
			ResourceClient:            client,
			ConfigProvider:            configProvider,
			Access:                    access,
			AccessClient:              access,
			ExtraBuilders:             extraBuilders,
			SupportedResourceProvider: supportedResourceProvider,
			RepoValidatorOptions:      repoValidatorOpts,
			URLValidator:              urlValidator,
			JobHistoryConfig:          jobHistoryConfig,
			QuotaGetter:               quotaGetter,
			Registry:                  reg,
			AllowedTargets:            allowedTargets,
			AllowImageRendering:       cfg.ProvisioningAllowImageRendering,
			FolderCountsEnabled:       cfg.ProvisioningFolderCountsEnabled,
			MinSyncInterval:           cfg.ProvisioningMinSyncInterval,
			IncrementalPolicy:         incrementalPolicy,
			MaxFileSize:               cfg.ProvisioningMaxFileSize,
			MaxJobBodySize:            cfg.ProvisioningMaxJobBodySize,
			// TODO: test the token access checker on the MT side before enabling it in ST.
			UseExclusivelyAccessCheckerForAuthz: false,
		})
		if err != nil {
			return nil, err
		}
		apiregistration.RegisterAPI(b)
		return b, nil
	}

	preferred, err := registerVersion(provisioning.VERSION, true)
	if err != nil {
		return nil, err
	}
	if _, err := registerVersion("v1beta1", false); err != nil {
		return nil, err
	}
	return preferred, nil
}

// allowedSyncTargets drops the instance target when a bootstrap repository exists, since that
// target needs an instance with no other repository. Saying so at admission beats a conflict.
func allowedSyncTargets(configured []string, bootstrapEnabled bool) []provisioning.SyncTargetType {
	targets := make([]provisioning.SyncTargetType, 0, len(configured))
	for _, target := range configured {
		if bootstrapEnabled && provisioning.SyncTargetType(target) == provisioning.SyncTargetTypeInstance {
			continue
		}
		targets = append(targets, provisioning.SyncTargetType(target))
	}
	return targets
}

// bootstrapConfigFromSettings reads [provisioning] bootstrap_path. A path set without the local
// repository type is an error: enabling it here would widen what the instance accepts.
func bootstrapConfigFromSettings(cfg *setting.Cfg) (bootstrap.Config, error) {
	// Single namespace: the parser rejects a manifest whose namespace is not the repository's.
	namespace := request.GetNamespaceMapper(cfg)(cfg.DefaultOrgID())
	if cfg.ProvisioningBootstrapPath == "" {
		// Still reconcilable, so a repository a previous run registered can be removed.
		return bootstrap.Config{Namespace: namespace}, nil
	}
	// The path is granted to every local repository before the bootstrap repository exists,
	// so a value admission would reject must not reach the permitted prefixes.
	if err := bootstrap.ValidatePath(cfg.ProvisioningBootstrapPath); err != nil {
		return bootstrap.Config{}, fmt.Errorf("[provisioning] bootstrap_path %q is not a valid local repository path: %w", cfg.ProvisioningBootstrapPath, err)
	}
	if len(cfg.ProvisioningRepositoryTypes) > 0 &&
		!slices.Contains(cfg.ProvisioningRepositoryTypes, string(provisioning.LocalRepositoryType)) {
		return bootstrap.Config{}, fmt.Errorf("[provisioning] bootstrap_path requires the %q repository type to be enabled", provisioning.LocalRepositoryType)
	}
	// Admission rejects a sync target that is not allowed, and the bootstrap repository always
	// uses the same one, so a target it cannot use leaves the instance unprovisioned with
	// nothing in the configuration to say why.
	if !slices.Contains(cfg.ProvisioningAllowedTargets, string(bootstrap.SyncTarget)) {
		return bootstrap.Config{}, fmt.Errorf("[provisioning] bootstrap_path requires the %q sync target to be allowed", bootstrap.SyncTarget)
	}

	return bootstrap.Config{Path: cfg.ProvisioningBootstrapPath, Namespace: namespace}, nil
}

// TODO: Move specific endpoint authorization together with the rest of the logic.
// so that things are not spread out all over the place.
func (b *APIBuilder) GetAuthorizer() authorizer.Authorizer {
	return authorizer.AuthorizerFunc(
		func(ctx context.Context, a authorizer.Attributes) (decision authorizer.Decision, reason string, err error) {
			if identity.IsServiceIdentity(ctx) {
				// A Grafana sub-system should have full access. We trust them to make wise decisions.
				return authorizer.DecisionAllow, "", nil
			}

			// Check if any extra authorizer has a decision.
			// Since the move to access checker when useExclusivelyAccessCheckerForAuthz=true, extra authorizers
			// need to run first because access checker is not aware of the extras logic
			for _, extra := range b.extras {
				decision, reason, err := extra.Authorize(ctx, a)
				if decision != authorizer.DecisionNoOpinion {
					return decision, reason, err
				}
			}

			return b.authorizeResource(ctx, a)
		})
}

// authorizeResource handles authorization for different resources.
// Uses fine-grained permissions defined in accesscontrol.go:
//
// Repositories:
//   - CRUD: repositories:create/read/write/delete
//   - Subresources: files (any auth), refs (editor), resources/stats/history/status (admin)
//   - Test: repositories:write
//   - Jobs subresource: jobs:create/read
//
// Connections:
//   - CRUD: connections:create/read/write/delete
//   - Status: connections:read/write
//
// Jobs:
//   - CRUD: jobs:create/read/write/delete
//
// Historic Jobs:
//   - Read-only: historicjobs:read
//
// Settings:
//   - settings:read - granted to Viewer (all logged-in users)
//
// Stats:
//   - stats:read - granted to Admin only
func (b *APIBuilder) authorizeResource(ctx context.Context, a authorizer.Attributes) (authorizer.Decision, string, error) {
	switch a.GetResource() {
	case provisioning.RepositoryResourceInfo.GetName():
		return b.authorizeRepositorySubresource(ctx, a)
	case provisioning.ConnectionResourceInfo.GetName():
		return b.authorizeConnectionSubresource(ctx, a)
	case provisioning.JobResourceInfo.GetName():
		return toAuthorizerDecision(b.accessWithEditor.Check(ctx, authlib.CheckRequest{
			Verb:      a.GetVerb(),
			Group:     provisioning.GROUP,
			Resource:  provisioning.JobResourceInfo.GetName(),
			Name:      a.GetName(),
			Namespace: a.GetNamespace(),
		}, ""))
	case provisioning.HistoricJobResourceInfo.GetName():
		// Historic jobs are read-only and admin-only (not editor)
		return toAuthorizerDecision(b.accessWithAdmin.Check(ctx, authlib.CheckRequest{
			Verb:      a.GetVerb(),
			Group:     provisioning.GROUP,
			Resource:  provisioning.HistoricJobResourceInfo.GetName(),
			Name:      a.GetName(),
			Namespace: a.GetNamespace(),
		}, ""))
	case "settings":
		// Settings are read-only and accessible by all logged-in users (Viewer role)
		return toAuthorizerDecision(b.accessWithViewer.Check(ctx, authlib.CheckRequest{
			Verb:      a.GetVerb(),
			Group:     provisioning.GROUP,
			Resource:  "settings",
			Namespace: a.GetNamespace(),
		}, ""))
	case "stats":
		// Stats are read-only and admin-only
		return toAuthorizerDecision(b.accessWithAdmin.Check(ctx, authlib.CheckRequest{
			Verb:      a.GetVerb(),
			Group:     provisioning.GROUP,
			Resource:  "stats",
			Namespace: a.GetNamespace(),
		}, ""))
	default:
		return b.authorizeDefault(ctx)
	}
}

// authorizeRepositorySubresource handles authorization for repository subresources.
// Uses the access checker with verb-based authorization.
func (b *APIBuilder) authorizeRepositorySubresource(ctx context.Context, a authorizer.Attributes) (authorizer.Decision, string, error) {
	switch a.GetSubresource() {
	// Repository CRUD - viewers can read, admins can write
	case "":
		verb := a.GetVerb()
		// Read operations (get, list, watch) are allowed for viewers
		// Write operations (create, update, patch, delete) require admin
		accessChecker := b.accessWithAdmin
		if verb == "get" || verb == "list" || verb == "watch" {
			accessChecker = b.accessWithViewer
		}
		return toAuthorizerDecision(accessChecker.Check(ctx, authlib.CheckRequest{
			Verb:      verb,
			Group:     provisioning.GROUP,
			Resource:  provisioning.RepositoryResourceInfo.GetName(),
			Name:      a.GetName(),
			Namespace: a.GetNamespace(),
		}, ""))

	// Test requires write permission (testing before save)
	case "test":
		return toAuthorizerDecision(b.accessWithAdmin.Check(ctx, authlib.CheckRequest{
			Verb:      apiutils.VerbUpdate,
			Group:     provisioning.GROUP,
			Resource:  provisioning.RepositoryResourceInfo.GetName(),
			Name:      a.GetName(),
			Namespace: a.GetNamespace(),
		}, ""))

	// Files subresource: allow any authenticated user at route level.
	// Directory listing checks repositories:read in the connector.
	// Individual file operations are authorized by DualReadWriter based on the actual resource.
	case "files":
		return authorizer.DecisionAllow, "", nil

	// refs subresource - lists the branches/commits of the repository.
	//
	// Two distinct flows legitimately need refs, and the repositories resource has no
	// Editor tier to express both (repositories:read is granted to Viewer, write/create/
	// delete to Admin), so we authorize with an OR of two semantically-correct checks:
	//   1. Admins / repository owners setting up or editing a repository pick a target
	//      branch -> repositories:write (VerbUpdate), scoped to this repository.
	//   2. Editors saving changes or opening a PR via the files/push-job flow need the
	//      branch list -> jobs:create (VerbCreate), namespace-scoped (as authorizeAdminJob).
	// Viewers satisfy neither and are denied, which is the intended tightening. Each check
	// uses its own correct resource, so this stays coherent under future per-repository
	// scoping (unlike borrowing the jobs resource with the repository name).
	case "refs":
		if err := b.accessWithAdmin.Check(ctx, authlib.CheckRequest{
			Verb:      apiutils.VerbUpdate,
			Group:     provisioning.GROUP,
			Resource:  provisioning.RepositoryResourceInfo.GetName(),
			Name:      a.GetName(),
			Namespace: a.GetNamespace(),
		}, ""); err == nil {
			return authorizer.DecisionAllow, "", nil
		}
		return toAuthorizerDecision(b.accessWithEditor.Check(ctx, authlib.CheckRequest{
			Verb:      apiutils.VerbCreate,
			Group:     provisioning.GROUP,
			Resource:  provisioning.JobResourceInfo.GetName(),
			Namespace: a.GetNamespace(),
		}, ""))

	// Read-only subresources: resources, stats, history, status (admin only).
	//
	// These expose repository management/inspection views and must be admin-only. We gate
	// on repositories:write (VerbUpdate) - an admin-only action - rather than
	// repositories:read, which is granted to Viewer and would expose these views to
	// viewers/editors. There is no admin-only *read* action on the repositories resource,
	// so write is the honest gate ("you can inspect a repository's management views if you
	// can manage it"). We keep the repositories resource with the repository Name rather
	// than proxying through an unrelated resource (e.g. stats), so this remains correct if
	// access is later scoped to individual repositories.
	case "resources", "stats", "history", "status":
		return toAuthorizerDecision(b.accessWithAdmin.Check(ctx, authlib.CheckRequest{
			Verb:      apiutils.VerbUpdate,
			Group:     provisioning.GROUP,
			Resource:  provisioning.RepositoryResourceInfo.GetName(),
			Name:      a.GetName(),
			Namespace: a.GetNamespace(),
		}, ""))

	// Jobs subresource - check jobs permissions with the verb (editors can manage jobs)
	case "jobs":
		return toAuthorizerDecision(b.accessWithEditor.Check(ctx, authlib.CheckRequest{
			Verb:      a.GetVerb(),
			Group:     provisioning.GROUP,
			Resource:  provisioning.JobResourceInfo.GetName(),
			Namespace: a.GetNamespace(),
		}, ""))

	default:
		id, err := identity.GetRequester(ctx)
		if err != nil {
			return authorizer.DecisionDeny, "failed to find requester", err
		}
		if id.GetIsGrafanaAdmin() {
			return authorizer.DecisionAllow, "", nil
		}
		return authorizer.DecisionDeny, "unmapped subresource defaults to no access", nil
	}
}

// authorizeConnectionSubresource handles authorization for connection subresources.
// Uses the access checker with verb-based authorization.
func (b *APIBuilder) authorizeConnectionSubresource(ctx context.Context, a authorizer.Attributes) (authorizer.Decision, string, error) {
	switch a.GetSubresource() {
	// Connection CRUD - use access checker with the actual verb
	case "":
		return toAuthorizerDecision(b.accessWithAdmin.Check(ctx, authlib.CheckRequest{
			Verb:      a.GetVerb(),
			Group:     provisioning.GROUP,
			Resource:  provisioning.ConnectionResourceInfo.GetName(),
			Name:      a.GetName(),
			Namespace: a.GetNamespace(),
		}, ""))

	case "status":
		return toAuthorizerDecision(b.accessWithAdmin.Check(ctx, authlib.CheckRequest{
			Verb:      a.GetVerb(),
			Group:     provisioning.GROUP,
			Resource:  provisioning.ConnectionResourceInfo.GetName(),
			Name:      a.GetName(),
			Namespace: a.GetNamespace(),
		}, ""))

	// Repositories is read-only
	case "repositories":
		return toAuthorizerDecision(b.accessWithAdmin.Check(ctx, authlib.CheckRequest{
			Verb:      apiutils.VerbGet,
			Group:     provisioning.GROUP,
			Resource:  provisioning.ConnectionResourceInfo.GetName(),
			Name:      a.GetName(),
			Namespace: a.GetNamespace(),
		}, ""))

	// Authorize mutates the connection secrets, so it requires write access
	case "authorize":
		return toAuthorizerDecision(b.accessWithAdmin.Check(ctx, authlib.CheckRequest{
			Verb:      apiutils.VerbUpdate,
			Group:     provisioning.GROUP,
			Resource:  provisioning.ConnectionResourceInfo.GetName(),
			Name:      a.GetName(),
			Namespace: a.GetNamespace(),
		}, ""))

	default:
		id, err := identity.GetRequester(ctx)
		if err != nil {
			return authorizer.DecisionDeny, "failed to find requester", err
		}
		if id.GetIsGrafanaAdmin() {
			return authorizer.DecisionAllow, "", nil
		}
		return authorizer.DecisionDeny, "unmapped subresource defaults to no access", nil
	}
}

// ----------------------------------------------------------------------------
// Authorization helpers
// ----------------------------------------------------------------------------

// toAuthorizerDecision converts an access check error to an authorizer decision tuple.
func toAuthorizerDecision(err error) (authorizer.Decision, string, error) {
	if err != nil {
		return authorizer.DecisionDeny, err.Error(), nil
	}
	return authorizer.DecisionAllow, "", nil
}

// authorizeDefault handles authorization for unmapped resources.
func (b *APIBuilder) authorizeDefault(ctx context.Context) (authorizer.Decision, string, error) {
	id, err := identity.GetRequester(ctx)
	if err != nil {
		return authorizer.DecisionDeny, "failed to find requester", err
	}
	// We haven't bothered with this kind yet.
	if id.GetIsGrafanaAdmin() {
		return authorizer.DecisionAllow, "", nil
	}
	return authorizer.DecisionDeny, "unmapped kind defaults to no access", nil
}

func (b *APIBuilder) GetGroupVersion() schema.GroupVersion {
	return b.gv
}

func (b *APIBuilder) GetResourceInfos(schema.GroupVersion) []apiutils.ResourceInfo {
	infos := []apiutils.ResourceInfo{
		provisioning.RepositoryResourceInfo,
		provisioning.ConnectionResourceInfo,
		provisioning.JobResourceInfo,
	}
	if b.jobHistoryConfig == nil || b.jobHistoryConfig.Loki == nil {
		infos = append(infos, provisioning.HistoricJobResourceInfo)
	}
	return infos
}

func (b *APIBuilder) GetClient() client.ProvisioningV0alpha1Interface {
	return b.client
}

func (b *APIBuilder) GetJobQueue() jobs.Queue {
	return b.jobs
}

func (b *APIBuilder) GetStatusPatcher() *appcontroller.RepositoryStatusPatcher {
	return b.statusPatcher
}

func (b *APIBuilder) GetIncrementalPolicy() repository.IncrementalSyncPolicy {
	return b.incrementalPolicy
}

func (b *APIBuilder) GetHealthChecker() *controller.RepositoryHealthChecker {
	return b.healthChecker
}

// GetResourceClients returns the clients for the resources repositories
// manage. They resolve every group through the API server's config, which
// routes kinds the router alone serves.
func (b *APIBuilder) GetResourceClients() resources.ClientFactory {
	return b.clients
}

func (b *APIBuilder) GetResourceLister() resources.ResourceLister {
	return b.resourceLister
}

func (b *APIBuilder) GetRepoValidator() repository.Validator {
	return b.repoValidator
}

func (b *APIBuilder) GetQuotaGetter() quotas.QuotaGetter {
	return b.quotaGetter
}

// HistoryWriter returns where finished jobs are recorded when that is not the
// provisioning API, and nil otherwise.
func (b *APIBuilder) HistoryWriter() jobs.HistoryWriter {
	if b.jobHistoryLoki == nil {
		return nil
	}
	return b.jobHistoryLoki
}

func (b *APIBuilder) InstallSchema(scheme *runtime.Scheme) error {
	err := provisioning.AddKnownTypes(b.gv, scheme)
	if err != nil {
		return err
	}

	// This is required for --server-side apply
	err = provisioning.AddKnownTypes(provisioning.InternalGroupVersion, scheme)
	if err != nil {
		return err
	}

	// Register custom field label conversion for Repository to enable field selectors like spec.connection.name
	err = scheme.AddFieldLabelConversionFunc(
		b.gv.WithKind("Repository"),
		func(label, value string) (string, string, error) {
			switch label {
			case "metadata.name", "metadata.namespace", "spec.connection.name":
				return label, value, nil
			default:
				return "", "", fmt.Errorf("field label not supported for Repository: %s", label)
			}
		},
	)
	if err != nil {
		return err
	}

	metav1.AddToGroupVersion(scheme, b.gv)

	if b.isPreferredVersion {
		return scheme.SetVersionPriority(b.gv)
	}
	return nil
}

func (b *APIBuilder) AllowedV0Alpha1Resources() []string {
	return []string{builder.AllResourcesAllowed}
}

func (b *APIBuilder) UpdateAPIGroupInfo(apiGroupInfo *genericapiserver.APIGroupInfo, opts builder.APIGroupOptions) error {
	// Create repository storage with custom field selectors (e.g., spec.connection.name)
	repositoryStorage, err := grafanaregistry.NewRegistryStoreWithSelectableFields(
		opts.Scheme,
		provisioning.RepositoryResourceInfo,
		opts.OptsGetter,
		grafanaregistry.SelectableFieldsOptions{
			GetAttrs: RepositoryGetAttrs,
		},
	)
	if err != nil {
		return fmt.Errorf("failed to create repository storage: %w", err)
	}

	repositoryStatusStorage := grafanaregistry.NewRegistryStatusStore(opts.Scheme, repositoryStorage)
	b.repoLister = repository.NewStorageLister(repositoryStorage)

	// Create admission handler and register mutators/validators
	b.admissionHandler = appadmission.NewHandler()

	// Repository mutator and validator
	existingReposValidator := repository.NewVerifyAgainstExistingRepositoriesValidator(b.repoLister, b.quotaGetter)
	connWebhookValidator := repogithub.NewConnectionWebhookValidator(b)
	repoAdmissionValidator := repository.NewAdmissionValidator(b.allowedTargets, b.repoValidator, existingReposValidator, connWebhookValidator)
	b.admissionHandler.RegisterMutator(provisioning.RepositoryResourceInfo.GetName(), repository.NewAdmissionMutator(b.repoFactory, b.minSyncInterval))
	b.admissionHandler.RegisterValidator(provisioning.RepositoryResourceInfo.GetName(), repoAdmissionValidator)
	// Connection mutator and validator
	connAdmissionValidator := connection.NewAdmissionValidator(b.connectionFactory, b.urlValidator)
	connDeleteValidator := connection.NewReferencedByRepositoriesValidator(b.repoLister)
	connCombinedValidator := appadmission.NewCombinedValidator(connAdmissionValidator, connDeleteValidator)
	b.admissionHandler.RegisterMutator(provisioning.ConnectionResourceInfo.GetName(), connection.NewAdmissionMutator(b.connectionFactory))
	b.admissionHandler.RegisterValidator(provisioning.ConnectionResourceInfo.GetName(), connCombinedValidator)
	// Jobs mutator and validator. The mutator attributes each job to the acting
	// user at creation time and the validator enforces that the recorded author
	// is immutable.
	b.admissionHandler.RegisterMutator(provisioning.JobResourceInfo.GetName(), appjobs.NewAdmissionMutator())
	admissionJobs := NewJobsConnector(b, b, b, nil, b.access, b.clients, performanceEnabled)
	// Every job is authorized at admission, so only admission counts the mode
	// of provisioning.changeSetAuthz that a job runs in.
	admissionJobs.modes = b.changeSetAuthzModes
	jobAuthz := appjobs.NewAuthzValidator(admissionJobs)
	b.admissionHandler.RegisterValidator(
		provisioning.JobResourceInfo.GetName(),
		appadmission.NewCombinedValidator(
			appjobs.NewAdmissionValidator(b.jobSupportedResources, performanceEnabled),
			jobAuthz,
		))
	b.admissionHandler.RegisterValidator(provisioning.HistoricJobResourceInfo.GetName(), appjobs.NewHistoricJobAdmissionValidator())

	jobStore, err := grafanaregistry.NewCompleteRegistryStore(opts.Scheme, provisioning.JobResourceInfo, opts.OptsGetter)
	if err != nil {
		return fmt.Errorf("failed to create job storage: %w", err)
	}

	storage := map[string]rest.Storage{}
	// Create job history based on configuration
	// Default to unified storage if no config provided
	var jobHistory jobs.HistoryReader
	if b.jobHistoryLoki != nil {
		jobHistory = b.jobHistoryLoki
	} else {
		historicJobStore, err := grafanaregistry.NewCompleteRegistryStore(opts.Scheme, provisioning.HistoricJobResourceInfo, opts.OptsGetter)
		if err != nil {
			return fmt.Errorf("create historic job storage: %w", err)
		}

		jobHistory, err = jobs.NewStorageBackedHistory(historicJobStore)
		if err != nil {
			return fmt.Errorf("create historic job wrapper: %w", err)
		}
		storage[provisioning.HistoricJobResourceInfo.StoragePath()] = &historicJobStorage{Store: historicJobStore}
	}

	connectionsStore, err := grafanaregistry.NewRegistryStore(opts.Scheme, provisioning.ConnectionResourceInfo, opts.OptsGetter)
	if err != nil {
		return fmt.Errorf("failed to create connection storage: %w", err)
	}
	connectionStatusStorage := grafanaregistry.NewRegistryStatusStore(opts.Scheme, connectionsStore)

	// When serving a non-storage version (e.g. v1beta1), wrap the CRUD stores
	// so that List re-stamps each item's apiVersion to match the served version.
	// See grafanaregistry.VersionedStore for details on why this is necessary.
	if b.gv.Version != provisioning.VERSION {
		storage[provisioning.RepositoryResourceInfo.StoragePath()] = grafanaregistry.NewVersionedStore(repositoryStorage, b.gv)
		storage[provisioning.ConnectionResourceInfo.StoragePath()] = grafanaregistry.NewVersionedStore(connectionsStore, b.gv)
		storage[provisioning.JobResourceInfo.StoragePath()] = grafanaregistry.NewVersionedStore(jobStore, b.gv)
		b.repoStore = grafanaregistry.NewVersionedStore(repositoryStorage, b.gv)
		b.connectionStore = grafanaregistry.NewVersionedStore(connectionsStore, b.gv)
	} else {
		storage[provisioning.RepositoryResourceInfo.StoragePath()] = repositoryStorage
		storage[provisioning.ConnectionResourceInfo.StoragePath()] = connectionsStore
		storage[provisioning.JobResourceInfo.StoragePath()] = jobStore
		b.repoStore = repositoryStorage
		b.connectionStore = connectionsStore
	}
	storage[provisioning.RepositoryResourceInfo.StoragePath("status")] = repositoryStatusStorage

	storage[provisioning.ConnectionResourceInfo.StoragePath("status")] = connectionStatusStorage
	storage[provisioning.ConnectionResourceInfo.StoragePath("repositories")] = WithTimeout(NewConnectionRepositoriesConnector(b), 30*time.Second)
	storage[provisioning.ConnectionResourceInfo.StoragePath("authorize")] = WithTimeout(NewConnectionAuthorizeConnector(b), 30*time.Second)

	// TODO: Add some logic so that the connectors can registered themselves and we don't have logic all over the place
	testTester := repository.NewTester(b.repoValidator, existingReposValidator)

	// TODO: Remove this connector when we deprecate the test endpoint
	// We should use fieldErrors from status instead.
	storage[provisioning.RepositoryResourceInfo.StoragePath("test")] = WithTimeout(NewTestConnector(b, testTester), 30*time.Second)
	// The files subresource authorizes folders and resources with
	// accessWithAdmin. The verb-aware checker (reads fall back to Viewer,
	// writes to Editor) is only used to list files and as a fallback where no
	// folder permission can apply: a new resource in a folder that is not
	// synced into Grafana and has no synced ancestor, in an instance or
	// folderless repository (see resources.NewFilesAuthorizer). Repository-
	// level operations remain Admin-gated by authorizeRepositorySubresource.
	filesAccess := auth.NewVerbAwareAccessChecker(b.accessWithViewer, b.accessWithEditor)
	storage[provisioning.RepositoryResourceInfo.StoragePath("files")] = WithTimeout(NewFilesConnector(b, b.parsers, b.clients, filesAccess, b.newFilesAuthorizerProvider(filesAccess), b.maxFileSize), 30*time.Second)
	storage[provisioning.RepositoryResourceInfo.StoragePath("refs")] = WithTimeout(NewRefsConnector(b), 30*time.Second)
	storage[provisioning.RepositoryResourceInfo.StoragePath("resources")] = WithTimeout(NewListConnector(b, b.resourceLister), 30*time.Second)
	storage[provisioning.RepositoryResourceInfo.StoragePath("stats")] = WithTimeout(NewStatsConnector(b.resourceLister), 30*time.Second)
	storage[provisioning.RepositoryResourceInfo.StoragePath("history")] = WithTimeout(NewHistorySubresource(b), 30*time.Second)
	jobsConnector := NewJobsConnector(b, b, b, jobHistory, b.access, b.clients, performanceEnabled)
	jobsConnector.SetMaxBodySize(b.maxJobBodySize)
	storage[provisioning.RepositoryResourceInfo.StoragePath("jobs")] = WithTimeout(jobsConnector, 30*time.Second)

	// Add any extra storage
	for _, extra := range b.extras {
		if err := extra.UpdateStorage(storage); err != nil {
			return fmt.Errorf("update storage for extra %T: %w", extra, err)
		}
	}

	apiGroupInfo.VersionedResourcesStorageMap[b.gv.Version] = storage
	return nil
}

// performanceEnabled reports whether the synthetic "test" job type is enabled.
// It is evaluated per request via OpenFeature (rather than captured once at
// startup) so the flag behaves consistently with the other provisioning flags.
func performanceEnabled(ctx context.Context) bool {
	return openfeature.NewDefaultClient().Boolean(ctx, featuremgmt.FlagProvisioningPerformance, false, openfeature.TransactionContext(ctx))
}

// Mutate delegates to the admission handler for resource-specific mutation
func (b *APIBuilder) Mutate(ctx context.Context, a admission.Attributes, o admission.ObjectInterfaces) error {
	obj := a.GetObject()

	if obj == nil || a.GetOperation() == admission.Connect {
		return nil // This is normal for sub-resource
	}

	return b.admissionHandler.Mutate(ctx, a, o)
}

// Validate delegates to the admission handler for resource-specific validation
func (b *APIBuilder) Validate(ctx context.Context, a admission.Attributes, o admission.ObjectInterfaces) (err error) {
	return b.admissionHandler.Validate(ctx, a, o)
}

func (b *APIBuilder) jobSupportedResources() []provisioning.SupportedResource {
	supported := b.supportedResourceProvider.Get()
	jobSupportedResources := make([]provisioning.SupportedResource, 0, len(supported))
	for _, r := range supported {
		jobSupportedResources = append(jobSupportedResources, provisioning.SupportedResource{
			Group:    r.Group,
			Kind:     r.Kind,
			Disabled: !r.IsActive(),
		})
	}
	return jobSupportedResources
}

// GetPostStartHooks connects the builder to the API it serves, then hands the
// loopback config to the controller services waiting in [APIBuilder.AwaitLoopbackConfig].
func (b *APIBuilder) GetPostStartHooks() (map[string]genericapiserver.PostStartHookFunc, error) {
	// Each registered version needs its own hook name.
	hookName := "grafana-provisioning-" + b.gv.Version
	return map[string]genericapiserver.PostStartHookFunc{
		hookName: func(hookCtx genericapiserver.PostStartHookContext) error {
			if err := b.connectLoopback(hookCtx.LoopbackClientConfig); err != nil {
				return err
			}
			b.publishLoopbackConfig(hookCtx.LoopbackClientConfig)
			return nil
		},
	}, nil
}

// connectLoopback builds the clients the API handlers need from the loopback config.
func (b *APIBuilder) connectLoopback(config *clientrest.Config) error {
	c, err := clientset.NewForConfig(config)
	if err != nil {
		return err
	}
	b.client = c.ProvisioningV0alpha1()

	b.jobs, err = jobs.NewJobStore(b.client, jobs.ClaimExpiry, b.registry)
	if err != nil {
		return fmt.Errorf("create API client job store: %w", err)
	}

	b.statusPatcher = appcontroller.NewRepositoryStatusPatcher(b.client)
	// FIXME: Health checker uses basic validation only - no additional validators needed
	// since the repository already passed admission validation when it was created/updated.
	// but that leads to possible race conditions when the repository is created/updated and violating some rules.
	b.healthChecker = controller.NewRepositoryHealthChecker(b.statusPatcher, repository.NewTester(b.repoValidator), controller.NewHealthMetricsRecorder(b.registry))
	return nil
}

func (b *APIBuilder) GetOpenAPIDefinitions() common.GetOpenAPIDefinitions {
	if b.gv.Version == "v1beta1" {
		return func(rc common.ReferenceCallback) map[string]common.OpenAPIDefinition {
			defs := provisioning.GetOpenAPIDefinitions(rc)
			return ReplaceOpenAPIVersion(defs, "provisioning", "v0alpha1", "v1beta1")
		}
	}
	return provisioning.GetOpenAPIDefinitions
}

// TODO: move endpoint specific logic to the connector so that we don't have things spread out all over the place.
func (b *APIBuilder) PostProcessOpenAPI(oas *spec3.OpenAPI) (*spec3.OpenAPI, error) {
	oas.Info.Description = "Provisioning"

	root := "/apis/" + b.GetGroupVersion().String() + "/"

	hideHistoricJobPaths(oas.Paths.Paths, root)

	repoprefix := root + "namespaces/{namespace}/repositories/{name}"
	defs := b.GetOpenAPIDefinitions()(func(path string) spec.Ref { return spec.Ref{} })
	refsBase := provisioning.OpenAPIPrefix
	compBase := refsBase

	// For v1beta1, update the component base to use the correct version
	if b.gv.Version == "v1beta1" {
		compBase = strings.Replace(compBase, ".v0alpha1.", ".v1beta1.", 1)
	}

	// TODO: Remove this endpoint when we deprecate the test endpoint
	// We should use fieldErrors from status instead.
	sub := oas.Paths.Paths[repoprefix+"/test"]
	if sub != nil {
		repoSchema := defs[compBase+"Repository"].Schema
		sub.Post.Description = "Check if the configuration is valid. Deprecated: this will go away in favour of fieldErrors from status"
		sub.Post.Deprecated = true
		sub.Post.RequestBody = &spec3.RequestBody{
			RequestBodyProps: spec3.RequestBodyProps{
				Required: false,
				Content: map[string]*spec3.MediaType{
					"application/json": {
						MediaTypeProps: spec3.MediaTypeProps{
							Schema: &repoSchema,
						},
					},
				},
			},
		}
	}

	ref := &spec3.Parameter{
		ParameterProps: spec3.ParameterProps{
			Name:    "ref",
			In:      "query",
			Example: "",
			Examples: map[string]*spec3.Example{
				"": {
					ExampleProps: spec3.ExampleProps{
						Summary: "The default",
					},
				},
				"branch": {
					ExampleProps: spec3.ExampleProps{
						Value:   "my-branch",
						Summary: "Select branch",
					},
				},
				"commit": {
					ExampleProps: spec3.ExampleProps{
						Value:   "7f7cc2153",
						Summary: "Commit hash (or prefix)",
					},
				},
			},
			Description: "branch or commit hash",
			Schema:      spec.StringProperty(),
			Required:    false,
		},
	}

	sub = oas.Paths.Paths[repoprefix+"/resources"]
	if sub != nil {
		sub.Get.Description = "Get the resources this repository manages"
		sub.Get.Parameters = []*spec3.Parameter{
			{
				ParameterProps: spec3.ParameterProps{
					Name:        "limit",
					In:          "query",
					Description: "maximum number of items to return; omit for all of them",
					Schema:      spec.Int64Property(),
					Required:    false,
				},
			},
			{
				ParameterProps: spec3.ParameterProps{
					Name:        "continue",
					In:          "query",
					Description: "continue token from the metadata of the previous page",
					Schema:      spec.StringProperty(),
					Required:    false,
				},
			},
		}
	}

	sub = oas.Paths.Paths[repoprefix+"/history"]
	if sub != nil {
		sub.Get.Description = "Get the history of the repository"
		sub.Get.Parameters = []*spec3.Parameter{ref}
	}

	sub = oas.Paths.Paths[repoprefix+"/history/{path}"]
	if sub != nil {
		sub.Get.Description = "Get the history of a path"
		sub.Get.Parameters = []*spec3.Parameter{ref}
	}

	// Show refs endpoint documentation
	sub = oas.Paths.Paths[repoprefix+"/refs"]
	if sub != nil {
		sub.Get.Description = "Get the repository references"
		sub.Get.Summary = "Repository refs listing"
		sub.Get.Parameters = []*spec3.Parameter{}
		sub.Post = nil
		sub.Put = nil
		sub.Delete = nil

		// Replace the content type for this response
		mt := sub.Get.Responses.StatusCodeResponses[200].Content
		s := defs[compBase+"RefList"].Schema
		mt["*/*"].Schema = &s
	}

	sub = oas.Paths.Paths[repoprefix+"/stats"]
	if sub != nil {
		sub.Get.Description = "Count the resources this repository manages"
		sub.Get.Summary = "Repository resource stats"
		sub.Get.Responses = getJSONResponse("#/components/schemas/" + refsBase + "ResourceCountList")
	}

	// Show a special list command
	sub = oas.Paths.Paths[repoprefix+"/files"]
	if sub != nil {
		delete(oas.Paths.Paths, repoprefix+"/files")
		oas.Paths.Paths[repoprefix+"/files/"] = sub // add the trailing final slash
		sub.Get.Description = "Get the files and content hash"
		sub.Get.Summary = "File listing"
		sub.Get.Parameters = []*spec3.Parameter{ref}
		sub.Post = nil
		sub.Put = nil
		sub.Delete = nil

		// Replace the content type for this response
		mt := sub.Get.Responses.StatusCodeResponses[200].Content
		s := defs[compBase+"FileList"].Schema
		mt["*/*"].Schema = &s
	}

	// update the version with a path
	sub = oas.Paths.Paths[repoprefix+"/files/{path}"]
	if sub != nil {
		sub.Get.Description = "Read value from upstream repository"
		sub.Get.Parameters = []*spec3.Parameter{ref}

		// Add message to the OpenAPI spec
		comment := []*spec3.Parameter{
			ref,
			{
				ParameterProps: spec3.ParameterProps{
					Name:        "message",
					In:          "query",
					Description: "optional message sent with any changes",
					Schema:      spec.StringProperty(),
					Required:    false,
				},
			},
			{
				ParameterProps: spec3.ParameterProps{
					Name:        "skipDryRun",
					In:          "query",
					Description: "do not pro-actively verify the payload",
					Schema:      spec.BooleanProperty(),
					Required:    false,
				},
			},
			{
				ParameterProps: spec3.ParameterProps{
					Name:        "originalPath",
					In:          "query",
					Description: "path of file to move (used with POST method for move operations). Must be same type as target path: file-to-file (e.g., 'some/a.json' -> 'c/d.json') or folder-to-folder (e.g., 'some/' -> 'new/')",
					Schema:      spec.StringProperty(),
					Required:    false,
				},
			},
		}
		sub.Delete.Parameters = comment
		sub.Post.Parameters = comment
		sub.Put.Parameters = comment
		sub.Post.RequestBody = &spec3.RequestBody{
			RequestBodyProps: spec3.RequestBodyProps{
				Content: map[string]*spec3.MediaType{
					"application/json": {
						MediaTypeProps: spec3.MediaTypeProps{
							Schema:  spec.MapProperty(nil),
							Example: &unstructured.Unstructured{},
							Examples: map[string]*spec3.Example{
								"dashboard": {
									ExampleProps: spec3.ExampleProps{
										Value: &unstructured.Unstructured{
											Object: map[string]interface{}{
												"spec": map[string]interface{}{
													"hello": "dashboard",
												},
											},
										},
									},
								},
								"playlist": {
									ExampleProps: spec3.ExampleProps{
										Value: &unstructured.Unstructured{
											Object: map[string]interface{}{
												"spec": map[string]interface{}{
													"hello": "playlist",
												},
											},
										},
									},
								},
							},
						},
					},
					"application/x-yaml": {
						MediaTypeProps: spec3.MediaTypeProps{
							Schema:  spec.MapProperty(nil),
							Example: &unstructured.Unstructured{},
							Examples: map[string]*spec3.Example{
								"dashboard": {
									ExampleProps: spec3.ExampleProps{
										Value: `apiVersion: dashboard.grafana.app/v0alpha1
kind: Dashboard
spec:
  title: Sample dashboard
`,
									},
								},
								"playlist": {
									ExampleProps: spec3.ExampleProps{
										Value: `apiVersion: playlist.grafana.app/v0alpha1
kind: Playlist
spec:
  title: Playlist from provisioning
  interval: 5m
  items:
  - type: dashboard_by_tag
    value: panel-tests
`,
									},
								},
							},
						},
					},
				},
			},
		}
		// POST and put have the same request
		sub.Put.RequestBody = sub.Post.RequestBody
	}

	sub = oas.Paths.Paths[repoprefix+"/jobs"]
	if sub != nil {
		sub.Post.Description = "Register a job for this repository"
		sub.Post.Responses = getJSONResponse("#/components/schemas/" + refsBase + "Job")
		sub.Post.RequestBody = &spec3.RequestBody{
			RequestBodyProps: spec3.RequestBodyProps{
				Content: map[string]*spec3.MediaType{
					"application/json": {
						MediaTypeProps: spec3.MediaTypeProps{
							Schema: &spec.Schema{
								SchemaProps: spec.SchemaProps{
									Ref: spec.MustCreateRef("#/components/schemas/" + refsBase + "JobSpec"),
								},
							},
							Examples: map[string]*spec3.Example{
								"incremental": {
									ExampleProps: spec3.ExampleProps{
										Summary:     "Pull (incremental)",
										Description: "look for changes since the last sync",
										Value: provisioning.JobSpec{
											Pull: &provisioning.SyncJobOptions{
												Incremental: true,
											},
										},
									},
								},
								"pull": {
									ExampleProps: spec3.ExampleProps{
										Summary:     "Pull from repository",
										Description: "pull all files",
										Value: provisioning.JobSpec{
											Pull: &provisioning.SyncJobOptions{
												Incremental: false,
											},
										},
									},
								},
							},
						},
					},
				},
			},
		}

		sub.Get.Description = "List recent jobs"
		sub.Get.Responses = getJSONResponse("#/components/schemas/" + refsBase + "JobList")
	}

	sub = oas.Paths.Paths[repoprefix+"/jobs/{path}"]
	if sub != nil {
		sub.Post = nil
		sub.Get.Description = "Get job by UID"
		sub.Get.Responses = getJSONResponse("#/components/schemas/" + refsBase + "Job")

		// Replace {path} with {uid} (it is a UID query, but all k8s sub-resources are called path)
		for _, v := range sub.Parameters {
			if v.Name == "path" {
				v.Name = "uid"
				v.Description = "Original Job UID"
				break
			}
		}

		delete(oas.Paths.Paths, repoprefix+"/jobs/{path}")
		oas.Paths.Paths[repoprefix+"/jobs/{uid}"] = sub
	}

	// Document connection authorize endpoint
	connectionprefix := root + "namespaces/{namespace}/connections/{name}"
	sub = oas.Paths.Paths[connectionprefix+"/authorize"]
	if sub != nil {
		authorizeSchema := defs[compBase+"ConnectionAuthorizeRequest"].Schema
		sub.Post.Description = "Complete the OAuth authorization of this connection by exchanging an authorization code"
		sub.Post.RequestBody = &spec3.RequestBody{
			RequestBodyProps: spec3.RequestBodyProps{
				Required: true,
				Content: map[string]*spec3.MediaType{
					"application/json": {
						MediaTypeProps: spec3.MediaTypeProps{
							Schema: &authorizeSchema,
						},
					},
				},
			},
		}
		sub.Post.Responses = getJSONResponse("#/components/schemas/" + refsBase + "ConnectionAuthorizeRequest")
	}

	// Document connection repositories endpoint
	sub = oas.Paths.Paths[connectionprefix+"/repositories"]
	if sub != nil {
		sub.Get.Description = "List repositories available from the external git provider through this connection. Returns 501 Not Implemented for connection types that cannot list repositories"
		sub.Get.Summary = "List external repositories"
		sub.Get.Parameters = []*spec3.Parameter{}
		sub.Post = nil
		sub.Put = nil
		sub.Delete = nil

		// Replace the content type for this response
		mt := sub.Get.Responses.StatusCodeResponses[200].Content
		s := defs[compBase+"ExternalRepositoryList"].Schema
		mt["*/*"].Schema = &s
	}

	// Run all extra post-processors.
	for _, extra := range b.extras {
		if err := extra.PostProcessOpenAPI(oas); err != nil {
			return nil, fmt.Errorf("post-process OpenAPI for extra %T: %w", extra, err)
		}
	}

	// Add any missing definitions
	//-----------------------------
	for k, v := range defs {
		if oas.Components.Schemas[k] == nil {
			oas.Components.Schemas[k] = &v.Schema
		}
	}
	schema := oas.Components.Schemas[compBase+"RepositoryViewList"].Properties["items"]
	schema.Items = &spec.SchemaOrArray{
		Schema: &spec.Schema{
			SchemaProps: spec.SchemaProps{
				AllOf: []spec.Schema{
					{
						SchemaProps: spec.SchemaProps{
							Ref: spec.MustCreateRef("#/components/schemas/" + compBase + "RepositoryView"),
						},
					},
				},
			},
		},
	}
	oas.Components.Schemas[compBase+"RepositoryViewList"].Properties["items"] = schema

	// availableResources is an array of SupportedResource; its $ref is stripped by the
	// defs loop above (empty ReferenceCallback) and has to be re-attached (same pattern
	// as RepositoryViewList.items).
	availableResources := oas.Components.Schemas[compBase+"RepositoryViewList"].Properties["availableResources"]
	availableResources.Items = &spec.SchemaOrArray{
		Schema: &spec.Schema{
			SchemaProps: spec.SchemaProps{
				AllOf: []spec.Schema{
					{
						SchemaProps: spec.SchemaProps{
							Ref: spec.MustCreateRef("#/components/schemas/" + compBase + "SupportedResource"),
						},
					},
				},
			},
		},
	}
	oas.Components.Schemas[compBase+"RepositoryViewList"].Properties["availableResources"] = availableResources

	// Fix up the RepositoryView.commit ref. Schemas added via the defs loop above
	// use an empty ReferenceCallback, so non-primitive fields like commit lose
	// their $ref and have to be re-attached here (same pattern as RepositoryViewList.items).
	commitSchema := oas.Components.Schemas[compBase+"RepositoryView"].Properties["commit"]
	commitSchema.AllOf = []spec.Schema{
		{
			SchemaProps: spec.SchemaProps{
				Ref: spec.MustCreateRef("#/components/schemas/" + compBase + "CommitOptions"),
			},
		},
	}
	oas.Components.Schemas[compBase+"RepositoryView"].Properties["commit"] = commitSchema

	// Re-attach the RepositoryView.branchOptions ref for the same reason as commit above.
	branchOptionsSchema := oas.Components.Schemas[compBase+"RepositoryView"].Properties["branchOptions"]
	branchOptionsSchema.AllOf = []spec.Schema{
		{
			SchemaProps: spec.SchemaProps{
				Ref: spec.MustCreateRef("#/components/schemas/" + compBase + "BranchOptions"),
			},
		},
	}
	oas.Components.Schemas[compBase+"RepositoryView"].Properties["branchOptions"] = branchOptionsSchema

	// Re-attach the RepositoryView.pullRequest ref for the same reason as commit above.
	pullRequestSchema := oas.Components.Schemas[compBase+"RepositoryView"].Properties["pullRequest"]
	pullRequestSchema.AllOf = []spec.Schema{
		{
			SchemaProps: spec.SchemaProps{
				Ref: spec.MustCreateRef("#/components/schemas/" + compBase + "PullRequestOptions"),
			},
		},
	}
	oas.Components.Schemas[compBase+"RepositoryView"].Properties["pullRequest"] = pullRequestSchema

	countSpec := &spec.SchemaOrArray{
		Schema: &spec.Schema{
			SchemaProps: spec.SchemaProps{
				AllOf: []spec.Schema{
					{
						SchemaProps: spec.SchemaProps{
							Ref: spec.MustCreateRef("#/components/schemas/" + refsBase + "ResourceCount"),
						},
					},
				},
			},
		},
	}
	managerSpec := &spec.SchemaOrArray{
		Schema: &spec.Schema{
			SchemaProps: spec.SchemaProps{
				AllOf: []spec.Schema{
					{
						SchemaProps: spec.SchemaProps{
							Ref: spec.MustCreateRef("#/components/schemas/" + compBase + "ManagerStats"),
						},
					},
				},
			},
		},
	}
	schema = oas.Components.Schemas[compBase+"ResourceStats"].Properties["instance"]
	schema.Items = countSpec
	oas.Components.Schemas[compBase+"ResourceStats"].Properties["instance"] = schema

	schema = oas.Components.Schemas[compBase+"ResourceStats"].Properties["unmanaged"]
	schema.Items = countSpec
	oas.Components.Schemas[compBase+"ResourceStats"].Properties["unmanaged"] = schema

	schema = oas.Components.Schemas[compBase+"ResourceStats"].Properties["managed"]
	schema.Items = managerSpec
	oas.Components.Schemas[compBase+"ResourceStats"].Properties["managed"] = schema

	schema = oas.Components.Schemas[compBase+"ManagerStats"].Properties["stats"]
	schema.Items = countSpec
	oas.Components.Schemas[compBase+"ManagerStats"].Properties["stats"] = schema

	schema = oas.Components.Schemas[compBase+"ResourceCountList"].Properties["items"]
	schema.Items = countSpec
	oas.Components.Schemas[compBase+"ResourceCountList"].Properties["items"] = schema

	// Clean up version-specific schemas and metadata
	switch b.gv.Version {
	case "v1beta1":
		// For v1beta1, replace all v0alpha1 references with v1beta1 and remove old schemas
		ReplaceOpenAPISpecVersion(oas, "provisioning", "v0alpha1", "v1beta1")
		// Ensure GVK extensions are present for top-level resources
		ensureGVKForVersion(oas, "provisioning.grafana.app", "v1beta1")
	case "v0alpha1":
		// For v0alpha1, remove any v1beta1 schemas and filter GVK metadata
		ReplaceOpenAPISpecVersion(oas, "provisioning", "v1beta1", "v0alpha1")
	}

	return oas, nil
}

// Historic jobs are internal. Keep both resource routes and any cross-namespace
// subresource routes out of the public API description.
func hideHistoricJobPaths(paths map[string]*spec3.Path, root string) {
	prefixes := []string{
		root + "historicjobs",
		root + "namespaces/{namespace}/historicjobs",
	}
	for path := range paths {
		for _, prefix := range prefixes {
			if strings.HasPrefix(path, prefix) {
				delete(paths, path)
				break
			}
		}
	}
}

// Helpers for fetching valid Repository objects
// TODO: where should the helpers live?

func (b *APIBuilder) GetRepository(ctx context.Context, name string) (repository.Repository, error) {
	obj, err := b.repoStore.Get(ctx, name, &metav1.GetOptions{})
	if err != nil {
		return nil, err
	}
	return b.asRepository(ctx, obj, nil)
}

func (b *APIBuilder) GetConnection(ctx context.Context, name string) (connection.Connection, error) {
	obj, err := b.connectionStore.Get(ctx, name, &metav1.GetOptions{})
	if err != nil {
		return nil, err
	}
	return b.asConnection(ctx, obj, nil)
}

func (b *APIBuilder) GetConnectionSpec(ctx context.Context, name string) (*provisioning.Connection, error) {
	obj, err := b.connectionStore.Get(ctx, name, &metav1.GetOptions{})
	if err != nil {
		return nil, err
	}
	c, ok := obj.(*provisioning.Connection)
	if !ok {
		return nil, fmt.Errorf("unexpected connection type %T", obj)
	}
	return c, nil
}

func (b *APIBuilder) GetRepoFactory() repository.Factory {
	return b.repoFactory
}

func (b *APIBuilder) GetConnectionFactory() connection.Factory {
	return b.connectionFactory
}

func (b *APIBuilder) GetHealthyRepository(ctx context.Context, name string) (repository.Repository, error) {
	repo, err := b.GetRepository(ctx, name)
	if err != nil {
		return nil, err
	}

	status := repo.Config().Status.Health
	if !status.Healthy {
		return nil, &apierrors.StatusError{ErrStatus: metav1.Status{
			Code:    http.StatusFailedDependency,
			Message: "The repository configuration is not healthy",
		}}
	}

	return repo, err
}

// GetPolicyRuleEvaluator defines the rules for logging auditing events from the API server.
func (b *APIBuilder) GetPolicyRuleEvaluator() auditing.PolicyRuleEvaluator {
	return auditing.NewDefaultGrafanaPolicyRuleEvaluator()
}

func (b *APIBuilder) asRepository(ctx context.Context, obj runtime.Object, old runtime.Object) (repository.Repository, error) {
	if obj == nil {
		return nil, fmt.Errorf("missing repository object")
	}

	r, ok := obj.(*provisioning.Repository)
	if !ok {
		return nil, fmt.Errorf("expected repository configuration")
	}

	// Copy previous values if they exist
	if old != nil {
		if oldRepo, ok := old.(*provisioning.Repository); ok {
			repository.CopySecureValues(r, oldRepo)
		}
	}

	return b.repoFactory.Build(ctx, r)
}

func (b *APIBuilder) asConnection(ctx context.Context, obj runtime.Object, old runtime.Object) (connection.Connection, error) {
	if obj == nil {
		return nil, fmt.Errorf("missing connection object")
	}

	c, ok := obj.(*provisioning.Connection)
	if !ok {
		return nil, fmt.Errorf("expected connection object")
	}

	// Copy previous values if they exist
	if old != nil {
		if oldConn, ok := old.(*provisioning.Connection); ok {
			connection.CopySecureValues(c, oldConn)
		}
	}

	return b.connectionFactory.Build(ctx, c)
}

func getJSONResponse(ref string) *spec3.Responses {
	return &spec3.Responses{
		ResponsesProps: spec3.ResponsesProps{
			StatusCodeResponses: map[int]*spec3.Response{
				200: {
					ResponseProps: spec3.ResponseProps{
						Content: map[string]*spec3.MediaType{
							"application/json": {
								MediaTypeProps: spec3.MediaTypeProps{
									Schema: &spec.Schema{
										SchemaProps: spec.SchemaProps{
											Ref: spec.MustCreateRef(ref),
										},
									},
								},
							},
						},
						Description: "OK",
					},
				},
			},
		},
	}
}
