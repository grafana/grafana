import { compare, type Operation } from 'fast-json-patch';

import { type PluginMeta } from '@grafana/data';

import { getFeatureFlagClient } from '../../internal/openFeature';
import { FlagKeys } from '../../internal/openFeature/openfeature.gen';
import { replaceCachedPromise } from '../../utils/getCachedPromise';
import { invalidateAPIDiscovery } from '../apiDiscovery/discovery';
import { resolveAppPluginAPIVersion } from '../appPluginAPIVersion';
import { getBackendSrv } from '../backendSrv';
import { refetchPluginMeta } from '../pluginMeta/plugins';
import { assertPluginIdFormat, getCacheKey, getNamespace } from '../pluginUtils';

import { logPluginSettingsDebug, logPluginSettingsError } from './logging';
import { getSettingsMapper } from './mappers/mappers';
import { inlineSecureValuesMapper, settingsSpecMapper } from './mappers/v0alpha1SettingsMapper';
import { refetchCachedAppSettings, refetchCachedLegacySettings } from './refetchPluginSettings';
import { type Settings as v0alpha1Settings } from './types';

// Enabling or disabling an app plugin changes which API groups the server serves.
function invalidateAPIDiscoveryIfEnabledChanges(stored: boolean, next: boolean): void {
  if (stored !== next) {
    invalidateAPIDiscovery();
  }
}

async function updateLegacySettings(pluginId: string, data: Partial<PluginMeta>): Promise<void> {
  logPluginSettingsDebug('PluginSettings: updating legacy plugin settings', { pluginId });
  await getBackendSrv()
    .post<void>(`/api/plugins/${pluginId}/settings`, data, { validatePath: true })
    .catch((err) => {
      logPluginSettingsError('PluginSettings: updating legacy plugin settings failed', err, { pluginId });
      return Promise.reject(err);
    });
  // The legacy endpoint stores an omitted `enabled` as false, so any update can enable or disable the app.
  invalidateAPIDiscovery();
}

async function internalUpdateAppPluginSettings(
  pluginId: string,
  apiVersion: string,
  data: Partial<PluginMeta>
): Promise<v0alpha1Settings> {
  const { metadata, ...stored } = await refetchCachedAppSettings(pluginId, false, apiVersion);

  // compare() emits a remove op for every stored field missing from the update, so the update
  // must be the full next state, not only the fields the caller passed.
  const secure = inlineSecureValuesMapper(stored.secure, data);
  const update = {
    ...stored,
    spec: settingsSpecMapper(stored.spec, data),
    ...(stored.secure || Object.keys(secure).length > 0 ? { secure } : {}),
  };

  const test: Operation = { op: 'test', path: '/metadata/resourceVersion', value: metadata.resourceVersion };
  const patch = [test, ...compare(stored, update)];
  logPluginSettingsDebug('PluginSettings: updating plugin settings', { pluginId });

  const updated = await getBackendSrv()
    .patch<v0alpha1Settings>(`/apis/${pluginId}/${apiVersion}/namespaces/${getNamespace()}/app/instance`, patch, {
      validatePath: true,
      headers: {
        'Content-Type': 'application/json-patch+json',
      },
    })
    .catch((err) => {
      logPluginSettingsError('PluginSettings: updating plugin settings failed', err, { pluginId });
      return Promise.reject(err);
    });
  invalidateAPIDiscoveryIfEnabledChanges(stored.spec.enabled, update.spec.enabled);

  return updated;
}

/**
 * Update the settings for an app plugin.
 *
 * Follows the legacy `POST /api/plugins/:id/settings` semantics:
 * - `jsonData` replaces the stored value; an omitted or empty `jsonData` keeps it.
 * - `secureJsonData` is merged per key; an omitted key keeps its value and an empty string removes it.
 * - `pinned` is not stored.
 *
 * With `plugins.useMTPluginSettings` enabled, two rules differ from the legacy endpoint:
 * - An omitted `enabled` keeps the stored value.
 * - `secureJsonFields[key] === false` removes the key when `secureJsonData` has no new value for it.
 *
 * When the flag is disabled, or the plugin metadata is not found, the update goes to the legacy
 * endpoint. Then an omitted `enabled` disables the app and `secureJsonFields` is ignored, so pass
 * `enabled` explicitly.
 * @param pluginId - The id of the plugin.
 * @param data - The partial `PluginMeta` to apply to the stored settings.
 * @returns The updated plugin's `PluginMeta`.
 */
export async function updateAppPluginSettings(pluginId: string, data: Partial<PluginMeta>): Promise<PluginMeta> {
  assertPluginIdFormat(pluginId);

  if (!getFeatureFlagClient().getBooleanValue(FlagKeys.PluginsUseMTPluginSettings, false)) {
    await updateLegacySettings(pluginId, data);
    return refetchCachedLegacySettings(pluginId, false);
  }

  const meta = await refetchPluginMeta(pluginId);
  if (!meta) {
    logPluginSettingsDebug('PluginSettings: falling back to updating legacy plugin settings', { pluginId });
    await updateLegacySettings(pluginId, data);
    return refetchCachedLegacySettings(pluginId, false);
  }

  if (meta.spec.pluginJson.type !== 'app') {
    const mapper = getSettingsMapper();
    return mapper(meta.spec);
  }

  const apiVersion = await resolveAppPluginAPIVersion(pluginId);
  if (!apiVersion) {
    logPluginSettingsDebug(
      'PluginSettings: API not served or discovery could not answer, falling back to updating legacy plugin settings',
      {
        pluginId,
      }
    );
    await updateLegacySettings(pluginId, data);
    return refetchCachedLegacySettings(pluginId, false);
  }

  const updatedSettings = await internalUpdateAppPluginSettings(pluginId, apiVersion, data);
  const cacheKey = getCacheKey(pluginId, apiVersion);
  replaceCachedPromise(cacheKey, updatedSettings); // add updated settings to cache
  const mapper = getSettingsMapper();
  return mapper(meta.spec, updatedSettings);
}
