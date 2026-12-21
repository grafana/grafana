import { useEffect, useRef } from 'react';

import { Trans, t } from '@grafana/i18n';
import { Alert, Stack, Text, TextLink } from '@grafana/ui';

import { grafanaRulesNav } from '../../utils/navigation';
import { RULE_QUALITY_SETTINGS_PATH, type RuleQualityRejection } from '../../utils/ruleQualityRejection';

interface Props {
  rejection: RuleQualityRejection;
}

export function RuleQualityRejectionAlert({ rejection }: Props) {
  const ref = useRef<HTMLDivElement>(null);

  useEffect(() => {
    // The save button is far below this alert, so bring it into view.
    ref.current?.scrollIntoView?.({ block: 'center' });
  }, [rejection]);

  return (
    <div ref={ref}>
      <Alert
        severity="error"
        title={t('alerting.rule-quality-rejection.title', 'The rule does not meet the alert rule quality policy')}
      >
        <Stack direction="column" gap={2}>
          <ul>
            {rejection.details.map((detail, index) => {
              const title = detail.title || detail.ruleUID;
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
                  <ul>
                    {detail.missingFields.map(({ field, policies }) => {
                      const names = policies.map((policy) => policy.name).join(', ');
                      return (
                        <li key={field}>
                          <code>{field}</code>{' '}
                          <Trans i18nKey="alerting.rule-quality-rejection.required-by">
                            required by {{ policies: names }}
                          </Trans>
                        </li>
                      );
                    })}
                  </ul>
                </li>
              );
            })}
          </ul>
          <TextLink href={RULE_QUALITY_SETTINGS_PATH} external={false}>
            {t('alerting.rule-quality-rejection.settings-link', 'View rule quality policy settings')}
          </TextLink>
        </Stack>
      </Alert>
    </div>
  );
}
