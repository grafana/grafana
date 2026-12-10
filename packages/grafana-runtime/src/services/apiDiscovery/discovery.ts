import { isObject } from '@grafana/data';

import { deepFreeze } from '../../utils/deepFreeze';
import { getCachedPromise, invalidateCachedPromise, replaceCachedPromise } from '../../utils/getCachedPromise';

import { entries, field, hasList } from './fields';
import { logAPIDiscoveryWarning } from './logging';
import { invalidateAppManifests } from './manifests';
import { getDiscoveryDocument } from './request';
import {
  fetchAllAPIResources,
  fetchAPIResources,
  type GroupVersionResources,
  StaleAPIResourcesError,
} from './resources';
import { type APIGroupInfo, type APIResourceInfo, type APIResourceQuery } from './types';

type GroupsByName = ReadonlyMap<string, APIGroupInfo>;

const ROOT_URL = '/apis';
const ROOT_CACHE_KEY = 'grafana-runtime:api-discovery:root';
const ALL_RESOURCES_CACHE_KEY = 'grafana-runtime:api-discovery:all-resources';
// A DNS subdomain, as Kubernetes requires for group names. The name ends up in a URL path.
const GROUP_NAME_PATTERN = /^[a-z0-9]([-a-z0-9]*[a-z0-9])?(\.[a-z0-9]([-a-z0-9]*[a-z0-9])?)*$/;

// Groups with a pending or cached group-endpoint answer, and the request that answers them. Lookups for
// them skip `/apis`, so a broken root endpoint isn't retried on every call, and invalidation uses them
// to find their cache entries.
const groupsFromFallback = new Map<string, Promise<APIGroupInfo | undefined>>();

// Group versions with a pending or cached resource list, so invalidation can find their cache entries.
const resourceCacheKeys = new Set<string>();

/**
 * Returns the versions the server serves for an `/apis` group, such as `dashboard.grafana.app`.
 * Answers are cached until {@link invalidateAPIDiscovery} or a page reload, and every call until then returns
 * the same frozen object: copy it before changing it, e.g. `[...info.versions].sort()`.
 *
 * Resolves `undefined`, without telling the two apart, when the group is:
 * - **Not served**: the server doesn't list it. Cached like any other answer.
 * - **Unknown**: there is no user session (e.g. a public dashboard), or the request failed or timed
 *   out. Not cached, so the next call asks again.
 *
 * It never rejects or shows an error. What to do on `undefined`, such as calling a legacy API, is up
 * to the caller.
 *
 * Important! It isn't filtered by RBAC, license, feature toggles or installed plugins, so a served
 * group can still be unusable for the current user or instance. Later versions may add these filters,
 * so a group served today may then resolve `undefined` for some users.
 *
 * @alpha
 */
export async function getAPIGroup(group: string): Promise<APIGroupInfo | undefined> {
  if (!GROUP_NAME_PATTERN.test(group)) {
    logAPIDiscoveryWarning('API discovery: not a valid API group name, such as dashboard.grafana.app', { group });
    return undefined;
  }

  if (groupsFromFallback.has(group)) {
    return getAPIGroupFromFallback(group);
  }

  try {
    const groups = await getCachedPromise(fetchAPIGroupList, { cacheKey: ROOT_CACHE_KEY });
    return groups.get(group);
  } catch {
    return getAPIGroupFromFallback(group);
  }
}

/**
 * Returns the resources the server serves in one version of an `/apis` group, such as
 * `('dashboard.grafana.app', 'v1beta1')`. Each subresource is listed under its resource.
 * Answers are cached until {@link invalidateAPIDiscovery} or a page reload, and every call until then returns
 * the same frozen array: copy it before changing it, e.g. `[...resources].sort()`.
 *
 * Resolves `undefined` when the group version is not served (cached) or when the answer is unknown
 * (not cached), as for {@link getAPIGroup}. Only a version that {@link getAPIGroup} lists is
 * requested, from `GET /apis/<group>/<version>`. A malformed resource is skipped, so it doesn't hide
 * the others.
 *
 * It never rejects or shows an error.
 *
 * Important! It isn't filtered by RBAC, license, feature toggles or installed plugins, so a served
 * resource can still be unusable for the current user or instance.
 *
 * @alpha
 */
