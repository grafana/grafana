// NOTE: This file was auto generated.  DO NOT EDIT DIRECTLY!
// To change feature flags, edit:
//  pkg/services/featuremgmt/registry.go
// Then run tests in:
//  pkg/services/featuremgmt/toggles_gen_test.go

package featuremgmt

const (
	// FlagPanelTitleSearch
	// Search for dashboards using panel title
	FlagPanelTitleSearch = "panelTitleSearch"

	// FlagPublicDashboardsEmailSharing
	// Enables public dashboard sharing to be restricted to only allowed emails
	FlagPublicDashboardsEmailSharing = "publicDashboardsEmailSharing"

	// FlagLokiExperimentalStreaming
	// Support new streaming approach for loki (prototype, needs special loki build)
	FlagLokiExperimentalStreaming = "lokiExperimentalStreaming"

	// FlagCloudWatchCrossAccountQuerying
	// Enables cross-account querying in CloudWatch datasources
	FlagCloudWatchCrossAccountQuerying = "cloudWatchCrossAccountQuerying"

	// FlagAlertingBacktesting
	// Rule backtesting API for alerting
	FlagAlertingBacktesting = "alertingBacktesting"

	// FlagAlertingRuleGroupSortByFolderFullpath
	// Sort alert rule groups by folder full path in the Prometheus rules API
	FlagAlertingRuleGroupSortByFolderFullpath = "alertingRuleGroupSortByFolderFullpath"

	// FlagLiveRunAPIServer
	// Registers a live apiserver
	FlagLiveRunAPIServer = "live.runAPIServer"

	// FlagLiveKeepHAPrefixInCloud
	// keep the prefix (just in case)
	FlagLiveKeepHAPrefixInCloud = "live.keepHAPrefixInCloud"

	// FlagRouterRegisterCoreAPIs
	// register the wired-in core APIs with the router
	FlagRouterRegisterCoreAPIs = "router.registerCoreAPIs"

	// FlagGrafanaUseRouterMiddleware
	// intercept /apis/... and /openapi/v3/... requests in middleware.
	FlagGrafanaUseRouterMiddleware = "grafana.useRouterMiddleware"

	// FlagInfluxqlStreamingParser
	// Enable streaming JSON parser for InfluxDB datasource InfluxQL query language
	FlagInfluxqlStreamingParser = "influxqlStreamingParser"

	// FlagInfluxdbRunQueriesInParallel
	// Enables running InfluxDB Influxql queries in parallel
	FlagInfluxdbRunQueriesInParallel = "influxdbRunQueriesInParallel"

	// FlagLokiLogsDataplane
	// Changes logs responses from Loki to be compliant with the dataplane specification.
	FlagLokiLogsDataplane = "lokiLogsDataplane"

	// FlagDisableSSEDataplane
	// Disables dataplane specific processing in server side expressions.
	FlagDisableSSEDataplane = "disableSSEDataplane"

	// FlagRenderAuthJWT
	// Uses JWT-based auth for rendering instead of relying on remote cache
	FlagRenderAuthJWT = "renderAuthJWT"

	// FlagAwsDatasourcesTempCredentials
	// Support temporary security credentials in AWS plugins for Grafana Cloud customers
	FlagAwsDatasourcesTempCredentials = "awsDatasourcesTempCredentials"

	// FlagAwsAssumeRolePerDatasourceExternalId
	// Generate a per-datasource external ID for Grafana Assume Role (jsonData.grafanaExternalId). When disabled, new datasources keep using the stack-level external ID.
	FlagAwsAssumeRolePerDatasourceExternalId = "awsAssumeRolePerDatasourceExternalId"

	// FlagMlExpressions
	// Enable support for Machine Learning in server-side expressions
	FlagMlExpressions = "mlExpressions"

	// FlagAlertingRuleStatusSync
	// Periodically syncs alert and recording rule status onto the k8s AlertRule/RecordingRule resources
	FlagAlertingRuleStatusSync = "alerting.ruleStatusSync"

	// FlagGrafanaAPIServerWithExperimentalAPIs
	// Register experimental APIs with the k8s API server, including all datasources
	FlagGrafanaAPIServerWithExperimentalAPIs = "grafanaAPIServerWithExperimentalAPIs"

	// FlagProvisioningExport
	// Enable export functionality for provisioned resources
	FlagProvisioningExport = "provisioningExport"

	// FlagAppPlatformSdkNatsInformers
	// Use Grafana App SDK informers for supported controllers
	FlagAppPlatformSdkNatsInformers = "appPlatform.sdkNatsInformers"

	// FlagGrafanaFrontendLegacyFeatureToggleHandling
	// Controls how the frontend handles reads of the legacy config.featureToggles map. One of "off", "log" (warn in the console once per toggle), "alert" (also raise a warning alert) or "block" (console only, and resolve every toggle to undefined).
	FlagGrafanaFrontendLegacyFeatureToggleHandling = "grafana.frontendLegacyFeatureToggleHandling"

	// FlagProvisioningPerformance
	// Enables the synthetic 'test' provisioning job type for load and performance testing of the job queue and controllers
	FlagProvisioningPerformance = "provisioning.performance"

	// FlagAwsAsyncQueryCaching
	// Enable caching for async queries for Redshift and Athena. Requires that the data source has caching and async query support enabled
	FlagAwsAsyncQueryCaching = "awsAsyncQueryCaching"

	// FlagConfigurableSchedulerTick
	// Enable changing the scheduler base interval via configuration option unified_alerting.scheduler_tick_interval
	FlagConfigurableSchedulerTick = "configurableSchedulerTick"

	// FlagSseGroupByDatasource
	// Send query to the same datasource in a single request when using server side expressions. The `cloudWatchBatchQueries` feature toggle should be enabled if this used with CloudWatch.
	FlagSseGroupByDatasource = "sseGroupByDatasource"

	// FlagSseExpressionErrorIsolation
	// Isolate expression build errors to the broken expression's refID instead of failing the entire pipeline
	FlagSseExpressionErrorIsolation = "sseExpressionErrorIsolation"

	// FlagLokiRunQueriesInParallel
	// Enables running Loki queries in parallel
	FlagLokiRunQueriesInParallel = "lokiRunQueriesInParallel"

	// FlagExternalServiceAccounts
	// Automatic service account and token setup for plugins
	FlagExternalServiceAccounts = "externalServiceAccounts"

	// FlagExternalSnapshotsK8SAPIPush
	// When kubernetesSnapshots is enabled, push/delete external snapshots via the K8s API. When off, the K8s snapshots handler falls back to the legacy /api/snapshots endpoint on the external instance.
	FlagExternalSnapshotsK8SAPIPush = "externalSnapshotsK8SAPIPush"

	// FlagExternalSnapshotsSupportLegacyAPI
	// On a SnapshotPublicMode instance with kubernetesSnapshots enabled, keep accepting anonymous /api/snapshots pushes by routing them through CreateDashboardSnapshotPublic instead of the authenticated k8s create endpoint. Default off: the migrated end state rejects anonymous legacy pushes. Turn on as a temporary backward-compat lever while senders migrate to the authenticated k8s API push, then turn off once migration completes. Not compatible with snapshot dual-write Mode5 (k8s-only storage), where the k8s create API is mandatory.
	FlagExternalSnapshotsSupportLegacyAPI = "externalSnapshotsSupportLegacyAPI"

	// FlagSnapshotsKubernetesSnapshots
	// Routes snapshot requests from /api to the /apis endpoint
	FlagSnapshotsKubernetesSnapshots = "snapshots.kubernetesSnapshots"

	// FlagLibraryelementsKubernetesLibraryPanels
	// Routes library panel requests from /api to the /apis endpoint
	FlagLibraryelementsKubernetesLibraryPanels = "libraryelements.kubernetesLibraryPanels"

	// FlagFolderPickerCreatePermission
	// Allow searching folders by dashboards:create (permission=create). When off, permission=create is treated as edit
	FlagFolderPickerCreatePermission = "folderPickerCreatePermission"

	// FlagKubernetesFolderCascadeDelete
	// Enable folder.grafana.app cascade deletion: opt-in non-empty delete via gracePeriodSeconds=0. Until cascade reconciliation exists, deleting a non-empty folder removes only the folder and leaves child dashboards, nested folders, and other contained resources orphaned
	FlagKubernetesFolderCascadeDelete = "kubernetesFolderCascadeDelete"

	// FlagFolderPendingDeletionWrites
	// Record durable pending folder deletions before sending folder deletes to storage
	FlagFolderPendingDeletionWrites = "folder.pendingDeletionWrites"

	// FlagFolderAsyncCascadeDeleteThroughController
	// Enable finalizer-driven asynchronous cascade deletion of folder.grafana.app folders: deleting a folder marks it terminating and a controller removes its descendants, reporting progress in status.cascadeDelete
	FlagFolderAsyncCascadeDeleteThroughController = "folder.asyncCascadeDeleteThroughController"

	// FlagGrafanaAnnotationsProxyAPIVersion
	// The annotation.grafana.app API version used by the legacy API migration proxy.
	FlagGrafanaAnnotationsProxyAPIVersion = "grafana.annotationsProxyAPIVersion"

	// FlagKubernetesCorrelations
	// Adds support for Kubernetes correlations
	FlagKubernetesCorrelations = "kubernetesCorrelations"

	// FlagKubernetesLogsDrilldown
	// Adds support for Kubernetes logs drilldown
	FlagKubernetesLogsDrilldown = "kubernetesLogsDrilldown"

	// FlagKubernetesQueryCaching
	// Adds support for Kubernetes querycaching
	FlagKubernetesQueryCaching = "kubernetesQueryCaching"

	// FlagDatasourcesQueryTypes
	// Load Query types from spec.{version}.query.{yaml|json}
	FlagDatasourcesQueryTypes = "datasources.queryTypes"

	// FlagDatasourcesLoadOpenAPI
	// Load the openapi spec from spec.{version}.openapi.{yaml|json}
	FlagDatasourcesLoadOpenAPI = "datasources.loadOpenAPI"

	// FlagDatasourcesChunkedQueryStreaming
	// Allow requesting query results as chunked jsonl rather than single json blob
	FlagDatasourcesChunkedQueryStreaming = "datasources.chunkedQueryStreaming"

	// FlagDatasourcesChunkedQueries
	// Use QueryChunkedData instead of QueryData for backend plugin queries, falling back to QueryData when unsupported
	FlagDatasourcesChunkedQueries = "datasources.chunkedQueries"

	// FlagDatasourceLegacyIdApi
	// Register legacy datasource apis that use the numeric id
	FlagDatasourceLegacyIdApi = "datasourceLegacyIdApi"

	// FlagQueryService
	// Register /apis/query.grafana.app/ -- will eventually replace /api/ds/query
	FlagQueryService = "queryService"

	// FlagQueryServiceWithConnections
	// Adds datasource connections to the query service
	FlagQueryServiceWithConnections = "queryServiceWithConnections"

	// FlagQueryServiceRewrite
	// Rewrite requests targeting /ds/query to the query service
	FlagQueryServiceRewrite = "queryServiceRewrite"

	// FlagDatasourcesRerouteLegacyCRUDAPIs
	// Handle datasource CRUD requests to the legacy API routes by querying the new datasource api group endpoints behind the scenes.
	FlagDatasourcesRerouteLegacyCRUDAPIs = "datasourcesRerouteLegacyCRUDAPIs"

	// FlagDatasourcesApiServerEnableResourceEndpoint
	// Handle datasource resource requests to the legacy API routes by querying the new datasource api group endpoints behind the scenes.
	FlagDatasourcesApiServerEnableResourceEndpoint = "datasourcesApiServerEnableResourceEndpoint"

	// FlagDatasourcesApiServerEnableProxyEndpoint
	// Handle datasource proxy requests through the datasource API group endpoint.
	FlagDatasourcesApiServerEnableProxyEndpoint = "datasourcesApiServerEnableProxyEndpoint"

	// FlagDatasourcesApiserverEnableResourceEndpointRedirect
	// redirect datasource resource requests from the legacy API routes to the new datasource api group endpoints.
	FlagDatasourcesApiserverEnableResourceEndpointRedirect = "datasourcesApiserverEnableResourceEndpointRedirect"

	// FlagCloudWatchBatchQueries
	// Runs CloudWatch metrics queries as separate batches
	FlagCloudWatchBatchQueries = "cloudWatchBatchQueries"

	// FlagAlertingProvenanceLockWrites
	// Enables a feature to avoid issues with concurrent writes to the alerting provenance table in MySQL
	FlagAlertingProvenanceLockWrites = "alertingProvenanceLockWrites"

	// FlagAlertingUIUseBackendFilters
	// Enables the UI to use certain backend-side filters
	FlagAlertingUIUseBackendFilters = "alertingUIUseBackendFilters"

	// FlagAlertingUIUseFullyCompatBackendFilters
	// Enables the UI to use rules backend-side filters 100% compatible with the frontend filters
	FlagAlertingUIUseFullyCompatBackendFilters = "alertingUIUseFullyCompatBackendFilters"

	// FlagAlertmanagerRemotePrimary
	// Enable Grafana to have a remote Alertmanager instance as the primary Alertmanager.
	FlagAlertmanagerRemotePrimary = "alertmanagerRemotePrimary"

	// FlagAnnotationPermissionUpdate
	// Change the way annotation permissions work by scoping them to folders and dashboards.
	FlagAnnotationPermissionUpdate = "annotationPermissionUpdate"

	// FlagDashboardNotebooks
	// Enable notebooks, a resource in the dashboard API group for mixing text cells, code cells, and visualization panels
	FlagDashboardNotebooks = "dashboard.notebooks"

	// FlagDashboardNotebookComments
	// Enables commenting on Notebook cells
	FlagDashboardNotebookComments = "dashboard.notebookComments"

	// FlagGrafanaSavedDashboardViews
	// Enables Saved Dashboard Views: per-dashboard saved variable, filter and time range state
	FlagGrafanaSavedDashboardViews = "grafana.savedDashboardViews"

	// FlagPdfTables
	// Enables generating table data as PDF in reporting
	FlagPdfTables = "pdfTables"

	// FlagReportingPdfTablesFrontend
	// Enables frontend-rendered table appendix pages in PDF reports
	FlagReportingPdfTablesFrontend = "reporting.pdfTablesFrontend"

	// FlagReportRenderBinding
	// Enables render binding support for report rendering
	FlagReportRenderBinding = "reportRenderBinding"

	// FlagCloudRBACRoles
	// Enabled grafana cloud specific RBAC roles
	FlagCloudRBACRoles = "cloudRBACRoles"

	// FlagAlertingQueryOptimization
	// Optimizes eligible queries in order to reduce load on datasources
	FlagAlertingQueryOptimization = "alertingQueryOptimization"

	// FlagJitterAlertRulesWithinGroups
	// Distributes alert rule evaluations more evenly over time, including spreading out rules within the same group. Disables sequential evaluation if enabled.
	FlagJitterAlertRulesWithinGroups = "jitterAlertRulesWithinGroups"

	// FlagAuditLoggingAppPlatform
	// Enable audit logging with Kubernetes under app platform
	FlagAuditLoggingAppPlatform = "auditLoggingAppPlatform"

	// FlagSecretsManagementAppPlatformUI
	// Enable the secrets management app platform UI
	FlagSecretsManagementAppPlatformUI = "secretsManagementAppPlatformUI"

	// FlagAlertingSaveStatePeriodic
	// Writes the state periodically to the database, asynchronous to rule evaluation
	FlagAlertingSaveStatePeriodic = "alertingSaveStatePeriodic"

	// FlagScopeApi
	// In-development feature flag for the scope api using the app platform.
	FlagScopeApi = "scopeApi"

	// FlagLogQLScope
	// In-development feature that will allow injection of labels into loki queries.
	FlagLogQLScope = "logQLScope"

	// FlagSqlExpressions
	// Enables SQL Expressions, which can execute SQL queries against data source results.
	FlagSqlExpressions = "sqlExpressions"

	// FlagScopeFilters
	// Enables the use of scope filters in Grafana
	FlagScopeFilters = "scopeFilters"

	// FlagOauthRequireSubClaim
	// Require that sub claims is present in oauth tokens.
	FlagOauthRequireSubClaim = "oauthRequireSubClaim"

	// FlagRefreshTokenRequired
	// Require that refresh tokens are present in oauth tokens.
	FlagRefreshTokenRequired = "refreshTokenRequired"

	// FlagNewDashboardWithFiltersAndGroupBy
	// Enables filters and group by variables on all new dashboards. Variables are added only if default data source supports filtering.
	FlagNewDashboardWithFiltersAndGroupBy = "newDashboardWithFiltersAndGroupBy"

	// FlagCloudWatchNewLabelParsing
	// Updates CloudWatch label parsing to be more accurate
	FlagCloudWatchNewLabelParsing = "cloudWatchNewLabelParsing"

	// FlagDisableNumericMetricsSortingInExpressions
	// In server-side expressions, disable the sorting of numeric-kind metrics by their metric name or labels.
	FlagDisableNumericMetricsSortingInExpressions = "disableNumericMetricsSortingInExpressions"

	// FlagGrafanaManagedRecordingRules
	// Enables Grafana-managed recording rules.
	FlagGrafanaManagedRecordingRules = "grafanaManagedRecordingRules"

	// FlagGrafanaSavedQueriesSearch
	// Enables unified search for saved queries
	FlagGrafanaSavedQueriesSearch = "grafana.savedQueriesSearch"

	// FlagGrafanaSavedQueriesPage
	// Enables the dedicated Saved queries page and its navigation entry
	FlagGrafanaSavedQueriesPage = "grafana.savedQueriesPage"

	// FlagPlaylistsRBAC
	// Enables RBAC for playlists
	FlagPlaylistsRBAC = "playlistsRBAC"

	// FlagDashboardLibrary
	// Displays datasource provisioned dashboards in dashboard empty page, only when coming from datasource configuration page
	FlagDashboardLibrary = "dashboardLibrary"

	// FlagSuggestedDashboards
	// Displays data source provisioned and community dashboards in dashboard empty page, only when coming from data source configuration page
	FlagSuggestedDashboards = "suggestedDashboards"

	// FlagDashboardValidatorApp
	// Enables dashboard validator app to run compatibility checks between a dashboard and data source
	FlagDashboardValidatorApp = "dashboardValidatorApp"

	// FlagDashboardTemplates
	// Enables a flow to get started with a new dashboard from a template
	FlagDashboardTemplates = "dashboardTemplates"

	// FlagGrafanaCustomDashboardTemplates
	// Enables custom dashboard templates for enterprise
	FlagGrafanaCustomDashboardTemplates = "grafana.customDashboardTemplates"

	// FlagGrafanaSmtpSettingsPage
	// Enables the SMTP settings admin page, which edits a stack's SMTP config through the settings service
	FlagGrafanaSmtpSettingsPage = "grafana.smtpSettingsPage"

	// FlagAlertingDisableSendAlertsExternal
	// Disables the ability to send alerts to an external Alertmanager datasource.
	FlagAlertingDisableSendAlertsExternal = "alertingDisableSendAlertsExternal"

	// FlagPluginProxyPreserveTrailingSlash
	// Preserve plugin proxy trailing slash.
	FlagPluginProxyPreserveTrailingSlash = "pluginProxyPreserveTrailingSlash"

	// FlagAzureMonitorPrometheusExemplars
	// Allows configuration of Azure Monitor as a data source that can provide Prometheus exemplars
	FlagAzureMonitorPrometheusExemplars = "azureMonitorPrometheusExemplars"

	// FlagAuthZGRPCServer
	// Enables the gRPC server for authorization
	FlagAuthZGRPCServer = "authZGRPCServer"

	// FlagAuthzLegacyUserPermissionsSearch
	// Route user permission searches through embedded AuthZ.
	FlagAuthzLegacyUserPermissionsSearch = "authz.legacyUserPermissionsSearch"

	// FlagAuthzLegacyUserPermissionsSearchShadow
	// Compare local user permission searches with embedded AuthZ when authz.legacyUserPermissionsSearch is enabled.
	FlagAuthzLegacyUserPermissionsSearchShadow = "authz.legacyUserPermissionsSearchShadow"

	// FlagAuthzLegacyUserPermissionsShadow
	// Compare local permissions with embedded AuthZ in the background when authz.legacyUserPermissions is enabled.
	FlagAuthzLegacyUserPermissionsShadow = "authz.legacyUserPermissionsShadow"

	// FlagAuthzLegacyUserPermissionsRemote
	// Send legacy Access Control permission loading to the remote AuthZ service instead of embedded AuthZ, when authz.legacyUserPermissions is enabled.
	FlagAuthzLegacyUserPermissionsRemote = "authz.legacyUserPermissionsRemote"

	// FlagAuthzLegacyUserPermissions
	// Load legacy Access Control permissions through embedded AuthZ.
	FlagAuthzLegacyUserPermissions = "authz.legacyUserPermissions"

	// FlagAuthzUserPermissions
	// Route user permission snapshots through the AuthZ service.
	FlagAuthzUserPermissions = "authz.userPermissions"

	// FlagAuthzUseLegacyCheck
	// Route legacy access-control evaluations through the AuthZ LegacyCheck RPC.
	FlagAuthzUseLegacyCheck = "authz.useLegacyCheck"

	// FlagAuthzUseLegacyCheckShadow
	// Compare local access-control evaluations with the AuthZ LegacyCheck RPC in the background.
	FlagAuthzUseLegacyCheckShadow = "authz.useLegacyCheckShadow"

	// FlagZanzana
	// Use openFGA as authorization engine.
	FlagZanzana = "zanzana"

	// FlagZanzanaNoLegacyClient
	// Use openFGA as main authorization engine and disable legacy RBAC clietn.
	FlagZanzanaNoLegacyClient = "zanzanaNoLegacyClient"

	// FlagZanzanaMergeUserPermissions
	// Merge Zanzana permissions into legacy RBAC for access-control API endpoints.
	FlagZanzanaMergeUserPermissions = "zanzanaMergeUserPermissions"

	// FlagEnableScopesInMetricsExplore
	// Enables the scopes usage in Metrics Explore
	FlagEnableScopesInMetricsExplore = "enableScopesInMetricsExplore"

	// FlagCloudWatchRoundUpEndTime
	// Round up end time for metric queries to the next minute to avoid missing data
	FlagCloudWatchRoundUpEndTime = "cloudWatchRoundUpEndTime"

	// FlagPrometheusAzureOverrideAudience
	// Deprecated. Allow override default AAD audience for Azure Prometheus endpoint. Enabled by default. This feature should no longer be used and will be removed in the future.
	FlagPrometheusAzureOverrideAudience = "prometheusAzureOverrideAudience"

	// FlagAppPlatformGrpcClientAuth
	// Enables the gRPC client to authenticate with the App Platform by using ID & access tokens
	FlagAppPlatformGrpcClientAuth = "appPlatformGrpcClientAuth"

	// FlagGroupAttributeSync
	// Enable the groupsync extension for managing Group Attribute Sync feature
	FlagGroupAttributeSync = "groupAttributeSync"

	// FlagUseSessionStorageForRedirection
	// Use session storage for handling the redirection after login
	FlagUseSessionStorageForRedirection = "useSessionStorageForRedirection"

	// FlagRolePickerDrawer
	// Enables the new role picker drawer design
	FlagRolePickerDrawer = "rolePickerDrawer"

	// FlagAzureMonitorDisableLogLimit
	// Disables the log limit restriction for Azure Monitor when true. The limit is enabled by default.
	FlagAzureMonitorDisableLogLimit = "azureMonitorDisableLogLimit"

	// FlagEnableExtensionsAdminPage
	// Enables the extension admin page regardless of development mode
	FlagEnableExtensionsAdminPage = "enableExtensionsAdminPage"

	// FlagEnableSCIM
	// Enables SCIM support for user and group management
	FlagEnableSCIM = "enableSCIM"

	// FlagAzureMonitorEnableUserAuth
	// Enables user auth for Azure Monitor datasource only
	FlagAzureMonitorEnableUserAuth = "azureMonitorEnableUserAuth"

	// FlagAlertingAIGenTemplates
	// Enable AI-generated alerting templates.
	FlagAlertingAIGenTemplates = "alertingAIGenTemplates"

	// FlagAlertingEnrichmentPerRule
	// Enable enrichment per rule in the alerting UI.
	FlagAlertingEnrichmentPerRule = "alertingEnrichmentPerRule"

	// FlagAlertingEnrichmentAssistantInvestigations
	// Enable Assistant Investigations enrichment type.
	FlagAlertingEnrichmentAssistantInvestigations = "alertingEnrichmentAssistantInvestigations"

	// FlagAlertingAIAnalyzeCentralStateHistory
	// Enable AI-analyze central state history.
	FlagAlertingAIAnalyzeCentralStateHistory = "alertingAIAnalyzeCentralStateHistory"

	// FlagAlertingRuleReviews
	// Enable assistant reviews on the alert quality page.
	FlagAlertingRuleReviews = "alerting.ruleReviews"

	// FlagAlertingRuleQuality
	// Enable the alert quality tab, which surfaces the health of your alert rules and recommends actions to improve them.
	FlagAlertingRuleQuality = "alerting.ruleQuality"

	// FlagLokiLabelNamesQueryApi
	// Defaults to using the Loki `/labels` API instead of `/series`
	FlagLokiLabelNamesQueryApi = "lokiLabelNamesQueryApi"

	// FlagTeamHttpHeadersTempo
	// Enables LBAC for datasources for Tempo to apply LBAC filtering of traces to the client requests for users in teams
	FlagTeamHttpHeadersTempo = "teamHttpHeadersTempo"

	// FlagTeamHttpHeadersFromAppPlatform
	// Use the Kubernetes TeamLBACRule API for team HTTP headers on datasource query requests
	FlagTeamHttpHeadersFromAppPlatform = "teamHttpHeadersFromAppPlatform"

	// FlagDatasourcesTeamHttpHeadersFromAppPlatformST
	// Use the IAM TeamLBACRule rules-for-subject API for team HTTP headers in single-tenant Grafana
	FlagDatasourcesTeamHttpHeadersFromAppPlatformST = "datasources.teamHttpHeadersFromAppPlatformST"

	// FlagDatasourcesTeamHttpHeadersFromAppPlatformMT
	// Use the IAM TeamLBACRule rules-for-subject API for team HTTP headers in multi-tenant datasource services
	FlagDatasourcesTeamHttpHeadersFromAppPlatformMT = "datasources.teamHttpHeadersFromAppPlatformMT"

	// FlagDatasourcesRejectProvisionedLBACRules
	// Reject embedded LBAC rules in data source provisioning files
	FlagDatasourcesRejectProvisionedLBACRules = "datasources.rejectProvisionedLBACRules"

	// FlagDatasourcesTeamHttpHeadersWriteGuard
	// Guard embedded Team LBAC rules against external datasource Kubernetes API writes
	FlagDatasourcesTeamHttpHeadersWriteGuard = "datasources.teamHttpHeadersWriteGuard"

	// FlagTeamlbacUsageFromAppPlatform
	// Collect Team LBAC usage through the IAM API instead of legacy datasource JSON
	FlagTeamlbacUsageFromAppPlatform = "teamlbac.usageFromAppPlatform"

	// FlagTeamlbacApiNoFallback
	// Return Team LBAC API Kubernetes errors instead of falling back to legacy datasource rules
	FlagTeamlbacApiNoFallback = "teamlbac.apiNoFallback"

	// FlagElasticsearchImprovedParsing
	// Enables less memory intensive Elasticsearch result parsing
	FlagElasticsearchImprovedParsing = "elasticsearchImprovedParsing"

	// FlagFetchRulesUsingPost
	// Use a POST request to list rules by passing down the namespaces user has access to
	FlagFetchRulesUsingPost = "fetchRulesUsingPost"

	// FlagFetchRulesInCompactMode
	// Add compact=true when fetching rules
	FlagFetchRulesInCompactMode = "fetchRulesInCompactMode"

	// FlagAlertingUseNewSimplifiedRoutingHashAlgorithm
	FlagAlertingUseNewSimplifiedRoutingHashAlgorithm = "alertingUseNewSimplifiedRoutingHashAlgorithm"

	// FlagScopeSearchAllLevels
	// Enable scope search to include all levels of the scope node tree
	FlagScopeSearchAllLevels = "scopeSearchAllLevels"

	// FlagNewShareReportDrawer
	// Enables the report creation drawer in a dashboard
	FlagNewShareReportDrawer = "newShareReportDrawer"

	// FlagAlertRuleRestore
	// Enables the alert rule restore feature
	FlagAlertRuleRestore = "alertRuleRestore"

	// FlagInfinityRunQueriesInParallel
	// Enables running Infinity queries in parallel
	FlagInfinityRunQueriesInParallel = "infinityRunQueriesInParallel"

	// FlagAzureMonitorLogsBuilderEditor
	// Enables the logs builder mode for the Azure Monitor data source
	FlagAzureMonitorLogsBuilderEditor = "azureMonitorLogsBuilderEditor"

	// FlagDatasourcesAzureMonitorBatchAPI
	// Enables the Metrics Batch API for the Azure Monitor data source, allowing up to 50 resources to be queried in a single request
	FlagDatasourcesAzureMonitorBatchAPI = "datasources.azureMonitorBatchAPI"

	// FlagAlertingRuleRecoverDeleted
	// Enables the UI functionality to recover and view deleted alert rules
	FlagAlertingRuleRecoverDeleted = "alertingRuleRecoverDeleted"

	// FlagMultiTenantTempCredentials
	// use multi-tenant path for awsTempCredentials
	FlagMultiTenantTempCredentials = "multiTenantTempCredentials"

	// FlagTempoAlerting
	// Enables creating alerts from Tempo data source
	FlagTempoAlerting = "tempoAlerting"

	// FlagPluginsAutoUpdate
	// Enables auto-updating of users installed plugins
	FlagPluginsAutoUpdate = "pluginsAutoUpdate"

	// FlagKubernetesAuthZResourcePermissionsRedirect
	// Redirects the traffic from the legacy resource permissions endpoints to the new K8s AuthZ endpoints
	FlagKubernetesAuthZResourcePermissionsRedirect = "kubernetesAuthZResourcePermissionsRedirect"

	// FlagKubernetesAuthzResourcePermissionApis
	// Registers AuthZ resource permission /apis endpoints
	FlagKubernetesAuthzResourcePermissionApis = "kubernetesAuthzResourcePermissionApis"

	// FlagAuthzDelegationChecks
	// Use AuthZ Check and LegacyCheck for single-org IAM delegation checks (resolved at startup)
	FlagAuthzDelegationChecks = "authzDelegationChecks"

	// FlagKubernetesAuthzZanzanaSync
	// Enable sync of Zanzana authorization store on AuthZ CRD mutations
	FlagKubernetesAuthzZanzanaSync = "kubernetesAuthzZanzanaSync"

	// FlagKubernetesAuthzGlobalRolesApi
	// Registers AuthZ Global Roles /apis endpoint
	FlagKubernetesAuthzGlobalRolesApi = "kubernetesAuthzGlobalRolesApi"

	// FlagKubernetesAuthzRolesApi
	// Registers AuthZ Roles /apis endpoint
	FlagKubernetesAuthzRolesApi = "kubernetesAuthzRolesApi"

	// FlagKubernetesAuthzTeamLBACRuleApi
	// Registers AuthZ TeamLBACRule /apis endpoint
	FlagKubernetesAuthzTeamLBACRuleApi = "kubernetesAuthzTeamLBACRuleApi"

	// FlagKubernetesAuthzRoleBindingsApi
	// Registers AuthZ Role Bindings /apis endpoint
	FlagKubernetesAuthzRoleBindingsApi = "kubernetesAuthzRoleBindingsApi"

	// FlagKubernetesAuthzRolesAndRoleBindingsRedirect
	// Redirects the traffic from the legacy roles and role bindings endpoints to the new K8s AuthZ endpoints
	FlagKubernetesAuthzRolesAndRoleBindingsRedirect = "kubernetesAuthzRolesAndRoleBindingsRedirect"

	// FlagKubernetesAuthzDatasourceResourcePermissions
	// Enables datasource resource permissions via the K8s IAM resource permission APIs
	FlagKubernetesAuthzDatasourceResourcePermissions = "kubernetesAuthzDatasourceResourcePermissions"

	// FlagKubernetesAuthzServiceAccountResourcePermissions
	// Enables service account resource permissions via the K8s IAM resource permission APIs
	FlagKubernetesAuthzServiceAccountResourcePermissions = "kubernetesAuthzServiceAccountResourcePermissions"

	// FlagAlertEnrichment
	// Enable configuration of alert enrichments in Grafana Cloud.
	FlagAlertEnrichment = "alertEnrichment"

	// FlagAlertEnrichmentMultiStep
	// Allow multiple steps per enrichment.
	FlagAlertEnrichmentMultiStep = "alertEnrichmentMultiStep"

	// FlagAlertEnrichmentConditional
	// Enable conditional alert enrichment steps.
	FlagAlertEnrichmentConditional = "alertEnrichmentConditional"

	// FlagAlertEnrichmentPreview
	// Enable alert enrichment preview (notification-history-based) in view and edit drawers.
	FlagAlertEnrichmentPreview = "alertEnrichmentPreview"

	// FlagAlertingImportAlertmanagerAPI
	// Enables the API to import Alertmanager configuration
	FlagAlertingImportAlertmanagerAPI = "alertingImportAlertmanagerAPI"

	// FlagNewInfluxDSConfigPageDesign
	// Enables new design for the InfluxDB data source configuration page
	FlagNewInfluxDSConfigPageDesign = "newInfluxDSConfigPageDesign"

	// FlagAlertingNotificationHistory
	// Enables the notification history feature
	FlagAlertingNotificationHistory = "alertingNotificationHistory"

	// FlagNewClickhouseConfigPageDesign
	// Enables new design for the Clickhouse data source configuration page
	FlagNewClickhouseConfigPageDesign = "newClickhouseConfigPageDesign"

	// FlagInteractiveLearning
	// Enables the interactive learning app
	FlagInteractiveLearning = "interactiveLearning"

	// FlagAlertingTriage
	// Deprecated. The alert activity page is shown when alert state history is written to Prometheus. Set to false to hide it.
	FlagAlertingTriage = "alertingTriage"

	// FlagGraphiteBackendMode
	// Enables the Graphite data source full backend mode
	FlagGraphiteBackendMode = "graphiteBackendMode"

	// FlagPrometheusTypeMigration
	// Checks for deprecated Prometheus authentication methods (SigV4 and Azure), installs the relevant data source, and migrates the Prometheus data sources
	FlagPrometheusTypeMigration = "prometheusTypeMigration"

	// FlagCdnPluginsLoadFirst
	// Prioritize loading plugins from the CDN before other sources
	FlagCdnPluginsLoadFirst = "cdnPluginsLoadFirst"

	// FlagPluginInstallAPISync
	// Enable syncing plugin installations to the installs API
	FlagPluginInstallAPISync = "pluginInstallAPISync"

	// FlagGrafanaDedicatedGrafanaComProxyAPIToken
	// Use a dedicated auth token for Grafana.com proxy requests and plugin installs
	FlagGrafanaDedicatedGrafanaComProxyAPIToken = "grafana.dedicatedGrafanaComProxyAPIToken"

	// FlagJaegerEnableGrpcEndpoint
	// Enable querying trace data through Jaeger's gRPC endpoint (HTTP)
	FlagJaegerEnableGrpcEndpoint = "jaegerEnableGrpcEndpoint"

	// FlagPluginStoreServiceLoading
	// Load plugins on store service startup instead of wire provider, and call RegisterFixedRoles after all plugins are loaded
	FlagPluginStoreServiceLoading = "pluginStoreServiceLoading"

	// FlagOnlyStoreActionSets
	// When storing dashboard and folder resource permissions, only store action sets and not the full list of underlying permission
	FlagOnlyStoreActionSets = "onlyStoreActionSets"

	// FlagOnlyStoreServiceAccountActionSets
	// When storing service account resource permissions, only store action sets and not the full list of underlying permissions
	FlagOnlyStoreServiceAccountActionSets = "onlyStoreServiceAccountActionSets"

	// FlagIamOnlyStoreDatasourceActionSets
	// When storing datasource resource permissions, only store action sets and not the full list of underlying permissions
	FlagIamOnlyStoreDatasourceActionSets = "iam.onlyStoreDatasourceActionSets"

	// FlagExcludeRedundantManagedPermissions
	// Exclude redundant individual dashboard/folder permissions from managed roles at query time
	FlagExcludeRedundantManagedPermissions = "excludeRedundantManagedPermissions"

	// FlagAwsDatasourcesHttpProxy
	// Enables http proxy settings for aws datasources
	FlagAwsDatasourcesHttpProxy = "awsDatasourcesHttpProxy"

	// FlagGrafanaRestrictWatchToServiceIdentities
	// Restrict API watches to service accounts, service identities, and privileged loopback clients
	FlagGrafanaRestrictWatchToServiceIdentities = "grafana.restrictWatchToServiceIdentities"

	// FlagGrafanaPublishLegacySQLEvents
	// Publish watch events when values are saved to legacy SQL tables
	FlagGrafanaPublishLegacySQLEvents = "grafana.publishLegacySQLEvents"

	// FlagPluginsUseMTPlugins
	// Enables plugins decoupling from bootdata
	FlagPluginsUseMTPlugins = "plugins.useMTPlugins"

	// FlagPluginsUseMTPluginInstall
	// Installs, updates and uninstalls plugins through the plugins API only, and falls back to the legacy API if that call fails
	FlagPluginsUseMTPluginInstall = "plugins.useMTPluginInstall"

	// FlagGlobalDashboardVariables
	// Enables global and folder-scoped dashboard variables via dashboard.grafana.app
	FlagGlobalDashboardVariables = "globalDashboardVariables"

	// FlagGrafanaDashboardGlobalVariables
	// Enables global and folder-scoped dashboard variables via dashboard.grafana.app
	FlagGrafanaDashboardGlobalVariables = "grafana.dashboardGlobalVariables"

	// FlagGrafanaDashboardVariablesMigration
	// Enables the tool that finds identical local variables across dashboards and promotes them to shared variables. Requires grafana.dashboardGlobalVariables
	FlagGrafanaDashboardVariablesMigration = "grafana.dashboardVariablesMigration"

	// FlagGrafanaDashboardPreferences
	// Enables org, folder and user preferences for new dashboards and panels (DashboardPreferences in dashboard.grafana.app)
	FlagGrafanaDashboardPreferences = "grafana.dashboardPreferences"

	// FlagGrafanaDraftDashboards
	// Enables the draft dashboard lifecycle: new dashboards can be created as drafts that stay hidden from list and search until they are published
	FlagGrafanaDraftDashboards = "grafana.draftDashboards"

	// FlagSecretsManagementAppPlatformAwsKeeper
	// Enables the creation of keepers that manage secrets stored on AWS secrets manager
	FlagSecretsManagementAppPlatformAwsKeeper = "secretsManagementAppPlatformAwsKeeper"

	// FlagPyroscopeUTF8LabelNames
	// Enables support for UTF-8 label names in Pyroscope label selectors
	FlagPyroscopeUTF8LabelNames = "pyroscopeUTF8LabelNames"

	// FlagAlertingSyncDispatchTimer
	// Use synchronized dispatch timer to minimize duplicate notifications across alertmanager HA pods
	FlagAlertingSyncDispatchTimer = "alertingSyncDispatchTimer"

	// FlagKubernetesTeamsApi
	// Enables team APIs in the app platform
	FlagKubernetesTeamsApi = "kubernetesTeamsApi"

	// FlagKubernetesTeamsRedirect
	// Redirects the request of the team endpoints to the app platform APIs
	FlagKubernetesTeamsRedirect = "kubernetesTeamsRedirect"

	// FlagResourcePermissionsBulkUserValidation
	// Resolves and validates users in bulk when setting permissions for many users at once, such as SCIM team membership sync
	FlagResourcePermissionsBulkUserValidation = "resourcePermissionsBulkUserValidation"

	// FlagResourcePermissionsBulkUserWrites
	// Writes managed permissions and team memberships for many users in bulk instead of one user at a time, such as for SCIM team membership sync
	FlagResourcePermissionsBulkUserWrites = "resourcePermissionsBulkUserWrites"

	// FlagKubernetesUsersApi
	// Enables user APIs in the app platform
	FlagKubernetesUsersApi = "kubernetesUsersApi"

	// FlagKubernetesUsersReadApi
	// Enables read-only user APIs in the app platform
	FlagKubernetesUsersReadApi = "kubernetesUsersReadApi"

	// FlagKubernetesServiceAccountsApi
	// Enables service account APIs in the app platform
	FlagKubernetesServiceAccountsApi = "kubernetesServiceAccountsApi"

	// FlagKubernetesServiceAccountTokensApi
	// Enables service account token APIs in the app platform
	FlagKubernetesServiceAccountTokensApi = "kubernetesServiceAccountTokensApi"

	// FlagKubernetesSsoSettingsApi
	// Enables SSO settings APIs in the app platform
	FlagKubernetesSsoSettingsApi = "kubernetesSsoSettingsApi"

	// FlagGrafanaSsoSettingsToMTSettings
	// Enables reading and writing SSO settings through the MT-Settings service
	FlagGrafanaSsoSettingsToMTSettings = "grafana.ssoSettingsToMTSettings"

	// FlagKubernetesExternalGroupMappingsApi
	// Enables external group mapping APIs in the app platform
	FlagKubernetesExternalGroupMappingsApi = "kubernetesExternalGroupMappingsApi"

	// FlagKubernetesExternalGroupMappingsRedirect
	// Redirects the request of the external group mapping endpoints to the app platform APIs
	FlagKubernetesExternalGroupMappingsRedirect = "kubernetesExternalGroupMappingsRedirect"

	// FlagKubernetesTeamSync
	// Use the new APIs for syncing users to teams
	FlagKubernetesTeamSync = "kubernetesTeamSync"

	// FlagKubernetesUsersRedirect
	// Redirects the requests of the user service to the app platform APIs
	FlagKubernetesUsersRedirect = "kubernetesUsersRedirect"

	// FlagIdTokenCacheDisabled
	// Disables the remote cache for signed ID tokens; a new token is signed on every authentication
	FlagIdTokenCacheDisabled = "idTokenCacheDisabled"

	// FlagKubernetesUsersRedirectNoFallback
	// Disables legacy fallback for the user service k8s redirect; failures surface as errors instead of falling back
	FlagKubernetesUsersRedirectNoFallback = "kubernetesUsersRedirectNoFallback"

	// FlagKubernetesUsersDeterministicUID
	// Derives a new k8s user UID from a hash of its namespace, email, and login instead of a random value
	FlagKubernetesUsersDeterministicUID = "kubernetesUsersDeterministicUID"

	// FlagKubernetesAuthInfoApi
	// Enables auth info APIs in the app platform
	FlagKubernetesAuthInfoApi = "kubernetesAuthInfoApi"

	// FlagKubernetesAuthInfoRedirect
	// Redirects the requests of the auth info service to the app platform APIs
	FlagKubernetesAuthInfoRedirect = "kubernetesAuthInfoRedirect"

	// FlagApppluginsLoadAppManifest
	// Load app manifest when loading plugin definitions
	FlagApppluginsLoadAppManifest = "appplugins.loadAppManifest"

	// FlagApppluginsRegisterAPIServer
	// Registers an API server for each backend app plugin exposing a settings endpoint
	FlagApppluginsRegisterAPIServer = "appplugins.registerAPIServer"

	// FlagApppluginsHandleProxyRequests
	// Register the proxy endpoints
	FlagApppluginsHandleProxyRequests = "appplugins.handleProxyRequests"

	// FlagApppluginsRewriteLegacyAPIs
	// Serve legacy app plugin settings, health, resources, and proxy endpoints from the app plugin settings API. Requires router middleware, appplugins.registerAPIServer, and the plugins.grafana.app metadata API
	FlagApppluginsRewriteLegacyAPIs = "appplugins.rewriteLegacyAPIs"

	// FlagAlertingIgnorePendingForNoDataAndError
	// Makes NoData and Error alerts fire immediately, without 'pending' stage
	FlagAlertingIgnorePendingForNoDataAndError = "alertingIgnorePendingForNoDataAndError"

	// FlagDeletedFolderResourceCleanup
	// Periodically deletes resources (alert rules, library panels) whose folder no longer exists in the folder API server. Library panel cleanup additionally requires libraryElementFolderUIDRepair
	FlagDeletedFolderResourceCleanup = "deletedFolderResourceCleanup"

	// FlagLibraryElementFolderUIDRepair
	// Repairs library_element rows whose folder_uid drifted from folder_id, once per org at startup
	FlagLibraryElementFolderUIDRepair = "libraryElementFolderUIDRepair"

	// FlagManagedPluginsV2
	// Enables managed plugins v2 (expanded rollout, community plugin coverage)
	FlagManagedPluginsV2 = "managedPluginsV2"

	// FlagRememberUserOrgForSso
	// Remember the last viewed organization for users using SSO
	FlagRememberUserOrgForSso = "rememberUserOrgForSso"

	// FlagDatasourcesApiServerEnableHealthEndpoint
	// Handle datasource health requests to the legacy API routes by querying the new datasource api group endpoints behind the scenes.
	FlagDatasourcesApiServerEnableHealthEndpoint = "datasourcesApiServerEnableHealthEndpoint"

	// FlagDatasourcesApiServerEnableHealthEndpointRedirect
	// Redirect datasource health requests from the legacy API routes to the new datasource api group endpoints.
	FlagDatasourcesApiServerEnableHealthEndpointRedirect = "datasourcesApiServerEnableHealthEndpointRedirect"

	// FlagStreamingForwardTeamHeadersTempo
	// Enables forwarding team headers from tempo for streaming requests with LBAC rules
	FlagStreamingForwardTeamHeadersTempo = "streamingForwardTeamHeadersTempo"

	// FlagLokiAlignedQuerySplitting
	// Aligns query splitting chunks with UTC midnight
	FlagLokiAlignedQuerySplitting = "lokiAlignedQuerySplitting"

	// FlagProfilesHeatmap
	// Enables heatmap visualization support for Pyroscope profiles
	FlagProfilesHeatmap = "profilesHeatmap"

	// FlagCacheConfigUnifiedStorageMigration
	// Enables cache configs data migration to unified storage
	FlagCacheConfigUnifiedStorageMigration = "cacheConfigUnifiedStorageMigration"

	// FlagQuerycachingRedirectToK8SApi
	// Redirect caching service cache config reads from legacy storage to K8s API
	FlagQuerycachingRedirectToK8SApi = "querycaching.redirectToK8SApi"

	// FlagQuerycachingEnableConnectionsClient
	// Use connections client instead of storage to resolve datasource plugin ID in query caching
	FlagQuerycachingEnableConnectionsClient = "querycaching.enableConnectionsClient"

	// FlagQuerycachingUseInQueryService
	// Enables the query service to do query caching
	FlagQuerycachingUseInQueryService = "querycaching.useInQueryService"

	// FlagInfluxDBConfigValidation
	// Enables validation on the InfluxDB data source configuration page
	FlagInfluxDBConfigValidation = "influxDBConfigValidation"

	// FlagClickHouseConfigValidation
	// Enables validation on the ClickHouse data source configuration page
	FlagClickHouseConfigValidation = "clickHouseConfigValidation"

	// FlagDatasourceUseNewCRUDAPIs
	// Use the new datasource API groups for datasource CRUD requests, backend flag
	FlagDatasourceUseNewCRUDAPIs = "datasource.useNewCRUDAPIs"

	// FlagReportingAnyPageReporting
	// Enables reporting for any page in Grafana
	FlagReportingAnyPageReporting = "reporting.anyPageReporting"

	// FlagAlertingRulesAPIV2
	// Enables the new Rules API v2 UI with evaluation chains and groupless rule creation
	FlagAlertingRulesAPIV2 = "alerting.rulesAPIV2"

	// FlagAlertingGmaOnlyListView
	// Enables the separate Grafana-managed Alert rules and Recording rules list pages, replacing the combined rule list
	FlagAlertingGmaOnlyListView = "alerting.gmaOnlyListView"

	// FlagGrafanaCorrelationsSkipLegacy
	// Route any calls to legacy correlations endpoints to call through to app platform
	FlagGrafanaCorrelationsSkipLegacy = "grafana.correlationsSkipLegacy"

	// FlagGrafanaMeticulousAIMode
	// Controls the Meticulous AI session recorder. One of "off", "on-prod-env" (recorder enabled, production-environment behaviour), or "on-dev-env" (recorder enabled, high-volume/development behaviour).
	FlagGrafanaMeticulousAIMode = "grafana.meticulousAIMode"

	// FlagPluginsMarketplaceLicensing
	// Enables marketplace plugin licensing
	FlagPluginsMarketplaceLicensing = "plugins.marketplaceLicensing"

	// FlagAlertingSyncExternalAlertmanager
	// Automatically keeps imported notification configuration up to date with a Mimir or Cortex Alertmanager data source
	FlagAlertingSyncExternalAlertmanager = "alerting.syncExternalAlertmanager"

	// FlagFrontendServiceReducedBootDataAPI
	// Frontend Service doesn't rely on the /bootdata API, instead loads configuration as needed
	FlagFrontendServiceReducedBootDataAPI = "frontendService.reducedBootDataAPI"

	// FlagFrontendDisableGrafanaLive
	// Disable the Grafana Live functionality
	FlagFrontendDisableGrafanaLive = "frontend.disableGrafanaLive"

	// FlagDashboardVectorSearch
	// Exposes the semantic (vector) search endpoint for dashboards under the dashboard API
	FlagDashboardVectorSearch = "dashboard.vectorSearch"

	// FlagSearchPerResourceFolderTree
	// Allow recursive folder filters in per-resource search APIs
	FlagSearchPerResourceFolderTree = "search.perResourceFolderTree"

	// FlagSearchElasticsearchPilot
	// Use the configured Elasticsearch search adapter for the pilot dashboard namespace
	FlagSearchElasticsearchPilot = "search.elasticsearchPilot"

	// FlagAlertingHybridSearch
	// Enables hybrid (lexical and semantic) search for alert rules in unified storage
	FlagAlertingHybridSearch = "alerting.hybridSearch"

	// FlagSplunkUseLegacyResultsApi
	// Makes the Splunk data source use the deprecated REST API v1 search result endpoints instead of v2
	FlagSplunkUseLegacyResultsApi = "splunk.useLegacyResultsApi"

	// FlagAuthTokenRotationGracePeriod
	// Keeps a recently rotated previous session token valid instead of forcing an urgent re-rotation, which should prevent multi-tab race-condition logouts
	FlagAuthTokenRotationGracePeriod = "auth.tokenRotationGracePeriod"

	// FlagKubernetesReporting
	// Add support for Kubernetes reporting new APIs
	FlagKubernetesReporting = "kubernetesReporting"

	// FlagReportingLegacyServiceUsesK8SClient
	// Redirect legacy report service to use the Kubernetes client wrapper
	FlagReportingLegacyServiceUsesK8SClient = "reporting.legacyServiceUsesK8SClient"

	// FlagReportingLegacySettingServiceUsesK8SClient
	// Redirect legacy report setting service to use the Kubernetes client wrapper
	FlagReportingLegacySettingServiceUsesK8SClient = "reporting.legacySettingServiceUsesK8SClient"

	// FlagReportingRedirectReportsToK8SApi
	// Redirect legacy report CRUD API endpoints to the Kubernetes reporting API
	FlagReportingRedirectReportsToK8SApi = "reporting.redirectReportsToK8SApi"

	// FlagReportingRedirectReportSettingsToK8SApi
	// Redirect legacy report settings API endpoints to the Kubernetes reporting API
	FlagReportingRedirectReportSettingsToK8SApi = "reporting.redirectReportSettingsToK8SApi"

	// FlagGrafanaOnDemandDiagnostics
	// Adds a 'Download diagnostics' action that bundles diagnostic artifacts such as HTTP traffic (HAR), server log, dashboard and panel JSONs, and more
	FlagGrafanaOnDemandDiagnostics = "grafana.onDemandDiagnostics"

	// FlagGrafanaFrontendLegacyAPIHandling
	// Controls how the frontend handles calls to legacy /api/ endpoints. One of "off", "log" (warn on each call) or "block" (reject before sending).
	FlagGrafanaFrontendLegacyAPIHandling = "grafana.frontendLegacyAPIHandling"

	// FlagFeaturesLegacyOverrideLookupBypass
	// Skips checking for flag overrides.
	FlagFeaturesLegacyOverrideLookupBypass = "features.legacyOverrideLookupBypass"

	// FlagGrafanaMultiTenantNavTree
	// Builds the navigation tree client-side instead of reading it from /bootdata
	FlagGrafanaMultiTenantNavTree = "grafana.multiTenantNavTree"

	// FlagGrafanaNavigationInfoArchRefresh
	// Enables the refreshed information architecture for Grafana's navigation
	FlagGrafanaNavigationInfoArchRefresh = "grafana.navigationInfoArchRefresh"

	// FlagAuthzListFoldersViaSearch
	// Build the access-control folder tree by listing folders via the unified-storage search index (lightweight UID+parent refs) instead of a full object list, avoiding paged object-list round-trips.
	FlagAuthzListFoldersViaSearch = "authz.listFoldersViaSearch"

	// FlagLibraryElementsFolderTreeViaSearch
	// Build the library-elements folder tree by listing folders via the unified-storage search index (lightweight UID+parent refs) instead of a full object list, avoiding paged object-list round-trips on GET /api/library-elements.
	FlagLibraryElementsFolderTreeViaSearch = "libraryElements.folderTreeViaSearch"

	// FlagAlertingStateManagerRequireWarm
	// Hold back alert state writes until the state cache has been warmed. For rulers that warm asynchronously, such as the multi-tenant ruler.
	FlagAlertingStateManagerRequireWarm = "alerting.stateManagerRequireWarm"

	// FlagGrafanaPluginPathNesting
	// Nest app plugin navigation items in the mega menu based on their URL path hierarchy
	FlagGrafanaPluginPathNesting = "grafana.pluginPathNesting"

	// FlagPluginsForceTls13
	// Forces the plugin HTTP client to use TLS 1.3 - if the plugin is using the SDK client
	FlagPluginsForceTls13 = "pluginsForceTls13"

	// FlagDatasourcesQueryGateway
	// Data source query gateway
	FlagDatasourcesQueryGateway = "datasources.queryGateway"

	// FlagSamlGosaml2Provider
	// Use the gosaml2 library instead of the crewjam SAML library for SAML authentication
	FlagSamlGosaml2Provider = "saml.gosaml2Provider"

	// FlagDatasourcesGatewayGuardrails
	// Data source query gateway guardrails
	FlagDatasourcesGatewayGuardrails = "datasources.gatewayGuardrails"

	// FlagAlertingFolderHasRulesLabel
	// Maintain the alerting.grafana.app/has-rules label on folders that contain Grafana-managed alert or recording rules, so folders holding rules can be queried by label selector
	FlagAlertingFolderHasRulesLabel = "alerting.folderHasRulesLabel"

	// FlagAlertingRemoteSmtpDisabled
	// Send the [smtp] enabled setting to the remote Alertmanager so it stops sending emails when SMTP is disabled
	FlagAlertingRemoteSmtpDisabled = "alerting.remoteSmtpDisabled"

	// FlagDatasourcesApiServerConnectToHostedGrafanaDatabases
	// Connect to hosted grafana databases from datasource API servers
	FlagDatasourcesApiServerConnectToHostedGrafanaDatabases = "datasources.apiServerConnectToHostedGrafanaDatabases"

	// FlagDatasourcesGatewayAuditPolicy
	// Enable support for the query gateway audit policies
	FlagDatasourcesGatewayAuditPolicy = "datasources.gatewayAuditPolicy"

	// FlagDashboardsDisablePublicDashboards
	// Disables public dashboards for the stack
	FlagDashboardsDisablePublicDashboards = "dashboards.disablePublicDashboards"

	// FlagFoldersParallelDashboardDeleteConcurrency
	// Maximum number of dashboard deletes in flight per folder deletion. 1 or less deletes the dashboards sequentially
	FlagFoldersParallelDashboardDeleteConcurrency = "folders.parallelDashboardDeleteConcurrency"

	// FlagDatasourcesGatewayRateLimits
	// Enable support for query gateway rate limits
	FlagDatasourcesGatewayRateLimits = "datasources.gatewayRateLimits"

	// FlagDatasourcesGatewayQueryUsage
	// Record billed query usage (Mimir samples read, Loki bytes processed) in query gateway audit events
	FlagDatasourcesGatewayQueryUsage = "datasources.gatewayQueryUsage"

	// FlagGrafanaBootdataAnalytics
	// Enable tracking of bootdata property access
	FlagGrafanaBootdataAnalytics = "grafana.bootdataAnalytics"

	// FlagDatasourcesJsonQueryDataFormat
	// Requests the JSON data frame wire format from backend plugins for unary QueryData
	FlagDatasourcesJsonQueryDataFormat = "datasources.jsonQueryDataFormat"

	// FlagAlertingPrometheusConversionRuleSequences
	// Writes rule groups imported through the Prometheus conversion API through the rules API, with a rule sequence for each group that has a recording rule
	FlagAlertingPrometheusConversionRuleSequences = "alerting.prometheusConversionRuleSequences"
)
