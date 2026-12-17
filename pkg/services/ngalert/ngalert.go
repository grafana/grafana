package ngalert

import (
	"context"
	"fmt"
	"net/url"
	"time"

	"github.com/benbjohnson/clock"
	"github.com/prometheus/alertmanager/featurecontrol"
	"github.com/prometheus/alertmanager/matchers/compat"
	"golang.org/x/sync/errgroup"

	"github.com/grafana/alerting/logging"
	notificationHistorian "github.com/grafana/alerting/notify/historian"
	"github.com/grafana/alerting/notify/historian/lokiclient"
	"github.com/grafana/alerting/notify/nfstatus"
	"github.com/grafana/grafana-app-sdk/resource"

	"github.com/grafana/grafana/pkg/services/ngalert/lokiconfig"
	"github.com/grafana/grafana/pkg/services/ngalert/notifier/inhibition_rules"
	"github.com/grafana/grafana/pkg/services/ngalert/notifier/routes"
	"github.com/grafana/grafana/pkg/services/ngalert/provisioning/validation"
	"github.com/grafana/grafana/pkg/services/ngalert/rules"
	"github.com/grafana/grafana/pkg/services/ngalert/rules/legacy"
	"github.com/grafana/grafana/pkg/services/ngalert/store/folderlabelsyncer"
	"github.com/grafana/grafana/pkg/services/ngalert/store/provenance"
	rulesstore "github.com/grafana/grafana/pkg/services/ngalert/store/rules"

	"github.com/grafana/grafana/pkg/api/routing"
	"github.com/grafana/grafana/pkg/apimachinery/identity"
	"github.com/grafana/grafana/pkg/bus"
	"github.com/grafana/grafana/pkg/configprovider"
	"github.com/grafana/grafana/pkg/expr"
	"github.com/grafana/grafana/pkg/infra/db"
	"github.com/grafana/grafana/pkg/infra/httpclient"
	"github.com/grafana/grafana/pkg/infra/kvstore"
	"github.com/grafana/grafana/pkg/infra/log"
	"github.com/grafana/grafana/pkg/infra/tracing"
	"github.com/grafana/grafana/pkg/services/accesscontrol"
	"github.com/grafana/grafana/pkg/services/annotations"
	"github.com/grafana/grafana/pkg/services/annotations/annotationsimpl"
	"github.com/grafana/grafana/pkg/services/apiserver/endpoints/request"
	"github.com/grafana/grafana/pkg/services/dashboards"
	"github.com/grafana/grafana/pkg/services/datasourceproxy"
	"github.com/grafana/grafana/pkg/services/datasources"
	"github.com/grafana/grafana/pkg/services/featuremgmt"
	"github.com/grafana/grafana/pkg/services/folder"
	ac "github.com/grafana/grafana/pkg/services/ngalert/accesscontrol"
	"github.com/grafana/grafana/pkg/services/ngalert/api"
	apiprometheus "github.com/grafana/grafana/pkg/services/ngalert/api/prometheus"
	"github.com/grafana/grafana/pkg/services/ngalert/cluster"
	"github.com/grafana/grafana/pkg/services/ngalert/eval"
	"github.com/grafana/grafana/pkg/services/ngalert/image"
	"github.com/grafana/grafana/pkg/services/ngalert/metrics"
	"github.com/grafana/grafana/pkg/services/ngalert/models"
	"github.com/grafana/grafana/pkg/services/ngalert/notifier"
	"github.com/grafana/grafana/pkg/services/ngalert/notifier/legacy_storage"
	v1 "github.com/grafana/grafana/pkg/services/ngalert/notifier/legacy_storage/v1"
	"github.com/grafana/grafana/pkg/services/ngalert/prom/groupwriter"
	"github.com/grafana/grafana/pkg/services/ngalert/provisioning"
	"github.com/grafana/grafana/pkg/services/ngalert/remote"
	remoteClient "github.com/grafana/grafana/pkg/services/ngalert/remote/client"
	"github.com/grafana/grafana/pkg/services/ngalert/rulesync"
	"github.com/grafana/grafana/pkg/services/ngalert/schedule"
	"github.com/grafana/grafana/pkg/services/ngalert/sender"
	"github.com/grafana/grafana/pkg/services/ngalert/state"
	"github.com/grafana/grafana/pkg/services/ngalert/state/historian"
	"github.com/grafana/grafana/pkg/services/ngalert/store"
	"github.com/grafana/grafana/pkg/services/ngalert/writer"
	"github.com/grafana/grafana/pkg/services/notifications"
	"github.com/grafana/grafana/pkg/services/org"
	"github.com/grafana/grafana/pkg/services/pluginsintegration/plugincontext"
	"github.com/grafana/grafana/pkg/services/pluginsintegration/pluginstore"
	"github.com/grafana/grafana/pkg/services/quota"
	"github.com/grafana/grafana/pkg/services/rendering"
	"github.com/grafana/grafana/pkg/services/secrets"
	"github.com/grafana/grafana/pkg/services/user"
	"github.com/grafana/grafana/pkg/setting"
)

