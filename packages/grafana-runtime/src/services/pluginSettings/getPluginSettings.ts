import { type KeyValue, type PluginMeta } from '@grafana/data';

import { getFeatureFlagClient } from '../../internal/openFeature';
import { FlagKeys } from '../../internal/openFeature/openfeature.gen';
import { getCachedPromiseWithArgs } from '../../utils/getCachedPromise';
import { getBackendSrv } from '../backendSrv';
import { getPluginMetaFromCache } from '../pluginMeta/plugins';
import {
  assertPluginIdFormat,
  getApiVersion,
  getCacheKey,
  getLegacyCacheKey,
  getNamespace,
  isAuthError,
} from '../pluginUtils';

import { logPluginSettingsDebug, logPluginSettingsError } from './logging';
import { getSettingsMapper } from './mappers/mappers';
import { type Settings as v0alpha1Settings } from './types';

export function getLegacySettings(pluginId: string, showErrorAlert?: boolean): Promise<PluginMeta> {
  const options = { showErrorAlert, validatePath: true };
  logPluginSettingsDebug('PluginSettings: getting legacy plugin settings', { pluginId });

  return getBackendSrv()
    .get(`/api/plugins/${pluginId}/settings`, undefined, undefined, options)
    .catch((err) => {
      // User does not have access to plugin
      if (isAuthError(err)) {
        err.isHandled = true;
        return Promise.reject(err);
      }

      logPluginSettingsError('PluginSettings: getting legacy plugin settings failed', err, { pluginId });
      return Promise.reject(new Error('Unknown Plugin', { cause: err }));
    });
}

export function getAppPluginSettings(
  pluginId: string,
  showErrorAlert: boolean | undefined,
  apiVersion: string
): Promise<v0alpha1Settings> {
  const options = { showErrorAlert, validatePath: true };
  logPluginSettingsDebug('PluginSettings: getting plugin settings', { pluginId });

  return getBackendSrv()
    .get<v0alpha1Settings>(
      `/apis/${pluginId}/${apiVersion}/namespaces/${getNamespace()}/app/instance`,
      undefined,
      undefined,
      options
    )
    .catch((err) => {
      // User does not have access to plugin
      if (isAuthError(err)) {
        err.isHandled = true;
        return Promise.reject(err);
      }

      logPluginSettingsError('PluginSettings: getting plugin settings failed', err, { pluginId });
      return Promise.reject(new Error('Unknown Plugin', { cause: err }));
    });
}

/**
 * Get the settings for a plugin, returning a cached promise when available.
 * @param pluginId - The id of the plugin.
 * @param showErrorAlert - Whether to show a UI error alert if the request fails.
 * @returns The plugin's `PluginMeta`. `T` types its `jsonData`; it is not checked at runtime.
 */
export async function getPluginSettings<T extends KeyValue = {}>(
  pluginId: string,
  showErrorAlert = false
): Promise<PluginMeta<T>> {
  // eslint-disable-next-line @typescript-eslint/consistent-type-assertions
  return getUntypedPluginSettings(pluginId, showErrorAlert) as Promise<PluginMeta<T>>;
}

async function getUntypedPluginSettings(pluginId: string, showErrorAlert: boolean): Promise<PluginMeta> {
  assertPluginIdFormat(pluginId);

  if (!getFeatureFlagClient().getBooleanValue(FlagKeys.PluginsUseMTPluginSettings, false)) {
    return getCachedLegacySettings(pluginId, showErrorAlert);
  }

  const meta = await getPluginMetaFromCache(pluginId);
  if (!meta) {
    logPluginSettingsDebug('PluginSettings: falling back to getting legacy plugin settings', { pluginId });
    return getCachedLegacySettings(pluginId, showErrorAlert);
  }

  if (meta.spec.pluginJson.type !== 'app') {
    const mapper = getSettingsMapper();
    return mapper(meta.spec);
  }

  const settings = await getCachedAppSettings(pluginId, showErrorAlert, await getApiVersion());
  const mapper = getSettingsMapper();
  return mapper(meta.spec, settings);
}

const getCachedLegacySettings = getCachedPromiseWithArgs(getLegacySettings, {
  cacheKeyFn: getLegacyCacheKey,
});

const getCachedAppSettings = getCachedPromiseWithArgs(getAppPluginSettings, {
  cacheKeyFn: getCacheKey,
});
