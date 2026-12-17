import { reportInteraction } from '@grafana/runtime';
import { type OwnerReference } from 'app/api/clients/folder/v1beta1';
import { useCreateFolder } from 'app/api/clients/folder/v1beta1/hooks';
import { useAppNotification } from 'app/core/copy/appNotification';
import { type FolderDTO } from 'app/types/folders';

/**
 * Creates a folder and tells the user how it went. Resolves with the new folder, or
 * undefined if the create failed. Where to go next is up to the caller.
 */
export function useCreateFolderWithFeedback(parentFolder?: FolderDTO) {
  const [createFolder] = useCreateFolder();
  const notifyApp = useAppNotification();

  return async (title: string, teamOwnerRefs?: OwnerReference[]) => {
    const result = await createFolder({
      title,
      parentUid: parentFolder?.uid,
      teamOwnerReferences: teamOwnerRefs,
    });

    // Reported before the error check, so failed attempts are counted too
    const depth = parentFolder ? (parentFolder.parents?.length || 0) + 1 : 0;
    reportInteraction('grafana_manage_dashboards_folder_created', {
      is_subfolder: Boolean(parentFolder?.uid),
      folder_depth: depth,
    });

    if (!result.error) {
      notifyApp.success('Folder created');
    } else {
      notifyApp.error('Failed to create folder');
    }

    return result.data;
  };
}
