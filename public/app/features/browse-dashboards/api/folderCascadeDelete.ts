import { type ThunkDispatch, type UnknownAction } from '@reduxjs/toolkit';

import { type FolderCascadeDeleteStatus } from '@grafana/api-clients/rtkq/folder/v1beta1';
import { AppEvents } from '@grafana/data';
import { t } from '@grafana/i18n';
import { isFetchError } from '@grafana/runtime';
import { folderAPIv1beta1 } from 'app/api/clients/folder/v1beta1';
import { appEvents } from 'app/core/app_events';

type Dispatch = ThunkDispatch<unknown, unknown, UnknownAction>;

const STATE_FAILED = 'Failed';
const POLL_INTERVAL_MS = 1000;
const POLL_TIMEOUT_MS = 60_000;
export const BULK_POLL_TIMEOUT_MS = 5 * 60_000;

export type FolderDeleteOutcome =
  /** Deleted: either the backend cascaded synchronously (200), or an async cascade had already finished (202, then 404) */
  | { kind: 'deleted' }
  | { kind: 'inProgress'; cascade?: FolderCascadeDeleteStatus }
  /** The controller keeps retrying a failed cascade, so the folder can still go away */
  | { kind: 'failed'; errors: string[] };

type FolderProbe =
  | { kind: 'gone' }
  | { kind: 'failed'; errors: string[] }
  | { kind: 'terminating'; cascade?: FolderCascadeDeleteStatus };

const sleep = (ms: number) => new Promise((resolve) => setTimeout(resolve, ms));

async function probeFolder(dispatch: Dispatch, uid: string): Promise<FolderProbe | undefined> {
  const { data, error } = await dispatch(
    folderAPIv1beta1.endpoints.getFolder.initiate({ name: uid }, { forceRefetch: true, subscribe: false })
  );
  if (isFetchError(error) && error.status === 404) {
    return { kind: 'gone' };
  }
  const cascade = data?.status?.cascadeDelete;
  if (cascade?.state === STATE_FAILED) {
    return { kind: 'failed', errors: cascade.errors ?? [] };
  }
  // Any other read error says nothing about the cascade, so it is not reported as one
  return data ? { kind: 'terminating', cascade } : undefined;
}

// The legacy API answers with a "Folder deleted" message that backendSrv shows as a toast; this API sends none
function notifyDeleted() {
  appEvents.publish({
    type: AppEvents.alertSuccess.name,
    payload: [t('browse-dashboards.folder-delete.success', 'Folder deleted')],
  });
}

/** Sends the delete. `accepted` is true for a 202, where the cascade is still running. */
async function sendDelete(dispatch: Dispatch, uid: string): Promise<{ error: unknown } | { accepted: boolean }> {
  // Untracked: nothing reads this mutation's state, and a tracked entry stays in the store until it is reset
  const { data, error } = await dispatch(
    folderAPIv1beta1.endpoints.deleteFolder.initiate({ name: uid, gracePeriodSeconds: 0 }, { track: false })
  );
  if (error) {
    return { error };
  }
  if (data?.code !== 200 && data?.code !== 202) {
    return {
      error: new Error(
        t(
          'browse-dashboards.folder-delete.unexpected-response',
          'Unexpected response deleting folder. Please try again later.'
        )
      ),
    };
  }
  return { accepted: data.code === 202 };
}

/** Deletes one folder and, if the cascade runs async, looks at it once after a short wait. */
export async function deleteFolderViaK8s(
  dispatch: Dispatch,
  uid: string
): Promise<{ data: FolderDeleteOutcome } | { error: unknown }> {
  const sent = await sendDelete(dispatch, uid);
  if ('error' in sent) {
    return sent;
  }
  if (!sent.accepted) {
    notifyDeleted();
    return { data: { kind: 'deleted' } };
  }

  await sleep(POLL_INTERVAL_MS);
  const probe = await probeFolder(dispatch, uid);
  if (probe?.kind === 'gone') {
    notifyDeleted();
    return { data: { kind: 'deleted' } };
  }
  if (probe?.kind === 'failed') {
    return { data: probe };
  }
  // Nothing observes the cascade from here, so the refreshes the caller already ran go stale once it finishes.
  // Observing it is left to future work.
  return { data: { kind: 'inProgress', cascade: probe?.cascade } };
}

/**
 * Deletes one folder for the bulk flow: polls until it is gone, its cascade failed or the deadline passes.
 * `bulkDeadline` is shared by all folders of one bulk delete; once it has passed, the delete is still sent but not waited for.
 * Running out of time is reported as in progress, not as an error.
 */
export async function deleteFolderViaK8sAndWait(
  dispatch: Dispatch,
  uid: string,
  bulkDeadline = Infinity
): Promise<{ error?: unknown; outcome?: FolderDeleteOutcome }> {
  const sent = await sendDelete(dispatch, uid);
  if ('error' in sent) {
    return sent;
  }
  if (!sent.accepted) {
    notifyDeleted();
    return { outcome: { kind: 'deleted' } };
  }

  const deadline = Math.min(Date.now() + POLL_TIMEOUT_MS, bulkDeadline);
  let last: FolderProbe | undefined;
  while (Date.now() < deadline) {
    await sleep(POLL_INTERVAL_MS);
    last = await probeFolder(dispatch, uid);
    if (last?.kind === 'gone') {
      notifyDeleted();
      return { outcome: { kind: 'deleted' } };
    }
    if (last?.kind === 'failed') {
      return { outcome: last };
    }
  }
  // As in the single delete, nothing observes the cascade after this; observing it is left to future work
  return { outcome: { kind: 'inProgress', cascade: last?.kind === 'terminating' ? last.cascade : undefined } };
}

/** One summary for the whole bulk delete, since the individual folders are not told apart */
export function notifyBulkDeleteOutcomes(failedErrors: string[][], inProgressCount: number) {
  if (failedErrors.length > 0) {
    appEvents.publish({
      type: AppEvents.alertError.name,
      payload: [
        t('browse-dashboards.folder-delete.bulk-failed', 'Some folders hit errors while being deleted'),
        failedErrors.flat().join('\n'),
      ],
    });
  }
  if (inProgressCount > 0) {
    appEvents.publish({
      type: AppEvents.alertInfo.name,
      payload: [
        t('browse-dashboards.folder-delete.bulk-in-progress', 'Folder deletion in progress'),
        t(
          'browse-dashboards.folder-delete.bulk-in-progress-message',
          'Folders still being deleted in the background: {{inProgress}}.',
          { inProgress: inProgressCount }
        ),
      ],
    });
  }
}
