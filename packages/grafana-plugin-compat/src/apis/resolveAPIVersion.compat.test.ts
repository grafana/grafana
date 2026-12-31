import { of, throwError } from 'rxjs';

import { type CurrentUserDTO, OrgRole } from '@grafana/data';
import { config, type FetchResponse, setBackendSrv } from '@grafana/runtime';

import { getMockedBackendSrv } from '../utils/mocks';

import { resolveAPIVersion } from './resolveAPIVersion';

jest.mock('@grafana/runtime', () => ({
  ...jest.requireActual('@grafana/runtime'),
  getAPIGroup: undefined,
  resolveAPIVersion: undefined,
}));

const mockBackendSrv = getMockedBackendSrv();
const originalUser = config.bootData.user;

const dashboardGroup = {
  name: 'dashboard.grafana.app',
  versions: [
    { groupVersion: 'dashboard.grafana.app/v1beta1', version: 'v1beta1' },
    { groupVersion: 'dashboard.grafana.app/v0alpha1', version: 'v0alpha1' },
    { groupVersion: 'dashboard.grafana.app/v2beta1', version: 'v2beta1' },
  ],
  preferredVersion: { groupVersion: 'dashboard.grafana.app/v1beta1', version: 'v1beta1' },
};

describe('resolveAPIVersion', () => {
  beforeEach(() => {
    jest.resetAllMocks();
    setBackendSrv(mockBackendSrv);
    // eslint-disable-next-line @typescript-eslint/consistent-type-assertions
    config.bootData.user = { isSignedIn: true, orgRole: OrgRole.Viewer } as CurrentUserDTO;
    // eslint-disable-next-line @typescript-eslint/consistent-type-assertions
    mockBackendSrv.fetch.mockReturnValue(of({ data: dashboardGroup } as FetchResponse));
  });

  afterAll(() => {
    config.bootData.user = originalUser;
  });

  it("should resolve the server's preferred version when it is supported", async () => {
    await expect(resolveAPIVersion('dashboard.grafana.app', ['v0alpha1', 'v1beta1'])).resolves.toBe('v1beta1');
    expect(mockBackendSrv.fetch).toHaveBeenCalledWith(expect.objectContaining({ url: '/apis/dashboard.grafana.app/' }));
  });

  it('should resolve the most stable shared version when the preferred one is not supported', async () => {
    await expect(resolveAPIVersion('dashboard.grafana.app', ['v0alpha1', 'v2beta1'])).resolves.toBe('v2beta1');
  });

  it("should resolve the caller's version type", async () => {
    const version: 'v2beta1' | 'v0alpha1' | undefined = await resolveAPIVersion('dashboard.grafana.app', [
      'v2beta1',
      'v0alpha1',
    ]);

    expect(version).toBe('v2beta1');
  });

  it('should resolve undefined when no supported version is served', async () => {
    await expect(resolveAPIVersion('dashboard.grafana.app', ['v2'])).resolves.toBeUndefined();
  });

  it('should resolve undefined when the group is not served', async () => {
    mockBackendSrv.fetch.mockReturnValue(throwError(() => ({ status: 404, data: {} })));

    await expect(resolveAPIVersion('dashboard.grafana.app', ['v1beta1'])).resolves.toBeUndefined();
  });
});
