import { config } from '../../../../config';
import { getAPIGroup } from '../../../apiDiscovery/discovery';
import { selectAPIVersion } from '../../../apiDiscovery/versions';
import { getBackendSrv, isFetchError } from '../../../backendSrv';
import { MT_CONNECTIONS_VERSION_UNSUPPORTED } from '../../constants';

import { type DataSourceConnection, type DataSourceConnectionList, type DataSourceResource } from './types';

// The MT source logs its failed requests, and a 404 is an expected answer. Neither must show an error toast.
const REQUEST_OPTIONS = { showErrorAlert: false };

/** The group that lists the connections of every data source. */
export const CONNECTIONS_GROUP = 'datasource.grafana.app';
const CONNECTIONS_SUPPORTED_VERSIONS = ['v0alpha1'];
// Every MT API served this version before discovery, so it is the best guess when discovery cannot answer.
export const LEGACY_MT_API_VERSION = 'v0alpha1';

/** The API group of one data source, and the version to call it in. */
export interface DataSourceGroupVersion {
  group: string;
  version: string;
}

/**
 * The version of the connections group to call, or `undefined` when discovery cannot answer. Rejects
 * when the group is served, but in no version this client can parse.
 */
export async function resolveConnectionsApiVersion(): Promise<string | undefined> {
  const info = await getAPIGroup(CONNECTIONS_GROUP);
  const version = info && selectAPIVersion(info, CONNECTIONS_SUPPORTED_VERSIONS);
  if (info && !version) {
    throw new Error(MT_CONNECTIONS_VERSION_UNSUPPORTED);
  }
  return version;
}

/**
 * The version of a data source group to call, or `undefined` when the group is not served or
 * discovery cannot answer. The plugin's own frontend reads `jsonData`, so the version the plugin
 * promoted wins over any list in core.
 */
export async function resolveDataSourceApiVersion(group: string): Promise<string | undefined> {
  return (await getAPIGroup(group))?.preferredVersion;
}

export interface FetchConnectionsOptions {
  /** Shared by every page request, so a newer fetch with the same id cancels the request in flight. */
  requestId?: string;
  /** Checked before each page. A fetch that a newer one replaced stops and resolves `undefined`. */
  isCurrent?: () => boolean;
}

/** Every connection: the API returns at most 1000 per page, so this follows `metadata.continue`. */
export async function fetchConnections(
  version: string,
  { requestId, isCurrent = () => true }: FetchConnectionsOptions = {}
): Promise<DataSourceConnectionList | undefined> {
  const items: DataSourceConnection[] = [];
  let next: string | undefined;
  do {
    // A page request would cancel the newer fetch's request, because both use the same id.
    if (!isCurrent()) {
      return undefined;
    }
    const params = next ? { continue: next } : undefined;
    const page = await getBackendSrv().get<DataSourceConnectionList>(
      `${getBaseUrl(CONNECTIONS_GROUP, version)}/connections`,
      params,
      requestId,
      REQUEST_OPTIONS
    );
    items.push(...(page.items ?? []));
    next = page.metadata?.continue;
  } while (next);
  return { items };
}

/** Resolves `undefined` on a 404; every other failure rejects with the `FetchError`. */
export async function fetchDataSourceResource(
  { group, version }: DataSourceGroupVersion,
  uid: string
): Promise<DataSourceResource | undefined> {
  try {
    return await getBackendSrv().get<DataSourceResource>(
      `${getBaseUrl(group, version)}/datasources/${encodeURIComponent(uid)}`,
      undefined,
      undefined,
      REQUEST_OPTIONS
    );
  } catch (error) {
    if (isFetchError(error) && error.status === 404) {
      return undefined;
    }
    throw error;
  }
}

function getBaseUrl(group: string, version: string): string {
  return `/apis/${group}/${version}/namespaces/${config.namespace}`;
}
