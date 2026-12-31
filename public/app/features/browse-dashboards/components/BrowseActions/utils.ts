import { t } from '@grafana/i18n';
import { type DescendantCount } from 'app/types/folders';

import { type DashboardTreeSelection } from '../../types';
import { getSelectedUIDs } from '../../utils/dashboards';

// The affected-items totals include rows the user explicitly selected.
export function getFolderContents(
  affectedItems: DescendantCount,
  selectedItems: Pick<DashboardTreeSelection, 'folder' | 'dashboard'>
): DescendantCount {
  return {
    ...affectedItems,
    folders: affectedItems.folders - getSelectedUIDs(selectedItems, 'folder').length,
    dashboards: affectedItems.dashboards - getSelectedUIDs(selectedItems, 'dashboard').length,
  };
}

export function getFolderIsEmpty(counts: DescendantCount): boolean {
  const remaining =
    counts.folders +
    counts.dashboards +
    counts.librarypanels +
    counts.alertrules +
    counts.recordingrules +
    counts.variables;

  return remaining <= 0;
}

export function formatDirectContents(counts: DescendantCount): string {
  const labels = [
    counts.dashboards > 0 &&
      t('browse-dashboards.delete-counts.dashboards', '', {
        count: counts.dashboards,
        defaultValue_one: '{{count}} dashboard',
        defaultValue_other: '{{count}} dashboards',
      }),
    counts.alertrules > 0 &&
      t('browse-dashboards.delete-counts.alert-rules', '', {
        count: counts.alertrules,
        defaultValue_one: '{{count}} alert rule',
        defaultValue_other: '{{count}} alert rules',
      }),
    counts.recordingrules > 0 &&
      t('browse-dashboards.delete-counts.recording-rules', '', {
        count: counts.recordingrules,
        defaultValue_one: '{{count}} recording rule',
        defaultValue_other: '{{count}} recording rules',
      }),
    counts.librarypanels > 0 &&
      t('browse-dashboards.delete-counts.library-panels', '', {
        count: counts.librarypanels,
        defaultValue_one: '{{count}} library panel',
        defaultValue_other: '{{count}} library panels',
      }),
    counts.variables > 0 &&
      t('browse-dashboards.delete-counts.variables', '', {
        count: counts.variables,
        defaultValue_one: '{{count}} variable',
        defaultValue_other: '{{count}} variables',
      }),
    counts.folders > 0 &&
      t('browse-dashboards.delete-counts.subfolders', '', {
        count: counts.folders,
        defaultValue_one: '{{count}} subfolder',
        defaultValue_other: '{{count}} subfolders',
      }),
  ].filter((label) => label !== false);

  return counts.folders > 0
    ? t(
        'browse-dashboards.delete-counts.caption-with-subfolders',
        'Direct contents: {{resources, list}}. Resources inside subfolders will also be deleted.',
        { resources: labels }
      )
    : t('browse-dashboards.delete-counts.caption', 'Direct contents: {{resources, list}}.', { resources: labels });
}
