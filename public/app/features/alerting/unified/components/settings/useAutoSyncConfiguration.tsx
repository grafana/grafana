import { useCallback, useMemo, useState } from 'react';

import { type AlertManagerDataSourceJsonData } from '@grafana/alerting/internal';
import { type DataSourceSettings } from '@grafana/data';
import { t } from '@grafana/i18n';
import { useAppNotification } from 'app/core/copy/appNotification';
import { contextSrv } from 'app/core/services/context_srv';
import { AccessControlAction } from 'app/types/accessControl';

import { dataSourcesApi } from '../../api/dataSourcesApi';
import { isNotFoundError } from '../../api/util';
import {
  type AutoSyncHealth,
  type AutoSyncState,
  type PredictedSyncIdentifier,
  type SyncIdentifiersInUse,
  deriveAutoSyncState,
  filterMimirCortexDatasources,
} from '../../utils/autoSync';
import { stringifyErrorLike } from '../../utils/misc';

import { useAutoSyncStatus } from './useAutoSyncStatus';
import { useUpdateAutoSyncSource } from './useUpdateAutoSyncSource';

export interface UseAutoSyncConfigurationResult {
  state: AutoSyncState;
  /** Health of the last sync attempt, for the status badge and the failure and merge callouts. */
  syncHealth: AutoSyncHealth;
  autoSyncEligibleAlertmanagers: Array<DataSourceSettings<AlertManagerDataSourceJsonData>>;
  selectedUid: string;
  /** The datasource the last sync ran from, kept on the status after sync is turned off. */
  lastSyncedUid: string;
  setSelectedUid: (uid: string) => void;
  /** The name a sync from `uid` imports under, to compare with the staged config's identifier. */
  getSyncIdentifier: (uid: string) => string;
  /** The name a first sync from `uid` would use, and whether the sync would fail with it. */
  predictSyncIdentifier: (uid: string, datasourceName: string, inUse: SyncIdentifiersInUse) => PredictedSyncIdentifier;
  /** Persists the given UID (or the current selection). Resolves to true on success. */
  save: (uidOverride?: string, opts?: { silent?: boolean }) => Promise<boolean>;
  /** Clears the synced UID. Resolves to true on success. */
  disableSync: () => Promise<boolean>;
  isPending: boolean;
  isLoading: boolean;
  /** Whether `save`/`disableSync` can do anything — gate write affordances on this. */
  isReady: boolean;
  /** Why `isReady` is false, as copy to render next to the affordance it disabled. */
  notReadyMessage?: string;
}

export function useAutoSyncConfiguration({ skip = false }: { skip?: boolean } = {}): UseAutoSyncConfigurationResult {
  const {
    configResource,
    source,
    syncHealth,
    lastSyncedUid,
    isReady,
    notReadyMessage,
    notifyNotReady,
    isLoading: isLoadingConfig,
    getSyncIdentifier,
    predictSyncIdentifier,
  } = useAutoSyncStatus({ skip });
  // Mirrors useAutoSyncConfigQuery's own RBAC gate: an unconditional caller (e.g. the Import
  // wizard) must not fire a guaranteed-403 datasources fetch for a user who can't read the Config.
  const canReadConfig = contextSrv.hasPermission(AccessControlAction.ActionAlertingNotificationsConfigRead);
  const { currentData: allDatasources, isLoading: isLoadingDatasources } =
    dataSourcesApi.endpoints.getAllDataSourceSettings.useQuery(undefined, {
      refetchOnMountOrArgChange: true,
      skip: skip || !canReadConfig,
    });
  const { setSource, clearSource, isLoading: isUpdating } = useUpdateAutoSyncSource();

  const autoSyncEligibleAlertmanagers = useMemo(() => filterMimirCortexDatasources(allDatasources), [allDatasources]);

  // Kept apart from the saved value so a background refetch cannot overwrite an in-flight choice.
  const [selectedOverride, setSelectedOverride] = useState<string | null>(null);
  const selectedUid = selectedOverride ?? source.uid;

  const state = useMemo(
    () => deriveAutoSyncState(source, autoSyncEligibleAlertmanagers),
    [source, autoSyncEligibleAlertmanagers]
  );

  const notify = useAppNotification();

  const persist = useCallback(
    async (uid: string, opts?: { silent?: boolean }): Promise<boolean> => {
      if (!configResource) {
        notifyNotReady();
        return false;
      }

      try {
        await (uid ? setSource({ uid }) : clearSource());
        if (!opts?.silent) {
          notify.success(
            uid
              ? t('alerting.settings.auto-sync.save-success', 'Mimir Alertmanager auto-sync enabled')
              : t('alerting.settings.auto-sync.disable-success', 'Mimir Alertmanager auto-sync disabled')
          );
        }
        setSelectedOverride(null);
        return true;
      } catch (err) {
        // The singleton disappeared between load and save (or was never seeded).
        if (isNotFoundError(err)) {
          notifyNotReady();
          return false;
        }
        notify.error(
          t('alerting.settings.auto-sync.save-error', 'Failed to save Mimir Alertmanager auto-sync'),
          stringifyErrorLike(err)
        );
        return false;
      }
    },
    [configResource, setSource, clearSource, notify, notifyNotReady]
  );

  const save = useCallback(
    (uidOverride?: string, opts?: { silent?: boolean }) => persist(uidOverride ?? selectedUid, opts),
    [persist, selectedUid]
  );
  // Clearing the UID, not deleting: delete is denied on the singleton, and admission permits clearing.
  const disableSync = useCallback(() => persist(''), [persist]);

  return {
    state,
    syncHealth,
    autoSyncEligibleAlertmanagers,
    selectedUid,
    lastSyncedUid,
    setSelectedUid: setSelectedOverride,
    getSyncIdentifier,
    predictSyncIdentifier,
    save,
    disableSync,
    isPending: isUpdating,
    isLoading: isLoadingConfig || isLoadingDatasources,
    isReady,
    notReadyMessage,
  };
}
