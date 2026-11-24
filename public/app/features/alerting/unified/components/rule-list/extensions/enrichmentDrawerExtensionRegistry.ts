import type { ComponentType } from 'react';

import type { EnrichmentDrawerExtensionProps } from './EnrichmentDrawerExtension';

// Lives apart from EnrichmentDrawerExtension so that registering the component does not load the extension and its imports.
// Internal variable to store the extension component, for now only one component is supported
let InternalEnrichmentDrawerExtension: ComponentType<EnrichmentDrawerExtensionProps> | null = null;

export function addEnrichmentDrawerExtension(component: ComponentType<EnrichmentDrawerExtensionProps>) {
  InternalEnrichmentDrawerExtension = component;
}

export function getEnrichmentDrawerExtension() {
  return InternalEnrichmentDrawerExtension;
}
