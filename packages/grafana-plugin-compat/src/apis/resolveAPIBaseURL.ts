import { config, resolveAPIBaseURL as stableResolveAPIBaseURL } from '@grafana/runtime';

import { resolveAPIVersion } from './resolveAPIVersion';
import { type ResolveAPIBaseURLOptions } from './types';

/**
 * `/apis/<group>/<version>/namespaces/<namespace>` for the version `resolveAPIVersion` picks, without the
 * namespace when `namespaced: false`. Resolves `undefined` when no version resolves. Never rejects.
 */
export async function resolveAPIBaseURL(
  group: string,
  supported: readonly string[],
  options?: ResolveAPIBaseURLOptions
): Promise<string | undefined> {
  const { includeSubPath = false, ...urlOptions } = options ?? {};
  const url = await resolveURLWithoutSubPath(group, supported, urlOptions);
  // Added here, not forwarded: some hosts' runtime export predates `includeSubPath` and would ignore it.
  // Not `locationUtil.assureBaseUrl()`: with Grafana under `/apis` it would take the URL as already prefixed.
  return url && includeSubPath ? `${config.appSubUrl}${url}` : url;
}

async function resolveURLWithoutSubPath(
  group: string,
  supported: readonly string[],
  { namespaced = true }: Omit<ResolveAPIBaseURLOptions, 'includeSubPath'>
): Promise<string | undefined> {
  if (typeof stableResolveAPIBaseURL === 'function') {
    return stableResolveAPIBaseURL(group, supported, { namespaced });
  }

  const version = await resolveAPIVersion(group, supported);
  if (!version) {
    return undefined;
  }
  const base = `/apis/${group}/${version}`;
  return namespaced ? `${base}/namespaces/${config.namespace}` : base;
}
