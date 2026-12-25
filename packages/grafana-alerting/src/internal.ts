/**
 * Export things here that you want to be available under @grafana/alerting/internal
 */

export { INHERITABLE_KEYS, type InheritableProperties } from './grafana/notificationPolicies/route.utils';

export {
  SUPPORTED_EXTERNAL_PROMETHEUS_FLAVORED_RULE_SOURCE_TYPES,
  SUPPORTED_EXTERNAL_RULE_SOURCE_TYPES,
  type SupportedExternalPrometheusFlavoredRulesSourceType,
  type SupportedExternalRulesSourceType,
  isAlertManagerWithConfigAPI,
  isSupportedExternalPrometheusFlavoredRulesSourceType,
  isSupportedExternalRulesSourceType,
  isDataSourceAllowedAsRecordingRulesTarget,
  isDataSourceManagingAlerts,
  isValidRecordingRulesTarget,
} from './grafana/dataSources/predicates';

export { type AlertManagerDataSourceJsonData, AlertManagerImplementation } from './grafana/dataSources/types';

export { getDataSourcesManagingAlerts, getDataSourcesWithValidRecordingTarget } from './grafana/dataSources/narrowings';
export { getRulesSourceDataSources, type RulesSourceDataSource } from './grafana/dataSources/rulesSources';
export {
  type Alertmanager,
  type AlertmanagerDataSourceInstance,
  type BuiltInAlertmanager,
  GRAFANA_BUILT_IN_ALERTMANAGER,
  getAlertmanagerDataSources,
  isGrafanaBuiltInAlertmanager,
  isVanillaPrometheusAlertmanager,
  isVanillaPrometheusAlertmanagerInSettings,
} from './grafana/dataSources/alertmanagers';
export {
  type AlertmanagerDataSourcesResult,
  type DataSourcesManagingAlertsByUidResult,
  type DataSourcesWithValidRecordingTargetByUidResult,
  type RulesSourceDataSourcesResult,
  useAlertmanagerDataSources,
  useDataSourcesManagingAlertsByUid,
  useDataSourcesWithValidRecordingTarget,
  useDataSourcesWithValidRecordingTargetByUid,
  useRulesSourceDataSources,
} from './grafana/dataSources/hooks';

export default {};
