import { throwError } from 'rxjs';

import { type CurrentUserDTO, OrgRole } from '@grafana/data';
import { type BackendSrv, config, getBackendSrv, invalidateAPIDiscovery, setBackendSrv } from '@grafana/runtime';
import { setAPIDiscoveryForTesting } from '@grafana/runtime/internal';
import { mockLogger, setTestFlags } from '@grafana/test-utils/unstable';

import { dashboardAPIVersionResolver } from './DashboardAPIVersionResolver';
import { UnifiedDashboardAPI } from './UnifiedDashboardAPI';
import { getDashboardAPI, setDashboardAPI } from './dashboard_api';
import { K8sDashboardAPI, getK8sV1DashboardApiConfig } from './v1';
import { K8sDashboardV2API, getK8sV2DashboardApiConfig } from './v2';

const originalBackendSrv = getBackendSrv();
const originalUser = config.bootData.user;

function mockDiscoveryResponse(versions: string[]) {
  setAPIDiscoveryForTesting([{ group: 'dashboard.grafana.app', versions, preferredVersion: versions[0] }]);
}

function mockDiscoveryFailure() {
  invalidateAPIDiscovery();
  mockLogger('grafana/runtime.apis.discovery');
  config.bootData.user = { isSignedIn: true, orgRole: OrgRole.Viewer } as CurrentUserDTO;
  setBackendSrv({ fetch: () => throwError(() => ({ status: 500, data: {} })) } as unknown as BackendSrv);
}

beforeAll(() => {
  dashboardAPIVersionResolver.set({ v1: 'v1beta1', v2: 'v2beta1' });
});

afterAll(() => {
  dashboardAPIVersionResolver.reset();
});

describe('DashboardApi', () => {
  afterEach(() => {
    setDashboardAPI(undefined);
    setTestFlags({});
  });

  describe('with dashboardNewLayouts off', () => {
    beforeEach(() => {
      setTestFlags({ dashboardNewLayouts: false });
    });

    it('should use unified api by default', async () => {
      expect(await getDashboardAPI()).toBeInstanceOf(UnifiedDashboardAPI);
    });

    it('should allow overriding the unified client in test environment', async () => {
      const unified = new UnifiedDashboardAPI();
      setDashboardAPI({ unified });
      expect(await getDashboardAPI()).toBe(unified);
    });
  });

  describe('with dashboardNewLayouts true (default)', () => {
    it('should use v2 api by default', async () => {
      expect(await getDashboardAPI()).toBeInstanceOf(K8sDashboardV2API);
    });

    it('should allow overriding clients in test environment', async () => {
      const v2 = new K8sDashboardV2API();
      setDashboardAPI({ unified: new UnifiedDashboardAPI(), v2 });
      expect(await getDashboardAPI()).toBe(v2);
    });
  });

  it('should return v1 if it is passed in the params', async () => {
    expect(await getDashboardAPI('v1')).toBeInstanceOf(K8sDashboardAPI);
  });

  it('should return v2 if it is passed in the params', async () => {
    expect(await getDashboardAPI('v2')).toBeInstanceOf(K8sDashboardV2API);
  });

  describe('client rebuild after transient discovery failure', () => {
    beforeEach(() => {
      dashboardAPIVersionResolver.reset();
      setDashboardAPI(undefined);
      jest.spyOn(console, 'log').mockImplementation();
    });

    afterEach(() => {
      dashboardAPIVersionResolver.reset();
      setDashboardAPI(undefined);
      invalidateAPIDiscovery();
      setBackendSrv(originalBackendSrv);
      config.bootData.user = originalUser;
    });

    it('should rebuild clients with correct versions after discovery recovers', async () => {
      // First call: discovery fails → clients built with beta fallback
      mockDiscoveryFailure();
      await getDashboardAPI('v2');
      expect(getK8sV2DashboardApiConfig().version).toBe('v2beta1');

      // Second call: discovery succeeds → clients rebuilt with stable versions
      mockDiscoveryResponse(['v2', 'v1']);
      await getDashboardAPI('v2');
      expect(getK8sV2DashboardApiConfig().version).toBe('v2');
      expect(getK8sV1DashboardApiConfig().version).toBe('v1');
    });
  });
});
