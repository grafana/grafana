import { useState } from 'react';

import { AppEvents } from '@grafana/data';
import { Trans, t } from '@grafana/i18n';
import { locationService, reportInteraction } from '@grafana/runtime';
import { Button, Drawer, Dropdown, Menu, MenuItem, Text } from '@grafana/ui';
import { type RepositoryView } from 'app/api/clients/provisioning/v0alpha1';
import { appEvents } from 'app/core/app_events';
import { FolderOwnerModal } from 'app/core/components/OwnerReferences/FolderOwnerModal';
import { contextSrv } from 'app/core/services/context_srv';
import { type RepoType } from 'app/features/provisioning/Wizard/types';
import { BulkMoveProvisionedResource } from 'app/features/provisioning/components/BulkActions/BulkMoveProvisionedResource';
import { DeleteProvisionedFolderForm } from 'app/features/provisioning/components/Folders/DeleteProvisionedFolderForm';
import {
  isItemManagedByRepository,
  isPluginManagedFolderReadOnly,
} from 'app/features/provisioning/utils/managedResource';
import { AccessControlAction } from 'app/types/accessControl';
import { ShowModalReactEvent } from 'app/types/events';
import { type FolderDTO } from 'app/types/folders';

import { useMoveFolder } from '../../../api/clients/folder/v1beta1/hooks';
import { extractErrorMessage } from '../../../api/utils';
import { useDeleteFolderMutation } from '../api/browseDashboardsAPI';
import { useIsFolderTerminating } from '../hooks/useIsFolderTerminating';
import { getFolderPermissions } from '../permissions';

import { DeleteModal } from './BrowseActions/DeleteModal';
import { MoveModal } from './BrowseActions/MoveModal';
import { FolderPermissions } from './FolderPermissions';

interface Props {
  folder: FolderDTO;
  /* If the folder is managed by a provisioned repo and is read-only */
  isReadOnlyRepo?: boolean;
  repoType?: RepoType;
  /* The repository managing the folder, if any */
  repository?: RepositoryView;
}

