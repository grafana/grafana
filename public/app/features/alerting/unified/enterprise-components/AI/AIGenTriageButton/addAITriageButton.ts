import { type ComponentType, createElement } from 'react';

import { type TimeRange } from '@grafana/data';
import { t } from '@grafana/i18n';
import { withErrorBoundary } from '@grafana/ui';

import { logError } from '../../../Analytics';
import { type LogRecord } from '../../../components/rules/state-history/common';

import { getAITriageButton } from './aiTriageButtonRegistry';

export interface GenAITriageButtonProps {
  logRecords: LogRecord[];
  timeRange: TimeRange;
}

export const AITriageButtonComponent: ComponentType<GenAITriageButtonProps> = (props) => {
  const InternalAITriageButtonComponent = getAITriageButton();
  if (!InternalAITriageButtonComponent) {
    return null;
  }

  // Wrap the component with error boundary
  const WrappedComponent = withErrorBoundary(InternalAITriageButtonComponent, {
    title: t('alerting.ai.error-boundary.triage-button', 'AI Triage Button failed to load'),
    style: 'alertbox',
    errorLogger: logError,
  });

  return createElement(WrappedComponent, props);
};
