import { Observable, of, throwError } from 'rxjs';

import { type CurrentUserDTO, OrgRole } from '@grafana/data';
import { type BackendSrv, config, type FetchResponse, setBackendSrv } from '@grafana/runtime';

import { getMockedBackendSrv } from '../utils/mocks';

import { getAPIGroup } from './getAPIGroup';

jest.mock('@grafana/runtime', () => ({
  ...jest.requireActual('@grafana/runtime'),
  getAPIGroup: undefined,
}));

const mockBackendSrv = getMockedBackendSrv();
const originalUser = config.bootData.user;

const dashboardGroup = {
  name: 'dashboard.grafana.app',
  versions: [
    { groupVersion: 'dashboard.grafana.app/v1beta1', version: 'v1beta1' },
    { groupVersion: 'dashboard.grafana.app/v0alpha1', version: 'v0alpha1' },
  ],
  preferredVersion: { groupVersion: 'dashboard.grafana.app/v1beta1', version: 'v1beta1' },
};

function setBootUser(user: Partial<CurrentUserDTO>) {
  // eslint-disable-next-line @typescript-eslint/consistent-type-assertions
  config.bootData.user = user as CurrentUserDTO;
}

function respondWith(data: unknown) {
  // eslint-disable-next-line @typescript-eslint/consistent-type-assertions
  mockBackendSrv.fetch.mockReturnValue(of({ data } as FetchResponse));
}

function failWith(status: number) {
  mockBackendSrv.fetch.mockReturnValue(throwError(() => ({ status, data: {} })));
}

describe('getAPIGroup', () => {
  beforeEach(() => {
    jest.resetAllMocks();
    setBackendSrv(mockBackendSrv);
    setBootUser({ isSignedIn: true, orgRole: OrgRole.Viewer });
    respondWith(dashboardGroup);
  });

  afterEach(() => {
    jest.useRealTimers();
  });

  afterAll(() => {
    config.bootData.user = originalUser;
  });

  it('should request the group without an error alert when getAPIGroup does not exist', async () => {
    await expect(getAPIGroup('dashboard.grafana.app')).resolves.toEqual({
      group: 'dashboard.grafana.app',
      versions: ['v1beta1', 'v0alpha1'],
      preferredVersion: 'v1beta1',
    });

    expect(mockBackendSrv.fetch).toHaveBeenCalledTimes(1);
    expect(mockBackendSrv.fetch).toHaveBeenCalledWith({
      url: '/apis/dashboard.grafana.app/',
      method: 'GET',
      showErrorAlert: false,
      validatePath: true,
    });
  });

  it.each([
    ['is missing', undefined],
    ['is not one of the versions', { groupVersion: 'dashboard.grafana.app/v2', version: 'v2' }],
  ])('should use the first version when the preferred version %s', async (_, preferredVersion) => {
    respondWith({ ...dashboardGroup, preferredVersion });

    await expect(getAPIGroup('dashboard.grafana.app')).resolves.toMatchObject({ preferredVersion: 'v1beta1' });
  });

  it.each([
    ['has no versions', { ...dashboardGroup, versions: [] }],
    ['has null versions', { ...dashboardGroup, versions: null }],
    ['has a version without a name', { ...dashboardGroup, versions: [...dashboardGroup.versions, { version: 1 }] }],
    ['has no name', { versions: dashboardGroup.versions }],
    ['is not an APIGroup', '<html>Not found</html>'],
  ])('should resolve undefined when the response %s', async (_, response) => {
    respondWith(response);

    await expect(getAPIGroup('dashboard.grafana.app')).resolves.toBeUndefined();
  });

  it.each([404, 401, 403, 500])('should resolve undefined when the request fails with %i', async (status) => {
    failWith(status);

    await expect(getAPIGroup('dashboard.grafana.app')).resolves.toBeUndefined();
  });

  it('should resolve undefined and cancel the request when it takes longer than 5 seconds', async () => {
    jest.useFakeTimers();
    const cancel = jest.fn();
    mockBackendSrv.fetch.mockReturnValue(new Observable(() => cancel));

    const result = getAPIGroup('dashboard.grafana.app');
    await jest.advanceTimersByTimeAsync(5_000);

    await expect(result).resolves.toBeUndefined();
    expect(cancel).toHaveBeenCalled();
  });

  it('should resolve undefined when getBackendSrv is not set up', async () => {
    setBackendSrv(undefined as unknown as BackendSrv);

    await expect(getAPIGroup('dashboard.grafana.app')).resolves.toBeUndefined();
  });

  it('should resolve undefined without a request when there is no user session', async () => {
    setBootUser({ isSignedIn: false, orgRole: '' });

    await expect(getAPIGroup('dashboard.grafana.app')).resolves.toBeUndefined();
    expect(mockBackendSrv.fetch).not.toHaveBeenCalled();
  });

  it.each(['', '../api/admin', 'Dashboard.grafana.app', 'dashboard.grafana.app/v1'])(
    'should resolve undefined without a request for the invalid group name %j',
    async (group) => {
      await expect(getAPIGroup(group)).resolves.toBeUndefined();
      expect(mockBackendSrv.fetch).not.toHaveBeenCalled();
    }
  );

  it('should share one in-flight request per group', async () => {
    const results = await Promise.all([
      getAPIGroup('dashboard.grafana.app'),
      getAPIGroup('dashboard.grafana.app'),
      getAPIGroup('folder.grafana.app'),
    ]);

    expect(results[0]).toEqual(results[1]);
    expect(mockBackendSrv.fetch).toHaveBeenCalledTimes(2);
    expect(mockBackendSrv.fetch).toHaveBeenCalledWith(expect.objectContaining({ url: '/apis/folder.grafana.app/' }));
  });

  it("should give each caller its own copy, so changing one answer doesn't change another", async () => {
    const [first, second] = await Promise.all([
      getAPIGroup('dashboard.grafana.app'),
      getAPIGroup('dashboard.grafana.app'),
    ]);

    // eslint-disable-next-line @typescript-eslint/consistent-type-assertions
    (first?.versions as string[]).push('v9');

    expect(second?.versions).toEqual(['v1beta1', 'v0alpha1']);
    expect(mockBackendSrv.fetch).toHaveBeenCalledTimes(1);
  });

  it('should not cache answers once the request settles', async () => {
    failWith(500);
    await expect(getAPIGroup('dashboard.grafana.app')).resolves.toBeUndefined();

    respondWith(dashboardGroup);
    await expect(getAPIGroup('dashboard.grafana.app')).resolves.toMatchObject({ group: 'dashboard.grafana.app' });
    await getAPIGroup('dashboard.grafana.app');

    expect(mockBackendSrv.fetch).toHaveBeenCalledTimes(3);
  });
});
