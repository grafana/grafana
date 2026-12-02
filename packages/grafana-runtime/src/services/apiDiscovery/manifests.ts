import { get } from 'lodash';

import { isObject } from '@grafana/data';

import { getCachedPromise, invalidateCachedPromise, replaceCachedPromise } from '../../utils/getCachedPromise';

import { logAPIDiscoveryWarning } from './logging';
import { getDiscoveryDocument } from './request';
import {
  type AppManifest,
  type AppManifestKind,
  type AppManifestKindUI,
  type AppManifestList,
  type AppManifestVersion,
} from './types';

const MANIFESTS_URL = '/apis/discovery/v1alpha2/manifests';
const MANIFESTS_CACHE_KEY = 'grafana-runtime:api-discovery:manifests';
const UI_STRING_FIELDS: Record<keyof AppManifestKindUI, true> = {
  icon: true,
  route: true,
  createRoute: true,
  label: true,
  labelPlural: true,
};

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
  if (!isValidManifest(value)) {
    logAPIDiscoveryWarning('API discovery: skipped a malformed app manifest', {
      group: String(get(value, 'spec.group')),
    });
    return undefined;
  }
  const { appName, group, versions } = value.spec;
  return {
    spec: {
      appName,
      group,
      versions: versions.map(({ name, kinds }) => ({ name, kinds: kinds?.map(toAppManifestKind) })),
    },
  };
}

function toAppManifestKind(manifestKind: AppManifestKind): AppManifestKind {
  const { kind, plural, resource, scope, folderScoped, extensions } = manifestKind;
  const ui = extensions?.ui;
  return {
    kind,
    plural,
    resource,
    scope,
    folderScoped,
    extensions: ui && {
      ui: { icon: ui.icon, route: ui.route, createRoute: ui.createRoute, label: ui.label, labelPlural: ui.labelPlural },
    },
  };
}

function isValidManifest(value: unknown): value is AppManifest {
  return (
    isObject(value) &&
    'spec' in value &&
    isObject(value.spec) &&
    'group' in value.spec &&
    typeof value.spec.group === 'string' &&
    'appName' in value.spec &&
    typeof value.spec.appName === 'string' &&
    'versions' in value.spec &&
    Array.isArray(value.spec.versions) &&
    value.spec.versions.every(isManifestVersion)
  );
}

function isManifestVersion(value: unknown): value is AppManifestVersion {
  return (
    isObject(value) &&
    'name' in value &&
    typeof value.name === 'string' &&
    (!('kinds' in value) || (Array.isArray(value.kinds) && value.kinds.every(isManifestKind)))
  );
}

function isManifestKind(value: unknown): value is AppManifestKind {
  return (
    isObject(value) &&
    'kind' in value &&
    typeof value.kind === 'string' &&
    'scope' in value &&
    (value.scope === 'Namespaced' || value.scope === 'Cluster') &&
    isOptionalString(value, 'plural') &&
    isOptionalString(value, 'resource') &&
    (!('folderScoped' in value) || typeof value.folderScoped === 'boolean') &&
    (!('extensions' in value) || isKindExtensions(value.extensions))
  );
}

function isKindExtensions(value: unknown): boolean {
  return isObject(value) && (!('ui' in value) || isKindUI(value.ui));
}

function isKindUI(value: unknown): value is AppManifestKindUI {
  return isObject(value) && Object.keys(UI_STRING_FIELDS).every((key) => isOptionalString(value, key));
}

function isOptionalString(value: object, key: string): boolean {
  return !(key in value) || typeof get(value, key) === 'string';
}

function isAppManifestList(value: unknown): value is AppManifestList {
  return isObject(value) && 'items' in value && Array.isArray(value.items);
}
