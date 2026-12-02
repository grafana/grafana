import {
  type AlertRule,
  type AlertRuleExecErrState,
  type AlertRuleExpression,
  type AlertRuleNoDataState,
  type RecordingRule,
} from '@grafana/api-clients/rtkq/rules.alerting/v0alpha1';
import { locationService } from '@grafana/runtime';
import { AnnoKeyFolder } from 'app/features/apiserver/types';
import { type AlertDataQuery, type AlertQuery, GrafanaAlertStateDecision } from 'app/types/unified-alerting-dto';

import { type Folder, RuleFormType, type RuleFormValues } from '../../types/rule-form';
import { recordToArray } from '../../utils/misc';
import { safeParsePrometheusDuration } from '../../utils/time';
import { createRelativeUrl } from '../../utils/url';
import { type RuleKind } from '../shared/ruleKind';

import { type DeletedRule } from './deletedRulesPage';

// Maps every k8s state string to the form enum. The only mismatch is 'Ok' → OK.
const DECISION_MAP: Record<AlertRuleNoDataState | AlertRuleExecErrState, GrafanaAlertStateDecision> = {
  Ok: GrafanaAlertStateDecision.OK,
  Alerting: GrafanaAlertStateDecision.Alerting,
  NoData: GrafanaAlertStateDecision.NoData,
  KeepLast: GrafanaAlertStateDecision.KeepLast,
  Error: GrafanaAlertStateDecision.Error,
};

function normaliseDecision(state: AlertRuleNoDataState | AlertRuleExecErrState): GrafanaAlertStateDecision {
  return DECISION_MAP[state];
}

function folderFromAnnotations(annotations: Record<string, string> | undefined): Folder | undefined {
  const uid = annotations?.[AnnoKeyFolder];
  return uid ? { uid, title: '' } : undefined;
}

/** Converts a k8s expression map to the array of AlertQuery the rule form expects. */
function expressionsToQueries(expressions: Record<string, AlertRuleExpression>): AlertQuery[] {
  return Object.entries(expressions).map(([refId, expr]) => ({
    refId,
    queryType: expr.queryType ?? '',
    relativeTimeRange: expr.relativeTimeRange
      ? {
          // safeParsePrometheusDuration returns milliseconds; divide by 1000 for seconds.
          from: safeParsePrometheusDuration(expr.relativeTimeRange.from) / 1000,
          to: safeParsePrometheusDuration(expr.relativeTimeRange.to) / 1000,
        }
      : undefined,
    datasourceUid: expr.datasourceUID ?? '',
    // The k8s model field is an open Record; the form validates it on use.
    // eslint-disable-next-line @typescript-eslint/consistent-type-assertions
    model: expr.model as AlertDataQuery,
  }));
}

export function alertRuleToFormDefaults(rule: AlertRule): Partial<RuleFormValues> {
  const expressions = rule.spec.expressions ?? {};
  const queries = expressionsToQueries(expressions);
  const condition = Object.entries(expressions).find(([, e]) => e.source)?.[0] ?? '';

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
    labels: recordToArray(rule.spec.labels ?? {}),
    annotations: recordToArray(rule.spec.annotations ?? {}),
    folder: folderFromAnnotations(rule.metadata?.annotations),
  };
}

export function recordingRuleToFormDefaults(rule: RecordingRule): Partial<RuleFormValues> {
  const expressions = rule.spec.expressions ?? {};
  const queries = expressionsToQueries(expressions);
  const condition = Object.entries(expressions).find(([, e]) => e.source)?.[0] ?? '';

  return {
    name: rule.spec.title,
    type: RuleFormType.grafanaRecording,
    queries,
    condition,
    metric: rule.spec.metric,
    targetDatasourceUid: rule.spec.targetDatasourceUID,
    labels: recordToArray(rule.spec.labels ?? {}),
    folder: folderFromAnnotations(rule.metadata?.annotations),
  };
}

const KIND_CONFIG = {
  alert: {
    // eslint-disable-next-line @typescript-eslint/consistent-type-assertions
    toFormDefaults: (rule: DeletedRule) => alertRuleToFormDefaults(rule as AlertRule),
    path: '/alerting/new' as const,
    returnTo: '/alerting/rules/alert/deleted',
  },
  recording: {
    // eslint-disable-next-line @typescript-eslint/consistent-type-assertions
    toFormDefaults: (rule: DeletedRule) => recordingRuleToFormDefaults(rule as RecordingRule),
    path: '/alerting/new/grafana-recording' as const,
    returnTo: '/alerting/rules/recording/deleted',
  },
} satisfies Record<RuleKind, unknown>;

export function navigateToClone(rule: DeletedRule, kind: RuleKind): void {
  const { toFormDefaults, path, returnTo } = KIND_CONFIG[kind];
  locationService.push(createRelativeUrl(path, { defaults: JSON.stringify(toFormDefaults(rule)), returnTo }));
}
