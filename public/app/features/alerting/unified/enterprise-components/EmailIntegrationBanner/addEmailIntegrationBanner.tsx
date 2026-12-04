import { type ComponentType } from 'react';

let InternalEmailIntegrationBanner: ComponentType | null = null;

// Rendered by the contact point form when an email integration is selected. Renders nothing in OSS.
export function EmailIntegrationBannerComponent() {
  return InternalEmailIntegrationBanner ? <InternalEmailIntegrationBanner /> : null;
}

export function addEmailIntegrationBanner(component: ComponentType | null) {
  InternalEmailIntegrationBanner = component;
}
