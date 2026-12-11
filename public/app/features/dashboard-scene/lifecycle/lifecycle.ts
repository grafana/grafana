import { t } from '@grafana/i18n';

import { type PendingChangePreview, proposesNewDashboard } from './pendingChangePreview';

/**
 * Label shown next to the dashboard title in the breadcrumbs while it shows pending changes: Unsaved
 * for a new dashboard, which doesn't exist until it is saved, and Unsaved changes otherwise.
 */
export function getLifecycleBreadcrumbLabel(preview: PendingChangePreview | undefined): string | undefined {
  if (!preview?.previewing) {
    return undefined;
  }
  return proposesNewDashboard(preview.pending)
    ? t('dashboard-scene.lifecycle.breadcrumb-unsaved', 'Unsaved')
    : t('dashboard-scene.lifecycle.breadcrumb-pending-changes', 'Unsaved changes');
}
