import { useState } from 'react';

import { t } from '@grafana/i18n';
import { getLanguage } from '@grafana/i18n/internal';
import { reportInteraction } from '@grafana/runtime';
import { ConfirmModal, Space } from '@grafana/ui';
import { type DescendantCount } from 'app/types/folders';

import { type DashboardTreeSelection } from '../../types';
import { getSelectedUIDs } from '../../utils/dashboards';
import { DeletedDashboardsInfo } from '../DeletedDashboardsInfo';

import { AffectedFolderContents } from './AffectedFolderContents';

export interface Props {
  isOpen: boolean;
  onConfirm: () => Promise<void>;
  onDismiss: () => void;
  selectedItems: DashboardTreeSelection;
}

export const DeleteModal = ({ onConfirm, onDismiss, selectedItems, ...props }: Props) => {
  const [isDeleting, setIsDeleting] = useState(false);

  const selectedFolders = getSelectedUIDs(selectedItems, 'folder');
  const selectedDashboards = getSelectedUIDs(selectedItems, 'dashboard');

  const onDelete = async () => {
    reportInteraction('grafana_manage_dashboards_delete_clicked', {
      item_counts: {
        dashboard: Object.keys(selectedItems.dashboard).length,
        folder: Object.keys(selectedItems.folder).length,
      },
      source: 'browse_dashboards',
    });
    setIsDeleting(true);
    try {
      await onConfirm();
      setIsDeleting(false);
      onDismiss();
    } catch {
      setIsDeleting(false);
    }
  };

  return (
    <ConfirmModal
      body={
        <>
          <DeletedDashboardsInfo target="folder" />
          <Space v={2} />

          <AffectedFolderContents
            selectedItems={selectedItems}
            emptyMessage={t('browse-dashboards.action.delete-modal-folder-empty', '', {
              count: selectedFolders.length,
              defaultValue_one: 'Selected folder is empty',
              defaultValue_other: 'Selected folders are empty',
            })}
            nonEmptyMessage={t('browse-dashboards.action.delete-modal-folder-not-empty', '', {
              count: selectedFolders.length,
              defaultValue_one: 'Selected folder contains resources that will be deleted',
              defaultValue_other: 'Selected folders contain resources that will be deleted',
            })}
            nonEmptyDetails={(counts) =>
              formatDirectContents(counts, selectedFolders.length, selectedDashboards.length)
            }
          />
          <Space v={2} />
        </>
      }
      confirmationText={t('browse-dashboards.action.confirmation-text', 'Delete')}
      confirmText={
        isDeleting
          ? t('browse-dashboards.action.deleting', 'Deleting...')
          : t('browse-dashboards.action.delete-button', 'Delete')
      }
      onDismiss={onDismiss}
      onConfirm={onDelete}
      title={t('browse-dashboards.action.delete-modal-title', 'Delete')}
      {...props}
      disabled={isDeleting}
    />
  );
};

function formatDirectContents(counts: DescendantCount, selectedFolders: number, selectedDashboards: number) {
  // The existing affected-items query also includes explicitly selected rows.
  const dashboards = counts.dashboards - selectedDashboards;
  const subfolders = counts.folders - selectedFolders;
  const labels = [
    dashboards > 0 &&
      t('browse-dashboards.delete-counts.dashboards', '', {
        count: dashboards,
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
    subfolders > 0 &&
      t('browse-dashboards.delete-counts.subfolders', '', {
        count: subfolders,
        defaultValue_one: '{{count}} subfolder',
        defaultValue_other: '{{count}} subfolders',
      }),
  ].filter((label) => label !== false);
  const resources = new Intl.ListFormat(getLanguage()).format(labels);

  return subfolders > 0
    ? t(
        'browse-dashboards.delete-counts.caption-with-subfolders',
        'Direct contents: {{resources}}. Resources inside subfolders will also be deleted.',
        { resources }
      )
    : t('browse-dashboards.delete-counts.caption', 'Direct contents: {{resources}}.', { resources });
}
