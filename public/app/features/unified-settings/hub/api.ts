import { getBackendSrv } from '@grafana/runtime';

import { type SettingsSchemaItem, type SettingsSchemaList } from '../types';

let loaded: SettingsSchemaItem[] | undefined;
let pending: Promise<SettingsSchemaItem[]> | undefined;

/**
 * The schemas of every plugin that declares its settings, once they have loaded. The nav is built
 * synchronously while the store is created, so the list has to be loaded before that (see preloadSettingsHub).
 */
export function getLoadedSettingsSchemas(): SettingsSchemaItem[] | undefined {
  return loaded;
}

/**
 * One request per page load, shared by the nav, the overview and the destination pages. A failure resolves to
 * an empty list and is not kept, so the hub degrades to the manifest entries and the next caller retries.
 */
export function loadSettingsSchemas(): Promise<SettingsSchemaItem[]> {
  if (loaded) {
    return Promise.resolve(loaded);
  }
  if (!pending) {
    const request = getBackendSrv()
      .get<SettingsSchemaList>('/api/plugins/settings-schemas', undefined, undefined, { showErrorAlert: false })
      .then((list) => {
        loaded = list.items ?? [];
        return loaded;
      })
      .catch((error) => {
        console.warn('[unified-settings] could not load plugin settings schemas', error);
        return [];
      })
      .finally(() => {
        if (pending === request) {
          pending = undefined;
        }
      });
    pending = request;
  }
  return pending;
}

export function resetSettingsSchemasCache() {
  loaded = undefined;
  pending = undefined;
}
