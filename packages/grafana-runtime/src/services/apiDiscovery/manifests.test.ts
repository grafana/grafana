import { from, map, type Observable, throwError } from 'rxjs';

import { type CurrentUserDTO, OrgRole } from '@grafana/data';
import { mockLogger } from '@grafana/test-utils/unstable';

import { config } from '../../config';
import { type MonitoringLogger } from '../../utils/logging';
import { type BackendSrv, type BackendSrvRequest, type FetchError, setBackendSrv } from '../backendSrv';

import { invalidateAPIDiscovery, setAPIDiscoveryForTesting } from './discovery';
import { getAppManifests, setAppManifestsForTesting } from './manifests';
import { type AppManifest } from './types';

const MANIFESTS_URL = '/apis/discovery/v1alpha2/manifests';
const backendFetch = jest.fn<Observable<{ data: unknown }>, [BackendSrvRequest]>();
let logger: MonitoringLogger;
const originalUser = config.bootData.user;

const dashboardManifest: AppManifest = {
  spec: {
    appName: 'dashboard',
    group: 'dashboard.grafana.app',
    versions: [{ name: 'v1beta1', kinds: [{ kind: 'Dashboard', plural: 'Dashboards', scope: 'Namespaced' }] }],
  },
};

const pluginManifest: AppManifest = {
  spec: { appName: 'my-app', group: 'myapp.ext.grafana.app', versions: [{ name: 'v1alpha1', kinds: [] }] },
};

const otherPluginManifest: AppManifest = {
  spec: { appName: 'other-app', group: 'otherapp.ext.grafana.app', versions: [{ name: 'v1alpha1', kinds: [] }] },
};

function fetchError(status: number): FetchError {
  return { status, statusText: `status ${status}`, data: {}, config: { url: MANIFESTS_URL } };
}

function setBootUser(user: Partial<CurrentUserDTO> | undefined) {
  // eslint-disable-next-line @typescript-eslint/consistent-type-assertions
  config.bootData.user = user as CurrentUserDTO;
}

function respondWith(items: unknown) {
  backendFetch.mockImplementation(() => from(Promise.resolve({ items })).pipe(map((data) => ({ data }))));
}

function failWith(status: number) {
  backendFetch.mockImplementation(() => throwError(() => fetchError(status)));
}

function requestedUrls(): string[] {
  return backendFetch.mock.calls.map(([{ url }]) => url);
}

beforeEach(() => {
  jest.clearAllMocks();
  invalidateAPIDiscovery();
  setBackendSrv({ fetch: backendFetch } as unknown as BackendSrv);
  logger = mockLogger('grafana/runtime.apis.discovery');
  setBootUser({ isSignedIn: true, orgRole: OrgRole.Viewer });
});

afterAll(() => {
  config.bootData.user = originalUser;
});

