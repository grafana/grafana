package provisioning

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"sync"
	"time"

	"github.com/grafana/dskit/backoff"
	"github.com/grafana/dskit/services"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	apierrors "k8s.io/apimachinery/pkg/api/errors"

	"github.com/grafana/grafana/pkg/infra/db"
	"github.com/grafana/grafana/pkg/infra/log"
	"github.com/grafana/grafana/pkg/infra/serverlock"
	"github.com/grafana/grafana/pkg/infra/serverready"
	"github.com/grafana/grafana/pkg/infra/tracing"
	"github.com/grafana/grafana/pkg/registry"
	"github.com/grafana/grafana/pkg/services/accesscontrol"
	"github.com/grafana/grafana/pkg/services/correlations"
	dashboardservice "github.com/grafana/grafana/pkg/services/dashboards"
	datasourceservice "github.com/grafana/grafana/pkg/services/datasources"
	"github.com/grafana/grafana/pkg/services/encryption"
	"github.com/grafana/grafana/pkg/services/featuremgmt"
	"github.com/grafana/grafana/pkg/services/folder"
	alertingauthz "github.com/grafana/grafana/pkg/services/ngalert/accesscontrol"
	ngmodels "github.com/grafana/grafana/pkg/services/ngalert/models"
	"github.com/grafana/grafana/pkg/services/ngalert/notifier"
	"github.com/grafana/grafana/pkg/services/ngalert/notifier/legacy_storage"
	v1 "github.com/grafana/grafana/pkg/services/ngalert/notifier/legacy_storage/v1"
	"github.com/grafana/grafana/pkg/services/ngalert/notifier/routes"
	"github.com/grafana/grafana/pkg/services/ngalert/provisioning"
	"github.com/grafana/grafana/pkg/services/ngalert/provisioning/validation"
	alertingrules "github.com/grafana/grafana/pkg/services/ngalert/rules"
	alertstore "github.com/grafana/grafana/pkg/services/ngalert/store"
	"github.com/grafana/grafana/pkg/services/ngalert/store/provenance"
	"github.com/grafana/grafana/pkg/services/notifications"
	"github.com/grafana/grafana/pkg/services/org"
	"github.com/grafana/grafana/pkg/services/pluginsintegration/pluginsettings"
	"github.com/grafana/grafana/pkg/services/pluginsintegration/pluginstore"
	"github.com/grafana/grafana/pkg/services/promtypemigration"
	prov_alerting "github.com/grafana/grafana/pkg/services/provisioning/alerting"
	"github.com/grafana/grafana/pkg/services/provisioning/dashboards"
	"github.com/grafana/grafana/pkg/services/provisioning/datasources"
	"github.com/grafana/grafana/pkg/services/provisioning/plugins"
	"github.com/grafana/grafana/pkg/services/quota"
	"github.com/grafana/grafana/pkg/services/secrets"
	"github.com/grafana/grafana/pkg/services/user"
	"github.com/grafana/grafana/pkg/setting"
	"github.com/grafana/grafana/pkg/storage/legacysql/dualwrite"
)

const ServiceName = "provisioning"

// Dashboard provisioning can transiently fail at startup when the folder API is
// not yet available (e.g. an aggregated folder.grafana.app that is still coming
// up). Retry a bounded number of times before falling back to the allow-list, so
// a brief folder outage does not silently leave dashboards unprovisioned until
// the next restart.
const (
	defaultDashboardProvisionRetries      = 5
	defaultDashboardProvisionRetryBackoff = 15 * time.Second
)

