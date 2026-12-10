import { type PluginMeta } from '@grafana/data';

import { getFeatureFlagClient } from '../../internal/openFeature';
import { FlagKeys } from '../../internal/openFeature/openfeature.gen';
import { getCachedPromiseWithArgs } from '../../utils/getCachedPromise';
import { resolveAppPluginAPIVersion } from '../appPluginAPIVersion';
import { getBackendSrv } from '../backendSrv';
import { getPluginMetaFromCache } from '../pluginMeta/plugins';
import { assertPluginIdFormat, getCacheKey, getLegacyCacheKey, getNamespace, isAuthError } from '../pluginUtils';

import { invalidateOtherPluginSettingsCaches } from './invalidatePluginSettingsCache';
import { logPluginSettingsDebug, logPluginSettingsError } from './logging';
import { getSettingsMapper } from './mappers/mappers';
import { type Settings as v0alpha1Settings } from './types';

// Discovery can move a plugin between the legacy endpoint and an API version from one call to the next, so
// each fetch drops the copies cached from the other endpoints: they are older than this fetch and would be
// served once discovery moves the plugin back.

export function getLegacySettings(pluginId: string, showErrorAlert?: boolean): Promise<PluginMeta> {
  invalidateOtherPluginSettingsCaches(pluginId, getLegacyCacheKey(pluginId));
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
  invalidateOtherPluginSettingsCaches(pluginId, getCacheKey(pluginId, apiVersion));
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

  const apiVersion = await resolveAppPluginAPIVersion(pluginId);
  if (!apiVersion) {
    logPluginSettingsDebug('PluginSettings: API not served, falling back to getting legacy plugin settings', {
      pluginId,
    });
    return getCachedLegacySettings(pluginId, showErrorAlert);
  }

  const settings = await getCachedAppSettings(pluginId, showErrorAlert, apiVersion);
  const mapper = getSettingsMapper();
  return mapper(meta.spec, settings);
}

const getCachedLegacySettings = getCachedPromiseWithArgs(getLegacySettings, {
  cacheKeyFn: getLegacyCacheKey,
});

export function getAppSettingsCacheKey(pluginId: string, _showErrorAlert: boolean | undefined, apiVersion: string) {
  return getCacheKey(pluginId, apiVersion);
}

const getCachedAppSettings = getCachedPromiseWithArgs(getAppPluginSettings, {
  cacheKeyFn: getAppSettingsCacheKey,
});
