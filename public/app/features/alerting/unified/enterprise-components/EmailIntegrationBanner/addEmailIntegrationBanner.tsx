import { type ComponentType } from 'react';

import { t } from '@grafana/i18n';
import { withErrorBoundary } from '@grafana/ui';

import { logError } from '../../Analytics';

let InternalEmailIntegrationBanner: ComponentType | null = null;

// Rendered by the contact point form when an email integration is selected. Renders nothing in OSS.
export function EmailIntegrationBannerComponent() {
  return InternalEmailIntegrationBanner ? <InternalEmailIntegrationBanner /> : null;
}

export function addEmailIntegrationBanner(component: ComponentType | null) {
  InternalEmailIntegrationBanner = component
    ? withErrorBoundary(component, {
        title: t('alerting.contact-points.email-banner.error-boundary', 'Email integration banner failed to load'),
        style: 'alertbox',
        errorLogger: logError,
      })
    : null;
}
