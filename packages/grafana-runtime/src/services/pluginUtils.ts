import { config } from '../config';

import { isAPIVersion } from './apiDiscovery/versions';

export const SUPPORTED_APP_PLUGIN_API_VERSIONS: readonly string[] = ['v0alpha1'];

export async function getApiVersion(): Promise<string> {
  return 'v0alpha1';
}

export function getNamespace(): string {
  return config.namespace;
}

export function isAuthError(err: unknown): boolean {
  if (typeof err === 'object' && err !== null && 'status' in err && (err.status === 403 || err.status === 401)) {
    return true;
  }

  return false;
}

export function getLegacyCacheKey(pluginId: string, _showErrorAlert = false) {
  return `getLegacySettings-${pluginId}`;
}

// Keyed by version, so settings fetched in one version are never served after discovery resolves another.
export function getCacheKey(pluginId: string, apiVersion: string) {
  return `getAppPluginSettings-${pluginId}-${apiVersion}`;
}

const pluginIdFormatPattern = /^[a-zA-Z0-9_-]+$/;
export function assertPluginIdFormat(pluginId = ''): void {
  if (typeof pluginId !== 'string' || !pluginIdFormatPattern.test(pluginId)) {
    throw new Error(`Invalid plugin ID "${pluginId}"`);
  }
}

export function assertApiVersion(apiVersion = ''): void {
  if (typeof apiVersion !== 'string' || !isAPIVersion(apiVersion)) {
    throw new Error(`Invalid API version "${apiVersion}"`);
  }
}
const uidPattern = /^[a-zA-Z0-9_-]{1,40}$/;
export function assertUIDFormat(uid = ''): void {
  if (typeof uid !== 'string' || !uidPattern.test(uid)) {
    throw new Error(`Invalid UID "${uid}"`);
  }
}