func ProvideService(
	ac accesscontrol.AccessControl,
	ruleMutationValidator provisioning.RuleMutationValidator,
	cfg *setting.Cfg,
	features featuremgmt.FeatureToggles,
	sqlStore db.DB,
	pluginStore pluginstore.Store,
	alertingStore *alertstore.DBstore,
	ruleService alertingrules.RuleService,
	provenanceStore *provenance.ProvenanceStore,
	encryptionService encryption.Internal,
	notificatonService *notifications.NotificationService,
	dashboardProvisioningService dashboardservice.DashboardProvisioningService,
	datasourceService datasourceservice.DataSourceService,
	correlationsService correlations.Service,
	dashboardService dashboardservice.DashboardService,
	folderService folder.Service,
	pluginSettings pluginsettings.Service,
	quotaService quota.Service,
	secrectService secrets.Service, //nolint:staticcheck // SA1019: Legacy envelope encryption for single-tenant feature
	orgService org.Service,
	userService user.Service,
	resourcePermissions accesscontrol.ReceiverPermissionsService,
	tracer tracing.Tracer,
	dual dualwrite.Service,
	promTypeMigrationProvider promtypemigration.PromTypeMigrationProvider,
	serverLockService *serverlock.ServerLockService,
	routesPermissions accesscontrol.RoutePermissionsService,
	serverReady *serverready.Service,
) (*ProvisioningServiceImpl, error) {
	s := &ProvisioningServiceImpl{
		ruleMutationValidator:        ruleMutationValidator,
		Cfg:                          cfg,
		features:                     features,
		SQLStore:                     sqlStore,
		ac:                           ac,
		pluginStore:                  pluginStore,
		alertingStore:                alertingStore,
		ruleService:                  ruleService,
		provenanceStore:              provenanceStore,
		EncryptionService:            encryptionService,
		NotificationService:          notificatonService,
		newDashboardProvisioner:      dashboards.New,
		provisionDatasources:         datasources.Provision,
		provisionPlugins:             plugins.Provision,
		provisionAlerting:            prov_alerting.Provision,
		dashboardProvisioningService: dashboardProvisioningService,
		dashboardService:             dashboardService,
		datasourceService:            datasourceService,
		correlationsService:          correlationsService,
		pluginsSettings:              pluginSettings,
		quotaService:                 quotaService,
		secretService:                secrectService,
		log:                          log.New("provisioning"),
		orgService:                   orgService,
		userService:                  userService,
		folderService:                folderService,
		resourcePermissions:          resourcePermissions,
		tracer:                       tracer,
		migratePrometheusType:        promTypeMigrationProvider.Run,
		dual:                         dual,
		serverLock:                   serverLockService,
		routesPermissions:            routesPermissions,
		serverReady:                  serverReady,

		dashboardProvisionRetries:      defaultDashboardProvisionRetries,
		dashboardProvisionRetryBackoff: defaultDashboardProvisionRetryBackoff,
	}

	s.NamedService = services.NewBasicService(s.starting, s.running, nil).WithName(ServiceName)

	if err := s.setDashboardProvisioner(context.Background()); err != nil {
		return nil, err
	}

	return s, nil
}

func (ps *ProvisioningServiceImpl) starting(ctx context.Context) error {
	if err := ps.ProvisionDatasources(ctx); err != nil {
		ps.log.Error("Failed to provision data sources", "error", err)
		return err
	}

	if err := ps.ProvisionPlugins(ctx); err != nil {
		ps.log.Error("Failed to provision plugins", "error", err)
		return err
	}

	if err := ps.ProvisionAlerting(ctx); err != nil {
		ps.log.Error("Failed to provision alerting", "error", err)
		return err
	}

	// Migrating prom types relies on data source provisioning to already be completed
	// If we can make services depend on other services completing first,
	// then we should remove this from provisioning
	if err := ps.migratePrometheusType(ctx); err != nil {
		ps.log.Error("Failed to migrate Prometheus type", "error", err)
		return err
	}

	if ps.Cfg.ClassicProvisioningDashboardsWaitForReady {
		return nil
	}
	return ps.provisionDashboardsOnStartup(ctx)
}

func (ps *ProvisioningServiceImpl) provisionDashboardsOnStartup(ctx context.Context) error {
	if err := ps.provisionDashboardsWithRetry(ctx); err != nil {
		ps.log.Error("Failed to provision dashboard", "error", err)
		// Consider the allow list of errors for which running the provisioning service should not
		// fail. For now this includes only dashboards.ErrGetOrCreateFolder.
		if !errors.Is(err, dashboards.ErrGetOrCreateFolder) {
			return err
		}
	}
	return nil
}

