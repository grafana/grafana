import type { ComponentType } from 'react';

import type { RuleViewerExtensionProps } from './RuleViewerExtension';

// Lives apart from RuleViewerExtension so that registering the component does not load the extension and its imports.
let InternalRulePageEnrichmentSection: ComponentType<RuleViewerExtensionProps> | null = null;

export function addRulePageEnrichmentSection(component: ComponentType<RuleViewerExtensionProps>) {
  InternalRulePageEnrichmentSection = component;
}

export function getRulePageEnrichmentSection() {
  return InternalRulePageEnrichmentSection;
}
