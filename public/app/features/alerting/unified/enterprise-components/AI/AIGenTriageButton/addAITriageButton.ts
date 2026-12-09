import { type ComponentType } from 'react';

import { type TimeRange } from '@grafana/data';
import { t } from '@grafana/i18n';

import { type LogRecord } from '../../../components/rules/state-history/common';
import { createExtensionSlot } from '../../../utils/extensionSlot';

export interface GenAITriageButtonProps {
  logRecords: LogRecord[];
  timeRange: TimeRange;
}

const slot = createExtensionSlot<GenAITriageButtonProps>({
  getTitle: () => t('alerting.ai.error-boundary.triage-button', 'AI Triage Button failed to load'),
  // time range bounds and number of records, not the array/object identities
  getResetDeps: ({ logRecords, timeRange }) => [timeRange.from.valueOf(), timeRange.to.valueOf(), logRecords.length],
});

export const AITriageButtonComponent: ComponentType<GenAITriageButtonProps> = slot.Slot;

export function addAITriageButton(component: ComponentType<GenAITriageButtonProps> | null) {
  slot.register(component);
}
