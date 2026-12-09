import { LabelKeyLifecycle, LifecycleDraft, type ObjectMeta } from 'app/features/apiserver/types';

import { DashboardInteractions, type DraftCreatedFrom } from '../utils/interactions';

import { getDraftDashboardExtension } from './enterprise-components/DraftDashboardExtension';

/**
 * Reports a dashboard create that succeeded. Call it with the labels of the created resource, so the event
 * reflects what was stored rather than what was sent.
 */
export function trackDashboardCreate({
  dashboardUid,
  labels,
  createdFrom = 'unknown',
  published,
}: {
  dashboardUid: string;
  labels: ObjectMeta['labels'];
  createdFrom?: DraftCreatedFrom;
  published?: boolean;
}) {
  if (labels?.[LabelKeyLifecycle] === LifecycleDraft) {
    DashboardInteractions.draftCreated({ dashboardUid, createdFrom });
    return;
  }

  // isEnabled() is cached and can be stale, so this misses creates made right after draft mode was turned on
  if (getDraftDashboardExtension()?.isEnabled()) {
    DashboardInteractions.createdWithoutDraftLabel({
      dashboardUid,
      createdFrom,
      reason: published ? 'published' : 'label_missing',
    });
  }
}