// isRetriableFolderError reports whether a dashboard provisioning failure is a
// transient folder-API condition worth retrying (e.g. the aggregated folder API
// not yet available at startup), as opposed to a permanent configuration error
// (invalid folder UID, path deeper than the max nested depth) that waiting cannot fix.
func isRetriableFolderError(err error) bool {
	if !errors.Is(err, dashboards.ErrGetOrCreateFolder) {
		return false
	}
	if apierrors.IsServiceUnavailable(err) || apierrors.IsServerTimeout(err) ||
		apierrors.IsTimeout(err) || apierrors.IsTooManyRequests(err) {
		return true
	}
	// Folder lookups over unified storage surface raw gRPC status errors from the
	// search client that the Kubernetes apierrors predicates above do not match.
	switch status.Code(err) {
	case codes.Unavailable, codes.DeadlineExceeded, codes.ResourceExhausted:
		return true
	default:
		return false
	}
}

// provisionDashboardsWithRetry retries dashboard provisioning while it fails
// because the folder API is transiently unavailable. Any other error (including
// permanent folder configuration errors) returns immediately. The final error is
// returned to the caller, which allow-lists ErrGetOrCreateFolder so a folder
// outage does not block startup.
func (ps *ProvisioningServiceImpl) provisionDashboardsWithRetry(ctx context.Context) error {
	bo := backoff.New(ctx, backoff.Config{
		// Min==Max keeps the historical fixed backoff between attempts.
		MinBackoff: ps.dashboardProvisionRetryBackoff,
		MaxBackoff: ps.dashboardProvisionRetryBackoff,
		MaxRetries: ps.dashboardProvisionRetries,
	})
	var err error
	for {
		err = ps.ProvisionDashboards(ctx)
		if err == nil || !isRetriableFolderError(err) {
			return err
		}
		if !bo.Ongoing() {
			// Ongoing() is also false when the context is cancelled; surface the
			// cancellation rather than the allow-listed folder error in that case.
			if ctxErr := ctx.Err(); ctxErr != nil {
				return ctxErr
			}
			return err
		}
		ps.log.Warn("Failed to provision dashboards, folder API unavailable; retrying",
			"attempt", bo.NumRetries()+1, "maxRetries", ps.dashboardProvisionRetries, "error", err)
		bo.Wait()
		if ctxErr := ctx.Err(); ctxErr != nil {
			// Return the cancellation, not the folder error, so an aborted startup
			// is not allow-listed and reported as success by the caller.
			return ctxErr
		}
	}
}

func (ps *ProvisioningServiceImpl) running(ctx context.Context) error {
	if ps.Cfg.ClassicProvisioningDashboardsWaitForReady {
		// HTTP startup depends on this service reaching Running, so the readiness
		// wait must happen here rather than in starting.
		ps.log.Info("Waiting for Grafana readiness before provisioning dashboards")
		if err := ps.serverReady.Wait(ctx); err != nil {
			if ctx.Err() != nil {
				return nil
			}
			return err
		}
		if err := ps.provisionDashboardsOnStartup(ctx); err != nil {
			if ctx.Err() != nil && errors.Is(err, ctx.Err()) {
				return nil
			}
			return err
		}
	}

	for {
		// Wait for unlock. This is tied to new dashboardProvisioner to be instantiated before we start polling.
		ps.mutex.Lock()
		if ctx.Err() != nil {
			ps.cancelPolling()
			ps.mutex.Unlock()
			return nil
		}
		// Using background here because otherwise if root context was canceled the select later on would
		// non-deterministically take one of the route possibly going into one polling loop before exiting.
		pollingContext, cancelFun := context.WithCancel(context.Background())
		ps.pollingCtxCancel = cancelFun
		ps.getDashboardProvisioner().PollChanges(pollingContext)
		ps.mutex.Unlock()

		select {
		case <-pollingContext.Done():
			// Polling was canceled.
			continue
		case <-ctx.Done():
			// Root server context was cancelled so cancel polling and leave.
			ps.mutex.Lock()
			ps.cancelPolling()
			ps.mutex.Unlock()
			return nil
		}
	}
}

