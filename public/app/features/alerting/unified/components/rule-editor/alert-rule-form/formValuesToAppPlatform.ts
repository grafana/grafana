import {
  type AlertRule,
  type AlertRuleExpression,
  type AlertRuleSpec,
  type RecordingRule,
  type RecordingRuleExpression,
  type RecordingRuleSpec,
} from '@grafana/api-clients/rtkq/rules.alerting/v1beta1';
import { isExpressionQuery } from 'app/features/expressions/guards';
import { ExpressionQueryType } from 'app/features/expressions/types';

import { type RulesAPIVersion, rulesAPIGroupVersion } from '../../../api/rulesApiVersion';
import { type RuleFormValues } from '../../../types/rule-form';
import { cleanAnnotations, cleanLabels, fixBothInstantAndRangeQuery } from '../../../utils/rule-form';
import { stripNamedRouteLabel } from '../../notification-policies/useNotificationPolicyRoute';

import { toApiExecErrState, toApiNoDataState, toApiNotificationSettings } from './apiConverters';

const FOLDER_ANNOTATION = 'grafana.app/folder';

export function buildAlertRuleResource(
  values: RuleFormValues,
  existingK8sName?: string,
  version: RulesAPIVersion = 'v1beta1'
): AlertRule {
  const folderUid = values.folder?.uid;
  if (!folderUid) {
    throw new Error('Folder UID is required to create a Grafana-managed alert rule');
  }

  if (!values.condition) {
    throw new Error('Condition is required to create a Grafana-managed alert rule');
  }

  // The legacy label is fully superseded by routingTree — never send it, since the backend derives
  // the same routing label from routingTree and a stale one left in `labels` would win once
  // routingTree is unset (e.g. back to the Default policy).
  const labels = stripNamedRouteLabel(toRecord(cleanLabels(values.labels)));
  const annotations = toRecord(cleanAnnotations(values.annotations));
  const notificationSettings = toApiNotificationSettings(values);

  const spec = {
    title: values.name,
    expressions: toAlertExpressionMap(values),
    trigger: { interval: values.evaluateEvery },
    annotations,
    labels,
    noDataState: toApiNoDataState(values.noDataState),
    execErrState: toApiExecErrState(values.execErrState),
    for: values.evaluateFor,
    keepFiringFor: values.keepFiringFor,
    paused: Boolean(values.isPaused),
    missingSeriesEvalsToResolve: values.missingSeriesEvalsToResolve
      ? Number(values.missingSeriesEvalsToResolve)
      : undefined,
    notificationSettings,
  } satisfies AlertRuleSpec;

  return {
    apiVersion: rulesAPIGroupVersion(version),
    kind: 'AlertRule',
    metadata: {
      name: existingK8sName,
      annotations: { [FOLDER_ANNOTATION]: folderUid },
      labels: { [FOLDER_ANNOTATION]: folderUid },
    },
    spec,
  };
}

export function buildRecordingRuleResource(
  values: RuleFormValues,
  existingK8sName?: string,
  version: RulesAPIVersion = 'v1beta1'
): RecordingRule {
  const folderUid = values.folder?.uid;
  if (!folderUid) {
    throw new Error('Folder UID is required to create a Grafana-managed recording rule');
  }

  const labels = toRecord(cleanLabels(values.labels));

  const spec = {
    title: values.name,
    metric: values.metric ?? values.name,
    targetDatasourceUID: values.targetDatasourceUid ?? '',
    trigger: { interval: values.evaluateEvery },
    paused: Boolean(values.isPaused),
    expressions: toRecordingExpressionMap(values),
    labels,
  } satisfies RecordingRuleSpec;

  return {
    apiVersion: rulesAPIGroupVersion(version),
    kind: 'RecordingRule',
    metadata: {
      name: existingK8sName,
      annotations: { [FOLDER_ANNOTATION]: folderUid },
      labels: { [FOLDER_ANNOTATION]: folderUid },
    },
    spec,
  };
}

function toAlertExpressionMap(values: RuleFormValues): Record<string, AlertRuleExpression> {
  return values.queries.reduce<Record<string, AlertRuleExpression>>((acc, query) => {
    acc[fixBothInstantAndRangeQuery(query).refId] = toExpression(query, values.condition);
    return acc;
  }, {});
}

function toRecordingExpressionMap(values: RuleFormValues): Record<string, RecordingRuleExpression> {
  return values.queries.reduce<Record<string, RecordingRuleExpression>>((acc, query) => {
    acc[fixBothInstantAndRangeQuery(query).refId] = toExpression(query, values.condition);
    return acc;
  }, {});
}

export function toExpression(
  query: RuleFormValues['queries'][number],
  condition: RuleFormValues['condition']
): AlertRuleExpression {
  const normalizedQuery = fixBothInstantAndRangeQuery(query);
  const isSource = normalizedQuery.refId === condition;
  const hasRelativeTimeRange = normalizedQuery.relativeTimeRange !== undefined;
  const isExpression = isExpressionQuery(normalizedQuery.model);
  // Resample is the one expression type that needs its own time window (copied from the
  // source query by the query editor); every other expression type never has one.
  const isResample =
    isExpressionQuery(normalizedQuery.model) && normalizedQuery.model.type === ExpressionQueryType.resample;

  return {
    model: normalizedQuery.model,
    queryType: normalizedQuery.queryType || undefined,
    datasourceUID: isExpression ? undefined : normalizedQuery.datasourceUid,
    relativeTimeRange:
      (!isExpression || isResample) && hasRelativeTimeRange && normalizedQuery.relativeTimeRange
        ? {
            from: `${normalizedQuery.relativeTimeRange.from}s`,
            to: `${normalizedQuery.relativeTimeRange.to}s`,
          }
        : undefined,
    source: isSource,
  };
}

// Tags from the legacy alertingApi cache that the generated app-platform mutations
// don't invalidate (they live on a separate `createApi` instance with its own tag set).
// Dispatch these after each successful create/replace so list, details, and group views refetch.
export function legacyRuleCacheTagsForUid(uid: string) {
  return [
    'CombinedAlertRule' as const,
    'RuleNamespace' as const,
    'RuleGroup' as const,
    'GrafanaPrometheusGroups' as const,
    { type: 'GrafanaRulerRule' as const, id: uid },
    { type: 'GrafanaRulerRuleVersion' as const, id: uid },
  ];
}

function toRecord(items: Array<{ key: string; value: string }>): Record<string, string> {
  return items.reduce<Record<string, string>>((acc, item) => {
    acc[item.key] = item.value;
    return acc;
  }, {});
}
