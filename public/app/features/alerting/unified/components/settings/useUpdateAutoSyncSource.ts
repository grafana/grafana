import { useCallback } from 'react';

import { useDispatch } from 'app/types/store';

import { ALERTMANAGER_PROVIDED_ENTITY_TAGS, alertmanagerApi } from '../../api/alertmanagerApi';
import { CONFIG_SINGLETON_NAME, configApi } from '../../api/configApi';

/** Sets or clears the auto-sync datasource on the org Config. Both reject with the request's error. */
export function useUpdateAutoSyncSource() {
  const dispatch = useDispatch();
  const [updateConfig, { isLoading }] = configApi.useUpdateConfigMutation();

  const writeSource = useCallback(
    async (value: { datasourceUid?: string }): Promise<void> => {
      await updateConfig({
        name: CONFIG_SINGLETON_NAME,
        // Spec-scoped patch, not a whole-object PUT: the worker writes `status` every tick, so a PUT
        // pinning metadata.resourceVersion 409s. Patching the parent path survives it being absent.
        patch: [{ op: 'add', path: '/spec/externalAlertmanagerSync', value }],
      }).unwrap();
      // updateConfig invalidates only 'Config', in a different RTKQ slice; changing the source rewrites the
      // Alertmanager entities the worker imports.
      dispatch(alertmanagerApi.util.invalidateTags([...ALERTMANAGER_PROVIDED_ENTITY_TAGS]));
    },
    [updateConfig, dispatch]
  );

  const setSource = useCallback(({ uid }: { uid: string }) => writeSource({ datasourceUid: uid }), [writeSource]);
  // An empty spec clears the source. Delete is denied on the singleton, and admission permits clearing.
  const clearSource = useCallback(() => writeSource({}), [writeSource]);

  return { setSource, clearSource, isLoading };
}
