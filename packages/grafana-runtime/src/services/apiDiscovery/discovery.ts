import { lastValueFrom, timeout, TimeoutError } from 'rxjs';

import { isObject } from '@grafana/data';

import {
  getCachedPromise,
  getFetchErrorContext,
  invalidateCachedPromise,
  replaceCachedPromise,
} from '../../utils/getCachedPromise';
import { getBackendSrv, isFetchError } from '../backendSrv';
import { isSignedInOrAnonymous, NoUserSessionError } from '../user';

import { logAPIDiscoveryError, logAPIDiscoveryWarning } from './logging';
import { type GroupVersionForDiscovery, type K8sAPIGroup, type K8sAPIGroupList, type APIGroupInfo } from './types';

type GroupsByName = ReadonlyMap<string, APIGroupInfo>;

/** A discovery request that takes longer counts as unknown, so callers are never held up for long. */
export const API_DISCOVERY_TIMEOUT_MS = 5_000;

const ROOT_URL = '/apis';
const ROOT_CACHE_KEY = 'grafana-runtime:api-discovery:root';
// A DNS subdomain, as Kubernetes requires for group names. The name ends up in a URL path.
const GROUP_NAME_PATTERN = /^[a-z0-9]([-a-z0-9]*[a-z0-9])?(\.[a-z0-9]([-a-z0-9]*[a-z0-9])?)*$/;

// Groups with a pending or cached group-endpoint answer, and the request that answers them. Lookups for
// them skip `/apis`, so a broken root endpoint isn't retried on every call, and invalidation uses them
// to find their cache entries.
const groupsFromFallback = new Map<string, Promise<APIGroupInfo | undefined>>();

/**
 * Rejects the cached request after the failure is logged with its URL and reason. The rejection keeps
 * the unknown answer out of the cache, and `isHandled` stops `getCachedPromise` from logging it again.
 */
class DiscoveryRequestError extends Error {
  readonly isHandled = true;

  constructor(url: string, cause: unknown) {
    super(`API discovery: request to ${url} failed`, { cause });
    this.name = 'DiscoveryRequestError';
  }
}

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
  // A copy, so a caller changing it can't change the answer for other callers, plugins included.
  return structuredClone(await findAPIGroup(group));
}

async function findAPIGroup(group: string): Promise<APIGroupInfo | undefined> {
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
 * Forgets every cached discovery answer, so the next call asks the server again. Call it after
 * something changes which groups the server serves, such as installing or removing an app plugin.
 *
 * @alpha
 */
export function invalidateAPIDiscovery(): void {
  invalidateCachedPromise(ROOT_CACHE_KEY);
  for (const group of groupsFromFallback.keys()) {
    invalidateCachedPromise(groupCacheKey(group));
  }
  groupsFromFallback.clear();
}

/**
 * Makes discovery answer from `groups` without requests or a session, until `invalidateAPIDiscovery()`.
 *
 * @internal
 */
export function setAPIDiscoveryForTesting(groups: readonly APIGroupInfo[]): void {
  if (process.env.NODE_ENV !== 'test') {
    throw new Error('setAPIDiscoveryForTesting function can only be called from tests.');
  }

  invalidateAPIDiscovery();
  // A copy, so changing `groups` afterwards doesn't change the answers.
  replaceCachedPromise(ROOT_CACHE_KEY, new Map(structuredClone(groups).map((info) => [info.group, info])));
}

function groupCacheKey(group: string): string {
  return `grafana-runtime:api-discovery:group:${group}`;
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
  if (!isSignedInOrAnonymous()) {
    throw new NoUserSessionError();
  }

  try {
    const response = await getWithTimeout(ROOT_URL);
    if (!isK8sAPIGroupList(response)) {
      throw new Error('API discovery: the response is not an APIGroupList');
    }

    const infos = response.groups.map(toAPIGroupInfo).filter((info) => info !== undefined);
    return new Map(infos.map((info) => [info.group, info]));
  } catch (error) {
    throw logRequestFailure(ROOT_URL, error);
  }
}

async function fetchAPIGroup(group: string): Promise<APIGroupInfo | undefined> {
  if (!isSignedInOrAnonymous()) {
    throw new NoUserSessionError();
  }

  const url = `${ROOT_URL}/${group}/`;
  try {
    const response = await getWithTimeout(url);
    if (!isK8sAPIGroup(response)) {
      throw new Error('API discovery: the response is not an APIGroup');
    }
    return toAPIGroupInfo(response);
  } catch (error) {
    if (isFetchError(error) && error.status === 404) {
      return undefined;
    }
    throw logRequestFailure(url, error);
  }
}

async function getWithTimeout(url: string): Promise<unknown> {
  // On the deadline, `timeout` errors and unsubscribes, which cancels the request.
  const { data } = await lastValueFrom(
    getBackendSrv()
      .fetch<unknown>({ url, method: 'GET', showErrorAlert: false, validatePath: true })
      .pipe(timeout(API_DISCOVERY_TIMEOUT_MS))
  );
  return data;
}

function logRequestFailure(url: string, error: unknown): DiscoveryRequestError {
  const timedOut = error instanceof TimeoutError;
  logAPIDiscoveryError('API discovery: request failed', error, {
    ...getFetchErrorContext(error),
    url,
    reason: timedOut ? 'timeout' : 'error',
  });
  return new DiscoveryRequestError(url, error);
}

// Skips a malformed group instead of rejecting the response, so one bad entry doesn't hide the other groups.
function toAPIGroupInfo(apiGroup: K8sAPIGroup): APIGroupInfo | undefined {
  const entries: unknown[] = apiGroup.versions ?? [];
  if (typeof apiGroup.name !== 'string' || !entries.every(isGroupVersion)) {
    logAPIDiscoveryWarning('API discovery: skipped a malformed API group', { group: String(apiGroup.name) });
    return undefined;
  }

  const versions = entries.map(({ version }) => version);
  if (versions.length === 0) {
    return undefined;
  }
  // Kubernetes lists versions in order of preference, so the first one stands in for a missing preferredVersion.
  const preferredVersion = versions.find((version) => version === apiGroup.preferredVersion?.version) ?? versions[0];
  return { group: apiGroup.name, versions, preferredVersion };
}

function isGroupVersion(value: unknown): value is GroupVersionForDiscovery {
  return isObject(value) && 'version' in value && typeof value.version === 'string';
}

// Only the top level is checked here. `toAPIGroupInfo` checks each group.
function isK8sAPIGroupList(value: unknown): value is K8sAPIGroupList {
  return isObject(value) && 'groups' in value && Array.isArray(value.groups);
}

function isK8sAPIGroup(value: unknown): value is K8sAPIGroup {
  return isObject(value) && 'versions' in value && (value.versions === null || Array.isArray(value.versions));
}
