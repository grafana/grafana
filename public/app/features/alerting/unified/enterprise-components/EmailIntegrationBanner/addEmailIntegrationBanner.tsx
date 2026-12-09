import { type ComponentType } from 'react';

import { t } from '@grafana/i18n';

import { createExtensionSlot } from '../../utils/extensionSlot';

const { Slot, register } = createExtensionSlot({
  getTitle: () => t('alerting.contact-points.email-banner.error-boundary', 'Email integration banner failed to load'),
});

// Rendered by the contact point form when an email integration is selected. Renders nothing in OSS.
export const EmailIntegrationBannerComponent = Slot;

export function addEmailIntegrationBanner(component: ComponentType | null) {
  register(component);
}
