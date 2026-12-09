import { from, map, NEVER, Observable, throwError } from 'rxjs';

import { type CurrentUserDTO, OrgRole } from '@grafana/data';
import { mockLogger } from '@grafana/test-utils/unstable';

import { config } from '../../config';
import { type MonitoringLogger } from '../../utils/logging';
import { type BackendSrv, type BackendSrvRequest, type FetchError, setBackendSrv } from '../backendSrv';

import { getAPIGroup, invalidateAPIDiscovery, setAPIDiscoveryForTesting } from './discovery';
import { API_DISCOVERY_TIMEOUT_MS } from './request';

const backendFetch = jest.fn<Observable<{ data: unknown }>, [BackendSrvRequest]>();
let logger: MonitoringLogger;
const originalUser = config.bootData.user;
const originalPublicDashboardAccessToken = config.publicDashboardAccessToken;

const dashboardGroup = {
  name: 'dashboard.grafana.app',
  versions: [{ version: 'v1beta1' }, { version: 'v0alpha1' }],
  preferredVersion: { version: 'v1beta1' },
};

const groupList = { groups: [dashboardGroup] };

const dashboardInfo = {
  group: 'dashboard.grafana.app',
  versions: ['v1beta1', 'v0alpha1'],
  preferredVersion: 'v1beta1',
};

function fetchError(status: number): FetchError {
  return { status, statusText: `status ${status}`, data: {}, config: { url: '/apis' } };
}

function setBootUser(user: Partial<CurrentUserDTO> | undefined) {
  // eslint-disable-next-line @typescript-eslint/consistent-type-assertions
  config.bootData.user = user as CurrentUserDTO;
}

function respondTo(routes: Record<string, () => Promise<unknown>>) {
  backendFetch.mockImplementation(({ url }) => {
    const route = routes[url];
    return from(route ? route() : Promise.reject(fetchError(404))).pipe(map((data) => ({ data })));
  });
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
  config.publicDashboardAccessToken = undefined;
});

afterEach(() => {
  jest.useRealTimers();
});

afterAll(() => {
  config.bootData.user = originalUser;
  config.publicDashboardAccessToken = originalPublicDashboardAccessToken;
});