func ProvideService(
	cfg *setting.Cfg,
	featureToggles featuremgmt.FeatureToggles,
	dataSourceCache datasources.CacheService,
	dataSourceService datasources.DataSourceService,
	routeRegister routing.RouteRegister,
	sqlStore db.DB,
	kvStore kvstore.KVStore,
	expressionService *expr.Service,
	dataProxy *datasourceproxy.DataSourceProxyService,
	ruleMutationValidator provisioning.RuleMutationValidator,
	quotaService quota.Service,
	secretsService secrets.Service, //nolint:staticcheck // SA1019: Legacy envelope encryption for single-tenant feature
	notificationService notifications.Service,
	m *metrics.NGAlert,
	folderService folder.Service,
	ac accesscontrol.AccessControl,
	dashboardService dashboards.DashboardService,
	renderService rendering.Service,
	bus bus.Bus,
	accesscontrolService accesscontrol.Service,
	annotationsRepo annotations.Repository,
	pluginsStore pluginstore.Store,
	tracer tracing.Tracer,
	alertingStore *store.DBstore,
	ruleService rules.RuleService,
	ruleStore *rulesstore.RuleStore,
	provenanceStore *provenance.ProvenanceStore,
	httpClientProvider httpclient.Provider,
	pluginContextProvider *plugincontext.Provider,
	resourcePermissions accesscontrol.ReceiverPermissionsService,
	routeResourcePermissions accesscontrol.RoutePermissionsService,
	folderResourcePermissions accesscontrol.FolderPermissionsService,
	userService user.Service,
	orgService org.Service,
	clientGenerator resource.ClientGenerator,
	cfgProvider configprovider.ConfigProvider,
) (*AlertNG, error) {
	ng := &AlertNG{
		Cfg:                       cfg,
		FeatureToggles:            featureToggles,
		DataSourceCache:           dataSourceCache,
		DataSourceService:         dataSourceService,
		RouteRegister:             routeRegister,
		SQLStore:                  sqlStore,
		KVStore:                   kvStore,
		ExpressionService:         expressionService,
		DataProxy:                 dataProxy,
		ruleMutationValidator:     ruleMutationValidator,
		QuotaService:              quotaService,
		SecretsService:            secretsService,
		Metrics:                   m,
		Log:                       log.New("ngalert"),
		NotificationService:       notificationService,
		folderService:             folderService,
		accesscontrol:             ac,
		dashboardService:          dashboardService,
		renderService:             renderService,
		bus:                       bus,
		AccesscontrolService:      accesscontrolService,
		annotationsRepo:           annotationsRepo,
		pluginsStore:              pluginsStore,
		tracer:                    tracer,
		store:                     alertingStore,
		ruleService:               ruleService,
		ruleStore:                 ruleStore,
		provenanceStore:           provenanceStore,
		httpClientProvider:        httpClientProvider,
		pluginContextProvider:     pluginContextProvider,
		clientGenerator:           clientGenerator,
		ResourcePermissions:       resourcePermissions,
		RouteResourcePermissions:  routeResourcePermissions,
		FolderResourcePermissions: folderResourcePermissions,
		userService:               userService,
		orgService:                orgService,
		cfgProvider:               cfgProvider,
	}

	if ng.IsDisabled() {
		return ng, nil
	}

	if err := ng.init(); err != nil {
		return nil, err
	}

	return ng, nil
}

// AlertNG is the service for evaluating the condition of an alert definition.
type AlertNG struct {
	Cfg                   *setting.Cfg
	FeatureToggles        featuremgmt.FeatureToggles
	DataSourceCache       datasources.CacheService
	DataSourceService     datasources.DataSourceService
	RouteRegister         routing.RouteRegister
	SQLStore              db.DB
	KVStore               kvstore.KVStore
	ExpressionService     *expr.Service
	DataProxy             *datasourceproxy.DataSourceProxyService
	ruleMutationValidator provisioning.RuleMutationValidator
	QuotaService          quota.Service
	SecretsService        secrets.Service //nolint:staticcheck // SA1019: Legacy envelope encryption for single-tenant feature
	Metrics               *metrics.NGAlert
	NotificationService   notifications.Service
	Log                   log.Logger
	renderService         rendering.Service
	ImageService          image.ImageService
	RecordingWriter       schedule.RecordingWriter
	schedule              schedule.ScheduleService
	stateManager          *state.Manager
	folderService         folder.Service
	dashboardService      dashboards.DashboardService
	Api                   *api.API
	httpClientProvider    httpclient.Provider
	pluginContextProvider *plugincontext.Provider
	InstanceStore         state.InstanceStore
	// StartupInstanceReader is used to fetch the state of alerts on startup.
	StartupInstanceReader state.InstanceReader

	// Alerting notification services
	MultiOrgAlertmanager      *notifier.MultiOrgAlertmanager
	AlertsRouter              *sender.AlertsRouter
	externalRulerSyncer       *rulesync.ExternalRulerSyncer
	accesscontrol             accesscontrol.AccessControl
	AccesscontrolService      accesscontrol.Service
	ResourcePermissions       accesscontrol.ReceiverPermissionsService
	RouteResourcePermissions  accesscontrol.RoutePermissionsService
	FolderResourcePermissions accesscontrol.FolderPermissionsService
	annotationsRepo           annotations.Repository
	store                     *store.DBstore
	ruleService               rules.RuleService
	// ruleStore bypasses the rules service wrapper. The legacy rule service backs the
	// app-platform legacy storage, so routing it through the wrapper (which may delegate to
	// that storage) would recurse. Legacy-only fullpath maintenance uses it too.
	ruleStore       *rulesstore.RuleStore
	provenanceStore *provenance.ProvenanceStore
	userService     user.Service
	orgService      org.Service
	cfgProvider     configprovider.ConfigProvider

	bus             bus.Bus
	pluginsStore    pluginstore.Store
	tracer          tracing.Tracer
	clientGenerator resource.ClientGenerator

	folderLabelSyncer *folderlabelsyncer.Service

	evaluationCoordinator EvaluationCoordinator
	schedCfg              schedule.SchedulerCfg
}

// newRuleSequenceStore returns a RuleSequenceStore backed by the k8s API if a
// ClientGenerator is available, or nil otherwise (which causes NewScheduler
// to fall back to the NoopRuleSequenceStore).
func (ng *AlertNG) newRuleSequenceStore() schedule.RuleSequenceStore {
	if ng.clientGenerator == nil {
		return nil
	}
	return schedule.NewK8sRuleSequenceStore(
		ng.clientGenerator,
		schedule.RuleSequenceNamespace(ng.Cfg),
		log.New("ngalert.rulesequence.store"),
	)
}

func (ng *AlertNG) alertmanagerStore() notifier.AlertingStore {
	return notifier.CompositeAlertingStore{
		AlertingStore:             ng.store,
		ImageStore:                ng.store,
		ContactPointRoutingReader: ng.ruleService,
	}
}

