import {
  type RulerCloudRuleDTO,
  type RulerCloudRulesConfigDTO,
  type RulerRulesConfigDTO,
} from 'app/types/unified-alerting-dto';

import { rulerRuleType } from '../../utils/rules';

/**
 * Filter rules by namespace and group, excluding rules managed by external systems
 */
export function filterRulerRulesConfig(
  rulerRulesConfig: RulerRulesConfigDTO,
  namespace?: string,
  groupName?: string
): { filteredConfig: RulerCloudRulesConfigDTO; someRulesAreSkipped: boolean } {
  const filteredConfig: RulerCloudRulesConfigDTO = {};
  let someRulesAreSkipped = false;

  Object.entries(rulerRulesConfig).forEach(([ns, groups]) => {
    if (namespace && ns !== namespace) {
      return;
    }

    const filteredGroups = groups
      .filter((group) => {
        if (groupName && group.name !== groupName) {
          return false;
        }
        return true;
      })
      .map((group) => {
        const isLegacySyntheticsGroup = ns === 'synthetic_monitoring' && group.name === 'default';
        // Only data source rules can be imported, so Grafana-managed rules are skipped too.
        const filteredRules = group.rules.filter((rule): rule is RulerCloudRuleDTO => {
          // Convert marks legacy Synthetics alerts by their source group, not their editable labels.
          const isLegacySyntheticsAlert =
            isLegacySyntheticsGroup &&
            rulerRuleType.dataSource.alertingRule(rule) &&
            !rulerRuleType.dataSource.recordingRule(rule);
          const shouldSkip =
            !rulerRuleType.dataSource.rule(rule) || (!isLegacySyntheticsAlert && isRuleManagedByExternalSystem(rule));
          if (shouldSkip) {
            someRulesAreSkipped = true;
            return false;
          }
          return true;
        });

        return {
          ...group,
          rules: filteredRules,
        };
      })
      .filter((group) => group.rules.length > 0);

    if (filteredGroups.length > 0) {
      filteredConfig[ns] = filteredGroups;
    }
  });

  return { filteredConfig, someRulesAreSkipped };
}

/**
 * Check if a rule is managed by an external system (plugins, integrations, synthetics)
 */
function isRuleManagedByExternalSystem(rule: { labels?: Record<string, string> }): boolean {
  // Check if the rule has the '__grafana_origin' label (plugin-provided)
  if (rule.labels?.__grafana_origin) {
    return true;
  }

  // Check if the rule is from integrations
  if (rule.labels?.namespace?.startsWith('integrations-')) {
    return true;
  }

  // Check if the rule is from synthetics
  if (rule.labels?.namespace === 'synthetic_monitoring') {
    return true;
  }

  return false;
}
