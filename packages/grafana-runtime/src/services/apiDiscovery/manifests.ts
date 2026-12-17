import { isObject } from '@grafana/data';

import { deepFreeze } from '../../utils/deepFreeze';
import { getCachedPromise, invalidateCachedPromise, replaceCachedPromise } from '../../utils/getCachedPromise';

import { entries, field, hasList, isOptionalString } from './fields';
import { logAPIDiscoveryWarning } from './logging';
import { getDiscoveryDocument } from './request';
import { type AppManifest, type AppManifestKind, type AppManifestKindUI, type AppManifestVersion } from './types';

const MANIFESTS_URL = '/apis/discovery/v1alpha2/manifests';
const MANIFESTS_CACHE_KEY = 'grafana-runtime:api-discovery:manifests';
const NO_MANIFESTS: readonly AppManifest[] = Object.freeze([]);

/**
 * Returns the app manifests the server lists, with the kinds each app defines.
 * Answers are cached until `invalidateAPIDiscovery()` or a page reload, and every call until then returns the
 * same frozen array: copy it before changing it, e.g. `[...manifests].sort()`.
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
export async function getAppManifests(): Promise<readonly AppManifest[]> {
  return getCachedPromise(fetchAppManifests, { cacheKey: MANIFESTS_CACHE_KEY, defaultValue: NO_MANIFESTS });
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

  // A copy, so the caller's objects stay unfrozen and changing them later doesn't change the answer.
  replaceCachedPromise(MANIFESTS_CACHE_KEY, deepFreeze(structuredClone(manifests)));
}

async function fetchAppManifests(): Promise<readonly AppManifest[]> {
  const { items } = await getDiscoveryDocument(MANIFESTS_URL, hasList('items'));
  return deepFreeze(items.map(toAppManifest).filter((manifest) => manifest !== undefined));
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
  const resource = field(value, 'resource');
  const scope = field(value, 'scope');
  const folderScoped = field(value, 'folderScoped');
  const rawUI = field(field(value, 'extensions'), 'ui');
  const ui = rawUI === undefined ? undefined : toAppManifestKindUI(rawUI);
  if (
    typeof kind !== 'string' ||
    (scope !== 'Namespaced' && scope !== 'Cluster') ||
    !isOptionalString(plural) ||
    !isOptionalString(resource) ||
    (folderScoped !== undefined && typeof folderScoped !== 'boolean') ||
    (rawUI !== undefined && !ui)
  ) {
    return undefined;
  }
  return { kind, plural, resource, scope, folderScoped, extensions: ui && { ui } };
}

function toAppManifestKindUI(value: unknown): AppManifestKindUI | undefined {
  const icon = field(value, 'icon');
  const route = field(value, 'route');
  const createRoute = field(value, 'createRoute');
  const label = field(value, 'label');
  const labelPlural = field(value, 'labelPlural');
  if (
    !isObject(value) ||
    !isOptionalString(icon) ||
    !isOptionalString(route) ||
    !isOptionalString(createRoute) ||
    !isOptionalString(label) ||
    !isOptionalString(labelPlural)
  ) {
    return undefined;
  }
  return { icon, route, createRoute, label, labelPlural };
}
