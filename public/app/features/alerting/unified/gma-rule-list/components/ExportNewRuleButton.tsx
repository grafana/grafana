import { Trans, t } from '@grafana/i18n';
import { LinkButton } from '@grafana/ui';

import { createRelativeUrl } from '../../utils/url';

interface ExportNewRuleButtonProps {
  kind: 'AlertRule' | 'RecordingRule';
}

export function ExportNewRuleButton({ kind }: ExportNewRuleButtonProps) {
  const kindParam = kind === 'RecordingRule' ? 'recording' : 'alert';
  return (
    <LinkButton
      href={createRelativeUrl('/alerting/export-new-rule', { kind: kindParam })}
      icon="download-alt"
      variant="secondary"
      tooltip={t('alerting.gma-export-new-rule.tooltip', 'Export a new rule definition as a Kubernetes manifest')}
    >
      <Trans i18nKey="alerting.gma-export-new-rule.label">Export rule definition</Trans>
    </LinkButton>
  );
}
