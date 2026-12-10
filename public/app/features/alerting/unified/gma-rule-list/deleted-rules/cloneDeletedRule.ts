import { type AlertRule } from '@grafana/api-clients/rtkq/rules.alerting/v0alpha1';
import { locationService } from '@grafana/runtime';

import {
  alertRuleToFormDefaults,
  recordingRuleToFormDefaults,
} from '../../components/rule-editor/alert-rule-form/appPlatformToFormValues';
import { type RuleFormValues } from '../../types/rule-form';
import { type RuleKind } from '../shared/ruleKind';

import { type DeletedRule } from './deletedRulesPage';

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
  // isManualRestore triggers form validation on load and shows a review notice,
  // prompting the user to check for broken datasource refs or contact points.
  const params = new URLSearchParams({
    defaults: JSON.stringify(toFormDefaults(rule)),
    returnTo,
    isManualRestore: 'true',
  });
  locationService.push(`${path}?${params.toString()}`);
}