describe('getAPIGroup', () => {
  describe('when the root request succeeds', () => {
    beforeEach(() => {
      respondTo({ '/apis': () => Promise.resolve(groupList) });
    });

    it('returns the group in server order with its preferred version', async () => {
      await expect(getAPIGroup('dashboard.grafana.app')).resolves.toEqual(dashboardInfo);
    });

    it('returns the same answer on every call until invalidateAPIDiscovery()', async () => {
      const first = await getAPIGroup('dashboard.grafana.app');

      await expect(getAPIGroup('dashboard.grafana.app')).resolves.toBe(first);

      invalidateAPIDiscovery();
      const afterInvalidation = await getAPIGroup('dashboard.grafana.app');

      expect(afterInvalidation).not.toBe(first);
      expect(afterInvalidation).toEqual(dashboardInfo);
    });

    it('returns a frozen answer, so a caller changing it throws instead of changing the next answer', async () => {
      // Untyped plugin code can change the result, whatever `readonly` says.
      // eslint-disable-next-line @typescript-eslint/consistent-type-assertions
      const first = (await getAPIGroup('dashboard.grafana.app')) as unknown as {
        versions: string[];
        preferredVersion: string;
      };

      expect(() => first.versions.reverse()).toThrow(TypeError);
      expect(() => {
        first.preferredVersion = 'v0alpha1';
      }).toThrow(TypeError);
      await expect(getAPIGroup('dashboard.grafana.app')).resolves.toEqual(dashboardInfo);
    });

    it('requests the plain group list without an error toast, validating the path', async () => {
      await getAPIGroup('dashboard.grafana.app');

      expect(backendFetch).toHaveBeenCalledWith(
        expect.objectContaining({ url: '/apis', method: 'GET', showErrorAlert: false, validatePath: true })
      );
    });

    it('returns undefined for a group the server does not list, without logging', async () => {
      await expect(getAPIGroup('annotation.grafana.app')).resolves.toBeUndefined();
      expect(logger.logError).not.toHaveBeenCalled();
    });

    it('caches the list for served and unlisted groups', async () => {
      await getAPIGroup('dashboard.grafana.app');
      await getAPIGroup('annotation.grafana.app');
      await getAPIGroup('dashboard.grafana.app');

      expect(requestedUrls()).toEqual(['/apis']);
    });

    it('shares one in-flight request between concurrent callers', async () => {
      const results = await Promise.all([
        getAPIGroup('dashboard.grafana.app'),
        getAPIGroup('dashboard.grafana.app'),
        getAPIGroup('annotation.grafana.app'),
      ]);

      expect(results).toEqual([dashboardInfo, dashboardInfo, undefined]);
      expect(requestedUrls()).toEqual(['/apis']);
    });

    it('requests the list again after invalidateAPIDiscovery()', async () => {
      await getAPIGroup('dashboard.grafana.app');
      invalidateAPIDiscovery();
      await getAPIGroup('dashboard.grafana.app');

      expect(requestedUrls()).toEqual(['/apis', '/apis']);
    });

    it('uses the first listed version when the server names no preferred version', async () => {
      const { preferredVersion, ...withoutPreferred } = dashboardGroup;
      respondTo({ '/apis': () => Promise.resolve({ groups: [withoutPreferred] }) });

      await expect(getAPIGroup('dashboard.grafana.app')).resolves.toMatchObject({ preferredVersion: 'v1beta1' });
    });

    it('treats a listed group without versions as not served', async () => {
      respondTo({ '/apis': () => Promise.resolve({ groups: [{ ...dashboardGroup, versions: [] }] }) });

      await expect(getAPIGroup('dashboard.grafana.app')).resolves.toBeUndefined();
    });

    it('treats a listed group with null versions as not served, keeping the rest of the list', async () => {
      respondTo({
        '/apis': () => Promise.resolve({ groups: [{ name: 'quotas.grafana.app', versions: null }, dashboardGroup] }),
      });

      await expect(getAPIGroup('quotas.grafana.app')).resolves.toBeUndefined();
      await expect(getAPIGroup('dashboard.grafana.app')).resolves.toEqual(dashboardInfo);
      expect(requestedUrls()).toEqual(['/apis']);
      expect(logger.logError).not.toHaveBeenCalled();
    });

    it('uses the first listed version when the preferred version is not listed', async () => {
      respondTo({
        '/apis': () => Promise.resolve({ groups: [{ ...dashboardGroup, preferredVersion: { version: 'v9' } }] }),
      });

      await expect(getAPIGroup('dashboard.grafana.app')).resolves.toMatchObject({ preferredVersion: 'v1beta1' });
    });

    it.each([
      ['a null version entry', { name: 'quotas.grafana.app', versions: [null] }],
      ['a version entry without a version', { name: 'quotas.grafana.app', versions: [{}] }],
      ['a version that is not a string', { name: 'quotas.grafana.app', versions: [{ version: 1 }] }],
      ['a name that is not a string', { name: 1, versions: [{ version: 'v1' }] }],
    ])('skips a listed group with %s, keeping the rest of the list', async (_, malformed) => {
      respondTo({ '/apis': () => Promise.resolve({ groups: [malformed, dashboardGroup] }) });

      await expect(getAPIGroup('quotas.grafana.app')).resolves.toBeUndefined();
      await expect(getAPIGroup('dashboard.grafana.app')).resolves.toEqual(dashboardInfo);
      expect(requestedUrls()).toEqual(['/apis']);
      expect(logger.logWarning).toHaveBeenCalledWith('API discovery: skipped a malformed API group', expect.anything());
    });
  });

  describe('when the root request fails', () => {
    it.each([
      ['a server error', () => Promise.reject(fetchError(500))],
      ['a 401', () => Promise.reject(fetchError(401))],
      ['a 403', () => Promise.reject(fetchError(403))],
      ['a response that is not a group list', () => Promise.resolve('<!doctype html>')],
    ])('falls back to the group endpoint on %s', async (_, root) => {
      respondTo({ '/apis': root, '/apis/dashboard.grafana.app/': () => Promise.resolve(dashboardGroup) });

      await expect(getAPIGroup('dashboard.grafana.app')).resolves.toEqual(dashboardInfo);
      expect(requestedUrls()).toEqual(['/apis', '/apis/dashboard.grafana.app/']);
    });

    it('returns undefined when the group endpoint answers 404, and caches it', async () => {
      respondTo({ '/apis': () => Promise.reject(fetchError(500)) });

      await expect(getAPIGroup('annotation.grafana.app')).resolves.toBeUndefined();
      await expect(getAPIGroup('annotation.grafana.app')).resolves.toBeUndefined();

      expect(requestedUrls()).toEqual(['/apis', '/apis/annotation.grafana.app/']);
    });

    it('treats a group endpoint answer with null versions as not served, and caches it', async () => {
      respondTo({
        '/apis': () => Promise.reject(fetchError(500)),
        '/apis/quotas.grafana.app/': () => Promise.resolve({ name: 'quotas.grafana.app', versions: null }),
      });

      await expect(getAPIGroup('quotas.grafana.app')).resolves.toBeUndefined();
      await expect(getAPIGroup('quotas.grafana.app')).resolves.toBeUndefined();

      expect(requestedUrls()).toEqual(['/apis', '/apis/quotas.grafana.app/']);
    });

    it('treats a malformed group endpoint answer as not served, and warns about it', async () => {
      respondTo({
        '/apis': () => Promise.reject(fetchError(500)),
        '/apis/dashboard.grafana.app/': () => Promise.resolve({ name: 'dashboard.grafana.app', versions: [{}] }),
      });

      await expect(getAPIGroup('dashboard.grafana.app')).resolves.toBeUndefined();
      expect(logger.logWarning).toHaveBeenCalledWith('API discovery: skipped a malformed API group', {
        group: 'dashboard.grafana.app',
      });
    });

    it('memoizes the group answer instead of retrying the root request for that group', async () => {
      respondTo({
        '/apis': () => Promise.reject(fetchError(500)),
        '/apis/dashboard.grafana.app/': () => Promise.resolve(dashboardGroup),
      });

      await getAPIGroup('dashboard.grafana.app');
      await getAPIGroup('dashboard.grafana.app');

      expect(requestedUrls()).toEqual(['/apis', '/apis/dashboard.grafana.app/']);
    });

    it('returns the same frozen group endpoint answer on every call', async () => {
      respondTo({
        '/apis': () => Promise.reject(fetchError(500)),
        '/apis/dashboard.grafana.app/': () => Promise.resolve(dashboardGroup),
      });

      const first = await getAPIGroup('dashboard.grafana.app');

      await expect(getAPIGroup('dashboard.grafana.app')).resolves.toBe(first);
      expect(Object.isFrozen(first)).toBe(true);
      expect(Object.isFrozen(first?.versions)).toBe(true);
    });

    it('requests the group again after invalidateAPIDiscovery()', async () => {
      respondTo({
        '/apis': () => Promise.reject(fetchError(500)),
        '/apis/dashboard.grafana.app/': () => Promise.resolve(dashboardGroup),
      });
      await getAPIGroup('dashboard.grafana.app');

      invalidateAPIDiscovery();
      await getAPIGroup('dashboard.grafana.app');

      expect(requestedUrls()).toEqual([
        '/apis',
        '/apis/dashboard.grafana.app/',
        '/apis',
        '/apis/dashboard.grafana.app/',
      ]);
    });

    it('still invalidates a group answer when an older request for it fails afterwards', async () => {
      let failFirstRequest = (_: unknown) => {};
      const groupAnswers = [
        () => new Promise((_, reject) => (failFirstRequest = reject)),
        () => Promise.resolve(dashboardGroup),
        () => Promise.reject(fetchError(404)),
      ];
      respondTo({
        '/apis': () => Promise.reject(fetchError(500)),
        '/apis/dashboard.grafana.app/': () => groupAnswers.shift()!(),
      });

      const first = getAPIGroup('dashboard.grafana.app');
      // Lets the first call get past the failed root request and start its group request.
      await new Promise((resolve) => setTimeout(resolve, 0));
      invalidateAPIDiscovery();
      await expect(getAPIGroup('dashboard.grafana.app')).resolves.toEqual(dashboardInfo);
      failFirstRequest(fetchError(500));
      await first;

      invalidateAPIDiscovery();

      await expect(getAPIGroup('dashboard.grafana.app')).resolves.toBeUndefined();
      expect(groupAnswers).toHaveLength(0);
    });

    it('retries the root request for a group it has not answered yet', async () => {
      respondTo({ '/apis': () => Promise.reject(fetchError(500)) });
      await getAPIGroup('annotation.grafana.app');

      respondTo({ '/apis': () => Promise.resolve(groupList) });

      await expect(getAPIGroup('dashboard.grafana.app')).resolves.toEqual(dashboardInfo);
      expect(requestedUrls()).toEqual(['/apis', '/apis/annotation.grafana.app/', '/apis']);
    });

    it('logs one event per failed request, not per caller', async () => {
      respondTo({ '/apis': () => Promise.reject(fetchError(500)) });

      await Promise.all([getAPIGroup('annotation.grafana.app'), getAPIGroup('annotation.grafana.app')]);

      expect(logger.logError).toHaveBeenCalledTimes(1);
      expect(logger.logError).toHaveBeenCalledWith(
        expect.any(Error),
        expect.objectContaining({ url: '/apis', status: '500' })
      );
    });
  });

  describe('when discovery cannot answer', () => {
    it.each([
      ['a server error', 500],
      ['a 401', 401],
      ['a 403', 403],
    ])('returns undefined on %s, and retries on the next call', async (_, status) => {
      failWith(status);

      await expect(getAPIGroup('dashboard.grafana.app')).resolves.toBeUndefined();

      respondTo({ '/apis': () => Promise.resolve(groupList) });

      await expect(getAPIGroup('dashboard.grafana.app')).resolves.toEqual(dashboardInfo);
      expect(requestedUrls()).toEqual(['/apis', '/apis/dashboard.grafana.app/', '/apis']);
    });

    it('logs both the failed root request and the failed group request', async () => {
      failWith(500);

      await getAPIGroup('dashboard.grafana.app');

      expect(logger.logError).toHaveBeenCalledTimes(2);
      expect(logger.logError).toHaveBeenCalledWith(
        expect.any(Error),
        expect.objectContaining({ url: '/apis/dashboard.grafana.app/' })
      );
    });

    it('logs a failed request only to the discovery logger', async () => {
      const cacheLogger = mockLogger('grafana/runtime.utils.getCachedPromise');
      failWith(500);

      await getAPIGroup('dashboard.grafana.app');

      expect(cacheLogger.logError).not.toHaveBeenCalled();
    });

    it('treats a request that outlasts the timeout as unknown, and retries on the next call', async () => {
      jest.useFakeTimers();
      backendFetch.mockReturnValue(NEVER);

      const pending = getAPIGroup('dashboard.grafana.app');
      await jest.advanceTimersByTimeAsync(API_DISCOVERY_TIMEOUT_MS);
      await jest.advanceTimersByTimeAsync(API_DISCOVERY_TIMEOUT_MS);

      await expect(pending).resolves.toBeUndefined();
      expect(logger.logError).toHaveBeenCalledTimes(2);
      expect(logger.logError).toHaveBeenCalledWith(expect.any(Error), expect.objectContaining({ reason: 'timeout' }));

      respondTo({ '/apis': () => Promise.resolve(groupList) });
      await expect(getAPIGroup('dashboard.grafana.app')).resolves.toEqual(dashboardInfo);
    });

    it('cancels a request that outlasts the timeout', async () => {
      jest.useFakeTimers();
      const cancel = jest.fn();
      backendFetch.mockReturnValue(new Observable(() => cancel));

      const pending = getAPIGroup('dashboard.grafana.app');
      await jest.advanceTimersByTimeAsync(API_DISCOVERY_TIMEOUT_MS);

      expect(cancel).toHaveBeenCalledTimes(1);

      await jest.advanceTimersByTimeAsync(API_DISCOVERY_TIMEOUT_MS);
      await pending;
    });
  });

  describe('without a user session', () => {
    it.each([
      ['no boot user', undefined],
      ['a boot user without an org role', { isSignedIn: false, orgRole: '' as const }],
    ])('returns undefined without a request for %s', async (_, user) => {
      setBootUser(user);

      await expect(getAPIGroup('dashboard.grafana.app')).resolves.toBeUndefined();
      expect(backendFetch).not.toHaveBeenCalled();
      expect(logger.logError).not.toHaveBeenCalled();
    });

    // Public dashboard viewers have no session, and `/apis` requires one.
    it('returns undefined without a request for a public dashboard viewer', async () => {
      setBootUser({ isSignedIn: false, orgRole: '' });
      config.publicDashboardAccessToken = 'public-token';

      await expect(getAPIGroup('dashboard.grafana.app')).resolves.toBeUndefined();
      expect(backendFetch).not.toHaveBeenCalled();
    });

    it('requests the list once a session exists', async () => {
      setBootUser(undefined);
      await getAPIGroup('dashboard.grafana.app');

      setBootUser({ isSignedIn: false, orgRole: OrgRole.Viewer });
      respondTo({ '/apis': () => Promise.resolve(groupList) });

      await expect(getAPIGroup('dashboard.grafana.app')).resolves.toEqual(dashboardInfo);
    });
  });

  it('returns undefined without a request for a group name that is not a valid API group', async () => {
    await expect(getAPIGroup('../api/admin')).resolves.toBeUndefined();
    expect(backendFetch).not.toHaveBeenCalled();
  });

  it('warns about a group name that is not a valid API group', async () => {
    await getAPIGroup('Dashboard.grafana.app');

    expect(logger.logWarning).toHaveBeenCalledWith(expect.stringContaining('not a valid API group name'), {
      group: 'Dashboard.grafana.app',
    });
  });

  it('does not warn about a valid group name', async () => {
    respondTo({ '/apis': () => Promise.resolve(groupList) });

    await getAPIGroup('annotation.grafana.app');

    expect(logger.logWarning).not.toHaveBeenCalled();
  });
});