func (ps *ProvisioningServiceImpl) setDashboardProvisioner(ctx context.Context) error {
	dashboardPath := filepath.Join(ps.Cfg.ProvisioningPath, "dashboards")
	dashProvisioner, err := ps.newDashboardProvisioner(ctx, dashboardPath, ps.dashboardProvisioningService, ps.Cfg, ps.orgService, ps.dashboardService, ps.folderService, ps.serverLock)
	if err != nil {
		return fmt.Errorf("%v: %w", "Failed to create provisioner", err)
	}
	ps.dashboardProvisionerMutex.Lock()
	ps.dashboardProvisioner = dashProvisioner
	ps.dashboardProvisionerMutex.Unlock()
	return nil
}

func (ps *ProvisioningServiceImpl) getDashboardProvisioner() dashboards.DashboardProvisioner {
	ps.dashboardProvisionerMutex.RLock()
	defer ps.dashboardProvisionerMutex.RUnlock()
	return ps.dashboardProvisioner
}

type ProvisioningService interface {
	registry.BackgroundService
	RunInitProvisioners(ctx context.Context) error
	ProvisionDatasources(ctx context.Context) error
	ProvisionPlugins(ctx context.Context) error
	ProvisionDashboards(ctx context.Context) error
	ProvisionAlerting(ctx context.Context) error
	GetDashboardProvisionerResolvedPath(name string) string
	GetAllowUIUpdatesFromConfig(name string) bool
}

// Used for testing purposes
func newProvisioningServiceImpl(
	newDashboardProvisioner dashboards.DashboardProvisionerFactory,
	provisionDatasources func(context.Context, string, datasources.BaseDataSourceService, datasources.CorrelationsStore, org.Service) error,
	provisionPlugins func(context.Context, string, pluginstore.Store, pluginsettings.Service, org.Service) error,
	migratePrometheusType func(context.Context) error,
) (*ProvisioningServiceImpl, error) {
	s := &ProvisioningServiceImpl{
		ruleMutationValidator:   provisioning.NoopRuleMutationValidator{},
		log:                     log.New("provisioning"),
		newDashboardProvisioner: newDashboardProvisioner,
		provisionDatasources:    provisionDatasources,
		provisionPlugins:        provisionPlugins,
		Cfg:                     setting.NewCfg(),
		migratePrometheusType:   migratePrometheusType,
		serverReady:             serverready.ProvideService(),

		dashboardProvisionRetries:      defaultDashboardProvisionRetries,
		dashboardProvisionRetryBackoff: defaultDashboardProvisionRetryBackoff,
	}

	s.NamedService = services.NewBasicService(s.starting, s.running, nil).WithName(ServiceName)

	if err := s.setDashboardProvisioner(context.Background()); err != nil {
		return nil, err
	}

	return s, nil
}

type ProvisioningServiceImpl struct {
	services.NamedService
	Cfg                          *setting.Cfg
	features                     featuremgmt.FeatureToggles
	SQLStore                     db.DB
	orgService                   org.Service
	userService                  user.Service
	ac                           accesscontrol.AccessControl
	ruleMutationValidator        provisioning.RuleMutationValidator
	pluginStore                  pluginstore.Store
	alertingStore                *alertstore.DBstore
	ruleService                  alertingrules.RuleService
	provenanceStore              *provenance.ProvenanceStore
	EncryptionService            encryption.Internal
	NotificationService          *notifications.NotificationService
	log                          log.Logger
	pollingCtxCancel             context.CancelFunc
	newDashboardProvisioner      dashboards.DashboardProvisionerFactory
	dashboardProvisioner         dashboards.DashboardProvisioner
	dashboardProvisionerMutex    sync.RWMutex
	serverReady                  *serverready.Service
	provisionDatasources         func(context.Context, string, datasources.BaseDataSourceService, datasources.CorrelationsStore, org.Service) error
	provisionPlugins             func(context.Context, string, pluginstore.Store, pluginsettings.Service, org.Service) error
	provisionAlerting            func(context.Context, prov_alerting.ProvisionerConfig) error
	mutex                        sync.Mutex
	dashboardProvisioningService dashboardservice.DashboardProvisioningService
	dashboardService             dashboardservice.DashboardService
	datasourceService            datasourceservice.DataSourceService
	correlationsService          correlations.Service
	pluginsSettings              pluginsettings.Service
	quotaService                 quota.Service
	secretService                secrets.Service //nolint:staticcheck // SA1019: Legacy envelope encryption for single-tenant feature
	folderService                folder.Service
	resourcePermissions          accesscontrol.ReceiverPermissionsService
	routesPermissions            accesscontrol.RoutePermissionsService
	tracer                       tracing.Tracer
	dual                         dualwrite.Service
	serverLock                   *serverlock.ServerLockService
	migratePrometheusType        func(context.Context) error

	dashboardProvisionRetries      int
	dashboardProvisionRetryBackoff time.Duration
}

