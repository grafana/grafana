import { useLocalStorage } from 'react-use';

import { Trans, t } from '@grafana/i18n';
import { config } from '@grafana/runtime';
import { Alert, LinkButton } from '@grafana/ui';

import { useAlertRulesExtensionTabs } from '../navigation/extensions';
import { createRelativeUrl } from '../utils/url';

const ALERT_QUALITY_PATH = '/alerting/list/quality';

export function AlertOptimizerBanner() {
  const extensionTabs = useAlertRulesExtensionTabs();
  const [dismissed, setDismissed] = useLocalStorage(
    `grafana.alerting.alert_optimizer_banner.dismissed-org-${config.bootData.user.orgId}`,
    false
  );
  const qualityTabAvailable = extensionTabs.some((tab) => tab.url === ALERT_QUALITY_PATH);

  if (!qualityTabAvailable || dismissed) {
    return null;
  }

  return (
    <Alert
      severity="info"
      title={t('alerting.alert-optimizer-banner.title', 'Alert Optimizer is now available to try in preview')}
      onRemove={() => setDismissed(true)}
      action={
        <LinkButton href={createRelativeUrl(ALERT_QUALITY_PATH)} variant="secondary" size="sm">
          <Trans i18nKey="alerting.alert-optimizer-banner.open-button">Try Alert Optimizer</Trans>
        </LinkButton>
      }
    >
      <Trans i18nKey="alerting.alert-optimizer-banner.description">
        Reduce alert noise: fix noisy rules and add missing labels and annotations for more actionable notifications.
        Enforce label and annotation requirements by team or globally to keep future rules compliant.
      </Trans>
    </Alert>
  );
}
