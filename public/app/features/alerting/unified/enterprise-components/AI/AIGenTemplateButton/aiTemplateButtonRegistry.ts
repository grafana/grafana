import type { ComponentType } from 'react';

import type { GenAITemplateButtonProps } from './addAITemplateButton';

// Lives apart from addAITemplateButton so that registering the button does not load the wrapper and its imports.
let InternalAITemplateButtonComponent: ComponentType<GenAITemplateButtonProps> | null = null;

export function addAITemplateButton(component: ComponentType<GenAITemplateButtonProps> | null) {
  InternalAITemplateButtonComponent = component;
}

export function getAITemplateButton() {
  return InternalAITemplateButtonComponent;
}
