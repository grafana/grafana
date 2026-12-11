import { type Observable, of, throwError } from 'rxjs';

import { type CurrentUserDTO, OrgRole } from '@grafana/data';
import {
  type BackendSrv,
  type BackendSrvRequest,
  config,
  getBackendSrv,
  invalidateAPIDiscovery,
  setBackendSrv,
} from '@grafana/runtime';
import { setAPIDiscoveryForTesting } from '@grafana/runtime/internal';
import { mockLogger } from '@grafana/test-utils/unstable';

import { dashboardAPIVersionResolver } from './DashboardAPIVersionResolver';

const BETA_FALLBACK = { v1: 'v1beta1', v2: 'v2beta1' };
const ALL_VERSIONS = ['v2', 'v2beta1', 'v1', 'v1beta1'];

const originalBackendSrv = getBackendSrv();
const originalUser = config.bootData.user;

function serveDashboardGroup(versions: string[], preferredVersion = versions[0]) {
  setAPIDiscoveryForTesting([{ group: 'dashboard.grafana.app', versions, preferredVersion }]);
}

function answerDiscoveryWith(fetch: (request: BackendSrvRequest) => Observable<unknown>) {
  invalidateAPIDiscovery();
  mockLogger('grafana/runtime.apis.discovery');
  config.bootData.user = { isSignedIn: true, orgRole: OrgRole.Viewer } as CurrentUserDTO;
  setBackendSrv({ fetch } as unknown as BackendSrv);
}

function failDiscoveryRequests() {
  answerDiscoveryWith(() => throwError(() => ({ status: 500, data: {} })));
}

