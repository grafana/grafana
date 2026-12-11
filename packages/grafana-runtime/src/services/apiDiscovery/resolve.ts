import { config } from '../../config';
import { getNamespace } from '../pluginUtils';

import { getAPIGroup } from './discovery';
import { selectAPIVersion } from './versions';

/**
 * @alpha
 */
export interface ResolveAPIBaseURLOptions {
  /** Whether the URL ends in the current namespace. Set `false` for cluster-scoped resources. Defaults to `true`. */
  namespaced?: boolean;
  /**
   * Whether the URL starts with the sub-path Grafana runs under (for example `/grafana`), for a
   * plain `fetch` or another HTTP client that doesn't add it. Defaults to `false`.
   *
   * Leave it off with `getBackendSrv()` and the clients built on it: they add the sub-path
   * themselves, so a URL that already includes it is requested with the sub-path twice.
   */
  includeSubPath?: boolean;
}

/**
 * Picks the version of `group` to call from the versions in `supported`: the server's preferred
 * version if `supported` lists it, otherwise the most stable version both sides have (`v1`, then
 * `v1beta1`, then `v1alpha1`). It never returns a version that `supported` doesn't list.
 *
 * Resolves `undefined` when the group is not served, when there is no version in common, or when
 * discovery can't answer (see {@link getAPIGroup}). The fallback is up to the caller.
 *
 * Important! Not filtered by RBAC, license, feature toggles or installed plugins yet (see
 * {@link getAPIGroup}).
 *
 * @alpha
 */
export async function resolveAPIVersion<V extends string>(
  group: string,
  supported: readonly V[]
): Promise<V | undefined> {
  const info = await getAPIGroup(group);
  return info ? selectAPIVersion(info, supported) : undefined;
}

/**
 * Like {@link resolveAPIVersion}, but resolves the base URL to call:
 * `/apis/<group>/<version>/namespaces/<namespace>` for the current namespace, or
 * `/apis/<group>/<version>` with `{ namespaced: false }`. Resolves `undefined` when no version resolves.
 *
 * Important! Not filtered by RBAC, license, feature toggles or installed plugins yet (see
 * {@link getAPIGroup}).
 *
 * By default the URL doesn't include the sub-path Grafana runs under, because `getBackendSrv()` adds
 * it. With a plain `fetch`, pass `{ includeSubPath: true }`.
 *
 * @example
 * ```ts
 * const baseURL = await resolveAPIBaseURL('dashboard.grafana.app', ['v1beta1', 'v2beta1']);
 * if (!baseURL) {
 *   // Not served or unknown: use the legacy API instead.
 * }
 * ```
 *
 * @example
 * ```ts
 * const baseURL = await resolveAPIBaseURL('dashboard.grafana.app', ['v1beta1'], { includeSubPath: true });
 * if (baseURL) {
 *   await fetch(`${baseURL}/dashboards`);
 * }
 * ```
 *
 * @alpha
 */
export async function resolveAPIBaseURL(
  group: string,
  supported: readonly string[],
  { namespaced = true, includeSubPath = false }: ResolveAPIBaseURLOptions = {}
): Promise<string | undefined> {
  const version = await resolveAPIVersion(group, supported);
  if (!version) {
    return undefined;
  }
  const base = `/apis/${group}/${version}`;
  const url = namespaced ? `${base}/namespaces/${getNamespace()}` : base;
  // Not `locationUtil.assureBaseUrl()`: it takes a URL that starts with the sub-path as already
  // prefixed, so with Grafana under `/apis` it would leave the sub-path out.
  return includeSubPath ? `${config.appSubUrl}${url}` : url;
}
