import { type ComponentType, memo } from 'react';

import { t } from '@grafana/i18n';
import { withErrorBoundary } from '@grafana/ui';

import { logError } from '../../../Analytics';

import { getEnrichmentDrawerExtension } from './enrichmentDrawerExtensionRegistry';

export interface EnrichmentDrawerExtensionProps {
  ruleUid: string;
  onClose: () => void;
}

// This component is used to render the enrichment drawer extension.
const EnrichmentDrawerExtensionComponent: ComponentType<EnrichmentDrawerExtensionProps> = (props) => {
  const InternalEnrichmentDrawerExtension = getEnrichmentDrawerExtension();
  if (!InternalEnrichmentDrawerExtension) {
    return null;
  }

  // Wrap the component with error boundary
  const WrappedComponent = withErrorBoundary(InternalEnrichmentDrawerExtension, {
    title: t(
      'alerting.enrichment.error-boundary.enrichment-drawer-extension',
      'Enrichment Drawer Extension failed to load'
    ),
    style: 'alertbox',
    errorLogger: logError,
  });

  return <WrappedComponent {...props} />;
};

export const EnrichmentDrawerExtension = memo(EnrichmentDrawerExtensionComponent, (prevProps, nextProps) => {
  // Only re-render if ruleUid changes
  return prevProps.ruleUid === nextProps.ruleUid;
});
