/**
 * NOTE: This file was auto generated.  DO NOT EDIT DIRECTLY!
 * To change feature flags, edit:
 *  pkg/services/featuremgmt/registry.go
 * Then run:
 *  make gen-feature-toggles
 */

import "@openfeature/core";

declare module "@openfeature/core" {
  export type BooleanFlagKey =
    // adaptivelogs.*
    | "adaptivelogs.enableTimeMachine"

    // alerting.*
    | "alerting.dataSourceManagedRouteProxy"
    | "alerting.gmaOnlyListView"
    | "alerting.legacyGroupsMigration"
    | "alerting.manualAssistantInvestigation"
    | "alerting.ruleQuality"
    | "alerting.ruleQualityFix"
    | "alerting.ruleQualityFixAll"
    | "alerting.ruleReviews"
    | "alerting.syncExternalAlertmanager"
    | "alerting.watchersBanner"

    // assistant.*
    | "assistant.dashboard.artifacts"
    | "assistant.dashboardPlanBuildingScreen"
    | "assistant.dashboardPlanEditing"
    | "assistant.dashboardPlanning"
    | "assistant.frontend.tools.dashboardTemplates"
    | "assistant.fullscreenWorkspace"

    // dashboard.*
    | "dashboard.notebookComments"
    | "dashboard.notebooks"
    | "dashboard.vectorSearch"

    // dashboards.*
    | "dashboards.disableLiveSaveNotices"
    | "dashboards.disablePublicDashboards"
    | "dashboards.libraryPanelHorizontalRepeatFullWidth"
    | "dashboards.libraryPanelRepeatFromServerResolution"
    | "dashboards.publicDashboardBadgeFromApi"

    // datasources.*
    | "datasources.azureMonitorBatchAPI"
    | "datasources.config.ui.useNewDatasourceCRUDAPIs"
    | "datasources.gatewayAuditPolicy"
    | "datasources.gatewayGuardrails"
    | "datasources.gatewayRateLimits"
    | "datasources.querier.newName"
    | "datasources.queryGateway"

    // dataviz.*
    | "dataviz.experimentalColorSchemes"
    | "dataviz.reverseColorScheme"
    | "dataviz.statRefresh"
    | "dataviz.tabularNums"

    // flameGraph.*
    | "flameGraph.tableNg"

    // grafana.*
    | "grafana.announcementBannerDismissible"
    | "grafana.bootdataAnalytics"
    | "grafana.cmdkDashboardTags"
    | "grafana.cmdkHybridSearch"
    | "grafana.cmdkHybridSearchSkipRerank"
    | "grafana.configFromQueryDynamicName"
    | "grafana.customDashboardTemplates"
    | "grafana.customizableMegaMenu"
    | "grafana.dashboardAutoGridDefault"
    | "grafana.dashboardComposer"
    | "grafana.dashboardGlobalVariables"
    | "grafana.dashboardPreferences"
    | "grafana.dashboardPreviewMode"
    | "grafana.dashboardQuestions"
    | "grafana.dashboardSettingsRedesign"
    | "grafana.dashboardSidebarExplicitOpen"
    | "grafana.dashboardVariablesMigration"
    | "grafana.dashboardsAutoHeightPanels"
    | "grafana.draftDashboards"
    | "grafana.dynamicTraceToLogs"
    | "grafana.enableScopesFirstMode"
    | "grafana.exploreMetricsSidebar"
    | "grafana.extensionSidebarFloating"
    | "grafana.extensionSidebarPlacements"
    | "grafana.filterablePanels"
    | "grafana.folderPickerFolderEditAccess"
    | "grafana.geomapProtomapsBasemap"
    | "grafana.kubernetesAnnotationsClient"
    | "grafana.logLevelInference"
    | "grafana.logsInfiniteScrollTop"
    | "grafana.megaMenuPeekAndDock"
    | "grafana.mobileEditDeprecation"
    | "grafana.multiTenantHomepage"
    | "grafana.multiTenantNavTree"
    | "grafana.multiTenantUserPermissions"
    | "grafana.navigationAdminSubNav"
    | "grafana.navigationInfoArchRefresh"
    | "grafana.newPanelQueryErrorsUI"
    | "grafana.newTextPanel"
    | "grafana.onDemandDiagnostics"
    | "grafana.otelLogDetails"
    | "grafana.panelActionsPopover"
    | "grafana.panelEditNextFeedbackEvent"
    | "grafana.panelOptionInterpolation"
    | "grafana.panelPluginTransformations"
    | "grafana.panelQuickEdits"
    | "grafana.pluginExtensionReactElementProps"
    | "grafana.pluginPathNesting"
    | "grafana.preserveDashboardLoginTabTitle"
    | "grafana.preserveLoginTabTitle"
    | "grafana.recordedQueriesDisableCreate"
    | "grafana.responsiveTimePickerTabs"
    | "grafana.savedDashboardViews"
    | "grafana.savedQueriesPage"
    | "grafana.scenesFlickeringFix"
    | "grafana.scopesDashboardsMegaMenu"
    | "grafana.secretsReferenceValueUI"
    | "grafana.smtpSettingsPage"
    | "grafana.thresholdsInterpolation"
    | "grafana.useDefaultScopesEndpoint"
    | "grafana.viewPanelPane"
    | "grafana.visualDesignRefresh"

