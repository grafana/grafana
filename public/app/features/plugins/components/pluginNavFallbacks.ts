import type { ComponentType } from 'react';

import { ASSISTANT_APP_ID } from 'app/core/appPluginIds';

import { AssistantNavOnboarding } from './AssistantNavOnboarding';

export const pluginNavFallbacks: Record<string, ComponentType> = {
  [ASSISTANT_APP_ID]: AssistantNavOnboarding,
};
