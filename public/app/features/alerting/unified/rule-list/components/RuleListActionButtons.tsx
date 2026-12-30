import { memo } from 'react';

import { Trans } from '@grafana/i18n';
import { logInfo } from '@grafana/runtime';
import { LinkButton, Stack } from '@grafana/ui';

import { LogMessages } from '../../Analytics';
import { useExternalGlobalRuleAbility, useGlobalRuleAbility } from '../../hooks/abilities/rules/ruleAbilities';
import { ExternalRuleAction, RuleAction } from '../../hooks/abilities/types';
import { createReturnTo } from '../../hooks/useReturnTo';
import { createRelativeUrl } from '../../utils/url';

interface RuleListActionButtonsProps {
  hasAlertRulesCreated: boolean;
}

export const RuleListActionButtons = memo<RuleListActionButtonsProps>(({ hasAlertRulesCreated }) => {
  if (!hasAlertRulesCreated) {
    return null;
  }

  return (
    <Stack gap={1}>
      <CreateAlertButtons />
    </Stack>
  );
});

RuleListActionButtons.displayName = 'RuleListActionButtons';

function CreateAlertButtons() {
  const { granted: canCreateGrafanaRules } = useGlobalRuleAbility(RuleAction.Create);
  const { granted: canCreateCloudRules } = useExternalGlobalRuleAbility(ExternalRuleAction.CreateAlertRule);

  const returnTo = createReturnTo();

  if (canCreateGrafanaRules || canCreateCloudRules) {
    return (
      <Stack direction="row" gap={1}>
        <LinkButton
          href={createRelativeUrl('/alerting/new/alerting', { returnTo })}
          icon="plus"
          onClick={() => logInfo(LogMessages.alertRuleFromScratch)}
        >
          <Trans i18nKey="alerting.rule-list.new-alert-rule">New alert rule</Trans>
        </LinkButton>
      </Stack>
    );
  }
  return null;
}
