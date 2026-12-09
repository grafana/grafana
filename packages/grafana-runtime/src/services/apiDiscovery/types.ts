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
 * A resource the server serves in one group version, as returned by {@link getAPIResources} and
 * {@link getAllAPIResources}.
 *
 * Important! Not filtered by RBAC, license, feature toggles or installed plugins yet.
 *
 * A simplified Kubernetes discovery entry, so callers don't depend on the Kubernetes format.
 * Kubernetes describes a resource in two shapes, an `APIResourceList` entry and an aggregated
 * `APIResourceDiscovery`, and this one type stands for both: each entry carries its group and
 * version, subresources are folded into their resource, and the scope is a boolean.
 *
 * @alpha
 */
export interface APIResourceInfo {
  /** The group name, such as `dashboard.grafana.app`. */
  readonly group: string;
  /** Such as `v1beta1`. */
  readonly version: string;
  /** The plural name used in URLs, such as `dashboards`. */
  readonly resource: string;
  /** Such as `Dashboard`. Empty when the server doesn't name it. */
  readonly kind: string;
  /** Whether the resource lives in a namespace. `false` for cluster-scoped resources. */
  readonly namespaced: boolean;
  /** The Kubernetes verbs it supports, such as `get`, `list` and `watch`. */
  readonly verbs: readonly string[];
  /** Such as `status`. Empty when the resource has none. */
  readonly subresources: readonly string[];
}

/**
 * What {@link isAPIResourceAvailable} checks.
 *
 * Kubernetes has no type for this question, so it names only what a caller checks: `subresource` and
 * `verb` are optional and narrow the check.
 *
 * @alpha
 */
export interface APIResourceQuery {
  readonly group: string;
  readonly version: string;
  readonly resource: string;
  readonly subresource?: string;
  /** Checked against the subresource's verbs when `subresource` is set, otherwise the resource's. */
  readonly verb?: string;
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
  readonly resource?: string;
  readonly scope: 'Namespaced' | 'Cluster';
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
