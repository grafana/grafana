/**
 * An `/apis` group the server serves, as returned by {@link getAPIGroup}.
 *
 * Important! Not filtered by RBAC, license, feature toggles or installed plugins yet.
 *
 * A simplified Kubernetes `APIGroup`, so callers don't depend on the Kubernetes format: versions are
 * plain strings, and `preferredVersion` is always set.
 *
 * @alpha
 */
export interface APIGroupInfo {
  /** The group name, such as `dashboard.grafana.app`. */
  readonly group: string;
  /** In the order the server lists them, which is its order of preference. */
  readonly versions: readonly string[];
  /** The version the server prefers. One of `versions`. */
  readonly preferredVersion: string;
}

/**
 * An app-sdk `apps.grafana.app/v1alpha2` AppManifest, as returned by {@link getAppManifests}. Only the
 * fields callers read.
 *
 * @alpha
 */
export interface AppManifest {
  readonly spec: AppManifestSpec;
}

/** @alpha */
export interface AppManifestSpec {
  readonly appName: string;
  readonly group: string;
  readonly versions: readonly AppManifestVersion[];
}

/** @alpha */
export interface AppManifestVersion {
  readonly name: string;
  readonly kinds: readonly AppManifestKind[];
}

/** @alpha */
export interface AppManifestKind {
  readonly kind: string;
  readonly plural?: string;
  readonly scope: 'Namespaced' | 'Cluster';
}
