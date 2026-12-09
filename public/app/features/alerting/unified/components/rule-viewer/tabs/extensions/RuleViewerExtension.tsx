import { type ComponentType } from 'react';

import { t } from '@grafana/i18n';

import { createExtensionSlot } from '../../../../utils/extensionSlot';

export interface RuleViewerExtensionProps {
  ruleUid: string;
}

const slot = createExtensionSlot<RuleViewerExtensionProps>({
  getTitle: () =>
    t(
      'alerting.enrichment.error-boundary.rule-viewer-section-extension',
      'Rule Viewer Enrichment Section failed to load'
    ),
  getResetDeps: ({ ruleUid }) => [ruleUid],
});

export const RulePageEnrichmentSectionExtension: ComponentType<RuleViewerExtensionProps> = slot.Slot;

export function addRulePageEnrichmentSection(component: ComponentType<RuleViewerExtensionProps>) {
  slot.register(component);
}