func (ng *AlertNG) init() error {
	// AlertNG should be initialized before the cancellation deadline of initCtx
	initCtx, cancelFunc := context.WithTimeout(context.Background(), ng.Cfg.UnifiedAlerting.InitializationTimeout)
	defer cancelFunc()

	ng.store.Logger = ng.Log

	// This initializes the compat package in fallback mode with logging. It parses first
	// using the UTF-8 parser and then fallsback to the classic parser on error.
	// UTF-8 is permitted in label names. This should be removed when the compat package
	// is removed from Alertmanager.
	compat.InitFromFlags(logging.NewSlogLogger(ng.Log), featurecontrol.NoopFlags{})

	// Configure the remote Alertmanager.
	var opts []notifier.Option
	var skipClustering bool
	moaLogger := log.New("ngalert.multiorg.alertmanager")
	crypto := notifier.NewCrypto(ng.SecretsService, ng.store, moaLogger)
	//nolint:staticcheck // not yet migrated to OpenFeature
	remoteAMEnabled := ng.FeatureToggles.IsEnabled(initCtx, featuremgmt.FlagAlertmanagerRemotePrimary)
	if remoteAMEnabled {
		m := ng.Metrics.GetRemoteAlertmanagerMetrics()
		runtimeConfig := remoteClient.RuntimeConfig{
			DispatchTimer: notifier.GetDispatchTimer(ng.FeatureToggles).String(),
		}

		cfg := remote.AlertmanagerConfig{
			BasicAuthPassword: ng.Cfg.UnifiedAlerting.RemoteAlertmanager.Password,
			DefaultConfig:     ng.Cfg.UnifiedAlerting.DefaultConfiguration,
			TenantID:          ng.Cfg.UnifiedAlerting.RemoteAlertmanager.TenantID,
			URL:               ng.Cfg.UnifiedAlerting.RemoteAlertmanager.URL,
			ExternalURL:       ng.Cfg.AppURL,
			SmtpConfig:        remote.LiveSmtpConfig(ng.cfgProvider, ng.Cfg),
			Timeout:           ng.Cfg.UnifiedAlerting.RemoteAlertmanager.Timeout,
			RuntimeConfig:     runtimeConfig,
		}

		ng.Log.Debug("Starting Grafana with remote Alertmanager enabled")
		metrics.RegisterRemoteAlertmanagerInfo(ng.Metrics.Registerer)
		override := remote.NewFactory(cfg, ng.KVStore, crypto, m, ng.tracer, ng.FeatureToggles)
		skipClustering = true

		opts = append(opts, notifier.WithAlertmanagerOverride(override))
	}

	notificationHistorian, err := configureNotificationHistorian(
		initCtx,
		ng.FeatureToggles,
		ng.Cfg.UnifiedAlerting.NotificationHistory,
		ng.Metrics.GetNotificationHistorianMetrics(),
		ng.Log,
		ng.tracer,
	)
	if err != nil {
		return err
	}

	decryptFn := ng.SecretsService.GetDecryptedValue
	multiOrgMetrics := ng.Metrics.GetMultiOrgAlertmanagerMetrics()

	// Routes the config GET through the datasource proxy service (same
	// transport, auth and egress validation as the user-driven proxy and the
	// external ruler sync worker) — the syncer no longer owns its own transport
	// or request validator.
	externalAMSyncer := notifier.NewExternalAMSyncer(
		ng.DataSourceService,
		ng.DataProxy,
		ng.Cfg,
		multiOrgMetrics,
		moaLogger,
		ng.clientGenerator,
		request.GetNamespaceMapper(ng.Cfg),
		ng.store,
	)

	moa, err := notifier.NewMultiOrgAlertmanager(
		ng.Cfg,
		ng.alertmanagerStore(),
		ng.store,
		ng.KVStore,
		ng.provenanceStore,
		decryptFn,
		multiOrgMetrics,
		ng.NotificationService,
		ng.ResourcePermissions,
		ng.RouteResourcePermissions,
		moaLogger,
		ng.SecretsService,
		ng.FeatureToggles,
		notificationHistorian,
		skipClustering,
		externalAMSyncer,
		opts...,
	)
	if err != nil {
		return err
	}
	ng.MultiOrgAlertmanager = moa

	imageService, err := image.NewScreenshotImageServiceFromCfg(ng.Cfg, ng.store, ng.dashboardService, ng.renderService, ng.Metrics.Registerer)
	if err != nil {
		return err
	}
	ng.ImageService = imageService

	// Let's make sure we're able to complete an initial sync of Alertmanagers before we start the alerting components.
	if err := ng.MultiOrgAlertmanager.LoadAndSyncAlertmanagersForOrgs(initCtx); err != nil {
		return fmt.Errorf("failed to initialize alerting because multiorg alertmanager manager failed to warm up: %w", err)
	}

	appUrl, err := url.Parse(ng.Cfg.AppURL)
	if err != nil {
		ng.Log.Error("Failed to parse application URL. Continue without it.", "error", err)
		appUrl = nil
	}

	clk := clock.New()

	alertsRouter := sender.NewAlertsRouter(ng.MultiOrgAlertmanager, ng.store, clk, appUrl, ng.Cfg.UnifiedAlerting.DisabledOrgs,
		ng.Cfg.UnifiedAlerting.AdminConfigPollInterval, ng.DataSourceService, ng.SecretsService, ng.FeatureToggles,
		ng.Cfg.UnifiedAlerting.HASingleNodeEvaluation, ng.Metrics.GetSenderMetrics())

	// Make sure we sync at least once as Grafana starts to get the router up and running before we start sending any alerts.
	if err := alertsRouter.SyncAndApplyConfigFromDatabase(initCtx); err != nil {
		return fmt.Errorf("failed to initialize alerting because alert notifications router failed to warm up: %w", err)
	}

	ng.AlertsRouter = alertsRouter

	evalFactory := eval.NewEvaluatorFactory(ng.Cfg.UnifiedAlerting, ng.DataSourceCache, ng.ExpressionService)
	conditionValidator := eval.NewConditionValidator(ng.DataSourceCache, ng.ExpressionService, ng.pluginsStore)

	recordingWriter, err := createRecordingWriter(ng.Cfg.UnifiedAlerting.RecordingRules, ng.httpClientProvider, ng.DataSourceService, ng.pluginContextProvider, clk, ng.Metrics.GetRemoteWriterMetrics())
	if err != nil {
		return fmt.Errorf("failed to initialize recording writer: %w", err)
	}
	ng.RecordingWriter = recordingWriter

	ng.schedCfg = schedule.SchedulerCfg{
		RetryConfig: schedule.RetryConfig{
			MaxAttempts:         ng.Cfg.UnifiedAlerting.MaxAttempts,
			InitialRetryDelay:   ng.Cfg.UnifiedAlerting.InitialRetryDelay,
			MaxRetryDelay:       ng.Cfg.UnifiedAlerting.MaxRetryDelay,
			RandomizationFactor: ng.Cfg.UnifiedAlerting.RandomizationFactor,
		},
		C:                    clk,
		BaseInterval:         ng.Cfg.UnifiedAlerting.BaseInterval,
		MinRuleInterval:      ng.Cfg.UnifiedAlerting.MinInterval,
		DisableGrafanaFolder: ng.Cfg.UnifiedAlerting.ReservedLabels.IsReservedLabelDisabled(models.FolderTitleLabel),
		JitterEvaluations:    schedule.JitterStrategyFrom(ng.Cfg.UnifiedAlerting, ng.FeatureToggles),
		AppURL:               appUrl,
		EvaluatorFactory:     evalFactory,
		RuleStore:            ng.ruleService,
		RuleSequenceStore:    ng.newRuleSequenceStore(),
		RecordingRulesCfg:    ng.Cfg.UnifiedAlerting.RecordingRules,
		SeriesBudget:         state.NewSeriesBudget(ng.Cfg.UnifiedAlerting.RecordingRules.MaxTrackedSeries),
		Metrics:              ng.Metrics.GetSchedulerMetrics(),
		AlertSender:          alertsRouter,
		Tracer:               ng.tracer,
		Log:                  log.New("ngalert.scheduler"),
		RecordingWriter:      ng.RecordingWriter,
		FeatureToggles:       ng.FeatureToggles,
	}

	history, err := configureHistorianBackend(
		initCtx,
		ng.Cfg.UnifiedAlerting.StateHistory,
		ng.Cfg.AnnotationMaximumTagsLength,
		ng.annotationsRepo,
		ng.dashboardService,
		ng.ruleService,
		ng.Metrics.GetHistorianMetrics(),
		ng.Log,
		ng.tracer,
		ac.NewRuleService(ng.accesscontrol),
		ng.DataSourceService,
		ng.httpClientProvider,
		ng.pluginContextProvider,
		clk,
		ng.Metrics.GetRemoteWriterMetrics(),
	)
	if err != nil {
		return err
	}

	ng.InstanceStore = initInstanceStore(ng.store.SQLStore, ng.Log, ng.FeatureToggles)
	ng.StartupInstanceReader = ng.InstanceStore

	stateManagerCfg := state.ManagerCfg{
		Metrics:                        ng.Metrics.GetStateMetrics(),
		ExternalURL:                    appUrl,
		DisableExecution:               !ng.Cfg.UnifiedAlerting.ExecuteAlerts,
		InstanceStore:                  ng.InstanceStore,
		Images:                         ng.ImageService,
		Clock:                          clk,
		Historian:                      history,
		MaxStateSaveConcurrency:        ng.Cfg.UnifiedAlerting.MaxStateSaveConcurrency,
		StatePeriodicSaveBatchSize:     ng.Cfg.UnifiedAlerting.StatePeriodicSaveBatchSize,
		StatePeriodicSaveJitterEnabled: ng.Cfg.UnifiedAlerting.StatePeriodicSaveJitterEnabled,
		StatePeriodicSaveInterval:      ng.Cfg.UnifiedAlerting.StatePeriodicSaveInterval,
		RulesPerRuleGroupLimit:         ng.Cfg.UnifiedAlerting.RulesPerRuleGroupLimit,
		Tracer:                         ng.tracer,
		Log:                            log.New("ngalert.state.manager"),
		ResolvedRetention:              ng.Cfg.UnifiedAlerting.ResolvedAlertRetention,

		IgnorePendingForNoDataAndError: ng.Cfg.IsFeatureToggleEnabled(featuremgmt.FlagAlertingIgnorePendingForNoDataAndError),
		RequireWarm:                    ng.Cfg.IsFeatureToggleEnabled(featuremgmt.FlagAlertingStateManagerRequireWarm),
	}
	statePersister := initStatePersister(stateManagerCfg, ng.FeatureToggles)
	ng.stateManager = state.NewManager(stateManagerCfg, statePersister)

	var apiStateManager state.AlertInstanceManager
	var ruleMutator apiprometheus.RuleMutator
	if ng.Cfg.UnifiedAlerting.HASingleNodeEvaluation {
		peer := ng.MultiOrgAlertmanager.Peer()
		if peer == nil {
			return fmt.Errorf("single-node evaluation in HA mode requires HA clustering to be enabled")
		}
		var err error
		ng.evaluationCoordinator, err = cluster.NewEvaluationCoordinator(peer, ng.Log)
		if err != nil {
			return fmt.Errorf("failed to create evaluation coordinator: %w", err)
		}

		// Use StoreStateReader to serve rule statuses / alert instances from the database,
		// because non-primary nodes have no in-memory state
		storeStateReader := state.NewStoreStateReader(ng.InstanceStore, ng.Log)
		apiStateManager = storeStateReader
		ruleMutator = apiprometheus.NewDBRuleMutator(storeStateReader)
	} else {
		// No need for a real evaluation coordinator in non-HA mode.
		ng.evaluationCoordinator = cluster.NewNoopEvaluationCoordinator()

		// Use in-memory state/scheduler for API calls
		apiStateManager = ng.stateManager
		ng.schedule = schedule.NewScheduler(ng.schedCfg, ng.stateManager)
		ruleMutator = apiprometheus.NewInMemoryRuleMutator(ng.schedule, ng.stateManager)
	}

	configStore := legacy_storage.NewAlertmanagerConfigStore(ng.store, notifier.NewExtraConfigsCrypto(ng.SecretsService), ng.FeatureToggles).
		WithMaxConfigSize(ng.Cfg.UnifiedAlerting.AlertmanagerMaxConfigSize)

	routeAccess := ac.NewRouteAccess[*v1.ManagedRoute](ng.accesscontrol, ng.RouteResourcePermissions, false)
	routeService := routes.NewService(configStore, ng.provenanceStore, ng.store, ng.Cfg.UnifiedAlerting, ng.FeatureToggles, ng.Log, validation.NewPermissionAwareValidator(ng.accesscontrol), ng.tracer, routeAccess)
	provisionRouteService := routes.NewService(
		configStore,
		ng.provenanceStore,
		ng.store,
		ng.Cfg.UnifiedAlerting,
		ng.FeatureToggles,
		ng.Log,
		validation.NewPermissionAwareValidator(ng.accesscontrol),
		ng.tracer,
		ac.NewRouteAccess[*v1.ManagedRoute](ng.accesscontrol, ng.RouteResourcePermissions, true),
	)

	emailValidator := notifier.NewEmailValidator(ng.orgService, ng.Cfg.UnifiedAlerting.LimitEmailToOrgMembers)

	receiverAccess := ac.NewReceiverAccess[*models.Receiver](ng.accesscontrol, false)
	receiverService := notifier.NewReceiverService(
		receiverAccess,
		configStore,
		ng.provenanceStore,
		ng.ruleService,
		routeService,
		ng.SecretsService,
		ng.store,
		ng.Log,
		ng.ResourcePermissions,
		ng.tracer,
		validation.NewPermissionAwareValidator(ng.accesscontrol),
		//nolint:staticcheck // not yet migrated to OpenFeature
		ng.FeatureToggles.IsEnabledGlobally(featuremgmt.FlagAlertingImportAlertmanagerAPI),
		ng.Cfg.UnifiedAlerting.AllowedIntegrations,
		emailValidator,
		ng.MultiOrgAlertmanager,
	)
	receiverTestService := notifier.NewReceiverTestingService(
		receiverService,
		ng.MultiOrgAlertmanager,
		ng.SecretsService,
		receiverAccess,
		ng.Cfg.UnifiedAlerting.AllowedIntegrations,
		emailValidator,
	)

	provisioningReceiverAuthz := ac.NewReceiverAccess[*models.Receiver](ng.accesscontrol, true)
	provisioningReceiverService := notifier.NewReceiverService(
		provisioningReceiverAuthz,
		configStore,
		ng.provenanceStore,
		ng.ruleService,
		routeService,
		ng.SecretsService,
		ng.store,
		ng.Log,
		ng.ResourcePermissions,
		ng.tracer,
		validation.NewPermissionAwareValidator(ng.accesscontrol),
		false, // imported resources are not exposed via provisioning APIs
		ng.Cfg.UnifiedAlerting.AllowedIntegrations,
		emailValidator,
		ng.MultiOrgAlertmanager,
	)

	// Create limits provider depending on whether the remote Alertmanager is enabled.
	// The provider is used for both template and silence limit validation.
	// Both provisioning.LimitsProvider and notifier.LimitsProvider interfaces have identical
	// signatures, so NoopLimitsProvider and RemoteLimitsProvider satisfy both via structural typing.
	var limitsProvider provisioning.LimitsProvider
	if remoteAMEnabled {
		// For remote alertmanager, create a MimirClient to fetch limits
		remoteURL, err := url.Parse(ng.Cfg.UnifiedAlerting.RemoteAlertmanager.URL)
		if err != nil {
			ng.Log.Warn("Failed to parse remote alertmanager URL for limits provider, using noop limits", "error", err)
			limitsProvider = &provisioning.NoopLimitsProvider{}
		} else {
			mimirCfg := &remoteClient.Config{
				URL:      remoteURL,
				TenantID: ng.Cfg.UnifiedAlerting.RemoteAlertmanager.TenantID,
				Password: ng.Cfg.UnifiedAlerting.RemoteAlertmanager.Password,
				Logger:   log.New("ngalert.remote.limits"),
				Timeout:  ng.Cfg.UnifiedAlerting.RemoteAlertmanager.Timeout,
			}
			mimirClient, err := remoteClient.New(mimirCfg, ng.Metrics.GetRemoteAlertmanagerMetrics(), ng.tracer)
			if err != nil {
				ng.Log.Warn("Failed to create MimirClient for limits provider, using noop limits", "error", err)
				limitsProvider = &provisioning.NoopLimitsProvider{}
			} else {
				limitsProvider = provisioning.NewRemoteLimitsProvider(mimirClient)
			}
		}
	} else {
		// For local alertmanager, skip limit validation (limits are enforced at runtime by the alerting library)
		limitsProvider = &provisioning.NoopLimitsProvider{}
	}

	// Provisioning
	policyService := provisioning.NewNotificationPolicyService(configStore, ng.provenanceStore, ng.store, provisionRouteService, ng.Cfg.UnifiedAlerting, ng.Log, validation.NewPermissionAwareValidator(ng.accesscontrol))
	contactPointService := provisioning.NewContactPointService(provisioningReceiverAuthz, configStore, ng.SecretsService, ng.provenanceStore, ng.store, provisioningReceiverService, ng.Log, ng.ruleService, ng.ResourcePermissions, ng.Cfg.UnifiedAlerting.AllowedIntegrations, emailValidator)
	templateService := provisioning.NewTemplateService(configStore, ng.provenanceStore, ng.store, ng.Log, validation.NewPermissionAwareValidator(ng.accesscontrol))
	if ng.Cfg.UnifiedAlerting.ValidateTemplateExternalURL {
		templateService = templateService.WithExternalURLCheck()
	}
	templateServiceWithLimits := templateService.WithLimitsProvider(limitsProvider)
	muteTimingService := provisioning.NewMuteTimingService(configStore, ng.provenanceStore, ng.store, ng.Log, ng.ruleService, provisionRouteService, validation.NewPermissionAwareValidator(ng.accesscontrol))
	inhibitionRuleService := inhibition_rules.NewService(configStore, ng.Log, ng.FeatureToggles, validation.NewPermissionAwareValidator(ng.accesscontrol))
	alertRuleService := provisioning.NewAlertRuleService(ng.ruleService, ng.provenanceStore, ng.folderService, ng.QuotaService, ng.store,
		int64(ng.Cfg.UnifiedAlerting.DefaultRuleEvaluationInterval.Seconds()),
		int64(ng.Cfg.UnifiedAlerting.BaseInterval.Seconds()),
		ng.Cfg.UnifiedAlerting.RulesPerRuleGroupLimit, ng.Log, notifier.NewNotificationSettingsValidationService(ng.store),
		ac.NewRuleService(ng.accesscontrol), ng.ruleMutationValidator)

	legacyRuleService := legacy.New(ng.ruleStore, ng.provenanceStore, ng.folderService, ng.QuotaService, ng.store,
		int64(ng.Cfg.UnifiedAlerting.DefaultRuleEvaluationInterval.Seconds()), ng.Log, notifier.NewNotificationSettingsValidationService(ng.store),
		ac.NewRuleService(ng.accesscontrol), ng.ruleMutationValidator, request.GetNamespaceMapper(ng.Cfg))

	// External Mimir ruler sync worker. Routes the ruler config GET through
	// the datasource proxy service (same transport, auth and egress validation as
	// the user-driven proxy). Runs operator-wide via the external_ruler_uid
	// setting and/or per-org via the rules Config resource; neither path needs
	// a feature flag — setting the ini value or the resource's
	// spec.externalRulerSync.datasourceUid is itself the enable signal.
	ng.externalRulerSyncer = rulesync.NewExternalRulerSyncer(
		&ng.Cfg.UnifiedAlerting,
		log.New("ngalert.rulesync"),
		rulesync.NewMetrics(ng.Metrics.Registerer),
		ng.DataSourceService,
		ng.DataProxy,
		alertRuleService,
		ng.ruleService,
		ng.store,
		ng.FolderResourcePermissions,
		ng.clientGenerator,
		request.GetNamespaceMapper(ng.Cfg),
	)

	ng.Api = &api.API{
		Cfg:                   ng.Cfg,
		DatasourceCache:       ng.DataSourceCache,
		DatasourceService:     ng.DataSourceService,
		RouteRegister:         ng.RouteRegister,
		DataProxy:             ng.DataProxy,
		QuotaService:          ng.QuotaService,
		TransactionManager:    ng.store,
		RuleStore:             ng.ruleService,
		AlertingStore:         ng.store,
		AdminConfigStore:      ng.store,
		ProvenanceStore:       ng.provenanceStore,
		RuleMutationValidator: ng.ruleMutationValidator,
		MultiOrgAlertmanager:  ng.MultiOrgAlertmanager,
		StateManager:          apiStateManager,
		RuleMutator:           ruleMutator,
		AccessControl:         ng.accesscontrol,
		Policies:              policyService,
		RouteService:          routeService,
		ReceiverService:       receiverService,
		ReceiverTestService:   receiverTestService,
		ContactPointService:   contactPointService,
		Templates:             templateServiceWithLimits,
		MuteTimings:           muteTimingService,
		InhibitionRules:       inhibitionRuleService,
		AlertRules:            alertRuleService,
		LegacyRuleService:     legacyRuleService,
		AlertsRouter:          alertsRouter,
		ExternalRulerSync:     ng.externalRulerSyncer,
		ConvertedGroups:       groupwriter.NewWriter(ng.clientGenerator, request.GetNamespaceMapper(ng.Cfg)),
		EvaluatorFactory:      evalFactory,
		ConditionValidator:    conditionValidator,
		FeatureManager:        ng.FeatureToggles,
		AppUrl:                appUrl,
		Historian:             history,
		Hooks:                 api.NewHooks(ng.Log),
		Tracer:                ng.tracer,
		UserService:           ng.userService,
		SilenceLimitsProvider: limitsProvider,
	}
	ng.Api.RegisterAPIEndpoints(ng.Metrics.GetAPIMetrics())

	if err := RegisterQuotas(ng.Cfg, ng.QuotaService, ng.ruleService); err != nil {
		return err
	}

	log.RegisterContextualLogProvider(func(ctx context.Context) ([]interface{}, bool) {
		key, ok := models.RuleKeyFromContext(ctx)
		if !ok {
			return nil, false
		}
		return key.LogContext(), true
	})

	//nolint:staticcheck // not yet migrated to OpenFeature
	if ng.FeatureToggles.IsEnabledGlobally(featuremgmt.FlagAlertingFolderHasRulesLabel) {
		ng.folderLabelSyncer = folderlabelsyncer.NewService(ng.Cfg, ng.bus, ng.ruleService, ng.store, ng.clientGenerator,
			ng.Metrics.GetFolderLabelSyncerMetrics())
	}

	return ac.DeclareFixedRoles(ng.AccesscontrolService)
}

