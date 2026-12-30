import { t } from '@grafana/i18n';
import { type Folder } from 'app/api/clients/folder/v1beta1';
import { type RepositoryView } from 'app/api/clients/provisioning/v0alpha1';
import { AnnoKeySourcePath } from 'app/features/apiserver/types';
import { type DashboardTreeSelection } from 'app/features/browse-dashboards/types';
import { collectSelectedItems } from 'app/features/browse-dashboards/utils/dashboards';
import { isRootFolderUID } from 'app/features/search/constants';

import { getDefaultRef } from '../defaults';
import { joinPath } from '../utils/path';

export type BulkActionFormData = {
  comment: string;
  ref: string;
  targetFolderUID?: string;
};

export interface BulkActionProvisionResourceProps {
  folderUid?: string;
  selectedItems: Omit<DashboardTreeSelection, 'panel' | '$all'>;
  /**
   * The repository that manages every selected item. It names the repository on the root page,
   * where no folder in view does.
   */
  repositoryName?: string;
  // Fires once the job exists; the selection it was built from is spent from then on.
  onJobCreated?: () => void;
  onDismiss?: () => void;
}

/**
 * How a bulk action looks its repository up: through the folder in view or, on the root page
 * where there is none, by the name that the selected items share.
 */
export function getRepositoryLookup(folderUid: string | undefined, repositoryName: string | undefined) {
  return isRootFolderUID(folderUid) ? { name: repositoryName } : { folderName: folderUid };
}

/**
 * Localized count summary (e.g. "3 resources") used as the `{{title}}` commit-template variable for
 * multi-resource bulk operations, which have no single resource title.
 */
export function getSelectedResourceCountSummary(
  selectedItems: BulkActionProvisionResourceProps['selectedItems']
): string {
  const count = collectSelectedItems(selectedItems).length;
  return t('browse-dashboards.bulk-actions.commit-title-resource-count', '', {
    count,
    defaultValue_one: '{{count}} resource',
    defaultValue_other: '{{count}} resources',
  });
}

export function getBulkActionInitialValues(
  repository: RepositoryView | undefined,
  branchPrefix: string
): BulkActionFormData {
  return {
    comment: '',
    ref: getDefaultRef(repository, branchPrefix),
  };
}

/**
 * @example
 * // Whole instance provisioned (root)
 * getTargetFolderPathInRepo({ targetFolderUID: '' }) // returns "/"
 *
 * // Repository root folder
 * getTargetFolderPathInRepo(...) // returns "/"
 *
 * // Nested folder
 * getTargetFolderPathInRepo(...) // returns "path/to/folder/"
 */

type GetTargetFolderPathInRepoParams = {
  targetFolderUID?: string;
  targetFolder?: Folder;
  repoName?: string;
  hidePrependSlash?: boolean;
};

export function getTargetFolderPathInRepo({
  targetFolderUID,
  targetFolder,
  repoName,
  hidePrependSlash = false,
}: GetTargetFolderPathInRepoParams): string | undefined {
  const ROOT_PATH = '/';
  const EMPTY_ROOT_PATH = ''; // this is used to prevent duplicate "/" in url

  // Case 1: Whole instance is provisioned and no folder uid passed in (empty UID indicates root)
  if (targetFolderUID === '') {
    return hidePrependSlash ? EMPTY_ROOT_PATH : ROOT_PATH;
  }

  // Case 2: Target folder is the repository root folder
  if (isRepositoryRootFolder(targetFolder, repoName)) {
    return hidePrependSlash ? EMPTY_ROOT_PATH : ROOT_PATH;
  }

  // Case 3: Regular folder with source path annotation
  return getNestedFolderPath(targetFolder);
}

/**
 * Checks if the target folder is the repository root folder
 */
function isRepositoryRootFolder(targetFolder?: Folder, repoName?: string) {
  return Boolean(targetFolder?.metadata?.name === repoName && repoName);
}

/**
 * Gets the path for a nested folder from its annotations
 */
export function getNestedFolderPath(targetFolder?: Folder): string | undefined {
  if (!targetFolder) {
    return undefined;
  }
  const folderAnnotations = targetFolder?.metadata?.annotations || {};
  const sourcePath = folderAnnotations[AnnoKeySourcePath] || '';

  return sourcePath ? joinPath(sourcePath, '') : '/';
}

export function getResourceTargetPath(currentPath: string, targetFolderPath: string): string {
  // Handle folder paths that end with '/'
  const cleanCurrentPath = currentPath.replace(/\/$/, ''); // Remove trailing slash
  const filename = cleanCurrentPath.split('/').pop();

  if (!filename) {
    throw new Error(`Invalid path: ${currentPath}`);
  }

  const isFolder = currentPath.endsWith('/');
  const basePath = joinPath(targetFolderPath, filename);
  return isFolder ? `${basePath}/` : basePath;
}

function normalizeRepoPath(path: string): string {
  return path.replace(/^\/+/, '').replace(/\/+$/, '');
}

export function isResourceAlreadyInTarget(currentPath: string, targetFolderPath: string): boolean {
  return normalizeRepoPath(currentPath) === normalizeRepoPath(getResourceTargetPath(currentPath, targetFolderPath));
}

/**
 * True when every selected item already sits directly under the target folder, so the move would be a no-op.
 * Items missing from the browse tree (undefined parent) never match; the backend skips them if already in place.
 */
export function isSelectionAlreadyInFolder(parentUIDs: Array<string | undefined>, targetFolderUID: string): boolean {
  return parentUIDs.length > 0 && parentUIDs.every((parentUID) => parentUID === targetFolderUID);
}