    // iam.*
    | "iam.useKubernetesUsersReadApi"

    // libraryelements.*
    | "libraryelements.kubernetesLibraryPanels"

    // live.*
    | "live.useAPIServerWebsocket"

    // paneledit.*
    | "paneledit.buttonLabels"

    // plugins.*
    | "plugins.disableMTPluginsFallback"
    | "plugins.initDataSourcesAsync"
    | "plugins.useMTPluginInstall"
    | "plugins.useMTPluginSettings"
    | "plugins.useMTPlugins"

    // queryHistory.*
    | "queryHistory.localOnly"
    | "queryHistory.recentQueriesUI"

    // queryeditor.*
    | "queryeditor.coauthoringUi"

    // rawPrometheus.*
    | "rawPrometheus.tableNg"

    // reporting.*
    | "reporting.anyPageReporting"
    | "reporting.removeLogoUrlField"

    // snapshots.*
    | "snapshots.kubernetesSnapshots"

    // stateTimeline.*
    | "stateTimeline.nameAboveBars"

    // table.*
    | "table.autoColumnWidths"
    | "table.inspectDataTableNG"
    | "table.paginationPageSize"
    | "table.refresh"
    | "table.refreshNewFeatures"

    // text.*
    | "text.newFeatures"

    // legacy toggles
    | "alertEnrichment"
    | "alertRuleRestore"
    | "alertingAlertListPanelEnhancements"
    | "alertingBacktesting"
    | "alertingDisableSendAlertsExternal"
    | "alertingEnrichmentAssistantInvestigations"
    | "alertingEnrichmentPerRule"
    | "alertingImportAlertmanagerAPI"
    | "alertingJiraIntegration"
    | "alertingListViewV2"
    | "alertingListViewV2PreviewToggle"
    | "alertingMigrationWizardUI"
    | "alertingNavigationV2"
    | "alertingPrometheusRulesPrimary"
    | "alertingRuleRecoverDeleted"
    | "alertingSyncNotifiersApiMigration"
    | "alertingTriage"
    | "alertingUIUseBackendFilters"
    | "alertingUIUseFullyCompatBackendFilters"
    | "analyticsFramework"
    | "awsAssumeRolePerDatasourceExternalId"
    | "azureMonitorEnableUserAuth"
    | "azureMonitorLogsBuilderEditor"
    | "azureResourcePickerUpdates"
    | "canvasPanelNesting"
    | "canvasPanelPanZoom"
    | "cloudWatchCrossAccountQuerying"
    | "connectionsFilterSidebar"
    | "crashDetection"
    | "createAlertRuleFromPanel"
    | "cujTracking"
    | "dashboardLevelTimeMacros"
    | "dashboardLibrary"
    | "dashboardNewLayouts"
    | "dashboardTemplates"
    | "dashboardTemplatesAssistantButton"
    | "dashboardUndoRedo"
    | "dashboardValidatorApp"
    | "datasourceConnectionsTab"
    | "disableScriptedDashboards"
    | "enableColorblindSafePanelOptions"
    | "enableExtensionsAdminPage"
    | "externalServiceAccounts"
    | "faroSessionReplay"
    | "favoriteDatasources"
    | "feedbackButton"
    | "globalDashboardVariables"
    | "grafanaAPIServerWithExperimentalAPIs"
    | "graphiteBackendMode"
    | "heatmapNegativeLogBuckets"
    | "inlineLogDetailsNoScrolls"
    | "kubernetesCorrelations"
    | "kubernetesTeamsApi"
    | "logsTablePanelNG"
    | "lokiLogsDataplane"
    | "lokiShardSplitting"
    | "managedPluginsV2"
    | "newDashboardWithFiltersAndGroupBy"
    | "otelLogsFormatting"
    | "panelTitleSearch"
    | "perPanelNonApplicableDrilldowns"
    | "pieChartGradientColorScheme"
    | "playlistsRBAC"
    | "pluginInsights"
    | "preferLibraryPanelTitle"
    | "preserveDashboardStateWhenNavigating"
    | "provisioningExport"
    | "publicDashboardsEmailSharing"
    | "queryEditorNext"
    | "queryService"
    | "queryServiceWithConnections"
    | "queryWithAssistant"
    | "recentlyViewedDashboards"
    | "reloadDashboardsOnParamsChange"
    | "reportingFooterSettings"
    | "reportingHeaderSettings"
    | "rolePickerDrawer"
    | "scopeFilters"
    | "scopeSearchAllLevels"
    | "secretsManagementAppPlatformUI"
    | "smoothingTransformation"
    | "splashScreen"
    | "sqlExpressionsCodeMirror"
    | "sqlExpressionsColumnAutoComplete"
    | "suggestedDashboards"
    | "suggestedDashboardsAssistantButton"
    | "tableSharedCrosshair"
    | "transformationsEmptyPlaceholder"
    | "unifiedNavbars"
    | "useKubernetesShortURLsAPI"
    | "vizActionsAuth";
  export type NumberFlagKey = never;
  export type StringFlagKey = never;
  export type ObjectFlagKey =
    // grafana.*
    | "grafana.mtFallback";
}
