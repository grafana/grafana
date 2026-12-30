/**
 * Shared converters between the k8s app-platform API types and RuleFormValues.
 * Both directions live here so they can't drift apart:
 *   form → k8s: toApiNoDataState, toApiExecErrState, toApiNotificationSettings
 *   k8s → form: fromApiDecision, fromApiNotificationSettings
 */

import { contactPointRouting, policyRouting, toRuleNotificationSettings } from '@grafana/alerting/unstable';
import {
  type AlertRuleExecErrState,
  type AlertRuleNoDataState,
  type AlertRuleNotificationSettings,
  type AlertRuleSpec,
} from '@grafana/api-clients/rtkq/rules.alerting/v0alpha1';
import { GrafanaAlertStateDecision } from 'app/types/unified-alerting-dto';

import { type ContactPoint, type RuleFormValues } from '../../../types/rule-form';

// ── form → k8s ───────────────────────────────────────────────────────────────

export function toApiNoDataState(decision: GrafanaAlertStateDecision): AlertRuleNoDataState {
  if (decision === GrafanaAlertStateDecision.Error) {
    return 'NoData';
  }

  return decision === GrafanaAlertStateDecision.OK ? 'Ok' : decision;
}

// NoData is not a valid ExecErrState in the API schema, so it falls back to Error.
// In practice this case is unreachable because the UI picker excludes NoData from execErrState.
export function toApiExecErrState(decision: GrafanaAlertStateDecision): AlertRuleExecErrState {
  if (decision === GrafanaAlertStateDecision.NoData) {
    return 'Error';
  }

  return decision === GrafanaAlertStateDecision.OK ? 'Ok' : decision;
}

export function toApiNotificationSettings(values: RuleFormValues): AlertRuleSpec['notificationSettings'] {
  if (values.selectedPolicy && !values.manualRouting) {
    return toRuleNotificationSettings(policyRouting(values.selectedPolicy));
  }

  const settings = values.contactPoints?.grafana;
  if (!values.manualRouting || !settings?.selectedContactPoint) {
    return undefined;
  }

  const {
    selectedContactPoint,
    muteTimeIntervals,
    activeTimeIntervals,
    overrideGrouping,
    groupBy,
    overrideTimings,
    groupWaitValue,
    groupIntervalValue,
    repeatIntervalValue,
  } = settings;

  return toRuleNotificationSettings(
    contactPointRouting(selectedContactPoint, {
      muteTimeIntervals,
      activeTimeIntervals,
      groupBy: overrideGrouping ? groupBy : undefined,
      groupWait: overrideTimings ? groupWaitValue : undefined,
      groupInterval: overrideTimings ? groupIntervalValue : undefined,
      repeatInterval: overrideTimings ? repeatIntervalValue : undefined,
    })
  );
}

// ── k8s → form ───────────────────────────────────────────────────────────────

// Maps every k8s state string to the form enum. The only mismatch is 'Ok' → OK.
const DECISION_MAP: Record<AlertRuleNoDataState | AlertRuleExecErrState, GrafanaAlertStateDecision> = {
  Ok: GrafanaAlertStateDecision.OK,
  Alerting: GrafanaAlertStateDecision.Alerting,
  NoData: GrafanaAlertStateDecision.NoData,
  KeepLast: GrafanaAlertStateDecision.KeepLast,
  Error: GrafanaAlertStateDecision.Error,
};

export function fromApiDecision(state: AlertRuleNoDataState | AlertRuleExecErrState): GrafanaAlertStateDecision {
  return DECISION_MAP[state];
}

export function fromApiNotificationSettings(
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
