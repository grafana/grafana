import { lastValueFrom, timeout } from 'rxjs';

import { isObject } from '@grafana/data';
import { config, getAPIGroup as stableGetAPIGroup, getBackendSrv } from '@grafana/runtime';

import { type APIGroupInfo } from './types';

// The host service's timeout: a slower request counts as unknown, so callers are never held up for long.
const API_DISCOVERY_TIMEOUT_MS = 5_000;

// A DNS subdomain, as Kubernetes requires for group names. The name ends up in a URL path.
const GROUP_NAME_PATTERN = /^[a-z0-9]([-a-z0-9]*[a-z0-9])?(\.[a-z0-9]([-a-z0-9]*[a-z0-9])?)*$/;

const inFlight = new Map<string, Promise<APIGroupInfo | undefined>>();

/**
 * Returns the versions the server serves for an `/apis` group, such as `dashboard.grafana.app`.
 * Resolves `undefined` when the group isn't served or discovery can't answer. Never rejects.
 */
export async function getAPIGroup(group: string): Promise<APIGroupInfo | undefined> {
  if (typeof stableGetAPIGroup === 'function') {
    return stableGetAPIGroup(group);
  }

  return backwardsCompatibleGetAPIGroup(group);
}

// Unlike the host service, this caches nothing: without the host there is nothing to invalidate it
// when plugins are installed, so only concurrent calls share a request.
function backwardsCompatibleGetAPIGroup(group: string): Promise<APIGroupInfo | undefined> {
  if (!GROUP_NAME_PATTERN.test(group) || !hasUserSession()) {
    return Promise.resolve(undefined);
  }

  const existing = inFlight.get(group);
  if (existing) {
    return existing;
  }

  const request = fetchAPIGroup(group).finally(() => inFlight.delete(group));
  inFlight.set(group, request);
  return request;
}

// `/apis` needs a signed-in or anonymous user, both of which have an org role.
function hasUserSession(): boolean {
  return Boolean(config.bootData.user?.orgRole);
}

async function fetchAPIGroup(group: string): Promise<APIGroupInfo | undefined> {
  try {
    // On the deadline, `timeout` errors and unsubscribes, which cancels the request.
    const { data } = await lastValueFrom(
      getBackendSrv()
        .fetch<unknown>({ url: `/apis/${group}/`, method: 'GET', showErrorAlert: false, validatePath: true })
        .pipe(timeout(API_DISCOVERY_TIMEOUT_MS))
    );
    return toAPIGroupInfo(data);
  } catch {
    return undefined;
  }
}

function toAPIGroupInfo(value: unknown): APIGroupInfo | undefined {
  const group = field(value, 'name');
  const versions = toVersions(field(value, 'versions') ?? []);
  if (typeof group !== 'string' || !versions?.length) {
    return undefined;
  }
  // Kubernetes lists versions in order of preference, so the first one stands in for a missing preferredVersion.
  const preferred = toVersion(field(value, 'preferredVersion'));
  // Frozen like the host's answers, since callers sharing a request get the same object.
  return Object.freeze({
    group,
    versions: Object.freeze(versions),
    preferredVersion: versions.find((version) => version === preferred) ?? versions[0],
  });
}

function toVersions(value: unknown): string[] | undefined {
  if (!Array.isArray(value)) {
    return undefined;
  }
  const versions = value.map(toVersion);
  return versions.every((version): version is string => version !== undefined) ? versions : undefined;
}

function toVersion(value: unknown): string | undefined {
  const version = field(value, 'version');
  return typeof version === 'string' ? version : undefined;
}

function field(value: unknown, key: string): unknown {
  return isObject(value) ? Reflect.get(value, key) : undefined;
}