func (ps *ProvisioningServiceImpl) RunInitProvisioners(ctx context.Context) error {
	// We had to move the initialization of OSS provisioners to Run()
	// because they need the /apis/* endpoints to be ready and listening.
	// They query these endpoints to retrieve folders and dashboards.
	return nil
}

func (ps *ProvisioningServiceImpl) Run(ctx context.Context) error {
	if err := ps.StartAsync(ctx); err != nil {
		return err
	}
	stopCtx := context.Background()
	return ps.AwaitTerminated(stopCtx)
}

func (ps *ProvisioningServiceImpl) ProvisionDatasources(ctx context.Context) error {
	ps.mutex.Lock()
	defer ps.mutex.Unlock()
	datasourcePath := filepath.Join(ps.Cfg.ProvisioningPath, "datasources")
	if err := ps.provisionDatasources(ctx, datasourcePath, ps.datasourceService, ps.correlationsService, ps.orgService); err != nil {
		err = fmt.Errorf("%v: %w", "Datasource provisioning error", err)
		ps.log.Error("Failed to provision data sources", "error", err)
		return err
	}
	return nil
}

func (ps *ProvisioningServiceImpl) ProvisionPlugins(ctx context.Context) error {
	ps.mutex.Lock()
	defer ps.mutex.Unlock()
	appPath := filepath.Join(ps.Cfg.ProvisioningPath, "plugins")
	if err := ps.provisionPlugins(ctx, appPath, ps.pluginStore, ps.pluginsSettings, ps.orgService); err != nil {
		err = fmt.Errorf("%v: %w", "app provisioning error", err)
		ps.log.Error("Failed to provision plugins", "error", err)
		return err
	}
	return nil
}

func (ps *ProvisioningServiceImpl) ProvisionDashboards(ctx context.Context) error {
	if ps.Cfg.ClassicProvisioningDashboardsWaitForReady {
		if err := ps.serverReady.Wait(ctx); err != nil {
			return err
		}
	}

	ps.mutex.Lock()
	defer ps.mutex.Unlock()
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := ps.setDashboardProvisioner(ctx); err != nil {
		return fmt.Errorf("%v: %w", "Failed to create provisioner", err)
	}

	ps.cancelPolling()
	provisioner := ps.getDashboardProvisioner()
	provisioner.CleanUpOrphanedDashboards(ctx)

	err := provisioner.Provision(ctx)
	if err != nil {
		return fmt.Errorf("%v: %w", "Failed to provision dashboards", err)
	}
	return nil
}

