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

export interface GroupVersionForDiscovery {
  version: string;
}

/** The Kubernetes `APIGroup`, served by `GET /apis/<group>/`. Only the fields discovery reads. */
export interface K8sAPIGroup {
  name: string;
  /** `null` when empty, because Go writes an empty list that way. */
  versions: GroupVersionForDiscovery[] | null;
  preferredVersion?: GroupVersionForDiscovery;
}

/** The Kubernetes `APIGroupList`, served by `GET /apis`. */
export interface K8sAPIGroupList {
  groups: K8sAPIGroup[];
}
