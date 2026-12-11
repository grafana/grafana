import { t } from '@grafana/i18n';
import { useDeleteNotebookMutation } from 'app/api/clients/dashboard/v2beta1';
import { useAppNotification } from 'app/core/copy/appNotification';
import { CORE_KINDS } from 'app/core/kinds/coreKinds';
import { starsSrv } from 'app/features/stars/service';

import { NotebookAnalytics } from '../analytics/main';
import { type NotebookDeleteSource } from '../analytics/types';

/**
 * Deletes a notebook and reports the outcome, for the two places that offer it: the list's row menu
 * and the notebook page's own toolbar.
 *
 * The list refreshes itself — the generated mutation invalidates the coarse `Notebook` tag, and the
 * hand-written search query tags itself into the same namespace precisely so writes reach it. The
 * starred lists are searched apart from it, so they are told, and a starred notebook leaves them.
 *
 * Resolves to whether the delete succeeded rather than throwing, so a caller can close its modal
 * either way and only navigate on success.
 *
 * The caller gives the surface once, at the hook: it belongs to the caller, not to each delete.
 */
export function useDeleteNotebook(source: NotebookDeleteSource) {
  const [deleteNotebook, { isLoading }] = useDeleteNotebookMutation();
  const notifyApp = useAppNotification();

  const remove = async (uid: string, title: string): Promise<boolean> => {
    try {
      await deleteNotebook({ name: uid }).unwrap();
      starsSrv.resourceDeleted({ group: CORE_KINDS.notebook.group, kind: CORE_KINDS.notebook.kind, name: uid });
      NotebookAnalytics.deleted(uid, source);
      notifyApp.success(t('notebooks.delete.success', 'Notebook deleted'), title);
      return true;
    } catch (error) {
      // Without this a failed delete looks like a modal that closed and did nothing.
      notifyApp.error(t('notebooks.delete.error', 'Failed to delete notebook'), title);
      return false;
    }
  };

  return { remove, isDeleting: isLoading };
}
