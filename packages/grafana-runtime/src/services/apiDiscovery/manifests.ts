import { get } from 'lodash';

import { isObject } from '@grafana/data';

import { getCachedPromise, invalidateCachedPromise, replaceCachedPromise } from '../../utils/getCachedPromise';
import { getAppPluginMetas } from '../pluginMeta/apps';
import { isSignedInOrAnonymous, NoUserSessionError } from '../user';

import { logAPIDiscoveryWarning } from './logging';
import { getWithTimeout, logRequestFailure } from './request';
import { type AppManifest, type AppManifestList } from './types';

const MANIFESTS_URL = '/apis/discovery/v1alpha2/manifests';
const MANIFESTS_CACHE_KEY = 'grafana-runtime:api-discovery:manifests';
const PLUGIN_GROUP_SUFFIX = '.ext.grafana.app';

/**
 * Returns the app manifests of the groups the server serves, such as the kinds each app defines.
 * Answers are cached until `invalidateAPIDiscovery()` or a page reload.
 *
 * Resolves `[]` when the answer is unknown: there is no user session (e.g. a public dashboard), or the
 * request failed or timed out. An unknown answer isn't cached, so the next call asks again. A
 * malformed manifest is skipped, so it doesn't hide the others.
 *
 * It never rejects or shows an error.
 *
 * Important! It isn't filtered by RBAC, license or feature toggles, so a manifest can describe a
 * group that is unusable for the current user or instance. Later versions may add these filters.
 *
 * @alpha
 */
export async function getAppManifests(): Promise<AppManifest[]> {
  return structuredClone(
    await getCachedPromise(fetchAppManifests, { cacheKey: MANIFESTS_CACHE_KEY, defaultValue: [] })
  );
}

export function invalidateAppManifests(): void {
  invalidateCachedPromise(MANIFESTS_CACHE_KEY);
}

/**
 * Makes `getAppManifests()` answer with `manifests` without requests or a session, until
 * `invalidateAPIDiscovery()`.
 *
 * @internal
 */
export function setAppManifestsForTesting(manifests: readonly AppManifest[]): void {
  if (process.env.NODE_ENV !== 'test') {
    throw new Error('setAppManifestsForTesting function can only be called from tests.');
  }

  invalidateAppManifests();
  replaceCachedPromise(MANIFESTS_CACHE_KEY, structuredClone([...manifests]));
}

async function fetchAppManifests(): Promise<AppManifest[]> {
  if (!isSignedInOrAnonymous()) {
    throw new NoUserSessionError();
  }

  let items: AppManifest[];
  try {
    const response = await getWithTimeout(MANIFESTS_URL);
    if (!isAppManifestList(response)) {
      throw new Error('API discovery: the response is not an AppManifestList');
    }
    items = response.items;
  } catch (error) {
    throw logRequestFailure(MANIFESTS_URL, error);
  }

  const installed = new Set((await getAppPluginMetas()).map((app) => app.id));
  return items.filter(isValidManifest).filter((manifest) => isInstalled(manifest, installed));
}

// Temporary: the manifests API doesn't filter by namespace yet, so it also lists plugins this
// instance hasn't installed. Remove this once it does.
function isInstalled({ spec }: AppManifest, installedPluginIds: Set<string>): boolean {
  if (spec.group.endsWith(PLUGIN_GROUP_SUFFIX)) {
    const prefix = spec.group.slice(0, -PLUGIN_GROUP_SUFFIX.length);
    return installedPluginIds.has(prefix) || installedPluginIds.has(spec.appName);
  }
  if (!spec.group.includes('.')) {
    return installedPluginIds.has(spec.group);
  }
  return true;
}

function isValidManifest(value: unknown): value is AppManifest {
  const valid =
    isObject(value) &&
    'spec' in value &&
    isObject(value.spec) &&
    'group' in value.spec &&
    typeof value.spec.group === 'string' &&
    'appName' in value.spec &&
    typeof value.spec.appName === 'string' &&
    'versions' in value.spec &&
    Array.isArray(value.spec.versions);
  if (!valid) {
    logAPIDiscoveryWarning('API discovery: skipped a malformed app manifest', {
      group: String(get(value, 'spec.group')),
    });
  }
  return valid;
}

function isAppManifestList(value: unknown): value is AppManifestList {
  return isObject(value) && 'items' in value && Array.isArray(value.items);
}
