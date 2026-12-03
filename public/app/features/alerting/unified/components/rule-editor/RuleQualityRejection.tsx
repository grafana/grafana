import { Trans, t } from '@grafana/i18n';
import { Alert, Stack, Text, TextLink } from '@grafana/ui';

import { grafanaRulesNav } from '../../utils/navigation';
import { RULE_QUALITY_SETTINGS_PATH, type RuleQualityRejection } from '../../utils/ruleQualityRejection';

interface Props {
  rejection: RuleQualityRejection;
}

export function RuleQualityRejectionAlert({ rejection }: Props) {
  return (
    <Alert severity="error" title={rejection.message || t('alerting.rule-quality-rejection.title', 'Rule rejected')}>
      <Stack direction="column" gap={2}>
        <ul>
          {rejection.details.map((detail, index) => {
            const title = detail.title || detail.ruleUID;
            const policy = detail.policy.team ? `${detail.policy.name} (${detail.policy.team})` : detail.policy.name;
            return (
              <li key={`${detail.ruleUID || detail.title}-${index}`}>
                {detail.ruleUID ? (
                  <TextLink href={grafanaRulesNav.viewLink(detail.ruleUID)} inline>
                    {title}
                  </TextLink>
                ) : (
                  <Text weight="bold">{title}</Text>
                )}
                {detail.group && (
                  <Text color="secondary">
                    {' '}
                    <Trans i18nKey="alerting.rule-quality-rejection.group">in group {{ group: detail.group }}</Trans>
                  </Text>
                )}
                {detail.folderUID && (
                  <>
                    {' '}
                    <TextLink href={`/dashboards/f/${encodeURIComponent(detail.folderUID)}`} inline>
                      {t('alerting.rule-quality-rejection.folder-link', 'Open folder')}
                    </TextLink>
                  </>
                )}
                {detail.folderUID && (
                  <>
                    {' '}
                    <TextLink href={`/dashboards/f/${encodeURIComponent(detail.folderUID)}`} inline>
                      {t('alerting.rule-quality-rejection.folder-link', 'Open folder')}
                    </TextLink>
                  </>
                )}
                <div>
                  <Trans i18nKey="alerting.rule-quality-rejection.policy">Policy: {{ policy }}. Missing:</Trans>{' '}
                  {detail.missingFields.map((field) => (
                    <code key={field}>{field} </code>
                  ))}
                </div>
              </li>
            );
          })}
        </ul>
        <TextLink href={RULE_QUALITY_SETTINGS_PATH} external={false}>
          {t('alerting.rule-quality-rejection.settings-link', 'View rule quality policy settings')}
        </TextLink>
      </Stack>
    </Alert>
  );
}
