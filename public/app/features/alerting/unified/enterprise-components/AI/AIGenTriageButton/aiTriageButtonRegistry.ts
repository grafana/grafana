import type { ComponentType } from 'react';

import type { GenAITriageButtonProps } from './addAITriageButton';

// Lives apart from addAITriageButton so that registering the button does not load the wrapper and its imports.
let InternalAITriageButtonComponent: ComponentType<GenAITriageButtonProps> | null = null;

export function addAITriageButton(component: ComponentType<GenAITriageButtonProps> | null) {
  InternalAITriageButtonComponent = component;
}

export function getAITriageButton() {
  return InternalAITriageButtonComponent;
}
