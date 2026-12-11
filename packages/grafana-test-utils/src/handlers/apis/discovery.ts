import { HttpResponse, http } from 'msw';

import { getErrorResponse } from '../helpers';

/**
 * The groups and versions that have a handler folder next to this file. The first version is the
 * preferred one, as in a Kubernetes `APIGroup`.
 */
export const SERVED_API_VERSIONS: Readonly<Record<string, readonly string[]>> = {
  'collections.grafana.app': ['v1alpha1'],
  'dashboard.grafana.app': ['v1beta1', 'v2beta1', 'v0alpha1'],
  'folder.grafana.app': ['v1beta1'],
  'iam.grafana.app': ['v0alpha1'],
  'plugins.grafana.app': ['v0alpha1'],
  'preferences.grafana.app': ['v1'],
  'provisioning.grafana.app': ['v0alpha1'],
  'quotas.grafana.app': ['v0alpha1'],
  'scope.grafana.app': ['v0alpha1'],
};

/** A resource one group version serves, keyed in `resources` by `<group>/<version>`. */
export interface ServedAPIResource {
  resource: string;
  kind: string;
  namespaced: boolean;
  verbs: readonly string[];
  subresources?: ReadonlyArray<{ subresource: string; verbs: readonly string[] }>;
}

type ServedAPIVersions = Readonly<Record<string, readonly string[]>>;
type ServedAPIResources = Readonly<Record<string, readonly ServedAPIResource[]>>;

const AGGREGATED_DISCOVERY_CONTENT_TYPE = 'application/json;g=apidiscovery.k8s.io;v=v2;as=APIGroupDiscoveryList';

function toAPIGroup(name: string, versions: readonly string[]) {
  const groupVersions = versions.map((version) => ({ groupVersion: `${name}/${version}`, version }));
  return { kind: 'APIGroup', apiVersion: 'v1', name, versions: groupVersions, preferredVersion: groupVersions[0] };
}

function toAPIResourceList(groupVersion: string, resources: readonly ServedAPIResource[]) {
  const entries = resources.flatMap(({ resource, kind, namespaced, verbs, subresources = [] }) => [
    { name: resource, kind, namespaced, verbs },
    ...subresources.map((sub) => ({ name: `${resource}/${sub.subresource}`, kind, namespaced, verbs: sub.verbs })),
  ]);
  return { kind: 'APIResourceList', apiVersion: 'v1', groupVersion, resources: entries };
}

function toAPIGroupDiscoveryList(served: ServedAPIVersions, resources: ServedAPIResources) {
  const items = Object.entries(served).map(([group, versions]) => ({
    metadata: { name: group },
    versions: versions.map((version) => {
      const responseKind = (kind: string) => ({ group, version, kind });
      const listed = (resources[`${group}/${version}`] ?? []).map(
        ({ resource, kind, namespaced, verbs, subresources }) => ({
          resource,
          responseKind: responseKind(kind),
          scope: namespaced ? 'Namespaced' : 'Cluster',
          verbs,
          ...(subresources && {
            subresources: subresources.map((sub) => ({ ...sub, responseKind: responseKind(kind) })),
          }),
        })
      );
      // Kubernetes leaves out an empty resource list, as for a version that serves routes only.
      return { version, freshness: 'Current', ...(listed.length > 0 && { resources: listed }) };
    }),
  }));
  return { kind: 'APIGroupDiscoveryList', apiVersion: 'apidiscovery.k8s.io/v2', metadata: {}, items };
}

function notFound() {
  return HttpResponse.json(getErrorResponse(`the server could not find the requested resource`, 404), {
    status: 404,
  });
}

function isAggregatedDiscoveryRequest(request: Request): boolean {
  return (request.headers.get('accept') ?? '').includes('as=APIGroupDiscoveryList');
}

/**
 * Handlers for the plain `GET /apis` group list, `GET /apis/<group>/` and `GET /apis/<group>/<version>`,
 * serving only `served`, and for `GET /apis/discovery/v1alpha2/manifests`, listing `manifests`. A group
 * version lists the `resources` under its `<group>/<version>` key, and none by default.
 *
 * The app also asks `/apis` for aggregated discovery. Without `resources`, those requests fall through to
 * other handlers; with them, they get the aggregated list of `served` and `resources`.
 */
export function getAPIDiscoveryHandlers({
  served = SERVED_API_VERSIONS,
  manifests = [],
  resources,
}: {
  served?: ServedAPIVersions;
  manifests?: readonly unknown[];
  resources?: ServedAPIResources;
} = {}) {
  return [
    http.get('/apis/discovery/v1alpha2/manifests', () =>
      HttpResponse.json({
        kind: 'AppManifestList',
        apiVersion: 'apps.grafana.app/v1alpha2',
        metadata: {},
        items: manifests,
      })
    ),

    http.get('/apis', ({ request }) => {
      if (isAggregatedDiscoveryRequest(request)) {
        return (
          resources &&
          HttpResponse.json(toAPIGroupDiscoveryList(served, resources), {
            headers: { 'Content-Type': AGGREGATED_DISCOVERY_CONTENT_TYPE },
          })
        );
      }
      const groups = Object.entries(served).map(([name, versions]) => toAPIGroup(name, versions));
      return HttpResponse.json({ kind: 'APIGroupList', apiVersion: 'v1', groups });
    }),

    http.get('/apis/:group/', ({ params }) => {
      const group = String(params.group);
      const versions = Object.hasOwn(served, group) ? served[group] : undefined;
      if (!versions) {
        return notFound();
      }
      return HttpResponse.json(toAPIGroup(group, versions));
    }),

    http.get('/apis/:group/:version', ({ params }) => {
      const group = String(params.group);
      const version = String(params.version);
      if (!Object.hasOwn(served, group) || !served[group].includes(version)) {
        return notFound();
      }
      const groupVersion = `${group}/${version}`;
      return HttpResponse.json(toAPIResourceList(groupVersion, resources?.[groupVersion] ?? []));
    }),
  ];
}

export default getAPIDiscoveryHandlers();