describe('DashboardAPIVersionResolver', () => {
  beforeEach(() => {
    dashboardAPIVersionResolver.reset();
    jest.spyOn(console, 'log').mockImplementation();
  });

  afterEach(() => {
    invalidateAPIDiscovery();
    setBackendSrv(originalBackendSrv);
    config.bootData.user = originalUser;
  });

  describe('resolve', () => {
    it.each([
      {
        desc: 'preferred v2 is in the v2 family',
        versions: ALL_VERSIONS,
        preferred: 'v2',
        expected: { v1: 'v1', v2: 'v2' },
      },
      {
        desc: 'preferred v2beta1 is in the v2 family, while v2 is served',
        versions: ALL_VERSIONS,
        preferred: 'v2beta1',
        expected: { v1: 'v1', v2: 'v2beta1' },
      },
      {
        desc: 'preferred v1beta1 is in the v1 family, while v1 is served',
        versions: ALL_VERSIONS,
        preferred: 'v1beta1',
        expected: { v1: 'v1beta1', v2: 'v2' },
      },
      {
        desc: 'preferred v2 is in the other family, and only v1 is served in the v1 family',
        versions: ['v2', 'v1'],
        preferred: 'v2',
        expected: { v1: 'v1', v2: 'v2' },
      },
      {
        desc: 'preferred v2 is in the other family, and only v1beta1 is served in the v1 family',
        versions: ['v2', 'v2beta1', 'v1beta1'],
        preferred: 'v2',
        expected: { v1: 'v1beta1', v2: 'v2' },
      },
      {
        desc: 'preferred v1 is in the other family, and only v2beta1 is served in the v2 family',
        versions: ['v1', 'v1beta1', 'v2beta1'],
        preferred: 'v1',
        expected: { v1: 'v1', v2: 'v2beta1' },
      },
      {
        desc: 'only the beta versions are served',
        versions: ['v2beta1', 'v1beta1'],
        preferred: 'v2beta1',
        expected: BETA_FALLBACK,
      },
    ])('resolves $expected.v1 and $expected.v2 when $desc', async ({ versions, preferred, expected }) => {
      serveDashboardGroup(versions, preferred);

      expect(await dashboardAPIVersionResolver.resolve()).toEqual(expected);
      expect(dashboardAPIVersionResolver.isResolved).toBe(true);
    });

    it('falls back to the beta versions in the family that serves no dashboard version', async () => {
      serveDashboardGroup(['v2', 'v0alpha1']);

      expect(await dashboardAPIVersionResolver.resolve()).toEqual({ v1: 'v1beta1', v2: 'v2' });
    });

    it.each([
      { desc: 'the group is not served', groups: [] },
      {
        desc: 'the group serves neither family',
        groups: [{ group: 'dashboard.grafana.app', versions: ['v0alpha1'], preferredVersion: 'v0alpha1' }],
      },
    ])('falls back to the beta versions without keeping them when $desc', async ({ groups }) => {
      setAPIDiscoveryForTesting(groups);

      expect(await dashboardAPIVersionResolver.resolve()).toEqual(BETA_FALLBACK);
      expect(dashboardAPIVersionResolver.isResolved).toBe(false);
    });

    it('asks discovery again after a failed discovery request', async () => {
      failDiscoveryRequests();
      expect(await dashboardAPIVersionResolver.resolve()).toEqual(BETA_FALLBACK);
      expect(dashboardAPIVersionResolver.isResolved).toBe(false);

      serveDashboardGroup(['v2', 'v1']);
      expect(await dashboardAPIVersionResolver.resolve()).toEqual({ v1: 'v1', v2: 'v2' });
    });

    it('sends one discovery request for concurrent resolve calls', async () => {
      const fetch = jest.fn(() =>
        of({
          data: {
            groups: [
              {
                name: 'dashboard.grafana.app',
                versions: [{ version: 'v2' }, { version: 'v1' }],
                preferredVersion: { version: 'v2' },
              },
            ],
          },
        })
      );
      answerDiscoveryWith(fetch);

      const results = await Promise.all([
        dashboardAPIVersionResolver.resolve(),
        dashboardAPIVersionResolver.resolve(),
        dashboardAPIVersionResolver.resolve(),
      ]);

      expect(results).toEqual([
        { v1: 'v1', v2: 'v2' },
        { v1: 'v1', v2: 'v2' },
        { v1: 'v1', v2: 'v2' },
      ]);
      expect(fetch).toHaveBeenCalledTimes(1);
    });

    it('keeps the first resolved versions when discovery answers differently later', async () => {
      serveDashboardGroup(['v2', 'v1']);
      await dashboardAPIVersionResolver.resolve();

      serveDashboardGroup(['v2beta1', 'v1beta1']);

      expect(await dashboardAPIVersionResolver.resolve()).toEqual({ v1: 'v1', v2: 'v2' });
    });

    it('returns the versions passed to set() instead of asking discovery', async () => {
      serveDashboardGroup(['v2beta1', 'v1beta1']);
      dashboardAPIVersionResolver.set({ v1: 'v1', v2: 'v2' });

      expect(await dashboardAPIVersionResolver.resolve()).toEqual({ v1: 'v1', v2: 'v2' });
    });

    describe('debug logging', () => {
      beforeEach(() => localStorage.setItem('grafana.debug.dashboardAPI', 'true'));
      afterEach(() => localStorage.removeItem('grafana.debug.dashboardAPI'));

      it('logs the resolved versions', async () => {
        serveDashboardGroup(['v2', 'v1']);
        await dashboardAPIVersionResolver.resolve();
        expect(console.log).toHaveBeenCalledWith(expect.stringContaining('Version negotiation: v1=v1, v2=v2'));
      });

      it('logs the fallback when no version resolves', async () => {
        failDiscoveryRequests();
        await dashboardAPIVersionResolver.resolve();
        expect(console.log).toHaveBeenCalledWith(expect.stringContaining('falling back to beta versions'));
      });
    });

    it('does not log when debug is disabled', async () => {
      localStorage.removeItem('grafana.debug.dashboardAPI');
      serveDashboardGroup(['v2', 'v1']);
      await dashboardAPIVersionResolver.resolve();
      expect(console.log).not.toHaveBeenCalled();
    });
  });

  describe('getV1 / getV2', () => {
    it('returns the beta versions before resolve is called', () => {
      expect(dashboardAPIVersionResolver.getV1()).toBe('v1beta1');
      expect(dashboardAPIVersionResolver.getV2()).toBe('v2beta1');
    });

    it('returns the resolved versions after resolve', async () => {
      serveDashboardGroup(['v2', 'v1']);
      await dashboardAPIVersionResolver.resolve();
      expect(dashboardAPIVersionResolver.getV1()).toBe('v1');
      expect(dashboardAPIVersionResolver.getV2()).toBe('v2');
    });
  });
});
