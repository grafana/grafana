import {
  type AlertRule,
  type AlertRuleExpression,
  type RecordingRule,
} from '@grafana/api-clients/rtkq/rules.alerting/v0alpha1';
import { AnnoKeyFolder } from 'app/features/apiserver/types';
import { type AlertDataQuery, type AlertQuery } from 'app/types/unified-alerting-dto';

import { type Folder, RuleFormType, type RuleFormValues } from '../../../types/rule-form';
import { recordToArray } from '../../../utils/misc';
import { safeParsePrometheusDuration } from '../../../utils/time';

import { fromApiDecision, fromApiNotificationSettings } from './apiConverters';

/**
 * Converts k8s app-platform rule resources to RuleFormValues for pre-filling the rule editor.
 * Reverse of formValuesToAppPlatform.ts. Shared state/notification converters live in apiConverters.ts.
 */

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
    keepFiringFor: rule.spec.keepFiringFor ?? '0s',
    noDataState: fromApiDecision(rule.spec.noDataState),
    execErrState: fromApiDecision(rule.spec.execErrState),
    missingSeriesEvalsToResolve: rule.spec.missingSeriesEvalsToResolve,
    isPaused: rule.spec.paused ?? false,
    labels: recordToArray(rule.spec.labels ?? {}),
    annotations: recordToArray(rule.spec.annotations ?? {}),
    folder: folderFromAnnotations(rule.metadata?.annotations),
    ...fromApiNotificationSettings(rule.spec.notificationSettings),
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
