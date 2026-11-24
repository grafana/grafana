import { type ComponentType } from 'react';

import { t } from '@grafana/i18n';
import { withErrorBoundary } from '@grafana/ui';

import { logError } from '../../../../Analytics';

import { getRulePageEnrichmentSection } from './ruleViewerExtensionRegistry';

export interface RuleViewerExtensionProps {
  ruleUid: string;
}

export const RulePageEnrichmentSectionExtension: ComponentType<RuleViewerExtensionProps> = (props) => {
  const InternalRulePageEnrichmentSection = getRulePageEnrichmentSection();
  if (!InternalRulePageEnrichmentSection) {
    return null;
  }

  const WrappedComponent = withErrorBoundary(InternalRulePageEnrichmentSection, {
    title: t(
      'alerting.enrichment.error-boundary.rule-viewer-section-extension',
      'Rule Viewer Enrichment Section failed to load'
    ),
    style: 'alertbox',
    errorLogger: logError,
  });

  return <WrappedComponent {...props} />;
};
