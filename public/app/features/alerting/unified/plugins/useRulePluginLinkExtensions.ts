import { isString } from 'lodash';
import { useMemo } from 'react';

import { type AlertRule, type RecordingRule } from '@grafana/api-clients/rtkq/rules.alerting/v0alpha1';
import { type PluginExtensionLink, PluginExtensionPoints } from '@grafana/data';
import { usePluginLinks } from '@grafana/runtime';
import { AnnoKeyFolder } from 'app/features/apiserver/types';
import { type Rule, type RuleGroupIdentifierV2 } from 'app/types/unified-alerting';
import { PromRuleType } from 'app/types/unified-alerting-dto';

import { isAlertRule } from '../gma-rule-list/shared/ruleKind';
import { getRulePluginOrigin } from '../utils/rules';

interface BaseRuleExtensionContext {
  name: string;
  namespace: string;
  group: string;
  expression: string;
  labels: Record<string, string>;
}

interface AlertingRuleExtensionContext extends BaseRuleExtensionContext {
  annotations: Record<string, string>;
}

interface RecordingRuleExtensionContext extends BaseRuleExtensionContext {}

// Stable empty array so consumers don't re-render when the rule has no extensions.
const EMPTY_LINKS: PluginExtensionLink[] = [];

export function useRulePluginLinkExtension(rule: Rule | undefined, groupIdentifier: RuleGroupIdentifierV2) {
  const ruleExtensionPoint = useRuleExtensionPoint(rule, groupIdentifier);
  const { links } = usePluginLinks(ruleExtensionPoint);

  if (!rule) {
    return EMPTY_LINKS;
  }

  const ruleOrigin = getRulePluginOrigin(rule);
  const ruleType = rule.type;
  if (!ruleOrigin || !ruleType) {
    return EMPTY_LINKS;
  }

  const { pluginId } = ruleOrigin;

  return links.filter((link) => link.pluginId === pluginId);
}

interface AlertingRuleExtensionPoint {
  extensionPointId: PluginExtensionPoints.AlertingAlertingRuleAction;
  context: AlertingRuleExtensionContext;
}

interface RecordingRuleExtensionPoint {
  extensionPointId: PluginExtensionPoints.AlertingRecordingRuleAction;
  context: RecordingRuleExtensionContext;
}

interface EmptyExtensionPoint {
  extensionPointId: '';
}

type RuleExtensionPoint = AlertingRuleExtensionPoint | RecordingRuleExtensionPoint | EmptyExtensionPoint;

function useRuleExtensionPoint(rule: Rule | undefined, groupIdentifier: RuleGroupIdentifierV2): RuleExtensionPoint {
  return useMemo<RuleExtensionPoint>(() => {
    if (!rule) {
      return { extensionPointId: '' };
    }

    const ruleType = rule.type;
    const { namespace, groupName } = groupIdentifier;
    const namespaceIdentifier = 'uid' in namespace ? namespace.uid : namespace.name;

    switch (ruleType) {
      case PromRuleType.Alerting:
        return {
          extensionPointId: PluginExtensionPoints.AlertingAlertingRuleAction,
          context: {
            name: rule.name,
            namespace: namespaceIdentifier,
            group: groupName,
            expression: rule.query,
            labels: rule.labels ?? {},
            annotations: rule.annotations ?? {},
          },
        };
      case PromRuleType.Recording:
        return {
          extensionPointId: PluginExtensionPoints.AlertingRecordingRuleAction,
          context: {
            name: rule.name,
            namespace: namespaceIdentifier,
            group: groupName,
            expression: rule.query,
            labels: rule.labels ?? {},
          },
        };
      default:
        return { extensionPointId: '' };
    }
  }, [groupIdentifier, rule]);
}

export function useK8sRulePluginLinkExtension(rule: AlertRule | RecordingRule) {
  const ruleExtensionPoint = useMemo(() => getK8sRuleExtensionPoint(rule), [rule]);
  const { links } = usePluginLinks(ruleExtensionPoint);

  const pluginId = getRulePluginOrigin(rule.spec)?.pluginId;
  return pluginId ? links.filter((link) => link.pluginId === pluginId) : EMPTY_LINKS;
}

export function getK8sRuleExtensionPoint(
  rule: AlertRule | RecordingRule
): AlertingRuleExtensionPoint | RecordingRuleExtensionPoint {
  if (isAlertRule(rule)) {
    return {
      extensionPointId: PluginExtensionPoints.AlertingAlertingRuleAction,
      context: alertRuleToExtensionContext(rule),
    };
  }
  return {
    extensionPointId: PluginExtensionPoints.AlertingRecordingRuleAction,
    context: recordingRuleToExtensionContext(rule),
  };
}

function alertRuleToExtensionContext(rule: AlertRule): AlertingRuleExtensionContext {
  return { ...k8sRuleToBaseExtensionContext(rule), annotations: rule.spec.annotations ?? {} };
}

function recordingRuleToExtensionContext(rule: RecordingRule): RecordingRuleExtensionContext {
  return k8sRuleToBaseExtensionContext(rule);
}

function k8sRuleToBaseExtensionContext(rule: AlertRule | RecordingRule): BaseRuleExtensionContext {
  return {
    name: rule.spec.title,
    namespace: rule.metadata.annotations?.[AnnoKeyFolder] ?? '',
    // Rules from the Kubernetes rules API have no evaluation group; plugins expect a string.
    group: '',
    // Same as the Prometheus API's rule query: every datasource query's `expr`, joined.
    expression: Object.values(rule.spec.expressions)
      .map((expression) => expression.model.expr)
      .filter(isString)
      .join(' | '),
    labels: rule.spec.labels ?? {},
  };
}
