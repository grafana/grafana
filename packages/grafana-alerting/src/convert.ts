/**
 * Export things here that you want to be available under @grafana/alerting/convert
 *
 * Everything for Grafana's Prometheus convert API, which imports Prometheus-compatible (Mimir, Cortex,
 * Prometheus) rule groups and Alertmanager configs as Grafana-managed resources. Functions, types and the
 * RTKQ client only; no components.
 */

// API client
export { convertAPI } from './convert/api/client';

// Types
export {
  type RulerRuleDTO,
  type RulerAlertingRuleDTO,
  type RulerRecordingRuleDTO,
  type RulerRuleGroupDTO,
  type RulerRulesConfigDTO,
  type RulerNotificationSettingsDTO,
  type RulerContactPointRoutingDTO,
  type RulerPolicyRoutingDTO,
  type ConvertPrometheusResponse,
  type ConvertAlertmanagerResponse,
  type RenameResources,
  type MergeStats,
  type AlertmanagerUserConfig,
} from './convert/api/types';

export {
  type ConvertAlertmanagerOptions,
  type ConvertRulesFolderOptions,
  type ConvertRulesOptions,
} from './convert/api/headers';

// Notification settings
export {
  type NotificationSettings,
  toRulerNotificationSettings,
  fromRulerNotificationSettings,
} from './convert/notificationSettings';
