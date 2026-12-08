import { deepFreeze } from '../../utils/deepFreeze';

import { entries, field, isOptionalString } from './fields';
import { logAPIDiscoveryWarning } from './logging';
import { getDiscoveryDocument } from './request';
import { type APIResourceInfo } from './types';

const ROOT_URL = '/apis';
const AGGREGATED_DISCOVERY_ACCEPT =
  'application/json;g=apidiscovery.k8s.io;v=v2;as=APIGroupDiscoveryList,application/json;g=apidiscovery.k8s.io;v=v2beta1;as=APIGroupDiscoveryList,application/json';

/** The resources of one group version, plus the verbs of each `<resource>/<subresource>`. */
export interface GroupVersionResources {
  resources: readonly APIResourceInfo[];
  subresourceVerbs: ReadonlyMap<string, readonly string[]>;
}

type ResourceBuilder = Omit<APIResourceInfo, 'subresources'> & { subresources: string[] };

interface APIResourceListEntry {
  name: string;
  kind: string;
  namespaced: boolean;
  verbs: string[];
}

/**
 * A stale version lists the resources the router last knew of. Rejecting with them keeps that answer
 * out of the cache, while callers can still use `resources`.
 */
export class StaleAPIResourcesError extends Error {
  readonly isHandled = true;

  constructor(readonly resources: readonly APIResourceInfo[]) {
    super('API discovery: the aggregated discovery list has a stale version');
    this.name = 'StaleAPIResourcesError';
  }
}

/** Fetches `GET /apis/<group>/<version>`. Resolves `undefined` on a 404. */
export async function fetchAPIResources(group: string, version: string): Promise<GroupVersionResources | undefined> {
  const response = await getDiscoveryDocument(`${ROOT_URL}/${group}/${version}`, isAPIResourceList, {
    notFound: undefined,
  });
  if (!response) {
    return undefined;
  }
  const listed = (response.resources ?? [])
    .map((value) => toAPIResourceListEntry(group, version, value))
    .filter((entry) => entry !== undefined);
  return deepFreeze(toGroupVersionResources(group, version, listed));
}

/** Fetches the aggregated discovery list. Rejects with {@link StaleAPIResourcesError} when a version is stale. */
export async function fetchAllAPIResources(): Promise<readonly APIResourceInfo[]> {
  const response = await getDiscoveryDocument(ROOT_URL, isAPIGroupDiscoveryList, {
    headers: { Accept: AGGREGATED_DISCOVERY_ACCEPT },
  });
  let stale = false;
  const resources = (response.items ?? []).flatMap((groupDiscovery) => {
    const group = field(field(groupDiscovery, 'metadata'), 'name');
    const versions = field(groupDiscovery, 'versions') ?? [];
    if (typeof group !== 'string' || !Array.isArray(versions)) {
      logAPIDiscoveryWarning('API discovery: skipped a malformed API group', { group: String(group) });
      return [];
    }
    return versions.flatMap((versionDiscovery) => {
      const version = field(versionDiscovery, 'version');
      const freshness = field(versionDiscovery, 'freshness');
      // Kubernetes leaves out the fields marked `omitempty` when they are empty, such as `resources` on a
      // version that serves routes only.
      const listed = field(versionDiscovery, 'resources') ?? [];
      if (typeof version !== 'string' || !isOptionalString(freshness) || !Array.isArray(listed)) {
        logAPIDiscoveryWarning('API discovery: skipped a malformed API group version', { group });
        return [];
      }
      stale ||= freshness === 'Stale';
      return listed.map((value) => toAPIResourceDiscovery(group, version, value)).filter((info) => info !== undefined);
    });
  });
  deepFreeze(resources);
  if (stale) {
    throw new StaleAPIResourcesError(resources);
  }
  return resources;
}

// Subresources are listed as entries named `<resource>/<subresource>`.
function toGroupVersionResources(
  group: string,
  version: string,
  listed: APIResourceListEntry[]
): GroupVersionResources {
  const resources = new Map<string, ResourceBuilder>();
  const subresourceVerbs = new Map<string, string[]>();
  for (const { name, kind, namespaced, verbs } of listed.filter((entry) => !entry.name.includes('/'))) {
    resources.set(name, { group, version, resource: name, kind, namespaced, verbs, subresources: [] });
  }
  for (const { name, namespaced, verbs } of listed.filter((entry) => entry.name.includes('/'))) {
    const slash = name.indexOf('/');
    const resource = name.slice(0, slash);
    // Like the Kubernetes conversion to aggregated discovery, an unlisted resource is added without verbs.
    const parent = resources.get(resource) ?? {
      group,
      version,
      resource,
      kind: '',
      namespaced,
      verbs: [],
      subresources: [],
    };
    resources.set(resource, parent);
    parent.subresources.push(name.slice(slash + 1));
    subresourceVerbs.set(name, verbs);
  }
  return { resources: [...resources.values()], subresourceVerbs };
}

function toAPIResourceListEntry(group: string, version: string, value: unknown): APIResourceListEntry | undefined {
  const name = field(value, 'name');
  const kind = field(value, 'kind');
  const namespaced = field(value, 'namespaced');
  const verbs = toVerbs(field(value, 'verbs'));
  if (typeof name !== 'string' || typeof kind !== 'string' || typeof namespaced !== 'boolean' || !verbs) {
    logAPIDiscoveryWarning('API discovery: skipped a malformed API resource', {
      group,
      version,
      resource: String(name),
    });
    return undefined;
  }
  return { name, kind, namespaced, verbs };
}

function toAPIResourceDiscovery(group: string, version: string, value: unknown): APIResourceInfo | undefined {
  const resource = field(value, 'resource');
  const kind = field(field(value, 'responseKind'), 'kind') ?? '';
  const scope = field(value, 'scope');
  const verbs = toVerbs(field(value, 'verbs'));
  const subresources = entries(field(value, 'subresources') ?? [], toSubresourceName);
  if (
    typeof resource !== 'string' ||
    typeof kind !== 'string' ||
    (scope !== 'Namespaced' && scope !== 'Cluster') ||
    !verbs ||
    !subresources
  ) {
    logAPIDiscoveryWarning('API discovery: skipped a malformed API resource', {
      group,
      version,
      resource: String(resource),
    });
    return undefined;
  }
  return { group, version, resource, kind, namespaced: scope === 'Namespaced', verbs, subresources };
}

function toSubresourceName(value: unknown): string | undefined {
  const subresource = field(value, 'subresource');
  return typeof subresource === 'string' && toVerbs(field(value, 'verbs')) ? subresource : undefined;
}

function toVerbs(value: unknown): string[] | undefined {
  return value === null ? [] : entries(value, (verb) => (typeof verb === 'string' ? verb : undefined));
}

function isAPIResourceList(value: unknown): value is { resources: unknown[] | null } {
  return isNullableList(field(value, 'resources'));
}

function isAPIGroupDiscoveryList(value: unknown): value is { items: unknown[] | null } {
  return isNullableList(field(value, 'items'));
}

// Go writes a nil slice as `null`.
function isNullableList(value: unknown): value is unknown[] | null {
  return value === null || Array.isArray(value);
}
