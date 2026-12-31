import { type ReactNode } from 'react';

import { reportInteraction } from '@grafana/runtime';
import { Stack, Text } from '@grafana/ui';
import { useUpdateFolder } from 'app/api/clients/folder/v1beta1/hooks';
import { FolderRepo } from 'app/core/components/NestedFolderPicker/FolderRepo';
import { EditableTitle } from 'app/core/components/Page/EditableTitle';
import {
  isItemManagedByRepository,
  isPluginManagedFolderReadOnly,
} from 'app/features/provisioning/utils/managedResource';
import { type FolderDTO } from 'app/types/folders';

import { useIsFolderTerminating } from '../hooks/useIsFolderTerminating';
import { canEditItemType, getFolderPermissions } from '../permissions';

interface Props {
  /** The title `Page` passes to `renderTitle`. */
  title: string;
  folder?: FolderDTO;
  /** The folder's path in its repository, for the badge's source link. */
  sourcePath?: string;
  /** Controls after the title, such as the provisioned-folder rename button. */
  children?: ReactNode;
}

/** The title of a folder's pages, with its managed badge on every tab. */
export function FolderPageTitle({ title, folder, sourcePath, children }: Props) {
  const [saveFolder] = useUpdateFolder();
  const permissions = getFolderPermissions(folder);
  const folderItem = folder && { ...folder, kind: 'folder' };
  const isTerminating = useIsFolderTerminating(folder);
  // Repository-managed folders are renamed through their repository, and plugin-managed folders only when their plugin allows edits.
  const canRename =
    Boolean(folder) &&
    permissions.canEditFolders &&
    !isTerminating &&
    !isItemManagedByRepository(folder) &&
    !isPluginManagedFolderReadOnly(folderItem);

  const onEditTitle = async (newValue: string) => {
    if (!folder) {
      reportInteraction('grafana_browse_dashboards_page_edit_folder_name', { status: 'failed_no_folderDTO' });
      return;
    }
    const result = await saveFolder({ ...folder, title: newValue });
    if ('error' in result) {
      reportInteraction('grafana_browse_dashboards_page_edit_folder_name', { status: 'failed_with_error' });
      throw result.error;
    }
    reportInteraction('grafana_browse_dashboards_page_edit_folder_name', { status: 'success' });
  };

  return (
    <Stack alignItems="center" gap={2}>
      {canRename ? <EditableTitle value={title} onEdit={onEditTitle} /> : <Text element="h1">{title}</Text>}
      {children}
      <FolderRepo
        folder={folderItem}
        enableRepositoryLink
        sourcePath={sourcePath}
        canEdit={canEditItemType('folder', permissions)}
      />
    </Stack>
  );
}
