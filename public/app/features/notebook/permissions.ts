import { getFolderAPIBaseURL, type FolderAccessInfo } from '@grafana/api-clients/rtkq/folder/v1beta1';
import { getBackendSrv, logError } from '@grafana/runtime';
import { contextSrv } from 'app/core/services/context_srv';
import { GENERAL_FOLDER_UID } from 'app/features/search/constants';
import { AccessControlAction } from 'app/types/accessControl';

/**
 * One action per verb, matching what the apiserver enforces: read/create/write/delete
 * (pkg/registry/apis/folders/sub_access.go). The fixed reader and writer roles bundle them, so these
 * only come apart for a custom role — where checking the wrong one both hides affordances a user is
 * entitled to and offers ones the backend will deny.
 *
 * All org-level rather than per-notebook: the list response carries no per-resource access info, so
 * there is nothing to check a single notebook against.
 */

/**
 * Not interchangeable with `DashboardScene.canEditDashboard()`, which also requires `!isEmbedded`.
 * Notebook scenes are always embedded, so that helper is false for every notebook.
 */
export function canEditNotebooks(): boolean {
  return contextSrv.hasPermission(AccessControlAction.NotebooksWrite);
}

export function canReadNotebooks(): boolean {
  return contextSrv.hasPermission(AccessControlAction.NotebooksRead);
}

// The new-notebook flow always saves to General. Once it supports choosing a folder,
// remove this cache and its boot-time request, and check create access for the selected folder.
export const notebookCreatePermission = { inGeneral: false };

export async function loadNotebookCreatePermission(): Promise<void> {
  notebookCreatePermission.inGeneral = false;
  try {
    const baseURL = await getFolderAPIBaseURL();
    const access = await getBackendSrv().get<FolderAccessInfo>(
      `${baseURL}/folders/${GENERAL_FOLDER_UID}/access`,
      undefined,
      undefined,
      { showErrorAlert: false }
    );
    notebookCreatePermission.inGeneral = access.accessControl?.[AccessControlAction.NotebooksCreate] === true;
  } catch (error) {
    logError(new Error('Failed to check notebook creation permission in General', { cause: error }));
  }
}

export function canCreateNotebooks(): boolean {
  return notebookCreatePermission.inGeneral && contextSrv.hasPermission(AccessControlAction.NotebooksCreate);
}

/** Separate from write: editing a notebook does not imply being allowed to remove it. */
export function canDeleteNotebooks(): boolean {
  return contextSrv.hasPermission(AccessControlAction.NotebooksDelete);
}

/**
 * Either is enough to open the picker, which offers two routes: adding to a notebook that already
 * exists needs write, creating one needs create. The modal hides whichever tab the user cannot use.
 */
export function canAddPanelToNotebook(): boolean {
  return canEditNotebooks() || canCreateNotebooks();
}