// initInstanceStore initializes the instance store used for writing and reading alert instances.
func initInstanceStore(sqlStore db.DB, logger log.Logger, featureToggles featuremgmt.FeatureToggles) state.InstanceStore {
	return store.ProtoInstanceDBStore{
		SQLStore:       sqlStore,
		Logger:         logger,
		FeatureToggles: featureToggles,
	}
}

func initStatePersister(cfg state.ManagerCfg, featureToggles featuremgmt.FeatureToggles) state.StatePersister {
	logger := log.New("ngalert.state.manager.persist")

	//nolint:staticcheck // not yet migrated to OpenFeature
	periodic := featureToggles.IsEnabledGlobally(featuremgmt.FlagAlertingSaveStatePeriodic)

	if periodic {
		logger.Info("Using async rule state persister (periodic)")
		return state.NewAsyncRuleStatePersister(logger, clock.New(), cfg.StatePeriodicSaveInterval, cfg)
	}
	logger.Info("Using sync rule state persister")
	return state.NewSyncRuleStatePersister(logger, cfg)
}

// BackfillFolderFullpaths populates folder_fullpath for all existing alert rules.
// This is a one-time operation that runs during startup after the migration.
func (ng *AlertNG) BackfillFolderFullpaths(ctx context.Context) error {
	// Get all organizations
	orgIDs, err := ng.store.FetchOrgIds(ctx)
	if err != nil {
		return fmt.Errorf("failed to fetch organizations: %w", err)
	}

	anyBackfilled := false
	for _, orgID := range orgIDs {
		select {
		case <-ctx.Done():
			return ctx.Err()
		default:
		}

		// A routed legacy database provider needs the org identity during startup too.
		orgCtx, _ := identity.WithServiceIdentity(ctx, orgID)
		folderUIDs, err := ng.ruleStore.GetFolderUIDsWithMissingFullpath(orgCtx, orgID)
		if err != nil {
			ng.Log.Error("Failed to fetch folder UIDs for backfill", "org_id", orgID, "error", err)
			continue
		}

		if len(folderUIDs) == 0 {
			continue
		}

		if !anyBackfilled {
			ng.Log.Info("Starting backfill of folder fullpaths for alert rules")
			anyBackfilled = true
		}

		ng.Log.Info("Backfilling folder fullpaths", "org_id", orgID, "folder_count", len(folderUIDs))

		// Use the existing sync method to populate fullpaths
		if err := ng.ruleStore.UpdateFolderFullpathsForFolders(ctx, orgID, folderUIDs); err != nil {
			ng.Log.Error("Failed to backfill folder fullpaths", "org_id", orgID, "error", err)
			// Continue with next org instead of failing completely
		}
	}

	if anyBackfilled {
		ng.Log.Info("Completed backfill of folder fullpaths for alert rules")
	}
	return nil
}

