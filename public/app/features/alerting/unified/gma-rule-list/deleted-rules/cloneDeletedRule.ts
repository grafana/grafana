import {
  type AlertRule,
  type AlertRuleExecErrState,
  type AlertRuleExpression,
  type AlertRuleNoDataState,
  type AlertRuleNotificationSettings,
  type RecordingRule,
} from '@grafana/api-clients/rtkq/rules.alerting/v0alpha1';
import { locationService } from '@grafana/runtime';
import { AnnoKeyFolder } from 'app/features/apiserver/types';
import { type AlertDataQuery, type AlertQuery, GrafanaAlertStateDecision } from 'app/types/unified-alerting-dto';

import { type ContactPoint, type Folder, RuleFormType, type RuleFormValues } from '../../types/rule-form';
import { recordToArray } from '../../utils/misc';
import { safeParsePrometheusDuration } from '../../utils/time';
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
    // Expression nodes have no datasourceUID in the k8s API (the form-to-k8s
    // converter omits it). Fall back to '__expr__' so the form identifies them correctly.
    datasourceUid: expr.datasourceUID ?? '__expr__',
    // The k8s model field is an open Record; the form validates it on use.
    // eslint-disable-next-line @typescript-eslint/consistent-type-assertions
    model: expr.model as AlertDataQuery,
  }));
}

/**
 * Converts k8s notificationSettings to the form's manualRouting + contactPoints / selectedPolicy fields.
 * Reverse of getNotificationSettings() in formValuesToAppPlatform.ts.
 */
function notificationSettingsToFormValues(
  notificationSettings: AlertRuleNotificationSettings | undefined
): Pick<Partial<RuleFormValues>, 'manualRouting' | 'contactPoints' | 'selectedPolicy'> {
  if (!notificationSettings) {
    return { manualRouting: false };
  }

  if ('routingTree' in notificationSettings) {
    return { manualRouting: false, selectedPolicy: notificationSettings.routingTree };
  }

  // SimplifiedRouting — map receiver + overrides back to the grafana ContactPoint shape.
  const s = notificationSettings;
  const grafana: ContactPoint = {
    selectedContactPoint: s.receiver,
    overrideGrouping: (s.groupBy?.length ?? 0) > 0,
    groupBy: s.groupBy ?? [],
    overrideTimings: Boolean(s.groupWait || s.groupInterval || s.repeatInterval),
    groupWaitValue: s.groupWait ?? '',
    groupIntervalValue: s.groupInterval ?? '',
    repeatIntervalValue: s.repeatInterval ?? '',
    muteTimeIntervals: s.muteTimeIntervals ?? [],
    activeTimeIntervals: s.activeTimeIntervals ?? [],
  };
  return { manualRouting: true, contactPoints: { grafana } };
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
    evaluateEvery: rule.spec.trigger.interval,
    evaluateFor: rule.spec.for ?? '0s',
    keepFiringFor: rule.spec.keepFiringFor,
    noDataState: normaliseDecision(rule.spec.noDataState),
    execErrState: normaliseDecision(rule.spec.execErrState),
    missingSeriesEvalsToResolve: rule.spec.missingSeriesEvalsToResolve,
    isPaused: rule.spec.paused ?? false,
    labels: recordToArray(rule.spec.labels ?? {}),
    annotations: recordToArray(rule.spec.annotations ?? {}),
    folder: folderFromAnnotations(rule.metadata?.annotations),
    ...notificationSettingsToFormValues(rule.spec.notificationSettings),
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
    evaluateEvery: rule.spec.trigger.interval,
    metric: rule.spec.metric,
    targetDatasourceUid: rule.spec.targetDatasourceUID,
    isPaused: rule.spec.paused ?? false,
    labels: recordToArray(rule.spec.labels ?? {}),
    folder: folderFromAnnotations(rule.metadata?.annotations),
  };
}

const KIND_CONFIG = {
  alert: { path: '/alerting/new' as const, returnTo: '/alerting/rules/alert/deleted' },
  recording: { path: '/alerting/new/grafana-recording' as const, returnTo: '/alerting/rules/recording/deleted' },
} satisfies Record<RuleKind, { path: string; returnTo: string }>;

function isAlertRule(rule: DeletedRule): rule is AlertRule {
  return rule.kind === 'AlertRule';
}

function toFormDefaults(rule: DeletedRule): Partial<RuleFormValues> {
  return isAlertRule(rule) ? alertRuleToFormDefaults(rule) : recordingRuleToFormDefaults(rule);
}

export function navigateToClone(rule: DeletedRule, kind: RuleKind): void {
  const { path, returnTo } = KIND_CONFIG[kind];
  // locationService handles the subpath prefix — do NOT use createRelativeUrl here,
  // which would prepend appSubUrl and cause a doubled prefix on subpath installs.
  const params = new URLSearchParams({ defaults: JSON.stringify(toFormDefaults(rule)), returnTo });
  locationService.push(`${path}?${params.toString()}`);
}
