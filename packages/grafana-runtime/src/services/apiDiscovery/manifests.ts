import { isObject } from '@grafana/data';

import { getCachedPromise, invalidateCachedPromise, replaceCachedPromise } from '../../utils/getCachedPromise';

import { logAPIDiscoveryWarning } from './logging';
import { getDiscoveryDocument } from './request';
import { type AppManifest, type AppManifestKind, type AppManifestList, type AppManifestVersion } from './types';

const MANIFESTS_URL = '/apis/discovery/v1alpha2/manifests';
const MANIFESTS_CACHE_KEY = 'grafana-runtime:api-discovery:manifests';

/**
 * Returns the app manifests the server lists, with the kinds each app defines.
 * Answers are cached until `invalidateAPIDiscovery()` or a page reload.
 *
 * Resolves `[]` when the answer is unknown: there is no user session (e.g. a public dashboard), or the
 * request failed or timed out. An unknown answer isn't cached, so the next call asks again. A
 * malformed manifest is skipped, so it doesn't hide the others.
 *
 * It never rejects or shows an error.
 *
 * Important! It isn't filtered by RBAC, license, feature toggles or installed plugins, so a manifest
 * can describe a group that is unusable for the current user or instance. Later versions may add
 * these filters.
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

  replaceCachedPromise(MANIFESTS_CACHE_KEY, structuredClone(manifests));
}

async function fetchAppManifests(): Promise<AppManifest[]> {
  const { items } = await getDiscoveryDocument(MANIFESTS_URL, isAppManifestList);
  return items.map(toAppManifest).filter((manifest) => manifest !== undefined);
}

function toAppManifest(value: unknown): AppManifest | undefined {
  const spec = field(value, 'spec');
  const appName = field(spec, 'appName');
  const group = field(spec, 'group');
  const versions = entries(field(spec, 'versions'), toAppManifestVersion);
  if (typeof appName !== 'string' || typeof group !== 'string' || !versions) {
    logAPIDiscoveryWarning('API discovery: skipped a malformed app manifest', { group: String(group) });
    return undefined;
  }
  return { spec: { appName, group, versions } };
}

function toAppManifestVersion(value: unknown): AppManifestVersion | undefined {
  const name = field(value, 'name');
  const kinds = entries(field(value, 'kinds'), toAppManifestKind);
  return typeof name === 'string' && kinds ? { name, kinds } : undefined;
}

function toAppManifestKind(value: unknown): AppManifestKind | undefined {
  const kind = field(value, 'kind');
  const plural = field(value, 'plural');
  const scope = field(value, 'scope');
  if (typeof kind !== 'string' || (scope !== 'Namespaced' && scope !== 'Cluster') || !isOptionalString(plural)) {
    return undefined;
  }
  return { kind, plural, scope };
}

function field(value: unknown, key: string): unknown {
  return isObject(value) ? Reflect.get(value, key) : undefined;
}

function entries<T>(value: unknown, toEntry: (entry: unknown) => T | undefined): T[] | undefined {
  if (!Array.isArray(value)) {
    return undefined;
  }
  const mapped = value.map(toEntry);
  return mapped.every((entry): entry is T => entry !== undefined) ? mapped : undefined;
}

function isOptionalString(value: unknown): value is string | undefined {
  return value === undefined || typeof value === 'string';
}

function isAppManifestList(value: unknown): value is AppManifestList {
  return isObject(value) && 'items' in value && Array.isArray(value.items);
}