// Run starts the scheduler and Alertmanager.
func (ng *AlertNG) Run(ctx context.Context) error {
	ng.Log.Debug("Starting", "execute_alerts", ng.Cfg.UnifiedAlerting.ExecuteAlerts)

	children, subCtx := errgroup.WithContext(ctx)

	// Run backfill job in background
	children.Go(func() error {
		if err := ng.BackfillFolderFullpaths(subCtx); err != nil {
			ng.Log.Warn("Failed to backfill folder fullpaths", "error", err)
		}
		return nil
	})

	children.Go(func() error {
		orgIDs, err := ng.store.FetchOrgIds(subCtx)
		if err != nil {
			ng.Log.Warn("Failed to backfill alert UIDs on annotations", "error", err)
			return nil
		}
		annotationsimpl.BackfillAlertUIDs(subCtx, ng.SQLStore, ng.ruleService, orgIDs, ng.Log.New("component", "annotation-alert-uid-backfill"))
		return nil
	})

	//nolint:staticcheck // not yet migrated to OpenFeature
	if ng.FeatureToggles.IsEnabledGlobally(featuremgmt.FlagAlertingFolderHasRulesLabel) && ng.folderLabelSyncer != nil {
		children.Go(func() error {
			return ng.folderLabelSyncer.Run(subCtx)
		})
	}

	// Alert delivery stops only after evaluation stops, so alerts evaluated during
	// a shutdown handover still reach the Alertmanagers.
	notifyCtx, stopNotify := context.WithCancel(context.WithoutCancel(subCtx))
	evaluationStopped := make(chan struct{})
	if !ng.Cfg.UnifiedAlerting.ExecuteAlerts {
		close(evaluationStopped)
	}
	children.Go(func() error {
		<-subCtx.Done()
		<-evaluationStopped
		stopNotify()
		return nil
	})

	children.Go(func() error {
		return ng.MultiOrgAlertmanager.Run(notifyCtx)
	})
	children.Go(func() error {
		return ng.AlertsRouter.Run(notifyCtx)
	})
	if ng.externalRulerSyncer != nil {
		children.Go(func() error {
			return ng.externalRulerSyncer.Run(subCtx)
		})
	}

	if ng.Cfg.UnifiedAlerting.ExecuteAlerts {
		children.Go(func() error {
			defer close(evaluationStopped)
			runner := &evaluationRunner{ng: ng}
			if ng.Cfg.UnifiedAlerting.HASingleNodeEvaluation {
				runner.handoverPeriod = ng.Cfg.UnifiedAlerting.HASingleNodeEvaluationHandoverPeriod
				runner.leaveCluster = ng.MultiOrgAlertmanager.LeaveCluster
			}
			return runner.run(subCtx)
		})
	}
	return children.Wait()
}

