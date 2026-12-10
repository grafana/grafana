import { PageLayoutType } from '@grafana/data';
import { t, Trans } from '@grafana/i18n';
import { Alert } from '@grafana/ui';

import { Page } from '../Page/Page';

/**
 * Shown when the signed-in user may not open a page, in place of sending them to the home page.
 * Uses the same words as an app page the user may not see, so every refusal reads the same.
 */
export function PageAccessDenied() {
  return (
    <Page
      navId="home"
      layout={PageLayoutType.Canvas}
      pageNav={{ text: t('page-access-denied.title', 'Access denied') }}
    >
      <Alert severity="warning" title={t('page-access-denied.alert-title', 'Access denied')}>
        <Trans i18nKey="page-access-denied.permission">You do not have permission to see this page.</Trans>
      </Alert>
    </Page>
  );
}