describe('setAPIDiscoveryForTesting', () => {
  it('answers from the given groups without a request or a session', async () => {
    setBootUser(undefined);
    setAPIDiscoveryForTesting([dashboardInfo]);

    await expect(getAPIGroup('dashboard.grafana.app')).resolves.toEqual(dashboardInfo);
    await expect(getAPIGroup('annotation.grafana.app')).resolves.toBeUndefined();
    expect(backendFetch).not.toHaveBeenCalled();
  });

  it('keeps its own copy, so changing the given groups afterwards does not change the answer', async () => {
    const groups = [{ ...dashboardInfo, versions: [...dashboardInfo.versions] }];
    setAPIDiscoveryForTesting(groups);
    groups[0].versions.push('v2');

    await expect(getAPIGroup('dashboard.grafana.app')).resolves.toEqual(dashboardInfo);
  });

  it('answers with the same frozen object on every call, leaving the given groups unfrozen', async () => {
    const groups = [{ ...dashboardInfo, versions: [...dashboardInfo.versions] }];
    setAPIDiscoveryForTesting(groups);

    const first = await getAPIGroup('dashboard.grafana.app');

    await expect(getAPIGroup('dashboard.grafana.app')).resolves.toBe(first);
    expect(Object.isFrozen(first?.versions)).toBe(true);
    expect(Object.isFrozen(groups[0].versions)).toBe(false);
  });

  it('is cleared by invalidateAPIDiscovery()', async () => {
    setAPIDiscoveryForTesting([dashboardInfo]);
    invalidateAPIDiscovery();
    respondTo({ '/apis': () => Promise.resolve({ groups: [] }) });

    await expect(getAPIGroup('dashboard.grafana.app')).resolves.toBeUndefined();
    expect(requestedUrls()).toEqual(['/apis']);
  });
});
