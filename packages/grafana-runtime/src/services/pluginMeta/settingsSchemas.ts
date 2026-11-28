import { config } from '../../config';
import { getBackendSrv } from '../backendSrv';

import { logPluginMetaError, logPluginMetaWarning } from './logging';
import { type SettingsSchema } from './types/settingsschema/settingsschema_object_gen';

export type { SettingsSchema } from './types/settingsschema/settingsschema_object_gen';
export type {
  SchemaSettings as SettingsSchemaSettings,
  SecureValue as SettingsSchemaSecureValue,
} from './types/settingsschema/types.spec.gen';
export type { Spec as SettingsSchemaSpec } from './types/settingsschema/types.spec.gen';

export interface SettingsSchemasResult {
  items: SettingsSchema[];
  /** Set when the list could not be read; `items` is then empty and means "unknown", not "none" */
  error?: Error;
}

let allSchemas: Promise<SettingsSchemasResult> | undefined;
const schemas = new Map<string, Promise<SettingsSchema | undefined>>();

const schemasUrl = () =>
  `/apis/plugins.grafana.app/v0alpha1/namespaces/${encodeURIComponent(config.namespace)}/settingsschemas`;

/** One plugin's settings schema. Undefined when it has none or it cannot be read. */
export function loadSettingsSchema(pluginId: string): Promise<SettingsSchema | undefined> {
  let request = schemas.get(pluginId);
  if (!request) {
    request = getBackendSrv()
      .get<SettingsSchema>(`${schemasUrl()}/${encodeURIComponent(pluginId)}`, undefined, undefined, {
        showErrorAlert: false,
      })
      .catch((error) => {
        // A plugin without a schema answers 404; anything else is worth a trace but must not break the page
        if (error?.status !== 404) {
          logPluginMetaWarning('could not load the settings schema', { pluginId, status: String(error?.status) });
        }
        schemas.delete(pluginId);
        return undefined;
      });
    schemas.set(pluginId, request);
  }
  return request;
}

/**
 * Every settings schema the caller may read. A failure is reported in `error` and not cached, so the next call
 * retries.
 */
export function loadAllSettingsSchemas(): Promise<SettingsSchemasResult> {
  if (!allSchemas) {
    allSchemas = getBackendSrv()
      .get<{ items?: SettingsSchema[] }>(schemasUrl(), undefined, undefined, { showErrorAlert: false })
      .then((list): SettingsSchemasResult => ({ items: list.items ?? [] }))
      .catch((cause) => {
        logPluginMetaError('could not load the settings schemas', cause);
        allSchemas = undefined;
        const error =
          cause instanceof Error ? cause : new Error(cause?.data?.message ?? 'Settings schemas failed to load');
        return { items: [], error };
      });
  }
  return allSchemas;
}

export function resetSettingsSchemasCacheForTests() {
  allSchemas = undefined;
  schemas.clear();
}
