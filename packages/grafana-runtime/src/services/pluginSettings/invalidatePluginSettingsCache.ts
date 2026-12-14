import { invalidateCachedPromise } from '../../utils/getCachedPromise';
import { getLegacyCacheKey, getCacheKey, SUPPORTED_APP_PLUGIN_API_VERSIONS } from '../pluginUtils';

function getSettingsCacheKeys(pluginId: string): string[] {
  return [
    getLegacyCacheKey(pluginId),
    ...SUPPORTED_APP_PLUGIN_API_VERSIONS.map((apiVersion) => getCacheKey(pluginId, apiVersion)),
  ];
}

/**
 * Invalidate the cached plugin settings for a plugin so the next call to
 * `getPluginSettings` re-fetches from the backend. Silently no-ops when no
 * cache entry exists for the given plugin id.
 * @param pluginId - The id of the plugin.
 */
export function invalidatePluginSettingsCache(pluginId: string): void {
  // The MT path also falls back to the legacy cache, so drop every key the settings may sit under.
  for (const key of getSettingsCacheKeys(pluginId)) {
    invalidateCachedPromise(key);
  }
}

/**
 * Drops the plugin settings cached under every key except `keptKey`. Each settings fetch calls it with
 * its own key, because discovery can move a plugin between the legacy endpoint and an API version from
 * one call to the next: the copies cached from the other endpoints are older than the fetch and would
 * be served once discovery moves the plugin back.
 */
export function invalidateOtherPluginSettingsCaches(pluginId: string, keptKey: string): void {
  for (const key of getSettingsCacheKeys(pluginId)) {
    if (key !== keptKey) {
      invalidateCachedPromise(key);
    }
  }
}
