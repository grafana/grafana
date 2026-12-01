import { type AlertRule, type RecordingRule } from '@grafana/api-clients/rtkq/rules.alerting/v0alpha1';
import { locationService } from '@grafana/runtime';
import { AnnoKeyFolder } from 'app/features/apiserver/types';
import { type AlertDataQuery, type AlertQuery, GrafanaAlertStateDecision } from 'app/types/unified-alerting-dto';

import { type Folder, RuleFormType, type RuleFormValues } from '../../types/rule-form';
import { createRelativeUrl } from '../../utils/url';
import { type RuleKind } from '../shared/ruleKind';

import { type DeletedRule } from './deletedRulesPage';

/** Converts a Prometheus duration string like "600s" or "5m" to seconds (number). */
function parseDuration(d: string): number {
  if (d.endsWith('s')) {
    return parseInt(d.slice(0, -1), 10);
  }
  if (d.endsWith('m')) {
    return parseInt(d.slice(0, -1), 10) * 60;
  }
  if (d.endsWith('h')) {
    return parseInt(d.slice(0, -1), 10) * 3600;
  }
  return parseInt(d, 10);
}

function normaliseDecision(state: string): GrafanaAlertStateDecision {
  if (state === 'Ok') {
    return GrafanaAlertStateDecision.OK;
  }
  // eslint-disable-next-line @typescript-eslint/consistent-type-assertions
  return state as GrafanaAlertStateDecision;
}

function toKvArray(record: Record<string, string> = {}): Array<{ key: string; value: string }> {
  return Object.entries(record).map(([key, value]) => ({ key, value }));
}

function folderFromAnnotations(annotations: Record<string, string> | undefined): Folder | undefined {
  const uid = annotations?.[AnnoKeyFolder];
  return uid ? { uid, title: '' } : undefined;
}

export function alertRuleToFormDefaults(rule: AlertRule): Partial<RuleFormValues> {
  const queries: AlertQuery[] = Object.entries(rule.spec.expressions ?? {}).map(([refId, expr]) => ({
    refId,
    queryType: expr.queryType ?? '',
    relativeTimeRange: expr.relativeTimeRange
      ? { from: parseDuration(expr.relativeTimeRange.from), to: parseDuration(expr.relativeTimeRange.to) }
      : undefined,
    datasourceUid: expr.datasourceUID ?? '',
    // eslint-disable-next-line @typescript-eslint/consistent-type-assertions
    model: expr.model as AlertDataQuery,
  }));

  const condition = Object.entries(rule.spec.expressions ?? {}).find(([, e]) => e.source)?.[0] ?? '';

  return {
    name: rule.spec.title,
    type: RuleFormType.grafana,
    queries,
    condition,
    evaluateFor: rule.spec.for ?? '0s',
    keepFiringFor: rule.spec.keepFiringFor,
    noDataState: normaliseDecision(rule.spec.noDataState),
    execErrState: normaliseDecision(rule.spec.execErrState),
    isPaused: rule.spec.paused ?? false,
    labels: toKvArray(rule.spec.labels),
    annotations: toKvArray(rule.spec.annotations),
    folder: folderFromAnnotations(rule.metadata?.annotations),
  };
}

export function recordingRuleToFormDefaults(rule: RecordingRule): Partial<RuleFormValues> {
  const queries: AlertQuery[] = Object.entries(rule.spec.expressions ?? {}).map(([refId, expr]) => ({
    refId,
    queryType: expr.queryType ?? '',
    relativeTimeRange: expr.relativeTimeRange
      ? { from: parseDuration(expr.relativeTimeRange.from), to: parseDuration(expr.relativeTimeRange.to) }
      : undefined,
    datasourceUid: expr.datasourceUID ?? '',
    // eslint-disable-next-line @typescript-eslint/consistent-type-assertions
    model: expr.model as AlertDataQuery,
  }));

  const condition = Object.entries(rule.spec.expressions ?? {}).find(([, e]) => e.source)?.[0] ?? '';

  return {
    name: rule.spec.title,
    type: RuleFormType.grafanaRecording,
    queries,
    condition,
    metric: rule.spec.metric,
    targetDatasourceUid: rule.spec.targetDatasourceUID,
    labels: toKvArray(rule.spec.labels),
    folder: folderFromAnnotations(rule.metadata?.annotations),
  };
}

export function navigateToClone(rule: DeletedRule, kind: RuleKind): void {
  let defaults: Partial<RuleFormValues>;
  let path: '/alerting/new' | '/alerting/new/grafana-recording';
  let returnTo: string;

  if (kind === 'alert') {
    // eslint-disable-next-line @typescript-eslint/consistent-type-assertions
    defaults = alertRuleToFormDefaults(rule as AlertRule);
    path = '/alerting/new';
    returnTo = '/alerting/rules/alert/deleted';
  } else {
    // eslint-disable-next-line @typescript-eslint/consistent-type-assertions
    defaults = recordingRuleToFormDefaults(rule as RecordingRule);
    path = '/alerting/new/grafana-recording';
    returnTo = '/alerting/rules/recording/deleted';
  }

  locationService.push(createRelativeUrl(path, { defaults: JSON.stringify(defaults), returnTo }));
}
