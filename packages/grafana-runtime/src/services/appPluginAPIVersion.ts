import { resolveAPIVersion } from './apiDiscovery/resolve';
import { SUPPORTED_APP_PLUGIN_API_VERSIONS } from './pluginUtils';

const apiGroupLabelPattern = /^[a-z0-9]([-a-z0-9]*[a-z0-9])?$/;

/**
 * Resolves the version of an app plugin's API, whose group is the plugin ID. `undefined` means the
 * group is not served or discovery could not answer, so the caller uses the legacy endpoint.
 */
export async function resolveAppPluginAPIVersion(pluginId: string): Promise<string | undefined> {
  // Plugin IDs may hold uppercase letters and underscores, which no API group can, so such a plugin is
  // never served and asking discovery would only log a warning on every call.
  if (!apiGroupLabelPattern.test(pluginId)) {
    return undefined;
  }
  return resolveAPIVersion(pluginId, SUPPORTED_APP_PLUGIN_API_VERSIONS);
}
