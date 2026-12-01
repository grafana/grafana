import { from, map, NEVER, type Observable, throwError } from 'rxjs';

import { type CurrentUserDTO, OrgRole } from '@grafana/data';
import { mockLogger } from '@grafana/test-utils/unstable';

import { config } from '../../config';
import { type MonitoringLogger } from '../../utils/logging';
import { type BackendSrv, type BackendSrvRequest, type FetchError, setBackendSrv } from '../backendSrv';

import { invalidateAPIDiscovery, setAPIDiscoveryForTesting } from './discovery';
import { getAppManifests, setAppManifestsForTesting } from './manifests';
import { API_DISCOVERY_TIMEOUT_MS } from './request';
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
  spec: { appName: 'my-app', group: 'myapp.ext.grafana.app', versions: [{ name: 'v1alpha1' }] },
};

const otherPluginManifest: AppManifest = {
  spec: { appName: 'other-app', group: 'otherapp.ext.grafana.app', versions: [{ name: 'v1alpha1' }] },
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

afterEach(() => {
  jest.useRealTimers();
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

    it('returns a copy, so a caller changing it does not change the next answer', async () => {
      const [first] = await getAppManifests();
      // eslint-disable-next-line @typescript-eslint/consistent-type-assertions
      (first.spec as { group: string }).group = 'changed.grafana.app';

      await expect(getAppManifests()).resolves.toEqual([dashboardManifest, pluginManifest]);
    });

    it('requests the manifests without an error toast, validating the path', async () => {
      await getAppManifests();

      expect(backendFetch).toHaveBeenCalledWith(
        expect.objectContaining({ url: MANIFESTS_URL, method: 'GET', showErrorAlert: false, validatePath: true })
      );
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

  it('skips a malformed manifest, keeping the rest, and warns about it', async () => {
    respondWith([{ spec: { group: 'broken.grafana.app' } }, dashboardManifest]);

    await expect(getAppManifests()).resolves.toEqual([dashboardManifest]);
    expect(logger.logWarning).toHaveBeenCalledWith(expect.stringContaining('malformed app manifest'), {
      group: 'broken.grafana.app',
    });
  });

  it.each([
    ['a version without a name', { kinds: [] }],
    ['a kind without a scope', { name: 'v1alpha1', kinds: [{ kind: 'Widget' }] }],
    [
      'a plural that is not a string',
      { name: 'v1alpha1', kinds: [{ kind: 'Widget', scope: 'Namespaced', plural: 1 }] },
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

  describe('when discovery cannot answer', () => {
    it.each([
      ['a server error', 500],
      ['a 401', 401],
      ['a 403', 403],
    ])('returns [] on %s, and retries on the next call', async (_, status) => {
      failWith(status);

      await expect(getAppManifests()).resolves.toEqual([]);

      respondWith([dashboardManifest]);

      await expect(getAppManifests()).resolves.toEqual([dashboardManifest]);
      expect(requestedUrls()).toEqual([MANIFESTS_URL, MANIFESTS_URL]);
    });

    it('logs a failed request once, only to the discovery logger', async () => {
      const cacheLogger = mockLogger('grafana/runtime.utils.getCachedPromise');
      failWith(500);

      await Promise.all([getAppManifests(), getAppManifests()]);

      expect(logger.logError).toHaveBeenCalledTimes(1);
      expect(logger.logError).toHaveBeenCalledWith(
        expect.any(Error),
        expect.objectContaining({ url: MANIFESTS_URL, status: '500' })
      );
      expect(cacheLogger.logError).not.toHaveBeenCalled();
    });

    it('treats a response that is not a manifest list as unknown', async () => {
      backendFetch.mockImplementation(() => from(Promise.resolve({ data: { kind: 'Status' } })));

      await expect(getAppManifests()).resolves.toEqual([]);
      expect(logger.logError).toHaveBeenCalledTimes(1);
    });

    it('treats a request that outlasts the timeout as unknown, and retries on the next call', async () => {
      jest.useFakeTimers();
      backendFetch.mockReturnValue(NEVER);

      const pending = getAppManifests();
      await jest.advanceTimersByTimeAsync(API_DISCOVERY_TIMEOUT_MS);

      await expect(pending).resolves.toEqual([]);
      expect(logger.logError).toHaveBeenCalledWith(expect.any(Error), expect.objectContaining({ reason: 'timeout' }));

      respondWith([dashboardManifest]);
      await expect(getAppManifests()).resolves.toEqual([dashboardManifest]);
    });
  });

  describe('without a user session', () => {
    it('returns [] without a request', async () => {
      setBootUser(undefined);

      await expect(getAppManifests()).resolves.toEqual([]);
      expect(backendFetch).not.toHaveBeenCalled();
      expect(logger.logError).not.toHaveBeenCalled();
    });

    it('requests the manifests once a session exists', async () => {
      setBootUser(undefined);
      await getAppManifests();

      setBootUser({ isSignedIn: true, orgRole: OrgRole.Viewer });
      respondWith([dashboardManifest]);

      await expect(getAppManifests()).resolves.toEqual([dashboardManifest]);
    });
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
