import { type ComponentType } from 'react';

import { t } from '@grafana/i18n';

import { createExtensionSlot } from '../../../utils/extensionSlot';

export interface GenAITemplateButtonProps {
  onTemplateGenerated: (template: string) => void;
  disabled?: boolean;
}

const slot = createExtensionSlot<GenAITemplateButtonProps>({
  getTitle: () => t('alerting.ai.error-boundary.template-button', 'AI Template Button failed to load'),
  // onTemplateGenerated is a callback, so it is deliberately not a reset dependency
  getResetDeps: ({ disabled }) => [disabled],
});

// this is the component that is used by the consumer in the grafana repo
export const AITemplateButtonComponent: ComponentType<GenAITemplateButtonProps> = slot.Slot;

export function addAITemplateButton(component: ComponentType<GenAITemplateButtonProps> | null) {
  slot.register(component);
}
