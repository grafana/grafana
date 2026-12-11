import type { ComponentType } from 'react';

import { AssistantNavOnboarding } from './AssistantNavOnboarding';

export const pluginNavFallbacks: Record<string, ComponentType> = {
  'grafana-assistant-app': AssistantNavOnboarding,
};

/**
 * First-party apps that another app replaced, by the ID of the app that replaced them. Once a retired app is no
 * longer installed, a link or bookmark to one of its pages opens the same page in its successor instead of App not
 * found. The successor keeps the retired app's paths.
 */
export const retiredAppSuccessors: Record<string, string> = {
  // AI Observability became Agent Observability.
  'grafana-sigil-app': 'grafana-agento11y-app',
};
