import { type PluginMeta } from '@grafana/data';

import { getFeatureFlagClient } from '../../internal/openFeature';
import { FlagKeys } from '../../internal/openFeature/openfeature.gen';
import { getCachedPromiseWithArgs } from '../../utils/getCachedPromise';
import { getBackendSrv, isFetchError } from '../backendSrv';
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

/**
 * Gets the settings object of an app plugin. Settings that do not exist mean the app is not
 * enabled, so a 404 resolves to undefined.
 */
export function getAppPluginSettings(
  pluginId: string,
  showErrorAlert: boolean | undefined,
  apiVersion: string
): Promise<v0alpha1Settings | undefined> {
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
      if (isFetchError(err) && err.status === 404) {
        return undefined;
      }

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
 * @returns The plugin's `PluginMeta`.
 */
export async function getPluginSettings(pluginId: string, showErrorAlert = false): Promise<PluginMeta> {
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
