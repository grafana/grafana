package featuremgmt

// codeowner string that references a GH team or user
// the value must match the format used in the CODEOWNERS file
type codeowner string

const (
	grafanaAppPlatformSquad                     codeowner = "@grafana/grafana-app-platform-squad"
	grafanaDashboardsSquad                      codeowner = "@grafana/dashboards-squad"
	grafanaDatavizSquad                         codeowner = "@grafana/dataviz-squad"
	grafanaSessionReplaySquad                   codeowner = "@grafana/session-replay"
	grafanaDashboardsEditSquad                  codeowner = "@grafana/grafana-dashboards-edit"
	grafanaFrontendPlatformSquad                codeowner = "@grafana/grafana-frontend-platform"
	grafanaFrontendNavigation                   codeowner = "@grafana/grafana-frontend-navigation"
	grafanaBackendServicesSquad                 codeowner = "@grafana/grafana-backend-services-squad"
	grafanaSearchAndStorageSquad                codeowner = "@grafana/grafana-search-and-storage"
	grafanaCatalogSquad                         codeowner = "@grafana/grafana-catalog"
	identityAccessTeam                          codeowner = "@grafana/identity-access-team"
	grafanaObservabilityLogsSquad               codeowner = "@grafana/observability-logs"
	grafanaObservabilityTracesAndProfilingSquad codeowner = "@grafana/observability-traces-and-profiling"
	grafanaObservabilityMetricsSquad            codeowner = "@grafana/observability-metrics"
	grafanaAlertingSquad                        codeowner = "@grafana/alerting-squad"
	appO11ySquad                                codeowner = "@grafana/app-o11y"
	grafanaOperatorExperienceSquad              codeowner = "@grafana/grafana-operator-experience-squad"
	grafanaSharingSquad                         codeowner = "@grafana/sharing-squad"
	grafanaDatasourcesCoreServicesSquad         codeowner = "@grafana/grafana-datasources-core-services"
	grafanaBackendGroup                         codeowner = "@grafana/grafana-backend-group"
	grafanaPathfinderSquad                      codeowner = "@grafana/pathfinder"
	grafanaDataSources                          codeowner = "@grafana/data-sources"
	grafanaDataSourcesPlugins                   codeowner = "@grafana/data-sources-plugins"
	grafanaAdaptiveTelemetrySquad               codeowner = "@grafana/adaptive-telemetry"
)
