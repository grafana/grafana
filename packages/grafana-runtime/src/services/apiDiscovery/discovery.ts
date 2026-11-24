import { isObject } from '@grafana/data';

import { getCachedPromise, invalidateCachedPromise, replaceCachedPromise } from '../../utils/getCachedPromise';

import { entries, field, hasList } from './fields';
import { logAPIDiscoveryWarning } from './logging';
import { invalidateAppManifests } from './manifests';
import { getDiscoveryDocument } from './request';
import { type APIGroupInfo } from './types';

/** `unknown` means discovery could not answer. It is never cached, so the next caller asks again. */
export type Outcome<T> = { kind: 'known'; value: T } | { kind: 'unknown' };

type GroupsByName = ReadonlyMap<string, APIGroupInfo>;

const ROOT_URL = '/apis';
const ROOT_CACHE_KEY = 'grafana-runtime:api-discovery:root';
const UNKNOWN: Outcome<never> = { kind: 'unknown' };
// A DNS subdomain, as Kubernetes requires for group names. The name ends up in a URL path.
const GROUP_NAME_PATTERN = /^[a-z0-9]([-a-z0-9]*[a-z0-9])?(\.[a-z0-9]([-a-z0-9]*[a-z0-9])?)*$/;

// Groups with a pending or cached group-endpoint answer, and the request that answers them. Lookups for
// them skip `/apis`, so a broken root endpoint isn't retried on every call, and invalidation uses them
// to find their cache entries.
const groupsFromFallback = new Map<string, Promise<APIGroupInfo | undefined>>();

/**
 * Returns the versions the server serves for an `/apis` group, such as `dashboard.grafana.app`.
 * Answers are cached until {@link invalidateAPIDiscovery} or a page reload.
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
  const outcome = await getAPIGroupOutcome(group);
  return outcome.kind === 'known' ? outcome.value : undefined;
}

/**
 * Like {@link getAPIGroup}, but tells a group the server does not serve (`known` with `undefined`)
 * apart from discovery that could not answer (`unknown`).
 *
 * @internal
 */
export async function getAPIGroupOutcome(group: string): Promise<Outcome<APIGroupInfo | undefined>> {
  const outcome = await findAPIGroup(group);
  // A copy, so a caller changing it can't change the answer for other callers, plugins included.
  return outcome.kind === 'known' ? { kind: 'known', value: structuredClone(outcome.value) } : outcome;
}

async function findAPIGroup(group: string): Promise<Outcome<APIGroupInfo | undefined>> {
  if (!GROUP_NAME_PATTERN.test(group)) {
    logAPIDiscoveryWarning('API discovery: not a valid API group name, such as dashboard.grafana.app', { group });
    return { kind: 'known', value: undefined };
  }

  if (groupsFromFallback.has(group)) {
    return getAPIGroupFromFallback(group);
  }

  try {
    const groups = await getCachedPromise(fetchAPIGroupList, { cacheKey: ROOT_CACHE_KEY });
    return { kind: 'known', value: groups.get(group) };
  } catch {
    return getAPIGroupFromFallback(group);
  }
}

/**
 * Forgets every cached discovery answer, app manifests included, so the next call asks the server again. Call it after
 * something changes which groups the server serves, such as installing or removing an app plugin.
 *
 * @alpha
 */
export function invalidateAPIDiscovery(): void {
  invalidateAPIGroups();
  invalidateAppManifests();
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
 * It resets the groups only: app manifests from `setAppManifestsForTesting()` stay.
 *
 * @internal
 */
export function setAPIDiscoveryForTesting(groups: readonly APIGroupInfo[]): void {
  if (process.env.NODE_ENV !== 'test') {
    throw new Error('setAPIDiscoveryForTesting function can only be called from tests.');
  }

  invalidateAPIGroups();
  // A copy, so changing `groups` afterwards doesn't change the answers.
  replaceCachedPromise(ROOT_CACHE_KEY, new Map(structuredClone(groups).map((info) => [info.group, info])));
}

function groupCacheKey(group: string): string {
  return `grafana-runtime:api-discovery:group:${group}`;
}

async function getAPIGroupFromFallback(group: string): Promise<Outcome<APIGroupInfo | undefined>> {
  const request = getCachedPromise(() => fetchAPIGroup(group), { cacheKey: groupCacheKey(group) });
  groupsFromFallback.set(group, request);
  try {
    return { kind: 'known', value: await request };
  } catch {
    // A newer request may answer the group by now, after an invalidation. Removing the group would
    // hide that request's cache entry from the next invalidation.
    if (groupsFromFallback.get(group) === request) {
      groupsFromFallback.delete(group);
    }
    return UNKNOWN;
  }
}

async function fetchAPIGroupList(): Promise<GroupsByName> {
  const { groups } = await getDiscoveryDocument(ROOT_URL, hasList('groups'));
  const infos = groups.map(toAPIGroupInfo).filter((info) => info !== undefined);
  return new Map(infos.map((info) => [info.group, info]));
}

async function fetchAPIGroup(group: string): Promise<APIGroupInfo | undefined> {
  const response = await getDiscoveryDocument(`${ROOT_URL}/${group}/`, isAPIGroup, { notFound: undefined });
  return response && toAPIGroupInfo(response);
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
