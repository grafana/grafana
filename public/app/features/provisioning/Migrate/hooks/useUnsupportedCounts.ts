import { useEffect, useState } from 'react';

import { t } from '@grafana/i18n';
import { isFetchError } from '@grafana/runtime';
import { folderAPIv1beta1 } from 'app/api/clients/folder/v1beta1';
import { getParsedCounts } from 'app/api/clients/folder/v1beta1/counts';
import { useDispatch } from 'app/types/store';

import { type UnsupportedCounts, unsupportedFromCounts } from '../unsupported';

// How many /counts requests to have in flight at once. Each folder is its own request, so a
// large instance would otherwise open hundreds of connections on load.
const COUNTS_CONCURRENCY = 5;

/** A folder whose /counts request failed, and why. */
interface FailedFolder {
  uid: string;
  message: string;
}

interface Settled {
  /** The request this result answers; see `requestKey` below. */
  key: string;
  counts: ReadonlyMap<string, UnsupportedCounts>;
  failedFolders: FailedFolder[];
}

interface Result {
  /** Each folder's own unsupported resources. Folders with none, and folders that failed, are left out. */
  counts: ReadonlyMap<string, UnsupportedCounts>;
  isLoading: boolean;
  /** Folders whose /counts request failed, so their unsupported resources are not known. */
  failedFolders: FailedFolder[];
}

const NO_COUNTS: ReadonlyMap<string, UnsupportedCounts> = new Map();
const NO_FAILURES: FailedFolder[] = [];

/** What went wrong with one request, as a line a person can read: "Access denied (403)". */
function describeError(err: unknown): string {
  if (isFetchError(err)) {
    const message = typeof err.data?.message === 'string' ? err.data.message : '';
    if (message) {
      return `${message} (${err.status})`;
    }
    return t('provisioning.migrate.counts-error-status', 'Request failed ({{status}})', { status: err.status });
  }
  if (err instanceof Error && err.message) {
    return err.message;
  }
  return t('provisioning.migrate.counts-error-unknown', 'Request failed');
}

/**
 * Reads the unsupported resources in each folder from the folder /counts API, which counts only
 * what sits directly in a folder, not its subfolders. The caller rolls them up the folder tree.
 *
 * Does nothing while `enabled` is false: not every environment serves /counts yet, and the
 * backend says so through the provisioning settings.
 *
 * A failed request does not discard the others. The folders that failed are returned in
 * `failedFolders`, with the reason, so the page can say which ones it could not check.
 */
export function useUnsupportedCounts(
  folderUids: string[],
  enabled: boolean,
  migratableResources: ReadonlySet<string>
): Result {
  const dispatch = useDispatch();
  const [settled, setSettled] = useState<Settled | undefined>();

  // Identity-stable dependencies: the arrays are rebuilt each render.
  const uidsKey = folderUids.join(',');
  const migratableKey = Array.from(migratableResources).sort().join(',');
  const requestKey = `${migratableKey}|${uidsKey}`;
  const active = enabled && folderUids.length > 0;

  useEffect(() => {
    if (!active) {
      return;
    }

    let cancelled = false;
    (async () => {
      const counts = new Map<string, UnsupportedCounts>();
      // One slot per folder. Requests finish in any order, so a failure goes in its folder's slot
      // to keep the failures in the order the folders were given.
      const failureSlots: Array<FailedFolder | undefined> = new Array(folderUids.length);
      let next = 0;

      const worker = async () => {
        while (!cancelled) {
          const index = next++;
          if (index >= folderUids.length) {
            return;
          }
          const name = folderUids[index];
          try {
            const result = await dispatch(
              folderAPIv1beta1.endpoints.getFolderCounts.initiate({ name }, { forceRefetch: true, subscribe: false })
            ).unwrap();
            const unsupported = unsupportedFromCounts(getParsedCounts(result.counts ?? []), migratableResources);
            if (unsupported.total > 0) {
              counts.set(name, unsupported);
            }
          } catch (err) {
            failureSlots[index] = { uid: name, message: describeError(err) };
          }
        }
      };
      await Promise.all(Array.from({ length: Math.min(COUNTS_CONCURRENCY, folderUids.length) }, worker));

      if (!cancelled) {
        const failedFolders = failureSlots.filter((failure): failure is FailedFolder => failure !== undefined);
        setSettled({ key: requestKey, counts, failedFolders });
      }
    })();

    return () => {
      cancelled = true;
    };
    // requestKey captures the meaningful contents of the inputs; dispatch is stable.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [requestKey, active, dispatch]);

  if (!active) {
    return { counts: NO_COUNTS, isLoading: false, failedFolders: NO_FAILURES };
  }
  // Loading is derived, not stored: on the render where the folders arrive, no effect has run yet,
  // and a stored flag would still say "not loading" before any folder has been checked.
  if (settled?.key !== requestKey) {
    return { counts: NO_COUNTS, isLoading: true, failedFolders: NO_FAILURES };
  }
  return { counts: settled.counts, isLoading: false, failedFolders: settled.failedFolders };
}