// IsDisabled returns true if the alerting service is disabled for this instance.
func (ng *AlertNG) IsDisabled() bool {
	if ng.Cfg == nil {
		return true
	}

	return !ng.Cfg.UnifiedAlerting.IsEnabled()
}

// GetHooks returns a facility for replacing handlers for paths. The handler hook for a path
// is invoked after all other middleware is invoked (authentication, instrumentation).
func (ng *AlertNG) GetHooks() *api.Hooks {
	return ng.Api.Hooks
}

type Historian interface {
	api.Historian
	state.Historian
}

func configureHistorianBackend(
	ctx context.Context,
	cfg setting.UnifiedAlertingStateHistorySettings,
	annotationMaxTagsLength int64,
	ar annotations.Repository,
	ds dashboards.DashboardService,
	rs historian.RuleStore,
	met *metrics.Historian,
	l log.Logger,
	tracer tracing.Tracer,
	ac historian.AccessControl,
	datasourceService datasources.DataSourceService,
	httpClientProvider httpclient.Provider,
	pluginContextProvider *plugincontext.Provider,
	clock clock.Clock,
	mw *metrics.RemoteWriter,
) (Historian, error) {
	if !cfg.Enabled {
		met.Info.WithLabelValues("noop").Set(0)
		return historian.NewNopHistorian(), nil
	}

	backend, err := historian.ParseBackendType(cfg.Backend)
	if err != nil {
		return nil, err
	}

	met.Info.WithLabelValues(backend.String()).Set(1)
	if backend == historian.BackendTypeMultiple {
		primaryCfg := cfg
		primaryCfg.Backend = cfg.MultiPrimary
		primary, err := configureHistorianBackend(ctx, primaryCfg, annotationMaxTagsLength, ar, ds, rs, met, l, tracer, ac, datasourceService, httpClientProvider, pluginContextProvider, clock, mw)
		if err != nil {
			return nil, fmt.Errorf("multi-backend target \"%s\" was misconfigured: %w", cfg.MultiPrimary, err)
		}

		var secondaries []historian.Backend
		for _, b := range cfg.MultiSecondaries {
			secCfg := cfg
			secCfg.Backend = b
			sec, err := configureHistorianBackend(ctx, secCfg, annotationMaxTagsLength, ar, ds, rs, met, l, tracer, ac, datasourceService, httpClientProvider, pluginContextProvider, clock, mw)
			if err != nil {
				return nil, fmt.Errorf("multi-backend target \"%s\" was miconfigured: %w", b, err)
			}
			secondaries = append(secondaries, sec)
		}

		l.Info("State history is operating in multi-backend mode", "primary", cfg.MultiPrimary, "secondaries", cfg.MultiSecondaries)
		return historian.NewMultipleBackend(primary, secondaries...), nil
	}
	if backend == historian.BackendTypeAnnotations {
		store := historian.NewAnnotationStore(ar, ds, met)
		logCtx := log.WithContextualAttributes(ctx, []any{"backend", "annotations"})
		annotationBackendLogger := log.New("ngalert.state.historian").FromContext(logCtx)
		return historian.NewAnnotationBackend(annotationBackendLogger, store, rs, met, ac, annotationMaxTagsLength), nil
	}
	if backend == historian.BackendTypeLoki {
		lcfg, err := lokiconfig.NewLokiConfig(cfg.LokiSettings)
		if err != nil {
			return nil, fmt.Errorf("invalid remote loki configuration: %w", err)
		}
		// Use external labels from state history config
		lcfg.ExternalLabels = cfg.ExternalLabels
		req := lokiclient.NewRequester()
		logCtx := log.WithContextualAttributes(ctx, []any{"backend", "loki"})
		lokiBackendLogger := log.New("ngalert.state.historian").FromContext(logCtx)
		backend := historian.NewRemoteLokiBackend(lokiBackendLogger, lcfg, req, met, tracer, rs, ac)

		testConnCtx, cancelFunc := context.WithTimeout(ctx, 10*time.Second)
		defer cancelFunc()
		if err := backend.TestConnection(testConnCtx); err != nil {
			l.Error("Failed to communicate with configured remote Loki backend, state history may not be persisted", "error", err)
		}
		return backend, nil
	}

	if backend == historian.BackendTypePrometheus {
		pcfg, err := historian.NewPrometheusConfig(cfg)
		if err != nil {
			return nil, fmt.Errorf("invalid remote prometheus configuration: %w", err)
		}
		writerCfg := writer.DatasourceWriterConfig{
			Timeout: cfg.PrometheusWriteTimeout,
		}
		logCtx := log.WithContextualAttributes(ctx, []any{"backend", "prometheus"})
		prometheusBackendLogger := log.New("ngalert.state.historian").FromContext(logCtx)
		w := writer.NewDatasourceWriter(writerCfg, datasourceService, httpClientProvider, pluginContextProvider, clock, prometheusBackendLogger, mw)
		if w == nil {
			return nil, fmt.Errorf("failed to create alert state metrics writer")
		}
		backend := historian.NewRemotePrometheusBackend(pcfg, w, prometheusBackendLogger, met)

		return backend, nil
	}

	return nil, fmt.Errorf("unrecognized state history backend: %s", backend)
}