describe('getAppManifests', () => {
  describe('when the request succeeds', () => {
    beforeEach(() => {
      respondWith([dashboardManifest, pluginManifest]);
    });

    it('returns the manifests the server lists', async () => {
      await expect(getAppManifests()).resolves.toEqual([dashboardManifest, pluginManifest]);
    });

    it('returns the same answer on every call until invalidateAPIDiscovery()', async () => {
      const first = await getAppManifests();

      await expect(getAppManifests()).resolves.toBe(first);

      invalidateAPIDiscovery();
      const afterInvalidation = await getAppManifests();

      expect(afterInvalidation).not.toBe(first);
      expect(afterInvalidation).toEqual([dashboardManifest, pluginManifest]);
    });

    it('returns a frozen answer, so a caller changing it throws instead of changing the next answer', async () => {
      // Untyped plugin code can change the result, whatever `readonly` says.
      // eslint-disable-next-line @typescript-eslint/consistent-type-assertions
      const manifests = (await getAppManifests()) as AppManifest[];

      expect(() => manifests.reverse()).toThrow(TypeError);
      expect(() => {
        // eslint-disable-next-line @typescript-eslint/consistent-type-assertions
        (manifests[0].spec as { group: string }).group = 'changed.grafana.app';
      }).toThrow(TypeError);
      expect(Object.isFrozen(manifests[0].spec.versions[0].kinds[0])).toBe(true);
      await expect(getAppManifests()).resolves.toEqual([dashboardManifest, pluginManifest]);
    });

    it('caches the answer and shares one in-flight request between concurrent callers', async () => {
      await Promise.all([getAppManifests(), getAppManifests()]);
      await getAppManifests();

      expect(requestedUrls()).toEqual([MANIFESTS_URL]);
    });

    it('requests the manifests again after invalidateAPIDiscovery()', async () => {
      await getAppManifests();
      invalidateAPIDiscovery();
      await getAppManifests();

      expect(requestedUrls()).toEqual([MANIFESTS_URL, MANIFESTS_URL]);
    });
  });

  it('keeps only the fields that the types declare', async () => {
    const kind = { kind: 'Widget', plural: 'Widgets', scope: 'Namespaced' };
    respondWith([
      {
        metadata: { name: 'myapp.ext.grafana.app' },
        spec: {
          appName: 'my-app',
          appDisplayName: 'My app',
          group: 'myapp.ext.grafana.app',
          preferredVersion: 'v1',
          versions: [{ name: 'v1', served: true, kinds: [{ ...kind, schemas: { Widget: {} } }] }],
        },
      },
    ]);

    await expect(getAppManifests()).resolves.toEqual([
      { spec: { appName: 'my-app', group: 'myapp.ext.grafana.app', versions: [{ name: 'v1', kinds: [kind] }] } },
    ]);
  });

  it('keeps the declared UI fields of a kind', async () => {
    const ui = {
      icon: 'apps',
      route: '/a/my-app/widgets/{name}',
      createRoute: '/a/my-app/widgets/new',
      label: 'widget',
      labelPlural: 'widgets',
    };
    const kind = { kind: 'Widget', resource: 'widgets', scope: 'Namespaced', folderScoped: false };
    respondWith([
      {
        spec: {
          ...pluginManifest.spec,
          versions: [
            {
              name: 'v1',
              kinds: [{ ...kind, extensions: { provisioning: { enabled: true }, ui: { ...ui, color: 'red' } } }],
            },
          ],
        },
      },
    ]);

    await expect(getAppManifests()).resolves.toEqual([
      { spec: { ...pluginManifest.spec, versions: [{ name: 'v1', kinds: [{ ...kind, extensions: { ui } }] }] } },
    ]);
  });

  it('skips a malformed manifest, keeping the rest, and warns about it', async () => {
    respondWith([{ spec: { group: 'broken.grafana.app' } }, dashboardManifest]);

    await expect(getAppManifests()).resolves.toEqual([dashboardManifest]);
    expect(logger.logWarning).toHaveBeenCalledWith(expect.stringContaining('malformed app manifest'), {
      group: 'broken.grafana.app',
    });
  });

  it.each([
    ['a version without a name', { kinds: [] }],
    ['a version without kinds', { name: 'v1alpha1' }],
    ['a kind without a scope', { name: 'v1alpha1', kinds: [{ kind: 'Widget' }] }],
    ['a scope that is not Namespaced or Cluster', { name: 'v1alpha1', kinds: [{ kind: 'Widget', scope: 'Global' }] }],
    [
      'a plural that is not a string',
      { name: 'v1alpha1', kinds: [{ kind: 'Widget', scope: 'Namespaced', plural: 1 }] },
    ],
    [
      'a resource that is not a string',
      { name: 'v1alpha1', kinds: [{ kind: 'Widget', scope: 'Namespaced', resource: 1 }] },
    ],
    [
      'a folderScoped that is not a boolean',
      { name: 'v1alpha1', kinds: [{ kind: 'Widget', scope: 'Namespaced', folderScoped: 'yes' }] },
    ],
    [
      'a UI route that is not a string',
      { name: 'v1alpha1', kinds: [{ kind: 'Widget', scope: 'Namespaced', extensions: { ui: { route: 1 } } }] },
    ],
  ])('skips a manifest with %s', async (_, version) => {
    respondWith([{ spec: { ...pluginManifest.spec, versions: [version] } }, dashboardManifest]);

    await expect(getAppManifests()).resolves.toEqual([dashboardManifest]);
  });

  it('returns [] when the request fails, and retries on the next call', async () => {
    failWith(500);

    await expect(getAppManifests()).resolves.toEqual([]);

    respondWith([dashboardManifest]);

    await expect(getAppManifests()).resolves.toEqual([dashboardManifest]);
    expect(requestedUrls()).toEqual([MANIFESTS_URL, MANIFESTS_URL]);
  });

  it('returns [] without a user session, and requests the manifests once a session exists', async () => {
    setBootUser(undefined);

    await expect(getAppManifests()).resolves.toEqual([]);
    expect(backendFetch).not.toHaveBeenCalled();

    setBootUser({ isSignedIn: true, orgRole: OrgRole.Viewer });
    respondWith([dashboardManifest]);

    await expect(getAppManifests()).resolves.toEqual([dashboardManifest]);
  });
});

describe('setAppManifestsForTesting', () => {
  it('answers from the given manifests without a request or a session', async () => {
    setBootUser(undefined);
    setAppManifestsForTesting([otherPluginManifest]);

    await expect(getAppManifests()).resolves.toEqual([otherPluginManifest]);
    expect(backendFetch).not.toHaveBeenCalled();
  });

  it('keeps its own copy, so changing the given manifests afterwards does not change the answer', async () => {
    const manifests = [structuredClone(dashboardManifest)];
    setAppManifestsForTesting(manifests);
    // eslint-disable-next-line @typescript-eslint/consistent-type-assertions
    (manifests[0].spec as { group: string }).group = 'changed.grafana.app';

    await expect(getAppManifests()).resolves.toEqual([dashboardManifest]);
  });

  it('answers with the same frozen object on every call, leaving the given manifests unfrozen', async () => {
    const manifests = [structuredClone(dashboardManifest)];
    setAppManifestsForTesting(manifests);

    const first = await getAppManifests();

    await expect(getAppManifests()).resolves.toBe(first);
    expect(Object.isFrozen(first[0].spec)).toBe(true);
    expect(Object.isFrozen(manifests[0].spec)).toBe(false);
  });

  it('is kept by setAPIDiscoveryForTesting()', async () => {
    setAppManifestsForTesting([dashboardManifest]);
    setAPIDiscoveryForTesting([]);

    await expect(getAppManifests()).resolves.toEqual([dashboardManifest]);
    expect(backendFetch).not.toHaveBeenCalled();
  });

  it('is cleared by invalidateAPIDiscovery()', async () => {
    setAppManifestsForTesting([dashboardManifest]);
    invalidateAPIDiscovery();
    respondWith([]);

    await expect(getAppManifests()).resolves.toEqual([]);
    expect(requestedUrls()).toEqual([MANIFESTS_URL]);
  });
});
