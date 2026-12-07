import { useLocalStorage } from 'react-use';

import { Trans, t } from '@grafana/i18n';
import { config } from '@grafana/runtime';
import { Alert, LinkButton } from '@grafana/ui';

import { trackQualityBannerClick, trackQualityBannerDismiss } from '../Analytics';
import { useAlertRulesExtensionTabs } from '../navigation/extensions';
import { createRelativeUrl } from '../utils/url';

const ALERT_QUALITY_PATH = '/alerting/list/quality';

export function AlertQualityBanner() {
  const extensionTabs = useAlertRulesExtensionTabs();
  const [dismissed, setDismissed] = useLocalStorage(
    `grafana.alerting.alert_quality_banner.dismissed-org-${config.bootData.user.orgId}`,
    false
  );
  const qualityTabAvailable = extensionTabs.some((tab) => tab.url === ALERT_QUALITY_PATH);

  if (!qualityTabAvailable || dismissed) {
    return null;
  }

  return (
    <Alert
      severity="info"
      title={t('alerting.alert-quality-banner.title', 'Alert rule quality is now available in preview')}
      onRemove={() => {
        setDismissed(true);
        trackQualityBannerDismiss();
      }}
      action={
        <LinkButton
          href={createRelativeUrl(ALERT_QUALITY_PATH)}
          variant="secondary"
          size="sm"
          onClick={trackQualityBannerClick}
        >
          <Trans i18nKey="alerting.alert-quality-banner.open-button">Explore alert quality</Trans>
        </LinkButton>
      }
    >
      <Trans i18nKey="alerting.alert-quality-banner.description">
        Find rules with missing labels and annotations. Enforce label and annotation requirements by team or globally to
        keep future rules compliant.
      </Trans>
    </Alert>
  );
}
