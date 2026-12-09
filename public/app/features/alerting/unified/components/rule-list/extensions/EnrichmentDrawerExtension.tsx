import { type ComponentType, memo } from 'react';

import { t } from '@grafana/i18n';

import { createExtensionSlot } from '../../../utils/extensionSlot';

export interface EnrichmentDrawerExtensionProps {
  ruleUid: string;
  onClose: () => void;
}

// for now only one component is supported
const slot = createExtensionSlot<EnrichmentDrawerExtensionProps>({
  getTitle: () =>
    t('alerting.enrichment.error-boundary.enrichment-drawer-extension', 'Enrichment Drawer Extension failed to load'),
  getResetDeps: ({ ruleUid }) => [ruleUid],
});

export const EnrichmentDrawerExtension = memo(slot.Slot, (prevProps, nextProps) => {
  // Only re-render if ruleUid changes
  return prevProps.ruleUid === nextProps.ruleUid;
});

export function addEnrichmentDrawerExtension(component: ComponentType<EnrichmentDrawerExtensionProps>) {
  slot.register(component);
}
