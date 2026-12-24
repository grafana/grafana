import { css } from '@emotion/css';

import { FeatureState, type NavModelItem } from '@grafana/data';
import { t } from '@grafana/i18n';
import { FeatureBadge, useStyles2 } from '@grafana/ui';

import { useAlertRule } from '../../components/rule-viewer/RuleContext';
import { isGranted } from '../../hooks/abilities/abilityUtils';
import { useEnrichmentAbility } from '../../hooks/abilities/otherAbilities';
import { EnrichmentAction } from '../../hooks/abilities/types';
import { rulerRuleType } from '../../utils/rules';

type SetActiveTab = (tab: string) => void;

type RuleViewTabBuilderArgs = {
  activeTab: string;
  setActiveTab: SetActiveTab;
};

type RuleViewTabBuilder = (args: RuleViewTabBuilderArgs) => NavModelItem | null;
type RuleViewTabBuilderConfig = {
  filterOnlyGrafanaAlertRules: boolean;
  ruleViewTabBuilder: RuleViewTabBuilder;
};

const ruleViewTabBuilders: RuleViewTabBuilderConfig[] = [];

function registerRuleViewTab(builder: RuleViewTabBuilder) {
  ruleViewTabBuilders.push({
    filterOnlyGrafanaAlertRules: true,
    ruleViewTabBuilder: builder,
  });
}

export function getRuleViewExtensionTabs(args: RuleViewTabBuilderArgs, isGrafanaAlertRule: boolean): NavModelItem[] {
  // Builders may call hooks, so every builder runs on every render; the rule type filter is applied
  // to their results. Skipping builders would change the hook count when the viewed rule type changes.
  return ruleViewTabBuilders
    .map((config) => ({ config, item: config.ruleViewTabBuilder(args) }))
    .filter(({ config }) => !config.filterOnlyGrafanaAlertRules || isGrafanaAlertRule)
    .map(({ item }) => item)
    .filter((item): item is NavModelItem => item !== null);
}

export function useRuleViewExtensionTabs(args: RuleViewTabBuilderArgs): NavModelItem[] {
  const { rule } = useAlertRule();
  const isGrafanaAlertRule = rulerRuleType.grafana.alertingRule(rule.rulerRule);

  return getRuleViewExtensionTabs(args, isGrafanaAlertRule);
}

export function addEnrichmentSection() {
  registerRuleViewTab(({ activeTab, setActiveTab }) => {
    const enrichmentReadAbility = useEnrichmentAbility(EnrichmentAction.Read);

    // Return null if user doesn't have permission (will be filtered out)
    if (!isGranted(enrichmentReadAbility)) {
      return null;
    }

    const tabId = 'enrichment';
    return {
      text: t('alerting.use-page-nav.page-nav.text.enrichment', 'Alert enrichment'),
      active: activeTab === tabId,
      onClick: () => setActiveTab(tabId),
      tabSuffix: () => <EnrichmentTabSuffix />,
    };
  });
}

// ONLY FOR TESTS: resets the registered tabs between tests
export function __clearRuleViewTabsForTests() {
  ruleViewTabBuilders.splice(0, ruleViewTabBuilders.length);
}

function getStyles() {
  return {
    tabSuffix: css({
      marginLeft: 8,
    }),
  };
}

function EnrichmentTabSuffix() {
  const styles = useStyles2(getStyles);
  return (
    <span className={styles.tabSuffix}>
      <FeatureBadge featureState={FeatureState.new} />
    </span>
  );
}