export async function getAPIResources(group: string, version: string): Promise<readonly APIResourceInfo[] | undefined> {
  return (await findGroupVersionResources(group, version))?.resources;
}

/**
 * Whether the server serves `resource` in the group version, and `subresource` and `verb` when
 * given. Uses {@link getAPIResources}, so it resolves `false` both when they are not served and when
 * the answer is unknown.
 *
 * Only registered subresources are listed. Custom routes, such as an app plugin's `proxy`, `health`
 * and `resources`, are not, so this resolves `false` for them.
 *
 * Important! It isn't filtered by RBAC, license, feature toggles or installed plugins, so a request
 * can still fail with a 403.
 *
 * @example
 * ```ts
 * const canWatch = await isAPIResourceAvailable({
 *   group: 'dashboard.grafana.app',
 *   version: 'v1beta1',
 *   resource: 'dashboards',
 *   verb: 'watch',
 * });
 * ```
 *
 * @alpha
 */
export async function isAPIResourceAvailable({
  group,
  version,
  resource,
  subresource,
  verb,
}: APIResourceQuery): Promise<boolean> {
  const served = await findGroupVersionResources(group, version);
  const info = served?.resources.find((candidate) => candidate.resource === resource);
  if (!served || !info) {
    return false;
  }

  if (subresource === undefined) {
    return verb === undefined || info.verbs.includes(verb);
  }
  const subresourceVerbs = served.subresourceVerbs.get(`${resource}/${subresource}`);
  return subresourceVerbs !== undefined && (verb === undefined || subresourceVerbs.includes(verb));
}

/**
 * Returns the resources of every group version the server serves, preferred or not, from the
 * aggregated discovery list at `GET /apis`. Filter by `group` and `version` as needed.
 * Answers are cached until {@link invalidateAPIDiscovery} or a page reload, and every call until then returns
 * the same frozen array: copy it before changing it, e.g. `[...resources].sort()`.
 *
 * Resolves `undefined` when the answer is unknown (not cached), as for {@link getAPIGroup}. When the
 * server lists a version as stale, it resolves the resources the server last knew of, without caching
 * them, so the next call asks again and returns a new array. A malformed resource is skipped, so it
 * doesn't hide the others.
 *
 * It never rejects or shows an error.
 *
 * Important! It isn't filtered by RBAC, license, feature toggles or installed plugins, so a served
 * resource can still be unusable for the current user or instance.
 *
 * @alpha
 */
export async function getAllAPIResources(): Promise<readonly APIResourceInfo[] | undefined> {
  try {
    return await getCachedPromise(fetchAllAPIResources, { cacheKey: ALL_RESOURCES_CACHE_KEY });
  } catch (error) {
    return error instanceof StaleAPIResourcesError ? error.resources : undefined;
  }
}

/**
 * Forgets every cached discovery answer, resources and app manifests included, so the next call asks
 * the server again. Call it after something changes which groups or resources the server serves, such
 * as installing or removing an app plugin.
 *
 * @alpha
 */
export function invalidateAPIDiscovery(): void {
  invalidateAPIGroups();
  invalidateAPIResources();
  invalidateAppManifests();
}

function invalidateAPIResources(): void {
  invalidateCachedPromise(ALL_RESOURCES_CACHE_KEY);
  for (const cacheKey of resourceCacheKeys) {
    invalidateCachedPromise(cacheKey);
  }
  resourceCacheKeys.clear();
}

