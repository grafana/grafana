/** Declared here because `@grafana/runtime` lacks it on older supported hosts. */
export interface APIGroupInfo {
  /** The group name, such as `dashboard.grafana.app`. */
  readonly group: string;
  /** In the order the server lists them, which is its order of preference. */
  readonly versions: readonly string[];
  /** The version the server prefers. One of `versions`. */
  readonly preferredVersion: string;
}

/** Declared here because `@grafana/runtime` lacks it on older supported hosts. */
export interface ResolveAPIBaseURLOptions {
  /** Whether the URL ends in the current namespace. Set `false` for cluster-scoped resources. Defaults to `true`. */
  namespaced?: boolean;
  /**
   * Whether the URL starts with the sub-path Grafana runs under, for a plain `fetch` or another client that
   * doesn't add it. Leave it off with `getBackendSrv()`, which adds it itself. Defaults to `false`.
   */
  includeSubPath?: boolean;
}
