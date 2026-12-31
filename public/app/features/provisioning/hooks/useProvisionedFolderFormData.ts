import { useMemo } from 'react';

import { type Folder } from 'app/api/clients/folder/v1beta1';
import { type RepositoryView } from 'app/api/clients/provisioning/v0alpha1';
import { AnnoKeySourcePath } from 'app/features/apiserver/types';
import { getCanPushToConfiguredBranch, getDefaultRef } from 'app/features/provisioning/components/defaults';
import { ensureFolderPathTrailingSlash } from 'app/features/provisioning/components/utils/path';
import { type RepositoryViewData } from 'app/features/provisioning/hooks/useGetResourceRepositoryView';

import { type BaseProvisionedFormData } from '../types/form';

interface UseProvisionedFolderFormDataProps {
  /** Resolved by the caller, so each form states its own lookup policy at the call site */
  view: RepositoryViewData;
  title?: string;
  branchPrefix?: string;
  /** The pull-request branch the form was opened from; the default target when set. */
  loadedFromRef?: string;
}

export interface ProvisionedFolderFormDataResult {
  repository?: RepositoryView;
  folder?: Folder;
  canPushToConfiguredBranch: boolean;
  initialValues?: BaseProvisionedFormData;
  isReadOnlyRepo: boolean;
  isLoading: boolean;
  /** True when loading has settled and no repository could be resolved. See useGetResourceRepositoryView. */
  isMissingRepo: boolean;
}

/**
 * Hook for managing provisioned folder form data (create/rename/delete).
 */
export function useProvisionedFolderFormData({
  view,
  title,
  branchPrefix = 'folder',
  loadedFromRef,
}: UseProvisionedFolderFormDataProps): ProvisionedFolderFormDataResult {
  const { repository, folder, isLoading, isReadOnlyRepo, isMissingRepo } = view;

  const canPushToConfiguredBranch = getCanPushToConfiguredBranch(repository);

  const initialValues = useMemo(() => {
    // Only create initial values when we have the data
    if (!repository || isLoading) {
      return undefined;
    }
    return {
      title: title || '',
      comment: '',
      ref: getDefaultRef(repository, branchPrefix, loadedFromRef),
      repo: repository.name || '',
      path: ensureFolderPathTrailingSlash(folder?.metadata?.annotations?.[AnnoKeySourcePath] || ''),
    };
  }, [repository, isLoading, title, folder?.metadata?.annotations, branchPrefix, loadedFromRef]);

  return {
    repository,
    folder,
    canPushToConfiguredBranch,
    initialValues,
    isReadOnlyRepo,
    isLoading: Boolean(isLoading),
    isMissingRepo,
  };
}