export function FolderActionsButton({ folder, repoType, isReadOnlyRepo, repository }: Props) {
  const [isOpen, setIsOpen] = useState(false);
  const [showPermissionsDrawer, setShowPermissionsDrawer] = useState(false);
  const [showManageOwnersModal, setShowManageOwnersModal] = useState(false);
  const [showDeleteProvisionedFolderDrawer, setShowDeleteProvisionedFolderDrawer] = useState(false);
  const [showMoveProvisionedFolderDrawer, setShowMoveProvisionedFolderDrawer] = useState(false);
  const [moveFolder] = useMoveFolder();
  const [deleteFolder] = useDeleteFolderMutation();

  const {
    canEditFolders,
    canDeleteFolders: canDeleteFoldersPermissions,
    canViewPermissions,
    canSetPermissions,
  } = getFolderPermissions(folder);

  const isProvisionedFolder = isItemManagedByRepository(folder);
  // Only a `folder` target repository has a root folder, and it shares the repository's name
  const isProvisionedRootFolder = repository?.target === 'folder' && folder.uid === repository.name;
  // The provisioned root folder, folders in a read-only repo and read-only plugin folders can be neither moved nor deleted
  const isLocked =
    isProvisionedRootFolder || isReadOnlyRepo || isPluginManagedFolderReadOnly({ ...folder, kind: 'folder' });
  const isTerminating = useIsFolderTerminating(folder);
  const canMoveFolder = canEditFolders && !isLocked && !isTerminating;
  const canDeleteFolders = canDeleteFoldersPermissions && !isLocked && !isTerminating;

  const onMove = async (destinationUID: string) => {
    await moveFolder({ folderUID: folder.uid, destinationUID: destinationUID });
    reportInteraction('grafana_manage_dashboards_item_moved', {
      item_counts: {
        folder: 1,
        dashboard: 0,
      },
      source: 'folder_actions',
    });
  };

  const onDelete = async () => {
    const result = await deleteFolder(folder);

    if (result.error) {
      const fallbackMessage = t(
        'browse-dashboards.folder-actions-button.delete-folder-error',
        'Error deleting folder. Please try again later.'
      );

      appEvents.publish({
        type: AppEvents.alertError.name,
        payload: [extractErrorMessage(result.error, fallbackMessage)],
      });
      return;
    }

    // Both outcomes still redirect: the folder is already terminating, so staying on it helps nobody
    const outcome = result.data;
    if (outcome?.kind === 'inProgress') {
      const { total, remaining } = outcome.cascade ?? {};
      appEvents.publish({
        type: AppEvents.alertInfo.name,
        payload: [
          t('browse-dashboards.folder-actions-button.delete-in-progress', 'Folder deletion in progress'),
          total !== undefined
            ? t(
                'browse-dashboards.folder-actions-button.delete-in-progress-counts',
                '{{remaining}} of {{total}} items directly inside it remain. The rest is deleted in the background.',
                { remaining: remaining ?? total, total }
              )
            : t(
                'browse-dashboards.folder-actions-button.delete-in-progress-message',
                'The folder and its contents are being deleted in the background.'
              ),
        ],
      });
    } else if (outcome?.kind === 'failed') {
      appEvents.publish({
        type: AppEvents.alertError.name,
        payload: [
          t('browse-dashboards.folder-actions-button.delete-cascade-failed', 'Folder deletion hit errors'),
          outcome.errors.join('\n'),
        ],
      });
    }

    if (outcome?.kind === 'deleted') {
      reportInteraction('grafana_manage_dashboards_item_deleted', {
        item_counts: {
          folder: 1,
          dashboard: 0,
        },
        source: 'folder_actions',
      });
    }
    const { parents } = folder;
    const parentUrl = parents && parents.length ? parents[parents.length - 1].url : '/dashboards';
    locationService.push(parentUrl);
  };

  const showMoveModal = () => {
    appEvents.publish(
      new ShowModalReactEvent({
        component: MoveModal,
        props: {
          selectedItems: {
            folder: { [folder.uid]: true },
            dashboard: {},
            panel: {},
            $all: false,
          },
          onConfirm: onMove,
        },
      })
    );
  };

  const showDeleteModal = () => {
    appEvents.publish(
      new ShowModalReactEvent({
        component: DeleteModal,
        props: {
          selectedItems: {
            folder: { [folder.uid]: true },
            dashboard: {},
            panel: {},
            $all: false,
          },
          onConfirm: onDelete,
        },
      })
    );
  };

  const showDeleteProvisionedModal = () => {
    setShowDeleteProvisionedFolderDrawer(true);
  };

  const handleShowMoveProvisionedFolderDrawer = () => {
    setShowMoveProvisionedFolderDrawer(true);
  };

  const managePermissionsLabel = t('browse-dashboards.folder-actions-button.manage-permissions', 'Manage permissions');
  const manageOwnersLabel = t('manage-owner-references.manage-folder-owner', 'Manage folder owner');
  const moveLabel = t('browse-dashboards.folder-actions-button.move', 'Move this folder');
  const deleteLabel = t('browse-dashboards.folder-actions-button.delete', 'Delete this folder');

  // If user can set permissions for the folder and read teams, they can manage folder owners
  const showManageOwners =
    canSetPermissions && contextSrv.hasPermission(AccessControlAction.ActionTeamsRead) && !isProvisionedFolder;

  const menu = (
    <Menu>
      {canViewPermissions && <MenuItem onClick={() => setShowPermissionsDrawer(true)} label={managePermissionsLabel} />}
      {showManageOwners && (
        <MenuItem
          onClick={() => {
            reportInteraction('grafana_folder_actions_manage_owners_clicked');
            setShowManageOwnersModal(true);
          }}
          label={manageOwnersLabel}
        />
      )}
      {canMoveFolder && (
        <MenuItem
          onClick={isProvisionedFolder ? handleShowMoveProvisionedFolderDrawer : showMoveModal}
          label={moveLabel}
        />
      )}
      {canDeleteFolders && (
        <MenuItem
          destructive
          onClick={isProvisionedFolder ? showDeleteProvisionedModal : showDeleteModal}
          label={deleteLabel}
        />
      )}
    </Menu>
  );

  if (!canViewPermissions && !showManageOwners && !canMoveFolder && !canDeleteFolders) {
    return null;
  }

  return (
    <>
      <Dropdown overlay={menu} onVisibleChange={setIsOpen}>
        <Button variant="secondary" icon={isOpen ? 'angle-up' : 'angle-down'} iconPlacement="right">
          <Trans i18nKey="browse-dashboards.folder-actions-button.folder-actions">Folder actions</Trans>
        </Button>
      </Dropdown>
      {showPermissionsDrawer && (
        <Drawer
          title={t('browse-dashboards.action.manage-permissions-button', 'Manage permissions')}
          subtitle={folder.title}
          onClose={() => setShowPermissionsDrawer(false)}
          size="md"
        >
          <FolderPermissions folder={folder} />
        </Drawer>
      )}
      {showManageOwnersModal && (
        <FolderOwnerModal
          onDismiss={() => setShowManageOwnersModal(false)}
          onSave={() => setShowManageOwnersModal(false)}
          onCancel={() => setShowManageOwnersModal(false)}
          isOpen={showManageOwnersModal}
          resourceId={folder.uid}
        />
      )}
      {showDeleteProvisionedFolderDrawer && (
        <Drawer
          title={
            <Text variant="h3" element="h2">
              {t('browse-dashboards.action.delete-provisioned-folder', 'Delete provisioned folder')}
            </Text>
          }
          subtitle={folder.title}
          onClose={() => setShowDeleteProvisionedFolderDrawer(false)}
        >
          <DeleteProvisionedFolderForm
            parentFolder={folder}
            onDismiss={() => setShowDeleteProvisionedFolderDrawer(false)}
          />
        </Drawer>
      )}
      {showMoveProvisionedFolderDrawer && (
        <Drawer
          title={
            <Text variant="h3" element="h2">
              {t('browse-dashboards.action.move-provisioned-folder', 'Move provisioned folder')}
            </Text>
          }
          subtitle={folder.title}
          onClose={() => setShowMoveProvisionedFolderDrawer(false)}
        >
          <BulkMoveProvisionedResource
            folderUid={folder.uid}
            selectedItems={{ dashboard: {}, folder: { [folder.uid]: true } }}
            onDismiss={() => setShowMoveProvisionedFolderDrawer(false)}
          />
        </Drawer>
      )}
    </>
  );
}
