import { useCallback, useEffect, useMemo } from 'react';

import { t } from '@grafana/i18n';
import { useAppNotification } from 'app/core/copy/appNotification';

import { logError } from '../../Analytics';
import { useAutoSyncConfigQuery } from '../../api/configApi';
import {
  type SyncIdentifiersInUse,
  autoSyncInitializingMessage,
  deriveReadiness,
  deriveSyncHealth,
  deriveSyncSource,
  getSyncIdentifier,
  predictSyncIdentifier,
} from '../../utils/autoSync';
import { AUTO_SYNC_CONFIG_POLL_INTERVAL_MS } from '../../utils/constants';

/** What reading the auto-sync Config needs, without the datasource list or the writer. */
export function useAutoSyncStatus({ skip = false }: { skip?: boolean } = {}) {
  const {
    currentData: configResource,
    isLoading,
    error: configError,
  } = useAutoSyncConfigQuery({
    skip,
    // The sync worker owns seeding the singleton, and nothing here invalidates the Config — without
    // polling, a pre-seed 404 stays cached as a rejection and "try again in a moment" never comes true.
    pollingInterval: AUTO_SYNC_CONFIG_POLL_INTERVAL_MS,
    skipPollingIfUnfocused: true,
    // Polling pauses while the tab is in the background, so catch up as soon as the user comes back.
    refetchOnFocus: true,
    refetchOnMountOrArgChange: true,
  });

  const source = useMemo(() => deriveSyncSource(configResource), [configResource]);
  const syncHealth = useMemo(() => deriveSyncHealth(configResource, source.uid), [configResource, source.uid]);
  const { isReady, notReadyMessage, readErrorMessage, readErrorStatus } = deriveReadiness(configResource, configError);

  const notify = useAppNotification();

  // Nothing else reports a failed read, and the tooltip is only seen by an admin who hovers it. Keyed
  // on the message, not the error object, which the poll hands back new on every failing tick.
  useEffect(() => {
    if (!readErrorMessage) {
      return;
    }
    logError(new Error(readErrorMessage), {
      operation: 'getAutoSyncConfig',
      ...(readErrorStatus && { status: readErrorStatus }),
    });
  }, [readErrorMessage, readErrorStatus]);

  const notifyNotReady = useCallback(() => {
    if (readErrorMessage) {
      notify.error(
        t('alerting.settings.auto-sync.read-error-title', 'Could not load the auto-sync configuration'),
        readErrorMessage
      );
      return;
    }
    notify.error(
      t('alerting.settings.auto-sync.not-ready-title', 'Auto-sync is still initializing'),
      autoSyncInitializingMessage()
    );
  }, [notify, readErrorMessage]);

  const getIdentifier = useCallback((uid: string) => getSyncIdentifier(configResource, uid), [configResource]);
  const predictIdentifier = useCallback(
    (uid: string, datasourceName: string, inUse: SyncIdentifiersInUse) =>
      predictSyncIdentifier(configResource, uid, datasourceName, inUse),
    [configResource]
  );

  return {
    configResource,
    source,
    syncHealth,
    lastSyncedUid: configResource?.status?.externalAlertmanagerSync?.datasourceUid ?? '',
    isReady,
    notReadyMessage,
    notifyNotReady,
    isLoading,
    getSyncIdentifier: getIdentifier,
    predictSyncIdentifier: predictIdentifier,
  };
}