function invalidateAPIGroups(): void {
  invalidateCachedPromise(ROOT_CACHE_KEY);
  for (const group of groupsFromFallback.keys()) {
    invalidateCachedPromise(groupCacheKey(group));
  }
  groupsFromFallback.clear();
}

/**
 * Makes discovery answer from `groups` without requests or a session, until `invalidateAPIDiscovery()`.
 * It resets the groups and their resources only: app manifests from `setAppManifestsForTesting()` stay.
 *
 * @internal
 */
export function setAPIDiscoveryForTesting(groups: readonly APIGroupInfo[]): void {
  if (process.env.NODE_ENV !== 'test') {
    throw new Error('setAPIDiscoveryForTesting function can only be called from tests.');
  }

  invalidateAPIGroups();
  invalidateAPIResources();
  // A copy, so the caller's objects stay unfrozen and changing them later doesn't change the answers.
  const infos = deepFreeze(structuredClone(groups));
  replaceCachedPromise(ROOT_CACHE_KEY, new Map(infos.map((info) => [info.group, info])));
}

function groupCacheKey(group: string): string {
  return `grafana-runtime:api-discovery:group:${group}`;
}

async function findGroupVersionResources(group: string, version: string): Promise<GroupVersionResources | undefined> {
  // Checking the group first keeps unserved versions, and anything unsafe in a URL, from being requested.
  const info = await getAPIGroup(group);
  if (!info?.versions.includes(version)) {
    return undefined;
  }

  const cacheKey = `grafana-runtime:api-discovery:resources:${group}/${version}`;
  resourceCacheKeys.add(cacheKey);
  try {
    return await getCachedPromise(() => fetchAPIResources(group, version), { cacheKey });
  } catch {
    return undefined;
  }
}

async function getAPIGroupFromFallback(group: string): Promise<APIGroupInfo | undefined> {
  const request = getCachedPromise(() => fetchAPIGroup(group), { cacheKey: groupCacheKey(group) });
  groupsFromFallback.set(group, request);
  try {
    return await request;
  } catch {
    // A newer request may answer the group by now, after an invalidation. Removing the group would
    // hide that request's cache entry from the next invalidation.
    if (groupsFromFallback.get(group) === request) {
      groupsFromFallback.delete(group);
    }
    return undefined;
  }
}

async function fetchAPIGroupList(): Promise<GroupsByName> {
  const { groups } = await getDiscoveryDocument(ROOT_URL, hasList('groups'));
  const infos = deepFreeze(groups.map(toAPIGroupInfo).filter((info) => info !== undefined));
  return new Map(infos.map((info) => [info.group, info]));
}

async function fetchAPIGroup(group: string): Promise<APIGroupInfo | undefined> {
  const response = await getDiscoveryDocument(`${ROOT_URL}/${group}/`, isAPIGroup, { notFound: undefined });
  return response && deepFreeze(toAPIGroupInfo(response));
}

// Skips a malformed group instead of rejecting the response, so one bad entry doesn't hide the other groups.
function toAPIGroupInfo(value: unknown): APIGroupInfo | undefined {
  const group = field(value, 'name');
  const versions = entries(field(value, 'versions') ?? [], toVersion);
  if (typeof group !== 'string' || !versions) {
    logAPIDiscoveryWarning('API discovery: skipped a malformed API group', { group: String(group) });
    return undefined;
  }
  if (versions.length === 0) {
    return undefined;
  }
  // Kubernetes lists versions in order of preference, so the first one stands in for a missing preferredVersion.
  const preferred = toVersion(field(value, 'preferredVersion'));
  return { group, versions, preferredVersion: versions.find((version) => version === preferred) ?? versions[0] };
}

function toVersion(value: unknown): string | undefined {
  const version = field(value, 'version');
  return typeof version === 'string' ? version : undefined;
}

function isAPIGroup(value: unknown): value is object {
  const versions = field(value, 'versions');
  return isObject(value) && (versions === null || Array.isArray(versions));
}