func configureNotificationHistorian(
	ctx context.Context,
	featureToggles featuremgmt.FeatureToggles,
	cfg setting.UnifiedAlertingNotificationHistorySettings,
	met *metrics.NotificationHistorian,
	l log.Logger,
	tracer tracing.Tracer,
) (nfstatus.NotificationHistorian, error) {
	//nolint:staticcheck // not yet migrated to OpenFeature
	if !featureToggles.IsEnabled(ctx, featuremgmt.FlagAlertingNotificationHistory) || !cfg.Enabled {
		met.Info.Set(0)
		return nil, nil
	}

	met.Info.Set(1)
	lcfg, err := lokiconfig.NewLokiConfig(cfg.LokiSettings)
	if err != nil {
		return nil, fmt.Errorf("invalid remote loki configuration: %w", err)
	}
	req := lokiclient.NewRequester()
	logger := log.New("ngalert.notifier.historian").FromContext(ctx)
	nh := notificationHistorian.NewNotificationHistorian(logger, lcfg, req, met.BytesWritten, met.WriteDuration, met.WritesTotal, met.WritesFailed, tracer)

	testConnCtx, cancelFunc := context.WithTimeout(ctx, 10*time.Second)
	defer cancelFunc()
	if err := nh.TestConnection(testConnCtx); err != nil {
		l.Error("Failed to communicate with configured remote Loki backend, notification history may not be persisted", "error", err)
	}
	return nh, nil
}

func createRecordingWriter(settings setting.RecordingRuleSettings, httpClientProvider httpclient.Provider, datasourceService datasources.DataSourceService, pluginContextProvider *plugincontext.Provider, clock clock.Clock, m *metrics.RemoteWriter) (schedule.RecordingWriter, error) {
	logger := log.New("ngalert.writer")

	if settings.Enabled {
		cfg := writer.DatasourceWriterConfig{
			Timeout:              settings.Timeout,
			CustomHeaders:        settings.CustomHeaders,
			DefaultDatasourceUID: settings.DefaultDatasourceUID,
			MaxBatchSize:         settings.MaxWriteBatchSize,
			MaxWriteConcurrency:  settings.MaxWriteConcurrency,
		}

		logger.Info("Setting up remote write using data sources",
			"timeout", cfg.Timeout, "default_datasource_uid", cfg.DefaultDatasourceUID)

		return writer.NewDatasourceWriter(cfg, datasourceService, httpClientProvider, pluginContextProvider, clock, logger, m), nil
	}

	return writer.NoopWriter{}, nil
}
