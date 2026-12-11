import { getResponse } from 'msw';
import { readdirSync } from 'node:fs';
import { join } from 'node:path';

import { getAPIDiscoveryHandlers, SERVED_API_VERSIONS } from './discovery';

// The handlers use relative paths, which MSW resolves against the page in jsdom. The package tests
// run in Node, so the origin is passed explicitly.
const ORIGIN = 'http://localhost';

const AGGREGATED_ACCEPT =
  'application/json;g=apidiscovery.k8s.io;v=v2;as=APIGroupDiscoveryList,application/json;g=apidiscovery.k8s.io;v=v2beta1;as=APIGroupDiscoveryList,application/json';

function request(path: string, init?: RequestInit, handlers = getAPIDiscoveryHandlers()) {
  return getResponse(handlers, new Request(`${ORIGIN}${path}`, init), { baseUrl: ORIGIN });
}

function listDirectories(path: string): string[] {
  return readdirSync(path, { withFileTypes: true })
    .filter((entry) => entry.isDirectory())
    .map((entry) => entry.name)
    .sort();
}

// Folders next to the group folders can hold shared helpers (e.g. `kindSearch`). API group names
// always contain a dot, which tells the two apart.
function isAPIGroupFolder(name: string): boolean {
  return name.includes('.');
}

describe('API discovery handlers', () => {
  it('serve every group and version that has a handler folder', () => {
    const fromFolders = Object.fromEntries(
      listDirectories(__dirname)
        .filter(isAPIGroupFolder)
        .map((group) => [group, listDirectories(join(__dirname, group))])
    );
    const served = Object.fromEntries(
      Object.entries(SERVED_API_VERSIONS).map(([group, versions]) => [group, [...versions].sort()])
    );

    expect(served).toEqual(fromFolders);
  });

  it('answer GET /apis with an APIGroupList', async () => {
    const body = await (await request('/apis'))?.json();

    expect(body.kind).toBe('APIGroupList');
    expect(body.groups).toContainEqual({
      kind: 'APIGroup',
      apiVersion: 'v1',
      name: 'dashboard.grafana.app',
      versions: SERVED_API_VERSIONS['dashboard.grafana.app'].map((version) => ({
        groupVersion: `dashboard.grafana.app/${version}`,
        version,
      })),
      preferredVersion: { groupVersion: 'dashboard.grafana.app/v1beta1', version: 'v1beta1' },
    });
  });

  it('answer GET /apis/<group>/ with the APIGroup', async () => {
    const body = await (await request('/apis/folder.grafana.app/'))?.json();

    expect(body).toMatchObject({
      kind: 'APIGroup',
      name: 'folder.grafana.app',
      preferredVersion: { version: 'v1beta1' },
    });
  });

  it('answer 404 for a group that is not served', async () => {
    const response = await request('/apis/annotation.grafana.app/');

    expect(response?.status).toBe(404);
  });

  it.each(['constructor', '__proto__', 'toString'])('answer 404 for the object prototype key %s', async (key) => {
    const response = await request(`/apis/${key}/`);

    expect(response?.status).toBe(404);
  });

  it('leave aggregated discovery requests to other handlers when given no resources', async () => {
    await expect(request('/apis', { headers: { Accept: AGGREGATED_ACCEPT } })).resolves.toBeUndefined();
  });

  it('answer GET /apis/<group>/<version> with an empty APIResourceList by default', async () => {
    const body = await (await request('/apis/folder.grafana.app/v1beta1'))?.json();

    expect(body).toEqual({
      kind: 'APIResourceList',
      apiVersion: 'v1',
      groupVersion: 'folder.grafana.app/v1beta1',
      resources: [],
    });
  });

  it.each([
    ['a group', '/apis/annotation.grafana.app/v0alpha1'],
    ['a version', '/apis/folder.grafana.app/v0alpha1'],
    ['an object prototype key', '/apis/constructor/v1'],
  ])('answer 404 for %s that is not served', async (_, path) => {
    const response = await request(path);

    expect(response?.status).toBe(404);
  });

  describe('with resources', () => {
    const handlers = getAPIDiscoveryHandlers({
      served: { 'dashboard.grafana.app': ['v1beta1', 'v0alpha1'] },
      resources: {
        'dashboard.grafana.app/v1beta1': [
          {
            resource: 'dashboards',
            kind: 'Dashboard',
            namespaced: true,
            verbs: ['get', 'list'],
            subresources: [{ subresource: 'dto', verbs: ['get'] }],
          },
        ],
      },
    });

    it('list subresources as <resource>/<subresource> entries in the APIResourceList', async () => {
      const body = await (await request('/apis/dashboard.grafana.app/v1beta1', undefined, handlers))?.json();

      expect(body.resources).toEqual([
        { name: 'dashboards', kind: 'Dashboard', namespaced: true, verbs: ['get', 'list'] },
        { name: 'dashboards/dto', kind: 'Dashboard', namespaced: true, verbs: ['get'] },
      ]);
    });

    it('answer an aggregated GET /apis with every served group version', async () => {
      const response = await request('/apis', { headers: { Accept: AGGREGATED_ACCEPT } }, handlers);
      const body = await response?.json();
      const responseKind = { group: 'dashboard.grafana.app', version: 'v1beta1', kind: 'Dashboard' };

      expect(response?.headers.get('content-type')).toContain('as=APIGroupDiscoveryList');
      expect(body.kind).toBe('APIGroupDiscoveryList');
      expect(body.items).toEqual([
        {
          metadata: { name: 'dashboard.grafana.app' },
          versions: [
            {
              version: 'v1beta1',
              freshness: 'Current',
              resources: [
                {
                  resource: 'dashboards',
                  responseKind,
                  scope: 'Namespaced',
                  verbs: ['get', 'list'],
                  subresources: [{ subresource: 'dto', responseKind, verbs: ['get'] }],
                },
              ],
            },
            // Kubernetes leaves out an empty resource list, as for a version that serves routes only.
            { version: 'v0alpha1', freshness: 'Current' },
          ],
        },
      ]);
    });

    it('still answer the plain GET /apis with the APIGroupList', async () => {
      const body = await (await request('/apis', undefined, handlers))?.json();

      expect(body.kind).toBe('APIGroupList');
    });
  });

  it('serve only the given groups', async () => {
    const handlers = getAPIDiscoveryHandlers({ served: { 'iam.grafana.app': ['v0alpha1'] } });

    const list = await (await request('/apis', undefined, handlers))?.json();
    const folder = await request('/apis/folder.grafana.app/', undefined, handlers);

    expect(list.groups.map((group: { name: string }) => group.name)).toEqual(['iam.grafana.app']);
    expect(folder?.status).toBe(404);
  });

  it('answer GET /apis/discovery/v1alpha2/manifests with no manifests by default', async () => {
    const body = await (await request('/apis/discovery/v1alpha2/manifests'))?.json();

    expect(body.items).toEqual([]);
  });

  it('list only the given manifests', async () => {
    const manifest = { spec: { appName: 'my-app', group: 'myapp.ext.grafana.app', versions: [] } };
    const handlers = getAPIDiscoveryHandlers({ manifests: [manifest] });

    const body = await (await request('/apis/discovery/v1alpha2/manifests', undefined, handlers))?.json();

    expect(body.items).toEqual([manifest]);
  });
});
