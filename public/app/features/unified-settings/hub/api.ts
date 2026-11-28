import { getBackendSrv } from '@grafana/runtime';

import { type SettingsSchemaItem, type SettingsSchemaList, type SettingsSchemaSummary } from '../types';

let summaries: SettingsSchemaSummary[] | undefined;
let pendingSummaries: Promise<SettingsSchemaSummary[]> | undefined;
let allSchemas: Promise<SettingsSchemaItem[]> | undefined;
const schemas = new Map<string, Promise<SettingsSchemaItem | undefined>>();

/**
 * The plugins that declare settings, once loaded. The nav is built synchronously while the store is created,
 * so the summaries have to be loaded before that (see preloadSettingsHub).
 */
export function getLoadedSettingsSummaries(): SettingsSchemaSummary[] | undefined {
  return summaries;
}

/**
 * Summaries are small and cover every plugin, so they load at boot; one request per page load, shared by the
 * nav, the overview and the destination pages. A failure resolves to an empty list and is not kept, so the hub
 * degrades to the manifest entries and the next caller retries.
 */
export function loadSettingsSummaries(): Promise<SettingsSchemaSummary[]> {
  if (summaries) {
    return Promise.resolve(summaries);
  }
  if (!pendingSummaries) {
    const request = getBackendSrv()
      .get<SettingsSchemaList>('/api/plugins/settings-schemas', undefined, undefined, { showErrorAlert: false })
      .then((list) => {
        summaries = list.items ?? [];
        return summaries;
      })
      .catch((error) => {
        console.warn('[unified-settings] could not load plugin settings summaries', error);
        return [];
      })
      .finally(() => {
        if (pendingSummaries === request) {
          pendingSummaries = undefined;
        }
      });
    pendingSummaries = request;
  }
  return pendingSummaries;
}

/** One plugin's complete schema, fetched when its page opens. Undefined when it has none. */
export function loadSettingsSchema(pluginId: string): Promise<SettingsSchemaItem | undefined> {
  let request = schemas.get(pluginId);
  if (!request) {
    request = getBackendSrv()
      .get<SettingsSchemaItem>(`/api/plugins/${encodeURIComponent(pluginId)}/settings-schema`, undefined, undefined, {
        showErrorAlert: false,
      })
      .catch((error) => {
        // A plugin without a schema answers 404; anything else is worth a trace but must not break the page
        if (error?.status !== 404) {
          console.warn('[unified-settings] could not load the settings schema of', pluginId, error);
        }
        schemas.delete(pluginId);
        return undefined;
      });
    schemas.set(pluginId, request);
  }
  return request;
}

/** Every complete schema, for field-level search. One request, fetched only when someone searches. */
export function loadAllSettingsSchemas(): Promise<SettingsSchemaItem[]> {
  if (!allSchemas) {
    allSchemas = getBackendSrv()
      .get<SettingsSchemaList<SettingsSchemaItem>>(
        '/api/plugins/settings-schemas?include=schema',
        undefined,
        undefined,
        {
          showErrorAlert: false,
        }
      )
      .then((list) => list.items ?? [])
      .catch((error) => {
        console.warn('[unified-settings] could not load the settings schemas', error);
        allSchemas = undefined;
        return [];
      });
  }
  return allSchemas;
}

export function resetSettingsApiCacheForTests() {
  summaries = undefined;
  pendingSummaries = undefined;
  allSchemas = undefined;
  schemas.clear();
}