func (ps *ProvisioningServiceImpl) ProvisionAlerting(ctx context.Context) error {
	alertingPath := filepath.Join(ps.Cfg.ProvisioningPath, "alerting")
	ruleService := provisioning.NewAlertRuleService(
		ps.ruleService,
		ps.provenanceStore,
		ps.folderService,
		// ps.dashboardService,
		ps.quotaService,
		ps.SQLStore,
		int64(ps.Cfg.UnifiedAlerting.DefaultRuleEvaluationInterval.Seconds()),
		int64(ps.Cfg.UnifiedAlerting.BaseInterval.Seconds()),
		ps.Cfg.UnifiedAlerting.RulesPerRuleGroupLimit,
		ps.log,
		notifier.NewCachedNotificationSettingsValidationService(ps.alertingStore),
		alertingauthz.NewRuleService(ps.ac),
		ps.ruleMutationValidator,
	)
	configStore := legacy_storage.NewAlertmanagerConfigStore(ps.alertingStore, notifier.NewExtraConfigsCrypto(ps.secretService), ps.features).
		WithMaxConfigSize(ps.Cfg.UnifiedAlerting.AlertmanagerMaxConfigSize)
	routeService := routes.NewService(
		configStore,
		ps.provenanceStore,
		ps.alertingStore,
		ps.Cfg.UnifiedAlerting,
		ps.features,
		ps.log,
		validation.ValidateProvenanceRelaxed,
		ps.tracer,
		alertingauthz.NewRouteAccess[*v1.ManagedRoute](ps.ac, ps.routesPermissions, true),
	)
	receiverAuthz := alertingauthz.NewReceiverAccess[*ngmodels.Receiver](ps.ac, true)
	emailValidator := notifier.NewEmailValidator(ps.orgService, ps.Cfg.UnifiedAlerting.LimitEmailToOrgMembers)
	receiverSvc := notifier.NewReceiverService(
		receiverAuthz,
		configStore,
		ps.provenanceStore,
		ps.ruleService,
		routeService,
		ps.secretService,
		ps.SQLStore,
		ps.log,
		ps.resourcePermissions,
		ps.tracer,
		validation.ValidateProvenanceRelaxed,
		false,
		ps.Cfg.UnifiedAlerting.AllowedIntegrations,
		emailValidator,
		notifier.NoopReceiverStatusFetcher{},
	)
	contactPointService := provisioning.NewContactPointService(receiverAuthz, configStore, ps.secretService,
		ps.provenanceStore, ps.SQLStore, receiverSvc, ps.log, ps.ruleService, ps.resourcePermissions, ps.Cfg.UnifiedAlerting.AllowedIntegrations, emailValidator)
	notificationPolicyService := provisioning.NewNotificationPolicyService(configStore,
		ps.provenanceStore, ps.SQLStore, routeService, ps.Cfg.UnifiedAlerting, ps.log, validation.ValidateProvenanceRelaxed)
	mutetimingsService := provisioning.NewMuteTimingService(configStore, ps.provenanceStore, ps.alertingStore, ps.log, ps.ruleService, routeService, validation.ValidateProvenanceRelaxed)
	templateService := provisioning.NewTemplateService(configStore, ps.provenanceStore, ps.alertingStore, ps.log, validation.ValidateProvenanceRelaxed)
	if ps.Cfg.UnifiedAlerting.ValidateTemplateExternalURL {
		templateService = templateService.WithExternalURLCheckOnChange()
	}
	cfg := prov_alerting.ProvisionerConfig{
		Path:                       alertingPath,
		RuleService:                *ruleService,
		FolderService:              ps.folderService,
		DashboardProvService:       ps.dashboardProvisioningService,
		ContactPointService:        *contactPointService,
		NotificiationPolicyService: *notificationPolicyService,
		MuteTimingService:          *mutetimingsService,
		TemplateService:            *templateService,
	}
	return ps.provisionAlerting(ctx, cfg)
}

func (ps *ProvisioningServiceImpl) GetDashboardProvisionerResolvedPath(name string) string {
	return ps.getDashboardProvisioner().GetProvisionerResolvedPath(name)
}

func (ps *ProvisioningServiceImpl) GetAllowUIUpdatesFromConfig(name string) bool {
	return ps.getDashboardProvisioner().GetAllowUIUpdatesFromConfig(name)
}

func (ps *ProvisioningServiceImpl) cancelPolling() {
	if ps.pollingCtxCancel != nil {
		ps.log.Debug("Stop polling for dashboard changes")
		ps.pollingCtxCancel()
	}
	ps.pollingCtxCancel = nil
}
