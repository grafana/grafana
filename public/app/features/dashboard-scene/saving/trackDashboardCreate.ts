import { logWarning } from '@grafana/runtime';
import { LabelKeyLifecycle, LifecycleDraft, type ObjectMeta } from 'app/features/apiserver/types';

import { DashboardInteractions, type DraftCreatedFrom } from '../utils/interactions';

import { getDraftDashboardExtension } from './enterprise-components/DraftDashboardExtension';

/**
 * Reports a dashboard create that succeeded. It never throws, so reporting cannot fail a save that went through.
 *
 * `storedLabels` are the labels of the created resource, so the event reflects what was stored rather than what was
 * sent. `requestedLabels` are what the draft extension's getCreateLabels() returned for this create: it reads draft
 * mode fresh and returns the draft label exactly when draft mode is on.
 */
export function trackDashboardCreate({
  dashboardUid,
  storedLabels,
  requestedLabels,
  createdFrom = 'unknown',
  published,
}: {
  dashboardUid: string;
  storedLabels: ObjectMeta['labels'];
  requestedLabels: Record<string, string> | undefined;
  createdFrom?: DraftCreatedFrom;
  published?: boolean;
}) {
  try {
    if (storedLabels?.[LabelKeyLifecycle] === LifecycleDraft) {
      DashboardInteractions.draftCreated({ dashboardUid, createdFrom });
      return;
    }

    if (published) {
      // A create saved published skips getCreateLabels(), so the cached isEnabled() is the only draft mode state.
      // It is also the state that offered the user Save and publish.
      if (getDraftDashboardExtension()?.isEnabled()) {
        DashboardInteractions.createdWithoutDraftLabel({ dashboardUid, createdFrom, reason: 'published' });
      }
      return;
    }

    if (requestedLabels?.[LabelKeyLifecycle] === LifecycleDraft) {
      DashboardInteractions.createdWithoutDraftLabel({ dashboardUid, createdFrom, reason: 'label_missing' });
    }
  } catch (error) {
    logWarning('Failed to report dashboard create', { error: String(error) });
  }
}
