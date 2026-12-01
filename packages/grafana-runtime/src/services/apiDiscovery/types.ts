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
  readonly preferredVersion?: string;
}

/** @alpha */
export interface AppManifestVersion {
  readonly name: string;
  readonly kinds?: readonly AppManifestKind[];
}

/** @alpha */
export interface AppManifestKind {
  readonly kind: string;
  readonly plural?: string;
  readonly resource?: string;
  readonly scope: string;
  readonly folderScoped?: boolean;
  readonly extensions?: { readonly ui?: AppManifestKindUI };
}

/**
 * How user interfaces show a kind, from the kind's `extensions.ui` in the manifest.
 *
 * @alpha
 */
export interface AppManifestKindUI {
  /** A Grafana UI icon name. */
  readonly icon?: string;
  /** Path of the page of one object, with `{name}` in place of its name. */
  readonly route?: string;
  /** Path of the page that creates an object of the kind. */
  readonly createRoute?: string;
  /** English name as it reads inside a sentence. */
  readonly label?: string;
  /** The plural of `label`. */
  readonly labelPlural?: string;
}

/** The list served by `GET /apis/discovery/v1alpha2/manifests`. */
export interface AppManifestList {
  items: AppManifest[];
}
