import { t } from '@grafana/i18n';
import { Alert, Spinner, Stack } from '@grafana/ui';
import { type OwnerReference } from 'app/api/clients/folder/v1beta1';
import { useGetCombinedFolderQuery } from 'app/api/clients/folder/v1beta1/hooks';
import { FormLoadingErrorAlert } from 'app/features/provisioning/components/Dashboards/FormLoadingErrorAlert';
import { RepoViewStatus } from 'app/features/provisioning/hooks/useGetResourceRepositoryView';
import { getSaveTarget, useSaveRepositoryView } from 'app/features/provisioning/hooks/useSaveRepositoryView';
import { isItemManagedByRepository } from 'app/features/provisioning/utils/managedResource';
import { getReadOnlyTooltipText } from 'app/features/provisioning/utils/tooltip';
import { GENERAL_FOLDER_UID, isRootFolderUID } from 'app/features/search/constants';
import { type FolderDTO } from 'app/types/folders';

import { useCreateFolderWithFeedback } from '../hooks/useCreateFolderWithFeedback';
import { getFolderPermissions } from '../permissions';

import { NewFolderForm } from './NewFolderForm';

export interface NewFolderFormExposedComponentProps {
  /** Folder to create in. Without one, the folder is created at the root. */
  parentFolderUid?: string;
  /** Called when the form is done with: on Cancel, and after a create attempt, whether it worked or not. */
  onDismiss: () => void;
  /** Called with the folder that was created. */
  onCreated?: (folder: { uid: string; title: string }) => void;
}

/**
 * the form of the "New folder" drawer on the Dashboards page, for a host that shows it in its own drawer.
 * the host decides what happens next: this does not navigate.
 */
export function NewFolderFormExposedComponent({
  parentFolderUid,
  onDismiss,
  onCreated,
}: NewFolderFormExposedComponentProps) {
  const isRoot = isRootFolderUID(parentFolderUid);
  // The root is not a stored folder. Its access says whether folders can be created there, as on the Dashboards page.
  const { data: folder, isLoading } = useGetCombinedFolderQuery(isRoot ? GENERAL_FOLDER_UID : parentFolderUid);

  if (isLoading) {
    return <Spinner />;
  }

  if (!folder) {
    return (
      <Alert
        severity="error"
        title={t('browse-dashboards.new-folder-form-exposed.not-found', 'Unable to load this folder.')}
      />
    );
  }

  if (!getFolderPermissions(folder).canCreateFolders) {
    return (
      <Alert
        severity="warning"
        title={t(
          'browse-dashboards.new-folder-form-exposed.no-permission',
          'You do not have permission to create folders here.'
        )}
      />
    );
  }

  return <NewFolderFormContent parent={isRoot ? undefined : folder} onDismiss={onDismiss} onCreated={onCreated} />;
}

interface ContentProps extends Pick<NewFolderFormExposedComponentProps, 'onDismiss' | 'onCreated'> {
  parent?: FolderDTO;
}

function NewFolderFormContent({ parent, onDismiss, onCreated }: ContentProps) {
  const createFolder = useCreateFolderWithFeedback(parent);
  const view = useSaveRepositoryView({
    folderUid: parent?.uid,
    isNew: true,
    isManaged: isItemManagedByRepository(parent),
  });

  // Rendering the form before the lookup settles would swap it out from under anything already typed
  if (view.status === RepoViewStatus.Loading) {
    return <Spinner />;
  }

  // Only the database form is exposed, so a location that has to go through a repository cannot be created in
  const needsRepository = getSaveTarget(view, 'database') === 'repository';

  const onConfirm = async (title: string, teamOwnerRefs?: OwnerReference[]) => {
    try {
      const created = await createFolder(title, teamOwnerRefs);
      if (created) {
        onCreated?.({ uid: created.uid, title: created.title });
      }
    } finally {
      onDismiss();
    }
  };

  return (
    <Stack direction="column" gap={2}>
      {view.status === RepoViewStatus.Error && <FormLoadingErrorAlert error={view.error} />}
      <NewFolderForm
        parentFolder={parent}
        onConfirm={onConfirm}
        onCancel={onDismiss}
        disabledReason={needsRepository ? getReadOnlyTooltipText({ isLocal: view.repoType === 'local' }) : undefined}
      />
    </Stack>
  );
}
