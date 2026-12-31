import { configureStore } from '@reduxjs/toolkit';
import { advanceBy } from 'jest-date-mock';
import { type UnknownAction } from 'redux';
import { of } from 'rxjs';
import { createFetchResponse } from 'test/helpers/createFetchResponse';

import { store } from '@grafana/data';
import { type BackendSrv, config, locationService, setBackendSrv } from '@grafana/runtime';
import { type SceneVariableSet } from '@grafana/scenes';
import {
  type Spec as DashboardV2Spec,
  defaultCustomVariableSpec,
  defaultSpec as defaultDashboardV2Spec,
} from '@grafana/schema/apis/dashboard.grafana.app/v2';
import { setTestFlags, testWithFlags } from '@grafana/test-utils/unstable';
import { provisioningAPIv0alpha1 } from 'app/api/clients/provisioning/v0alpha1';
import { markAsUrlRewrite } from 'app/core/navigation/urlRewrite';
import { contextSrv } from 'app/core/services/context_srv';
import { setMobileViewport } from 'app/features/dashboard-scene/utils/mobileViewportTestUtils';
import { getDashboardAPI } from 'app/features/dashboard/api/dashboard_api';
import { DashboardVersionError, type DashboardWithAccessInfo } from 'app/features/dashboard/api/types';
import { consumeDashboardFetchTiming } from 'app/features/dashboard/services/DashboardFetchTiming';
import {
  type DashboardLoaderSrv,
  type DashboardLoaderSrvV2,
  setDashboardLoaderSrv,
} from 'app/features/dashboard/services/DashboardLoaderSrv';
import { initializeReportRenderReadinessObserver } from 'app/features/dashboard/services/ReportRenderReadinessObserver';
import { getDashboardSnapshotSrv } from 'app/features/dashboard/services/SnapshotSrv';
import { playlistSrv } from 'app/features/playlist/PlaylistSrv';
import { DASHBOARD_FROM_LS_KEY, type DashboardDataDTO, type DashboardDTO, DashboardRoutes } from 'app/types/dashboard';

import { removeVariable } from '../actions/variable/removeVariable';
import {
  getPendingChangePreview,
  getScenePendingChangePreview,
  isPreviewingPendingChanges,
  loadPendingChangePreview,
  type PendingChangePreview,
  type PendingChangesHistory,
} from '../lifecycle/pendingChangePreview';
import { reloadPendingChangesPage } from '../lifecycle/pendingChangesPageReload';
import { DashboardScene } from '../scene/DashboardScene';
import * as DashboardTemplateExtensionModule from '../settings/enterprise-components/DashboardTemplateExtension';
import { DashboardInteractions } from '../utils/interactions';
import { setupLoadDashboardMock, setupLoadDashboardMockReject } from '../utils/test-utils';

import {
  DashboardScenePageStateManager,
  DashboardScenePageStateManagerV2,
  UnifiedDashboardScenePageStateManager,
  DASHBOARD_CACHE_TTL,
  getDashboardScenePageStateManager,
  reloadDashboardInPlace,
} from './DashboardScenePageStateManager';

jest.mock('../settings/enterprise-components/DashboardTemplateExtension', () => ({
  ...jest.requireActual('../settings/enterprise-components/DashboardTemplateExtension'),
  getDashboardTemplateExtension: jest.fn(() =>
    jest.requireActual('../settings/enterprise-components/DashboardTemplateExtension').getDashboardTemplateExtension()
  ),
}));

afterEach(() => {
  jest
    .mocked(DashboardTemplateExtensionModule.getDashboardTemplateExtension)
    .mockReset()
    .mockImplementation(
      jest.requireActual('../settings/enterprise-components/DashboardTemplateExtension').getDashboardTemplateExtension
    );
});

const fetchMock = jest.fn();

jest.mock('@grafana/runtime', () => {
  const original = jest.requireActual('@grafana/runtime');
  const originalGetBackendSrv = original.getBackendSrv;
  return {
    ...original,
    getBackendSrv: () => {
      const originalSrv = originalGetBackendSrv();
      return {
        ...originalSrv,
        fetch: fetchMock,
      };
    },
    config: {
      ...original.config,
      featureToggles: {
        ...original.config.featureToggles,
      },
      datasources: {
        'gdev-testdata': {
          id: 7,
          uid: 'abc',
          type: 'grafana-testdata-datasource',
          name: 'gdev-testdata',
          meta: {
            id: 'grafana-testdata-datasource',
            type: 'datasource',
            name: 'TestData',
            aliasIDs: ['testdata'],
          },
        },
        '-- Grafana --': {
          id: -1,
          uid: 'grafana',
          type: 'datasource',
          name: '-- Grafana --',
          meta: {
            id: 'grafana',
            type: 'datasource',
            name: '-- Grafana --',
          },
        },
      },
      defaultDatasource: 'gdev-testdata',
    },
  };
});

jest.mock('app/features/dashboard/api/dashboard_api', () => ({
  getDashboardAPI: jest.fn(),
}));

jest.mock('app/features/dashboard/services/ReportRenderReadinessObserver', () => ({
  initializeReportRenderReadinessObserver: jest.fn(),
}));

jest.mock('app/features/playlist/PlaylistSrv', () => ({
  playlistSrv: {
    state: {
      isPlaying: false,
    },
  },
}));

const mockUserStorageGetItem = jest.fn();
const mockGetPanelPluginMetasMap = jest.fn();
jest.mock('@grafana/runtime/internal', () => {
  const actual = jest.requireActual('@grafana/runtime/internal');
  return {
    ...actual,
    UserStorage: jest.fn().mockImplementation(() => ({ getItem: mockUserStorageGetItem })),
    getPanelPluginMetasMap: (...args: unknown[]) =>
      mockGetPanelPluginMetasMap(...args) ?? actual.getPanelPluginMetasMap(...args),
  };
});

const mockFetchPredefinedVariables = jest.fn();
jest.mock('../utils/predefinedVariables', () => ({
  ...jest.requireActual('../utils/predefinedVariables'),
  // Default to no predefined variables so unrelated tests are unaffected.
  fetchPredefinedVariables: (...args: unknown[]) => {
    const result = mockFetchPredefinedVariables(...args);
    // Preserve null (fetch failure); only default when the mock is unset.
    return result === undefined ? Promise.resolve([]) : result;
  },
}));

const mockResolveLegacyDatasourceNames = jest.fn();
jest.mock('../serialization/resolveLegacyDatasourceNames', () => ({
  resolveLegacyDatasourceNames: (...args: unknown[]) => mockResolveLegacyDatasourceNames(...args),
}));

const createTestStore = () =>
  configureStore({
    reducer: {
      [provisioningAPIv0alpha1.reducerPath]: provisioningAPIv0alpha1.reducer,
    },
    middleware: (getDefaultMiddleware) => getDefaultMiddleware().concat(provisioningAPIv0alpha1.middleware),
  });

let testStore: ReturnType<typeof createTestStore>;

jest.mock('../lifecycle/pendingChangePreview', () => {
  const actual = jest.requireActual('../lifecycle/pendingChangePreview');
  return {
    ...actual,
    isPreviewingPendingChanges: jest.fn(actual.isPreviewingPendingChanges),
    loadPendingChangePreview: jest.fn(actual.loadPendingChangePreview),
    getPendingChangePreview: jest.fn(actual.getPendingChangePreview),
    getScenePendingChangePreview: jest.fn(actual.getScenePendingChangePreview),
  };
});

jest.mock('app/store/store', () => {
  const actual = jest.requireActual('app/store/store');
  return {
    ...actual,
    dispatch: jest.fn((action: UnknownAction) => {
      if (testStore) {
        return testStore.dispatch(action);
      }
      return action;
    }),
  };
});

const setupDashboardAPI = (
  d: DashboardWithAccessInfo<DashboardV2Spec> | undefined,
  spy: jest.Mock,
  effect?: () => void
) => {
  (getDashboardAPI as jest.Mock).mockImplementation(() =>
    Promise.resolve({
      getDashboardDTO: async () => {
        spy();
        effect?.();
        return d;
      },
      deleteDashboard: jest.fn(),
      saveDashboard: jest.fn(),
    })
  );
};

const setupV1FailureV2Success = (
  v2Response: DashboardWithAccessInfo<DashboardV2Spec> = {
    access: {},
    apiVersion: 'v2beta1',
    kind: 'DashboardWithAccessInfo',
    metadata: {
      name: 'fake-dash',
      creationTimestamp: '',
      resourceVersion: '1',
    },
    spec: { ...defaultDashboardV2Spec() },
  }
) => {
  const getDashSpy = jest.fn();
  setupLoadDashboardMockReject(new DashboardVersionError('v2beta1'));
  setupDashboardAPI(v2Response, getDashSpy);
  return getDashSpy;
};

// Mock the DashboardLoaderSrv
const mockDashboardLoader = {
  loadDashboard: jest.fn(),
  loadSnapshot: jest.fn(),
};

// Set the mock loader
setDashboardLoaderSrv(mockDashboardLoader as unknown as DashboardLoaderSrv);

// Test helpers for query parameter processing tests
const mockTimeAndLocation = (mockNow: Date, queryParams: Record<string, string>) => {
  const originalDateNow = Date.now;
  Date.now = jest.fn(() => mockNow.getTime());

  const mockGetSearch = jest.fn().mockReturnValue(new URLSearchParams());
  const mockGetSearchObject = jest.fn().mockReturnValue(queryParams);

  locationService.getSearch = mockGetSearch;
  locationService.getSearchObject = mockGetSearchObject;

  return () => {
    Date.now = originalDateNow;
  };
};

const withFeatureToggle = (enabled: boolean, testFn: () => Promise<void>) => async () => {
  setTestFlags({ reloadDashboardsOnParamsChange: enabled });

  try {
    await testFn();
  } finally {
    setTestFlags({});
  }
};

// Test constants
const MOCK_DASHBOARD = { dashboard: { uid: 'fake-dash', editable: true }, meta: {} };
const MOCK_NOW = new Date('2023-10-01T12:00:00.000Z');

// Reset the mock between tests
beforeEach(() => {
  jest.clearAllMocks();
  mockDashboardLoader.loadDashboard.mockReset();
  mockDashboardLoader.loadSnapshot.mockReset();
  fetchMock.mockReset();
  mockUserStorageGetItem.mockReset();

  // Reset locationService mocks
  locationService.getSearch = jest.fn().mockReturnValue(new URLSearchParams());
  locationService.getSearchObject = jest.fn().mockReturnValue({});

  testStore = createTestStore();
});

describe('DashboardScenePageStateManager v1', () => {
  afterEach(() => {
    store.delete(DASHBOARD_FROM_LS_KEY);

    setBackendSrv({
      get: jest.fn(),
    } as unknown as BackendSrv);
  });

  describe('when fetching/loading a dashboard', () => {
    it('should call loader from server if the dashboard is not cached', async () => {
      const loadDashboardMock = setupLoadDashboardMock({ dashboard: { uid: 'fake-dash', editable: true }, meta: {} });

      const loader = new DashboardScenePageStateManager({});
      await loader.loadDashboard({ uid: 'fake-dash', route: DashboardRoutes.Normal });

      expect(loadDashboardMock).toHaveBeenCalledWith('db', '', 'fake-dash', undefined, { alertNotFound: true });

      // should use cache second time
      await loader.loadDashboard({ uid: 'fake-dash', route: DashboardRoutes.Normal });
      expect(loadDashboardMock.mock.calls.length).toBe(1);
    });

    it('should resolve legacy datasource names before building the scene', async () => {
      const dashboard = { uid: 'fake-dash', editable: true };
      setupLoadDashboardMock({ dashboard, meta: {} });

      const loader = new DashboardScenePageStateManager({});
      await loader.loadDashboard({ uid: 'fake-dash', route: DashboardRoutes.Normal });

      expect(mockResolveLegacyDatasourceNames).toHaveBeenCalledWith(expect.objectContaining(dashboard));
    });

    it('should not fetch predefined variables for v1 dashboards', async () => {
      setupLoadDashboardMock({ dashboard: { uid: 'fake-dash', editable: true }, meta: {} });

      const loader = new DashboardScenePageStateManager({});
      await loader.loadDashboard({ uid: 'fake-dash', route: DashboardRoutes.Normal });

      expect(mockFetchPredefinedVariables).not.toHaveBeenCalled();
    });

    it('should register report render readiness observer for render-authenticated normal route', async () => {
      const loadDashboardMock = setupLoadDashboardMock(MOCK_DASHBOARD);
      const originalAuthBy = contextSrv.user.authenticatedBy;
      contextSrv.user.authenticatedBy = 'render';

      const loader = new DashboardScenePageStateManager({});

      try {
        await loader.loadDashboard({ uid: 'fake-dash', route: DashboardRoutes.Normal });
        expect(loadDashboardMock).toHaveBeenCalledWith('db', '', 'fake-dash', undefined, { alertNotFound: true });
        expect(initializeReportRenderReadinessObserver as jest.Mock).toHaveBeenCalled();
      } finally {
        contextSrv.user.authenticatedBy = originalAuthBy;
      }
    });

    it('should not register report render readiness observer for non-render normal route', async () => {
      const loadDashboardMock = setupLoadDashboardMock(MOCK_DASHBOARD);
      const originalAuthBy = contextSrv.user.authenticatedBy;
      contextSrv.user.authenticatedBy = '';

      const loader = new DashboardScenePageStateManager({});

      try {
        await loader.loadDashboard({ uid: 'fake-dash', route: DashboardRoutes.Normal });
        expect(loadDashboardMock).toHaveBeenCalledWith('db', '', 'fake-dash', undefined, { alertNotFound: true });
        expect(initializeReportRenderReadinessObserver as jest.Mock).not.toHaveBeenCalled();
      } finally {
        contextSrv.user.authenticatedBy = originalAuthBy;
      }
    });

    describe('reloadDashboardsOnParamsChange feature toggle', () => {
      it(
        'should process query params when enabled',
        withFeatureToggle(true, async () => {
          const cleanup = mockTimeAndLocation(MOCK_NOW, {
            from: 'now-1h',
            to: 'now',
            timezone: 'UTC',
            extraParam: 'shouldBeRemoved',
          });

          const expectedFromISO = '2023-10-01T06:00:00.000Z'; // now-1h (calculated by dateMath)
          const expectedToISO = '2023-10-01T12:00:00.000Z'; // now

          const loadDashboardMock = setupLoadDashboardMock(MOCK_DASHBOARD);

          const loader = new DashboardScenePageStateManager({});
          await loader.loadDashboard({ uid: 'fake-dash', route: DashboardRoutes.Normal });

          // Verify that loadDashboard was called with processed query params
          expect(loadDashboardMock).toHaveBeenCalledWith(
            'db',
            '',
            'fake-dash',
            expect.objectContaining({
              from: expectedFromISO,
              to: expectedToISO,
            }),
            { alertNotFound: true }
          );

          // Verify that extra parameters were filtered out (including timezone)
          const callArgs = loadDashboardMock.mock.calls[0][3];
          expect(callArgs).not.toHaveProperty('extraParam');
          expect(callArgs).not.toHaveProperty('timezone'); // timezone is filtered out by design

          cleanup();
        })
      );

      it(
        'should pass undefined query params when disabled',
        withFeatureToggle(false, async () => {
          const loadDashboardMock = setupLoadDashboardMock(MOCK_DASHBOARD);

          const loader = new DashboardScenePageStateManager({});
          await loader.loadDashboard({ uid: 'fake-dash', route: DashboardRoutes.Normal });

          // Verify that loadDashboard was called without query params (3 parameters only)
          expect(loadDashboardMock).toHaveBeenCalledWith('db', '', 'fake-dash', undefined, { alertNotFound: true });
        })
      );

      it(
        'should filter parameters correctly when enabled',
        withFeatureToggle(true, async () => {
          const cleanup = mockTimeAndLocation(MOCK_NOW, {
            from: 'now-6h',
            to: 'now',
            'var-server': 'web-01',
            'var-env': 'production',
            scopes: 'scope1,scope2',
            version: '2',
            refresh: '5s', // should be filtered out
            theme: 'dark', // should be filtered out
            kiosk: 'true', // should be filtered out
          });

          const expectedFromISO = '2023-10-01T06:00:00.000Z'; // now-6h
          const expectedToISO = '2023-10-01T12:00:00.000Z'; // now

          const loadDashboardMock = setupLoadDashboardMock(MOCK_DASHBOARD);

          const loader = new DashboardScenePageStateManager({});
          await loader.loadDashboard({ uid: 'fake-dash', route: DashboardRoutes.Normal });

          const callArgs = loadDashboardMock.mock.calls[0][3];

          // Should keep allowed parameters with specific expected values
          expect(callArgs).toEqual(
            expect.objectContaining({
              from: expectedFromISO,
              to: expectedToISO,
              'var-server': 'web-01',
              'var-env': 'production',
              scopes: 'scope1,scope2',
              version: '2',
            })
          );

          // Should filter out disallowed parameters
          expect(callArgs).toEqual(
            expect.not.objectContaining({
              refresh: expect.anything(),
              theme: expect.anything(),
              kiosk: expect.anything(),
            })
          );

          cleanup();
        })
      );
    });

    it("should error when the dashboard doesn't exist", async () => {
      setupLoadDashboardMockReject({
        status: 404,
        statusText: 'Not Found',
        data: {
          message: 'Dashboard not found',
        },
        config: {
          method: 'GET',
          url: 'api/dashboards/uid/adfjq9edwm0hsdsa',
          retry: 0,
          headers: {
            'X-Grafana-Org-Id': 1,
          },
          hideFromInspector: true,
        },
        isHandled: true,
      });

      const loader = new DashboardScenePageStateManager({});

      await loader.loadDashboard({ uid: 'fake-dash', route: DashboardRoutes.Normal });

      expect(loader.state.dashboard).toBeUndefined();
      expect(loader.state.isLoading).toBe(false);
      expect(loader.state.loadError).toEqual({
        status: 404,
        messageId: undefined,
        message: 'Dashboard not found',
      });
    });

    describe('when captured by the image renderer', () => {
      let messageChannel: jest.Mock;

      beforeEach(() => {
        messageChannel = jest.fn();
        window.__grafanaImageRendererMessageChannel = messageChannel;
      });

      afterEach(() => {
        delete (window as Record<string, unknown>).__grafanaImageRendererMessageChannel;
      });

      it('reports why the dashboard failed to load', async () => {
        setupLoadDashboardMockReject({
          status: 403,
          statusText: 'Forbidden',
          data: { message: 'Access denied to this dashboard' },
          config: { method: 'GET', url: 'api/dashboards/uid/denied', retry: 0, headers: {}, hideFromInspector: true },
          isHandled: true,
        });

        const loader = new DashboardScenePageStateManager({});
        await loader.loadDashboard({ uid: 'denied', route: DashboardRoutes.Normal });

        expect(messageChannel).toHaveBeenCalledTimes(1);
        expect(JSON.parse(messageChannel.mock.calls[0][0])).toEqual({
          type: 'REPORT_RENDER_COMPLETE',
          data: { success: false, error: { status: 403, message: 'Access denied to this dashboard' } },
        });
      });

      it('reports why a snapshot failed to load', async () => {
        // Make sure this test uses the loader mock that it configures below.
        setDashboardLoaderSrv(mockDashboardLoader as unknown as DashboardLoaderSrv);
        mockDashboardLoader.loadSnapshot.mockRejectedValue({
          status: 404,
          statusText: 'Not Found',
          data: { message: 'Snapshot not found' },
          config: { method: 'GET', url: 'api/snapshots/gone', retry: 0, headers: {}, hideFromInspector: true },
          isHandled: true,
        });

        const loader = new DashboardScenePageStateManager({});
        await loader.loadSnapshot('gone');

        expect(messageChannel).toHaveBeenCalledTimes(1);
        expect(JSON.parse(messageChannel.mock.calls[0][0])).toEqual({
          type: 'REPORT_RENDER_COMPLETE',
          data: { success: false, error: { status: 404, message: 'Snapshot not found' } },
        });
      });

      it('does not report a failure when the dashboard must be loaded as another version', async () => {
        setupLoadDashboardMockReject(new DashboardVersionError('v2beta1'));

        const loader = new DashboardScenePageStateManager({});
        await expect(loader.loadDashboard({ uid: 'fake-dash', route: DashboardRoutes.Normal })).rejects.toThrow(
          DashboardVersionError
        );

        expect(messageChannel).not.toHaveBeenCalled();
      });

      it('does not report a failure when the dashboard loads', async () => {
        setupLoadDashboardMock({ dashboard: { uid: 'fake-dash' }, meta: {} });

        const loader = new DashboardScenePageStateManager({});
        await loader.loadDashboard({ uid: 'fake-dash', route: DashboardRoutes.Normal });

        expect(messageChannel).not.toHaveBeenCalled();
      });
    });

    it('should load the panel plugin metas as part of loading the dashboard', async () => {
      const loadDashboardMock = setupLoadDashboardMock({ dashboard: { uid: 'fake-dash' }, meta: {} });
      let resolveMetas: () => void = () => {};
      mockGetPanelPluginMetasMap.mockReturnValueOnce(new Promise<void>((resolve) => (resolveMetas = resolve)));

      const loader = new DashboardScenePageStateManager({});
      const loading = loader.loadDashboard({ uid: 'fake-dash', route: DashboardRoutes.Normal });

      expect(mockGetPanelPluginMetasMap).toHaveBeenCalled();

      resolveMetas();
      await loading;

      expect(loadDashboardMock).toHaveBeenCalledWith('db', '', 'fake-dash', undefined, { alertNotFound: true });
      expect(loader.state.dashboard?.state.uid).toBe('fake-dash');
    });

    it('should clear current dashboard while loading next', async () => {
      setupLoadDashboardMock({ dashboard: { uid: 'fake-dash', editable: true }, meta: {} });

      const loader = new DashboardScenePageStateManager({});
      await loader.loadDashboard({ uid: 'fake-dash', route: DashboardRoutes.Normal });

      expect(loader.state.dashboard).toBeDefined();

      setupLoadDashboardMock({ dashboard: { uid: 'fake-dash2', editable: true }, meta: {} });

      loader.loadDashboard({ uid: 'fake-dash2', route: DashboardRoutes.Normal });

      expect(loader.state.isLoading).toBe(true);
      expect(loader.state.dashboard).toBeUndefined();
    });

    it('should initialize the dashboard scene with the loaded dashboard', async () => {
      setupLoadDashboardMock({ dashboard: { uid: 'fake-dash' }, meta: {} });

      const loader = new DashboardScenePageStateManager({});
      await loader.loadDashboard({ uid: 'fake-dash', route: DashboardRoutes.Normal });

      expect(loader.state.dashboard?.state.uid).toBe('fake-dash');
      expect(loader.state.loadError).toBe(undefined);
      expect(loader.state.isLoading).toBe(false);
    });

    it('should use DashboardScene creator to initialize the scene', async () => {
      setupLoadDashboardMock({ dashboard: { uid: 'fake-dash' }, meta: {} });

      const loader = new DashboardScenePageStateManager({});
      await loader.loadDashboard({ uid: 'fake-dash', route: DashboardRoutes.Normal });

      expect(loader.state.dashboard).toBeInstanceOf(DashboardScene);
      expect(loader.state.isLoading).toBe(false);
    });

    it('should record dashboard fetch timing for the loaded uid', async () => {
      setupLoadDashboardMock({ dashboard: { uid: 'fake-dash' }, meta: {} });

      const loader = new DashboardScenePageStateManager({});
      await loader.loadDashboard({ uid: 'fake-dash', route: DashboardRoutes.Normal });

      expect(consumeDashboardFetchTiming('fake-dash')).toBeGreaterThanOrEqual(0);
    });

    it('should not record dashboard fetch timing when the fetch is cancelled', async () => {
      // fetchDashboard swallows cancelled fetch errors and resolves to null (see isFetchError(e) && e.cancelled).
      setupLoadDashboardMockReject({ status: 0, data: null, cancelled: true });

      const loader = new DashboardScenePageStateManager({});
      await loader.loadDashboard({ uid: 'fake-dash-cancelled', route: DashboardRoutes.Normal });

      expect(consumeDashboardFetchTiming('fake-dash-cancelled')).toBeUndefined();
    });

    it('should use DashboardScene creator to initialize the snapshot scene', async () => {
      setupLoadDashboardMock({ dashboard: { uid: 'fake-dash' }, meta: {} });

      const loader = new DashboardScenePageStateManager({});
      await loader.loadSnapshot('fake-slug');

      expect(loader.state.dashboard).toBeInstanceOf(DashboardScene);
      expect(loader.state.isLoading).toBe(false);
    });

    it('should store the snapshot key in meta.snapshotKey', async () => {
      setupLoadDashboardMock({ dashboard: { uid: 'fake-dash' }, meta: {} });

      const loader = new DashboardScenePageStateManager({});
      await loader.loadSnapshot('fake-slug');

      expect(loader.state.dashboard?.state.meta.snapshotKey).toBe('fake-slug');
    });

    describe('AssistantPreview', () => {
      const previewUid = btoa('preview-key');
      const v1StoredDashboard = { title: 'Preview', panels: [], schemaVersion: 40 };
      const v2StoredDashboard = { title: 'Preview', elements: {}, layout: { kind: 'GridLayout', spec: { items: [] } } };

      it('should load v1 dashboard from user storage', async () => {
        mockUserStorageGetItem.mockResolvedValue(JSON.stringify(v1StoredDashboard));

        const loader = new DashboardScenePageStateManager({});
        const result = await loader.fetchDashboard({ uid: previewUid, route: DashboardRoutes.AssistantPreview });

        expect(result).toEqual({ dashboard: v1StoredDashboard, meta: expect.any(Object) });
      });

      it('should throw DashboardVersionError when stored dashboard is v2', async () => {
        mockUserStorageGetItem.mockResolvedValue(JSON.stringify(v2StoredDashboard));

        const loader = new DashboardScenePageStateManager({});
        await expect(
          loader.fetchDashboard({ uid: previewUid, route: DashboardRoutes.AssistantPreview })
        ).rejects.toThrow(DashboardVersionError);
      });
    });

    describe('New dashboards', () => {
      it('Should have new empty model and should not be cached', async () => {
        const loader = new DashboardScenePageStateManager({});

        await loader.loadDashboard({ uid: '', route: DashboardRoutes.New });
        const dashboard = loader.state.dashboard!;

        expect(dashboard.state.isEditing).toBe(undefined);
        expect(dashboard.state.isDirty).toBe(false);

        dashboard.setState({ title: 'Changed' });

        await loader.loadDashboard({ uid: '', route: DashboardRoutes.New });
        const dashboard2 = loader.state.dashboard!;

        expect(dashboard2.state.title).toBe('New dashboard');
      });
    });

    describe('caching', () => {
      it('should return cached scene if updated_at matches', async () => {
        const loader = new DashboardScenePageStateManager({});

        // set cache
        loader.setSceneCache(
          'fake-dash',
          new DashboardScene({ title: 'Dashboard 1', uid: 'fake-dash', meta: { created: '1' }, version: 0 }, 'v1')
        );

        // should return cached scene
        expect(
          loader.transformResponseToScene(
            {
              meta: { created: '1' },
              dashboard: { title: 'Dashboard 1', uid: 'fake-dash', schemaVersion: 1, version: 0 },
            },
            { uid: 'fake-dash', route: DashboardRoutes.Normal }
          )?.state.title
        ).toBe('Dashboard 1');

        // try loading new scene
        loader.transformResponseToScene(
          {
            meta: { created: '2' },
            dashboard: { title: 'Dashboard 2', uid: 'fake-dash', schemaVersion: 1, version: 0 },
          },
          { uid: 'fake-dash', route: DashboardRoutes.Normal }
        );

        // should update cache with new scene
        expect(loader.getSceneFromCache('fake-dash').state.title).toBe('Dashboard 2');
      });

      it('public dashboard: should build scene from API and not reuse or keep stale scene cache', () => {
        const loader = new DashboardScenePageStateManager({});
        const accessToken = 'public-access-token';
        const staleScene = new DashboardScene(
          {
            title: 'Stale cached title',
            uid: 'underlying-dash-uid',
            meta: { created: 'same-created' },
            version: 2,
          },
          'v1'
        );

        loader.setSceneCache(accessToken, staleScene);

        const rsp: DashboardDTO = {
          meta: { created: 'same-created' },
          dashboard: {
            uid: 'underlying-dash-uid',
            title: 'Fresh from API',
            schemaVersion: 38,
            version: 2,
          } as DashboardDataDTO,
        };

        const scene = loader.transformResponseToScene(rsp, {
          uid: accessToken,
          route: DashboardRoutes.Public,
        });

        expect(rsp.dashboard?.title).toBe('Fresh from API');
        expect(scene).not.toBe(staleScene);
        expect(scene?.state.title).toBe('Fresh from API');
      });

      it('should take scene from cache if it exists', async () => {
        setupLoadDashboardMock({ dashboard: { uid: 'fake-dash', version: 10 }, meta: {} });

        const loader = new DashboardScenePageStateManager({});

        await loader.loadDashboard({ uid: 'fake-dash', route: DashboardRoutes.Normal });

        loader.state.dashboard?.onEnterEditMode();

        expect(loader.state.dashboard?.state.isEditing).toBe(true);

        loader.clearState();

        // now load it again
        await loader.loadDashboard({ uid: 'fake-dash', route: DashboardRoutes.Normal });

        // should still be editing
        expect(loader.state.dashboard?.state.isEditing).toBe(true);
        expect(loader.state.dashboard?.state.version).toBe(10);

        loader.clearState();

        loader.setDashboardCache('fake-dash', {
          dashboard: { title: 'new version', uid: 'fake-dash', version: 11, schemaVersion: 30 },
          meta: {},
        });

        // now load a third time
        await loader.loadDashboard({ uid: 'fake-dash', route: DashboardRoutes.Normal });

        expect(loader.state.dashboard!.state.isEditing).toBe(undefined);
        expect(loader.state.dashboard!.state.version).toBe(11);
      });

      it('should cache the dashboard DTO', async () => {
        setupLoadDashboardMock({ dashboard: { uid: 'fake-dash' }, meta: {} });

        const loader = new DashboardScenePageStateManager({});

        expect(loader.getDashboardFromCache('fake-dash')).toBeNull();

        await loader.loadDashboard({ uid: 'fake-dash', route: DashboardRoutes.Normal });

        expect(loader.getDashboardFromCache('fake-dash')).toBeDefined();
      });

      it('should load dashboard DTO from cache if requested again within 2s', async () => {
        const loadDashSpy = jest.fn();
        setupLoadDashboardMock({ dashboard: { uid: 'fake-dash' }, meta: {} }, loadDashSpy);

        const loader = new DashboardScenePageStateManager({});

        expect(loader.getDashboardFromCache('fake-dash')).toBeNull();

        await loader.fetchDashboard({ uid: 'fake-dash', route: DashboardRoutes.Normal });
        expect(loadDashSpy).toHaveBeenCalledTimes(1);

        advanceBy(DASHBOARD_CACHE_TTL / 2);
        await loader.fetchDashboard({ uid: 'fake-dash', route: DashboardRoutes.Normal });
        expect(loadDashSpy).toHaveBeenCalledTimes(1);

        advanceBy(DASHBOARD_CACHE_TTL / 2 + 1);
        await loader.fetchDashboard({ uid: 'fake-dash', route: DashboardRoutes.Normal });
        expect(loadDashSpy).toHaveBeenCalledTimes(2);
      });
    });
    describe('URL correction during playlist navigation', () => {
      const mockLocationService = locationService as jest.Mocked<typeof locationService>;
      let originalReplace: typeof locationService.replace;
      let originalGetLocation: typeof locationService.getLocation;

      beforeEach(() => {
        // Store original methods
        originalReplace = locationService.replace;
        originalGetLocation = locationService.getLocation;

        // Mock location service methods
        mockLocationService.replace = jest.fn();
        mockLocationService.getLocation = jest.fn().mockReturnValue({
          pathname: '/d/fake-uid/-warehouse-dashboard-test',
        });

        // Reset playlist service state
        playlistSrv.state.isPlaying = false;
        // Mock console.log to prevent test failures
        jest.spyOn(console, 'log').mockImplementation(() => {});
      });

      afterEach(() => {
        // Restore original location service methods
        locationService.replace = originalReplace;
        locationService.getLocation = originalGetLocation;
        // Restore console.log
        jest.restoreAllMocks();
      });

      it('should perform URL correction when playlist is not active', async () => {
        // Setup dashboard with mismatched URL (simulates emoji hex encoding scenario)
        const dashboardWithUrl = {
          dashboard: { uid: 'fake-uid', title: '📦 Warehouse Dashboard Test' },
          meta: { url: '/d/fake-uid/f09f93a6-warehouse-dashboard-test' }, // hex-encoded emoji
        };
        setupLoadDashboardMock(dashboardWithUrl);

        const loader = new DashboardScenePageStateManager({});
        await loader.loadDashboard({ uid: 'fake-uid', route: DashboardRoutes.Normal });

        // URL correction should happen because playlist is not active
        expect(mockLocationService.replace).toHaveBeenCalledWith(
          markAsUrlRewrite({
            pathname: '/d/fake-uid/f09f93a6-warehouse-dashboard-test',
          })
        );
      });

      it('should skip URL correction when playlist is active', async () => {
        // Set playlist as playing
        playlistSrv.state.isPlaying = true;

        // Setup dashboard with mismatched URL (same scenario as above)
        const dashboardWithUrl = {
          dashboard: { uid: 'fake-uid', title: '📦 Warehouse Dashboard Test' },
          meta: { url: '/d/fake-uid/f09f93a6-warehouse-dashboard-test' }, // hex-encoded emoji
        };
        setupLoadDashboardMock(dashboardWithUrl);

        const loader = new DashboardScenePageStateManager({});
        await loader.loadDashboard({ uid: 'fake-uid', route: DashboardRoutes.Normal });

        // URL correction should NOT happen because playlist is active
        expect(mockLocationService.replace).not.toHaveBeenCalled();
      });

      it('should not perform URL correction when URLs match', async () => {
        // Setup dashboard with matching URL
        const dashboardWithMatchingUrl = {
          dashboard: { uid: 'fake-uid', title: 'Regular Dashboard' },
          meta: { url: '/d/fake-uid/regular-dashboard' },
        };
        setupLoadDashboardMock(dashboardWithMatchingUrl);

        // Set current location to match meta.url
        mockLocationService.getLocation = jest.fn().mockReturnValue({
          pathname: '/d/fake-uid/regular-dashboard',
        });

        const loader = new DashboardScenePageStateManager({});
        await loader.loadDashboard({ uid: 'fake-uid', route: DashboardRoutes.Normal });

        // No URL correction needed since they match
        expect(mockLocationService.replace).not.toHaveBeenCalled();
      });

      it('should handle dashboard without meta.url', async () => {
        // Setup dashboard without URL metadata
        const dashboardWithoutUrl = {
          dashboard: { uid: 'fake-uid', title: 'Dashboard Without URL' },
          meta: {}, // No url property
        };
        setupLoadDashboardMock(dashboardWithoutUrl);

        const loader = new DashboardScenePageStateManager({});
        await loader.loadDashboard({ uid: 'fake-uid', route: DashboardRoutes.Normal });

        // No URL correction should happen since meta.url doesn't exist
        expect(mockLocationService.replace).not.toHaveBeenCalled();
      });

      it('should only perform URL correction for Normal route', async () => {
        // Setup dashboard with mismatched URL
        const dashboardWithUrl = {
          dashboard: { uid: 'fake-uid', title: 'Test Dashboard' },
          meta: { url: '/d/fake-uid/different-path' },
        };
        setupLoadDashboardMock(dashboardWithUrl);

        const loader = new DashboardScenePageStateManager({});

        // Test with non-Normal route (e.g., New route)
        await loader.loadDashboard({ uid: 'fake-uid', route: DashboardRoutes.New });

        // URL correction should NOT happen for non-Normal routes
        expect(mockLocationService.replace).not.toHaveBeenCalled();
      });
    });
  });
});

describe('DashboardScenePageStateManager v2', () => {
  afterEach(() => {
    store.delete(DASHBOARD_FROM_LS_KEY);
  });

  describe('when fetching/loading a dashboard', () => {
    it('should call loader from server if the dashboard is not cached', async () => {
      const getDashSpy = jest.fn();
      setupDashboardAPI(
        {
          access: {},
          apiVersion: 'v2beta1',
          kind: 'DashboardWithAccessInfo',
          metadata: {
            name: 'fake-dash',
            creationTimestamp: '',
            resourceVersion: '1',
          },
          spec: { ...defaultDashboardV2Spec() },
        },
        getDashSpy
      );

      const loader = new DashboardScenePageStateManagerV2({});
      await loader.loadDashboard({ uid: 'fake-dash', route: DashboardRoutes.Normal });

      expect(getDashSpy).toHaveBeenCalledTimes(1);

      // should use cache second time
      await loader.loadDashboard({ uid: 'fake-dash', route: DashboardRoutes.Normal });
      expect(getDashSpy).toHaveBeenCalledTimes(1);
    });

    describe('predefined variables', () => {
      testWithFlags({ 'grafana.dashboardGlobalVariables': true });

      const predefinedVariable = {
        kind: 'CustomVariable' as const,
        spec: {
          name: 'injectedGlobalVar',
          current: { text: 'a', value: 'a' },
          query: 'a,b,c',
          origin: { type: 'global' },
        },
      };

      const folderPredefinedVariable = {
        kind: 'CustomVariable' as const,
        spec: {
          name: 'injectedFolderVar',
          current: { text: 'b', value: 'b' },
          query: 'b,c',
          origin: { type: 'folder', folderUid: 'folder-uid' },
        },
      };

      const updatedPredefinedVariable = {
        kind: 'CustomVariable' as const,
        spec: {
          name: 'injectedGlobalVar',
          current: { text: 'x', value: 'x' },
          query: 'x,y,z',
          origin: { type: 'global' },
        },
      };

      const v2Response = (annotations?: Record<string, string>): DashboardWithAccessInfo<DashboardV2Spec> => ({
        access: {},
        apiVersion: 'v2beta1',
        kind: 'DashboardWithAccessInfo',
        metadata: {
          name: 'fake-dash',
          creationTimestamp: '',
          resourceVersion: '1',
          generation: 1,
          annotations,
        },
        spec: { ...defaultDashboardV2Spec() },
      });

      // Explicit opt-in (`all`/`all`). Absent annotation means not opted in.
      const optedInAnnotations = (extra?: Record<string, string>): Record<string, string> => ({
        'grafana.app/useCrossDashboardVariables': '{"global":"all","folder":"all"}',
        ...extra,
      });

      it('should inject predefined variables into the loaded scene', async () => {
        mockFetchPredefinedVariables.mockResolvedValueOnce([predefinedVariable]);
        setupDashboardAPI(v2Response(optedInAnnotations()), jest.fn());

        const loader = new DashboardScenePageStateManagerV2({});
        await loader.loadDashboard({ uid: 'fake-dash', route: DashboardRoutes.Normal });

        expect(mockFetchPredefinedVariables).toHaveBeenCalledWith(undefined);
        const names = loader.state.dashboard?.state.$variables?.state.variables.map((v) => v.state.name);
        expect(names).toContain('injectedGlobalVar');
      });

      it('should show an opted-in variable that a saved local variable hid once the local is removed', async () => {
        mockFetchPredefinedVariables.mockResolvedValueOnce([predefinedVariable]);
        const rsp = v2Response(optedInAnnotations());
        rsp.spec.variables = [
          { kind: 'CustomVariable', spec: { ...defaultCustomVariableSpec(), name: 'injectedGlobalVar', query: 'x,y' } },
        ];
        setupDashboardAPI(rsp, jest.fn());

        const loader = new DashboardScenePageStateManagerV2({});
        await loader.loadDashboard({ uid: 'fake-dash', route: DashboardRoutes.Normal });
        const dashboard = loader.state.dashboard!;
        // The sidebar runs edit actions such as removeVariable.
        dashboard.state.sidebar.activate();
        const variableSet = dashboard.state.$variables as SceneVariableSet;
        const local = variableSet.getByName('injectedGlobalVar')!;
        expect(local.state.origin).toBeUndefined();

        removeVariable({ source: variableSet, removedObject: local });

        expect(variableSet.state.variables.map((v) => [v.state.name, v.state.origin?.type])).toEqual([
          ['injectedGlobalVar', 'global'],
        ]);
      });

      it('should stash the hidden variable on a scene-cache hit too', async () => {
        mockFetchPredefinedVariables.mockResolvedValueOnce([]).mockResolvedValueOnce([predefinedVariable]);
        const rsp = v2Response(optedInAnnotations());
        rsp.spec.variables = [
          { kind: 'CustomVariable', spec: { ...defaultCustomVariableSpec(), name: 'injectedGlobalVar', query: 'x,y' } },
        ];
        setupDashboardAPI(rsp, jest.fn());

        const loader = new DashboardScenePageStateManagerV2({});
        await loader.loadDashboard({ uid: 'fake-dash', route: DashboardRoutes.Normal });
        const firstScene = loader.state.dashboard;
        loader.clearState();
        await loader.loadDashboard({ uid: 'fake-dash', route: DashboardRoutes.Normal });
        expect(loader.state.dashboard).toBe(firstScene);
        const dashboard = loader.state.dashboard!;
        // The sidebar runs edit actions such as removeVariable.
        dashboard.state.sidebar.activate();
        const variableSet = dashboard.state.$variables as SceneVariableSet;
        const local = variableSet.getByName('injectedGlobalVar')!;
        expect(local.state.origin).toBeUndefined();

        removeVariable({ source: variableSet, removedObject: local });

        expect(variableSet.state.variables.map((v) => [v.state.name, v.state.origin?.type])).toEqual([
          ['injectedGlobalVar', 'global'],
        ]);
      });

      it('should stash the hidden variable when the dashboard reloads', async () => {
        mockFetchPredefinedVariables.mockResolvedValueOnce([]).mockResolvedValueOnce([predefinedVariable]);
        const localVariables: DashboardV2Spec['variables'] = [
          { kind: 'CustomVariable', spec: { ...defaultCustomVariableSpec(), name: 'injectedGlobalVar', query: 'x,y' } },
        ];
        const rsp = v2Response(optedInAnnotations());
        rsp.spec.variables = localVariables;
        setupDashboardAPI(rsp, jest.fn());
        const loader = new DashboardScenePageStateManagerV2({});
        await loader.loadDashboard({ uid: 'fake-dash', route: DashboardRoutes.Normal });

        const reloaded = v2Response(optedInAnnotations());
        reloaded.metadata.generation = 2;
        reloaded.spec.variables = localVariables;
        setupDashboardAPI(reloaded, jest.fn());
        await loader.reloadDashboard({ version: 2, scopes: [], from: 'now-1h', to: 'now' });

        const dashboard = loader.state.dashboard!;
        expect(dashboard.state.version).toBe(2);
        dashboard.state.sidebar.activate();
        const variableSet = dashboard.state.$variables as SceneVariableSet;
        removeVariable({ source: variableSet, removedObject: variableSet.getByName('injectedGlobalVar')! });

        expect(variableSet.state.variables.map((v) => [v.state.name, v.state.origin?.type])).toEqual([
          ['injectedGlobalVar', 'global'],
        ]);
      });

      it('should stash the hidden variable when the dashboard reloads in place', async () => {
        mockFetchPredefinedVariables.mockResolvedValue([predefinedVariable]);
        setupDashboardAPI(v2Response(optedInAnnotations()), jest.fn());
        const loader = new DashboardScenePageStateManagerV2({});
        await loader.loadDashboard({ uid: 'fake-dash', route: DashboardRoutes.Normal });
        const open = loader.state.dashboard!;

        // The stored dashboard now has a local variable that hides the global one.
        const reloaded = v2Response(optedInAnnotations());
        reloaded.metadata.generation = 2;
        reloaded.spec.variables = [
          { kind: 'CustomVariable', spec: { ...defaultCustomVariableSpec(), name: 'injectedGlobalVar', query: 'x,y' } },
        ];
        setupDashboardAPI(reloaded, jest.fn());
        const manager = loader as unknown as UnifiedDashboardScenePageStateManager;
        await expect(
          reloadDashboardInPlace(manager, open, { uid: 'fake-dash', route: DashboardRoutes.Normal })
        ).resolves.toBe(true);

        expect(loader.state.dashboard).toBe(open);
        open.state.sidebar.activate();
        const variableSet = open.state.$variables as SceneVariableSet;
        removeVariable({ source: variableSet, removedObject: variableSet.getByName('injectedGlobalVar')! });

        expect(variableSet.state.variables.map((v) => [v.state.name, v.state.origin?.type])).toEqual([
          ['injectedGlobalVar', 'global'],
        ]);
      });

      it('should load the value this dashboard saved for a predefined variable', async () => {
        mockFetchPredefinedVariables.mockResolvedValueOnce([predefinedVariable]);
        setupDashboardAPI(
          v2Response({
            'grafana.app/useCrossDashboardVariables': JSON.stringify({
              global: 'all',
              folder: 'all',
              values: { injectedGlobalVar: { origin: 'global', text: 'c', value: 'c' } },
            }),
          }),
          jest.fn()
        );

        const loader = new DashboardScenePageStateManagerV2({});
        await loader.loadDashboard({ uid: 'fake-dash', route: DashboardRoutes.Normal });

        const variable = loader.state.dashboard?.state.$variables?.getByName('injectedGlobalVar');
        expect(variable?.getValue()).toBe('c');
        expect(variable?.state.origin).toMatchObject({ type: 'global', defaultCurrent: { text: 'a', value: 'a' } });
      });

      it('should not fetch predefined variables when the denylist annotation is absent', async () => {
        const loader = new DashboardScenePageStateManagerV2({});

        const options = await loader.enrichLoadOptions(v2Response(), {
          uid: 'fake-dash',
          route: DashboardRoutes.Normal,
        });

        expect(mockFetchPredefinedVariables).not.toHaveBeenCalled();
        expect(options.defaultVariables).toEqual([]);
      });

      it('should resolve the folder uid from the folder annotation', async () => {
        const loader = new DashboardScenePageStateManagerV2({});

        await loader.enrichLoadOptions(v2Response(optedInAnnotations({ 'grafana.app/folder': 'folder-uid' })), {
          uid: 'fake-dash',
          route: DashboardRoutes.Normal,
        });

        expect(mockFetchPredefinedVariables).toHaveBeenCalledWith('folder-uid');
      });

      it('should fall back to the url folder uid for new dashboards without a folder annotation', async () => {
        const loader = new DashboardScenePageStateManagerV2({});

        await loader.enrichLoadOptions(v2Response(optedInAnnotations()), {
          uid: '',
          route: DashboardRoutes.New,
          urlFolderUid: 'url-folder-uid',
        });

        expect(mockFetchPredefinedVariables).toHaveBeenCalledWith('url-folder-uid');
      });

      it('should attach an empty defaultVariables list when none are returned', async () => {
        mockFetchPredefinedVariables.mockResolvedValueOnce([]);
        const loader = new DashboardScenePageStateManagerV2({});

        const options = await loader.enrichLoadOptions(v2Response(optedInAnnotations()), {
          uid: 'fake-dash',
          route: DashboardRoutes.Normal,
        });

        expect(options.defaultVariables).toEqual([]);
      });

      it('should not fetch predefined variables for public dashboards', async () => {
        const loader = new DashboardScenePageStateManagerV2({});

        const options = await loader.enrichLoadOptions(v2Response(optedInAnnotations()), {
          uid: 'access-token',
          route: DashboardRoutes.Public,
        });

        expect(mockFetchPredefinedVariables).not.toHaveBeenCalled();
        expect(options.defaultVariables).toBeUndefined();
      });

      describe('global variables load tracking', () => {
        let loadedSpy: jest.SpyInstance;

        beforeEach(() => {
          loadedSpy = jest
            .spyOn(DashboardInteractions, 'predefinedVariablesLoaded')
            .mockImplementation(() => undefined);
        });

        afterEach(() => {
          loadedSpy.mockRestore();
        });

        it('reports loaded counts for global and folder variables', async () => {
          mockFetchPredefinedVariables.mockResolvedValueOnce([predefinedVariable, folderPredefinedVariable]);
          const loader = new DashboardScenePageStateManagerV2({});

          await loader.enrichLoadOptions(v2Response(optedInAnnotations({ 'grafana.app/folder': 'folder-uid' })), {
            uid: 'fake-dash',
            route: DashboardRoutes.Normal,
          });

          expect(loadedSpy).toHaveBeenCalledWith({
            global_count: 1,
            folder_count: 1,
            total_count: 2,
            mode: 'all',
          });
        });

        it('reports zero counts and mode none when the dashboard denies all', async () => {
          const loader = new DashboardScenePageStateManagerV2({});

          await loader.enrichLoadOptions(
            v2Response({
              'grafana.app/useCrossDashboardVariables': '{"global":"none","folder":"none"}',
            }),
            {
              uid: 'fake-dash',
              route: DashboardRoutes.Normal,
            }
          );

          expect(mockFetchPredefinedVariables).not.toHaveBeenCalled();
          expect(loadedSpy).toHaveBeenCalledWith({
            global_count: 0,
            folder_count: 0,
            total_count: 0,
            mode: 'none',
          });
        });

        it('reports zero counts and mode none when the denylist annotation is absent', async () => {
          const loader = new DashboardScenePageStateManagerV2({});

          await loader.enrichLoadOptions(v2Response(), {
            uid: 'fake-dash',
            route: DashboardRoutes.Normal,
          });

          expect(mockFetchPredefinedVariables).not.toHaveBeenCalled();
          expect(loadedSpy).toHaveBeenCalledWith({
            global_count: 0,
            folder_count: 0,
            total_count: 0,
            mode: 'none',
          });
        });

        it('does not report when the feature flag is off', async () => {
          setTestFlags({ 'grafana.dashboardGlobalVariables': false });
          const loader = new DashboardScenePageStateManagerV2({});

          await loader.enrichLoadOptions(v2Response(optedInAnnotations()), {
            uid: 'fake-dash',
            route: DashboardRoutes.Normal,
          });

          expect(loadedSpy).not.toHaveBeenCalled();
        });
      });

      it('should sync predefined variables onto a cached scene on revisit', async () => {
        mockFetchPredefinedVariables
          .mockResolvedValueOnce([predefinedVariable])
          .mockResolvedValueOnce([updatedPredefinedVariable]);
        setupDashboardAPI(v2Response(optedInAnnotations()), jest.fn());

        const loader = new DashboardScenePageStateManagerV2({});
        await loader.loadDashboard({ uid: 'fake-dash', route: DashboardRoutes.Normal });

        const firstQuery = loader.state.dashboard?.state.$variables?.state.variables.find(
          (v) => v.state.name === 'injectedGlobalVar'
        )?.state;
        expect(firstQuery).toMatchObject({ query: 'a,b,c' });

        // Second load hits the scene cache (same generation) but must still apply the
        // freshly fetched predefined variables — scene cache has no TTL.
        await loader.loadDashboard({ uid: 'fake-dash', route: DashboardRoutes.Normal });

        const synced = loader.state.dashboard?.state.$variables?.state.variables.find(
          (v) => v.state.name === 'injectedGlobalVar'
        )?.state;
        expect(synced).toMatchObject({ query: 'x,y,z' });
        expect(loader.state.dashboard).toBe(loader.getSceneFromCache('fake-dash'));
      });

      it('should clear predefined variables from a cached scene when none remain', async () => {
        mockFetchPredefinedVariables.mockResolvedValueOnce([predefinedVariable]).mockResolvedValueOnce([]);
        setupDashboardAPI(v2Response(optedInAnnotations()), jest.fn());

        const loader = new DashboardScenePageStateManagerV2({});
        await loader.loadDashboard({ uid: 'fake-dash', route: DashboardRoutes.Normal });
        expect(loader.state.dashboard?.state.$variables?.state.variables.map((v) => v.state.name)).toContain(
          'injectedGlobalVar'
        );

        await loader.loadDashboard({ uid: 'fake-dash', route: DashboardRoutes.Normal });
        expect(loader.state.dashboard?.state.$variables?.state.variables.map((v) => v.state.name)).not.toContain(
          'injectedGlobalVar'
        );
      });
    });

    it('public dashboard: should build scene from API and not reuse or keep stale scene cache', () => {
      const loader = new DashboardScenePageStateManagerV2({});
      const accessToken = 'public-access-token';
      const generation = 4;
      const staleScene = new DashboardScene(
        {
          title: 'Stale cached title',
          uid: 'dash-uid',
          meta: {},
          version: generation,
        },
        'v2'
      );

      loader.setSceneCache(accessToken, staleScene);

      const rsp: DashboardWithAccessInfo<DashboardV2Spec> = {
        access: {},
        apiVersion: 'v2beta1',
        kind: 'DashboardWithAccessInfo',
        metadata: {
          name: 'dash',
          creationTimestamp: '',
          resourceVersion: '1',
          generation,
        },
        spec: { ...defaultDashboardV2Spec(), title: 'Fresh from API' },
      };

      const scene = loader.transformResponseToScene(rsp, {
        uid: accessToken,
        route: DashboardRoutes.Public,
      });

      expect(rsp.spec?.title).toBe('Fresh from API');
      expect(scene).not.toBe(staleScene);
      expect(scene?.state.title).toBe('Fresh from API');
    });

    it('should register report render readiness observer for render-authenticated normal route', async () => {
      const getDashSpy = jest.fn();
      setupDashboardAPI(
        {
          access: {},
          apiVersion: 'v2beta1',
          kind: 'DashboardWithAccessInfo',
          metadata: {
            name: 'fake-dash',
            creationTimestamp: '',
            resourceVersion: '1',
          },
          spec: { ...defaultDashboardV2Spec() },
        },
        getDashSpy
      );

      const originalAuthBy = contextSrv.user.authenticatedBy;
      contextSrv.user.authenticatedBy = 'render';
      const loader = new DashboardScenePageStateManagerV2({});

      try {
        await loader.loadDashboard({ uid: 'fake-dash', route: DashboardRoutes.Normal });
        expect(getDashSpy).toHaveBeenCalledTimes(1);
        expect(initializeReportRenderReadinessObserver as jest.Mock).toHaveBeenCalled();
      } finally {
        contextSrv.user.authenticatedBy = originalAuthBy;
      }
    });

    it('should not register report render readiness observer for non-render normal route', async () => {
      const getDashSpy = jest.fn();
      setupDashboardAPI(
        {
          access: {},
          apiVersion: 'v2beta1',
          kind: 'DashboardWithAccessInfo',
          metadata: {
            name: 'fake-dash',
            creationTimestamp: '',
            resourceVersion: '1',
          },
          spec: { ...defaultDashboardV2Spec() },
        },
        getDashSpy
      );

      const originalAuthBy = contextSrv.user.authenticatedBy;
      contextSrv.user.authenticatedBy = '';
      const loader = new DashboardScenePageStateManagerV2({});

      try {
        await loader.loadDashboard({ uid: 'fake-dash', route: DashboardRoutes.Normal });
        expect(getDashSpy).toHaveBeenCalledTimes(1);
        expect(initializeReportRenderReadinessObserver as jest.Mock).not.toHaveBeenCalled();
      } finally {
        contextSrv.user.authenticatedBy = originalAuthBy;
      }
    });

    // TODO: Fix this test, v2 does not return undefined dashboard, but throws instead. The code needs to be updated.
    it.skip("should error when the dashboard doesn't exist", async () => {
      const getDashSpy = jest.fn();
      setupDashboardAPI(undefined, getDashSpy, () => {
        throw new Error('Dashhboard not found');
      });

      const loader = new DashboardScenePageStateManagerV2({});
      try {
        await loader.loadDashboard({ uid: 'fake-dash', route: DashboardRoutes.Normal });
      } catch (e) {
        expect(e).toBeInstanceOf(Error);
        expect((e as Error).message).toBe('Dashhboard not found');
      }

      // expect(loader.state.dashboard).toBeUndefined();
      expect(loader.state.isLoading).toBe(false);
      expect(loader.state.loadError).toBe('Dashboard not found');
    });

    it('should clear current dashboard while loading next', async () => {
      const getDashSpy = jest.fn();
      setupDashboardAPI(
        {
          access: {},
          apiVersion: 'v2beta1',
          kind: 'DashboardWithAccessInfo',
          metadata: {
            name: 'fake-dash',
            creationTimestamp: '',
            resourceVersion: '1',
          },
          spec: { ...defaultDashboardV2Spec() },
        },
        getDashSpy
      );

      const loader = new DashboardScenePageStateManagerV2({});
      await loader.loadDashboard({ uid: 'fake-dash', route: DashboardRoutes.Normal });

      expect(loader.state.dashboard).toBeDefined();

      setupDashboardAPI(
        {
          access: {},
          apiVersion: 'v2beta1',
          kind: 'DashboardWithAccessInfo',
          metadata: {
            name: 'fake-dash2',
            creationTimestamp: '',
            resourceVersion: '1',
          },
          spec: { ...defaultDashboardV2Spec() },
        },
        getDashSpy
      );

      loader.loadDashboard({ uid: 'fake-dash2', route: DashboardRoutes.Normal });

      expect(loader.state.isLoading).toBe(true);
      expect(loader.state.dashboard).toBeUndefined();
    });

    it('should initialize the dashboard scene with the loaded dashboard', async () => {
      const getDashSpy = jest.fn();
      setupDashboardAPI(
        {
          access: {},
          apiVersion: 'v2beta1',
          kind: 'DashboardWithAccessInfo',
          metadata: {
            name: 'fake-dash',
            creationTimestamp: '',
            resourceVersion: '1',
          },
          spec: { ...defaultDashboardV2Spec() },
        },
        getDashSpy
      );

      const loader = new DashboardScenePageStateManagerV2({});
      await loader.loadDashboard({ uid: 'fake-dash', route: DashboardRoutes.Normal });

      expect(loader.state.dashboard?.state.uid).toBe('fake-dash');
      expect(loader.state.loadError).toBe(undefined);
      expect(loader.state.isLoading).toBe(false);
    });

    it('should use DashboardScene creator to initialize the scene', async () => {
      const getDashSpy = jest.fn();
      setupDashboardAPI(
        {
          access: {},
          apiVersion: 'v2beta1',
          kind: 'DashboardWithAccessInfo',
          metadata: {
            name: 'fake-dash',
            creationTimestamp: '',
            resourceVersion: '1',
          },
          spec: { ...defaultDashboardV2Spec() },
        },
        getDashSpy
      );

      const loader = new DashboardScenePageStateManagerV2({});
      await loader.loadDashboard({ uid: 'fake-dash', route: DashboardRoutes.Normal });

      expect(loader.state.dashboard).toBeInstanceOf(DashboardScene);
      expect(loader.state.isLoading).toBe(false);
    });

    it('should use DashboardScene creator to initialize the snapshot scene', async () => {
      jest.spyOn(getDashboardSnapshotSrv(), 'getSnapshot').mockResolvedValue({
        // getSnapshot will return v1 dashboard
        // but ResponseTransformer in DashboardLoaderSrv will convert it to v2
        dashboard: {
          uid: 'fake-dash',
          title: 'Fake dashboard',
          schemaVersion: 40,
        },
        meta: { isSnapshot: true },
      });

      const loader = new DashboardScenePageStateManagerV2({});
      await loader.loadSnapshot('fake-slug');

      expect(loader.state.dashboard).toBeInstanceOf(DashboardScene);
      expect(loader.state.isLoading).toBe(false);
    });

    it('should store the snapshot key in meta.snapshotKey', async () => {
      jest.spyOn(getDashboardSnapshotSrv(), 'getSnapshot').mockResolvedValue({
        dashboard: {
          uid: 'fake-dash',
          title: 'Fake dashboard',
          schemaVersion: 40,
        },
        meta: { isSnapshot: true },
      });

      const loader = new DashboardScenePageStateManagerV2({});
      await loader.loadSnapshot('fake-slug');

      expect(loader.state.dashboard?.state.meta.snapshotKey).toBe('fake-slug');
    });

    describe('AssistantPreview', () => {
      const previewUid = btoa('preview-key');
      const v1StoredDashboard = { title: 'Preview', panels: [], schemaVersion: 40 };
      const v2StoredDashboard = { title: 'Preview', elements: {}, layout: { kind: 'GridLayout', spec: { items: [] } } };

      it('should load v2 dashboard from user storage', async () => {
        mockUserStorageGetItem.mockResolvedValue(JSON.stringify(v2StoredDashboard));

        const loader = new DashboardScenePageStateManagerV2({});
        const result = await loader.fetchDashboard({ uid: previewUid, route: DashboardRoutes.AssistantPreview });

        expect(result?.spec).toEqual(v2StoredDashboard);
        expect(result?.apiVersion).toBe('v2beta1');
      });

      it('should throw DashboardVersionError when stored dashboard is v1', async () => {
        mockUserStorageGetItem.mockResolvedValue(JSON.stringify(v1StoredDashboard));

        const loader = new DashboardScenePageStateManagerV2({});
        await expect(
          loader.fetchDashboard({ uid: previewUid, route: DashboardRoutes.AssistantPreview })
        ).rejects.toThrow(DashboardVersionError);
      });
    });

    describe('Home dashboard', () => {
      it('should handle home dashboard redirect', async () => {
        setBackendSrv({
          get: () => Promise.resolve({ redirectUri: '/d/asd' }),
        } as unknown as BackendSrv);

        const loader = new DashboardScenePageStateManagerV2({});
        await loader.loadDashboard({ uid: '', route: DashboardRoutes.Home });

        expect(loader.state.dashboard).toBeUndefined();
        expect(loader.state.loadError).toBeUndefined();
      });

      it('should preserve query params when redirecting to custom home dashboard', async () => {
        const mockLocationService = locationService as jest.Mocked<typeof locationService>;
        const originalReplace = locationService.replace;
        const originalGetLocation = locationService.getLocation;

        try {
          mockLocationService.replace = jest.fn();
          mockLocationService.getLocation = jest.fn().mockReturnValue({
            pathname: '/',
            search: '?doc=some-query-value',
            hash: '',
            state: {},
          });

          setBackendSrv({
            get: () => Promise.resolve({ redirectUri: '/d/custom-home?tab=recent' }),
          } as unknown as BackendSrv);

          const loader = new DashboardScenePageStateManagerV2({});
          await loader.loadDashboard({ uid: '', route: DashboardRoutes.Home });

          expect(mockLocationService.replace).toHaveBeenCalledWith(
            markAsUrlRewrite('/d/custom-home?tab=recent&doc=some-query-value')
          );
          expect(loader.state.dashboard).toBeUndefined();
        } finally {
          locationService.replace = originalReplace;
          locationService.getLocation = originalGetLocation;
        }
      });

      it('should handle invalid home dashboard request', async () => {
        setBackendSrv({
          get: () =>
            Promise.reject({
              status: 500,
              data: { message: 'Failed to load home dashboard' },
            }),
        } as unknown as BackendSrv);

        const loader = new DashboardScenePageStateManagerV2({});
        await loader.loadDashboard({ uid: '', route: DashboardRoutes.Home });

        expect(loader.state.dashboard).toBeUndefined();
        expect(loader.state.loadError).toEqual({
          message: 'Failed to load home dashboard',
          messageId: undefined,
          status: 500,
        });
      });
    });

    describe('New dashboards', () => {
      it('Should have new empty model and should not be cached', async () => {
        const loader = new DashboardScenePageStateManagerV2({});

        await loader.loadDashboard({ uid: '', route: DashboardRoutes.New });
        const dashboard = loader.state.dashboard!;

        expect(dashboard.state.isEditing).toBe(undefined);
        expect(dashboard.state.isDirty).toBe(false);

        dashboard.setState({ title: 'Changed' });

        await loader.loadDashboard({ uid: '', route: DashboardRoutes.New });
        const dashboard2 = loader.state.dashboard!;

        expect(dashboard2.state.title).toBe('New dashboard');
      });
    });

    describe('caching', () => {
      it('should take scene from cache if it exists', async () => {
        const getDashSpy = jest.fn();
        setupDashboardAPI(
          {
            access: {},
            apiVersion: 'v2beta1',
            kind: 'DashboardWithAccessInfo',
            metadata: {
              name: 'fake-dash',
              creationTimestamp: '',
              generation: 1,
              resourceVersion: '1',
            },
            spec: { ...defaultDashboardV2Spec() },
          },
          getDashSpy
        );

        const loader = new DashboardScenePageStateManagerV2({});

        await loader.loadDashboard({ uid: 'fake-dash', route: DashboardRoutes.Normal });

        loader.state.dashboard?.onEnterEditMode();

        expect(loader.state.dashboard?.state.isEditing).toBe(true);

        loader.clearState();

        // now load it again
        await loader.loadDashboard({ uid: 'fake-dash', route: DashboardRoutes.Normal });

        // should still be editing
        expect(loader.state.dashboard?.state.isEditing).toBe(true);
        expect(loader.state.dashboard?.state.version).toBe(1);

        loader.clearState();

        loader.setDashboardCache('fake-dash', {
          access: {},
          apiVersion: 'v2beta1',
          kind: 'DashboardWithAccessInfo',
          metadata: {
            name: 'fake-dash',
            creationTimestamp: '',
            generation: 2,
            resourceVersion: '2',
          },
          spec: { ...defaultDashboardV2Spec() },
        });

        // now load a third time
        await loader.loadDashboard({ uid: 'fake-dash', route: DashboardRoutes.Normal });

        expect(loader.state.dashboard!.state.isEditing).toBe(undefined);
        expect(loader.state.dashboard!.state.version).toBe(2);
      });

      it('should cache the dashboard DTO', async () => {
        const getDashSpy = jest.fn();
        setupDashboardAPI(
          {
            access: {},
            apiVersion: 'v2beta1',
            kind: 'DashboardWithAccessInfo',
            metadata: {
              name: 'fake-dash',
              creationTimestamp: '',
              resourceVersion: '1',
            },
            spec: { ...defaultDashboardV2Spec() },
          },
          getDashSpy
        );

        const loader = new DashboardScenePageStateManagerV2({});

        expect(loader.getDashboardFromCache('fake-dash')).toBeNull();

        await loader.loadDashboard({ uid: 'fake-dash', route: DashboardRoutes.Normal });

        expect(loader.getDashboardFromCache('fake-dash')).toBeDefined();
      });

      it('should load dashboard DTO from cache if requested again within 2s', async () => {
        const getDashSpy = jest.fn();
        setupDashboardAPI(
          {
            access: {},
            apiVersion: 'v2beta1',
            kind: 'DashboardWithAccessInfo',
            metadata: {
              name: 'fake-dash',
              creationTimestamp: '',
              resourceVersion: '1',
            },
            spec: { ...defaultDashboardV2Spec() },
          },
          getDashSpy
        );

        const loader = new DashboardScenePageStateManagerV2({});

        expect(loader.getDashboardFromCache('fake-dash')).toBeNull();

        await loader.fetchDashboard({ uid: 'fake-dash', route: DashboardRoutes.Normal });
        expect(getDashSpy).toHaveBeenCalledTimes(1);

        advanceBy(DASHBOARD_CACHE_TTL / 2);
        await loader.fetchDashboard({ uid: 'fake-dash', route: DashboardRoutes.Normal });
        expect(getDashSpy).toHaveBeenCalledTimes(1);

        advanceBy(DASHBOARD_CACHE_TTL / 2 + 1);
        await loader.fetchDashboard({ uid: 'fake-dash', route: DashboardRoutes.Normal });
        expect(getDashSpy).toHaveBeenCalledTimes(2);
      });
    });

    describe('URL correction during playlist navigation', () => {
      const mockLocationService = locationService as jest.Mocked<typeof locationService>;
      let originalReplace: typeof locationService.replace;
      let originalGetLocation: typeof locationService.getLocation;

      beforeEach(() => {
        originalReplace = locationService.replace;
        originalGetLocation = locationService.getLocation;

        mockLocationService.replace = jest.fn();
        mockLocationService.getLocation = jest.fn().mockReturnValue({
          pathname: '/d/fake-uid/-warehouse-dashboard-test',
        });

        // Reset playlist service state
        playlistSrv.state.isPlaying = false;
        jest.spyOn(console, 'log').mockImplementation(() => {});
      });

      afterEach(() => {
        locationService.replace = originalReplace;
        locationService.getLocation = originalGetLocation;
        jest.restoreAllMocks();
      });

      it('should perform URL correction when playlist is not active', async () => {
        // Setup v2 dashboard with mismatched URL (simulates emoji hex encoding scenario)
        const getDashSpy = jest.fn();
        setupDashboardAPI(
          {
            access: { url: '/d/fake-uid/f09f93a6-warehouse-dashboard-test' }, // v2 uses access.url
            apiVersion: 'v2beta1',
            kind: 'DashboardWithAccessInfo',
            metadata: {
              name: 'fake-uid',
              creationTimestamp: '',
              resourceVersion: '1',
            },
            spec: { ...defaultDashboardV2Spec(), title: '📦 Warehouse Dashboard Test' },
          },
          getDashSpy
        );

        const loader = new DashboardScenePageStateManagerV2({});
        await loader.loadDashboard({ uid: 'fake-uid', route: DashboardRoutes.Normal });

        // URL correction should happen because playlist is not active
        expect(mockLocationService.replace).toHaveBeenCalledWith(
          markAsUrlRewrite({
            pathname: '/d/fake-uid/f09f93a6-warehouse-dashboard-test',
          })
        );
      });

      it('should skip URL correction when playlist is active', async () => {
        // Set playlist as playing
        playlistSrv.state.isPlaying = true;

        // Setup v2 dashboard with mismatched URL
        const getDashSpy = jest.fn();
        setupDashboardAPI(
          {
            access: { url: '/d/fake-uid/f09f93a6-warehouse-dashboard-test' }, // v2 uses access.url
            apiVersion: 'v2beta1',
            kind: 'DashboardWithAccessInfo',
            metadata: {
              name: 'fake-uid',
              creationTimestamp: '',
              resourceVersion: '1',
            },
            spec: { ...defaultDashboardV2Spec(), title: '📦 Warehouse Dashboard Test' },
          },
          getDashSpy
        );

        const loader = new DashboardScenePageStateManagerV2({});
        await loader.loadDashboard({ uid: 'fake-uid', route: DashboardRoutes.Normal });

        // URL correction should NOT happen because playlist is active
        expect(mockLocationService.replace).not.toHaveBeenCalled();
      });

      it('should not perform URL correction when URLs match', async () => {
        // Setup v2 dashboard with matching URL
        const getDashSpy = jest.fn();
        setupDashboardAPI(
          {
            access: { url: '/d/fake-uid/regular-dashboard' }, // v2 uses access.url
            apiVersion: 'v2beta1',
            kind: 'DashboardWithAccessInfo',
            metadata: {
              name: 'fake-uid',
              creationTimestamp: '',
              resourceVersion: '1',
            },
            spec: { ...defaultDashboardV2Spec(), title: 'Regular Dashboard' },
          },
          getDashSpy
        );

        // Mock matching URLs
        mockLocationService.getLocation = jest.fn().mockReturnValue({
          pathname: '/d/fake-uid/regular-dashboard',
        });

        const loader = new DashboardScenePageStateManagerV2({});
        await loader.loadDashboard({ uid: 'fake-uid', route: DashboardRoutes.Normal });

        // No URL correction needed since they match
        expect(mockLocationService.replace).not.toHaveBeenCalled();
      });

      it('should handle v2 dashboard without access.url', async () => {
        // Setup v2 dashboard without URL metadata
        const getDashSpy = jest.fn();
        setupDashboardAPI(
          {
            access: {}, // No url property for v2
            apiVersion: 'v2beta1',
            kind: 'DashboardWithAccessInfo',
            metadata: {
              name: 'fake-uid',
              creationTimestamp: '',
              resourceVersion: '1',
            },
            spec: { ...defaultDashboardV2Spec(), title: 'Dashboard Without URL' },
          },
          getDashSpy
        );

        const loader = new DashboardScenePageStateManagerV2({});
        await loader.loadDashboard({ uid: 'fake-uid', route: DashboardRoutes.Normal });

        // No URL correction should happen since access.url doesn't exist
        expect(mockLocationService.replace).not.toHaveBeenCalled();
      });

      it('should only perform URL correction for Normal route', async () => {
        // Setup v2 dashboard with mismatched URL
        const getDashSpy = jest.fn();
        setupDashboardAPI(
          {
            access: { url: '/d/fake-uid/different-path' }, // v2 uses access.url
            apiVersion: 'v2beta1',
            kind: 'DashboardWithAccessInfo',
            metadata: {
              name: 'fake-uid',
              creationTimestamp: '',
              resourceVersion: '1',
            },
            spec: { ...defaultDashboardV2Spec(), title: 'Test Dashboard' },
          },
          getDashSpy
        );

        const loader = new DashboardScenePageStateManagerV2({});

        // Test with non-Normal route (e.g., New route)
        await loader.loadDashboard({ uid: 'fake-uid', route: DashboardRoutes.New });

        // URL correction should NOT happen for non-Normal routes
        expect(mockLocationService.replace).not.toHaveBeenCalled();
      });
    });

    describe('reloadDashboard', () => {
      it('should reload dashboard with updated parameters', async () => {
        const getDashSpy = jest.fn();
        setupDashboardAPI(
          {
            access: {},
            apiVersion: 'v2beta1',
            kind: 'DashboardWithAccessInfo',
            metadata: {
              name: 'fake-dash',
              creationTimestamp: '',
              resourceVersion: '1',
              generation: 1,
            },
            spec: { ...defaultDashboardV2Spec() },
          },
          getDashSpy
        );

        const loader = new DashboardScenePageStateManagerV2({});
        await loader.loadDashboard({ uid: 'fake-dash', route: DashboardRoutes.Normal });

        expect(getDashSpy).toHaveBeenCalledTimes(1);
        expect(loader.state.dashboard).toBeDefined();

        // Setup a new response with updated generation
        setupDashboardAPI(
          {
            access: {},
            apiVersion: 'v2beta1',
            kind: 'DashboardWithAccessInfo',
            metadata: {
              name: 'fake-dash',
              creationTimestamp: '',
              resourceVersion: '2',
              generation: 2,
            },
            spec: { ...defaultDashboardV2Spec() },
          },
          getDashSpy
        );

        const params = { version: 2, scopes: [], from: 'now-1h', to: 'now' };
        await loader.reloadDashboard(params);

        expect(getDashSpy).toHaveBeenCalledTimes(2);
        expect(loader.state.dashboard?.state.version).toBe(2);
      });

      it('should not reload dashboard if parameters are the same', async () => {
        const getDashSpy = jest.fn();
        setupDashboardAPI(
          {
            access: {},
            apiVersion: 'v2beta1',
            kind: 'DashboardWithAccessInfo',
            metadata: {
              name: 'fake-dash',
              creationTimestamp: '',
              resourceVersion: '1',
              generation: 1,
            },
            spec: { ...defaultDashboardV2Spec() },
          },
          getDashSpy
        );

        const loader = new DashboardScenePageStateManagerV2({});
        await loader.loadDashboard({ uid: 'fake-dash', route: DashboardRoutes.Normal });

        expect(getDashSpy).toHaveBeenCalledTimes(1);
        const initialDashboard = loader.state.dashboard;

        const params = { version: 1, scopes: [], from: 'now-1h', to: 'now' };
        await loader.reloadDashboard(params);

        expect(getDashSpy).toHaveBeenCalledTimes(2);
        expect(loader.state.dashboard).toBe(initialDashboard);
      });

      it('should not use cache if cache version and current dashboard state version differ', async () => {
        const getDashSpy = jest.fn();
        setupDashboardAPI(
          {
            access: {},
            apiVersion: 'v2beta1',
            kind: 'DashboardWithAccessInfo',
            metadata: {
              name: 'fake-dash',
              creationTimestamp: '',
              resourceVersion: '1',
              generation: 1,
            },
            spec: { ...defaultDashboardV2Spec() },
          },
          getDashSpy
        );

        const loader = new DashboardScenePageStateManagerV2({});
        await loader.loadDashboard({ uid: 'fake-dash', route: DashboardRoutes.Normal });

        expect(getDashSpy).toHaveBeenCalledTimes(1);

        setupDashboardAPI(
          {
            access: {},
            apiVersion: 'v2beta1',
            kind: 'DashboardWithAccessInfo',
            metadata: {
              name: 'fake-dash',
              creationTimestamp: '',
              resourceVersion: '1',
              generation: 2,
            },
            spec: { ...defaultDashboardV2Spec() },
          },
          getDashSpy
        );

        // mimic navigating from db1 to db2 and then back to db1, which maintains the cache. but on
        // db1 load the initial version will be 1. Since the cache is set we also need to verify against the
        // current dashboard state whether we should reload or not
        loader.setSceneCache('fake-dash', loader.state.dashboard!.clone({ version: 2 }));

        const params = { version: 2, scopes: [], from: 'now-1h', to: 'now' };
        await loader.reloadDashboard(params);

        expect(getDashSpy).toHaveBeenCalledTimes(2);
        expect(loader.state.dashboard?.state.version).toBe(2);
      });

      it('should handle errors during reload', async () => {
        const getDashSpy = jest.fn();
        setupDashboardAPI(
          {
            access: {},
            apiVersion: 'v2beta1',
            kind: 'DashboardWithAccessInfo',
            metadata: {
              name: 'fake-dash',
              creationTimestamp: '',
              resourceVersion: '1',
              generation: 1,
            },
            spec: { ...defaultDashboardV2Spec() },
          },
          getDashSpy
        );

        const loader = new DashboardScenePageStateManagerV2({});
        await loader.loadDashboard({ uid: 'fake-dash', route: DashboardRoutes.Normal });

        const mockLoader = {
          loadDashboard: jest.fn().mockRejectedValue(new Error('Failed to load dashboard')),
        };

        loader['dashboardLoader'] = mockLoader as unknown as DashboardLoaderSrvV2;

        const params = { version: 2, scopes: [], from: 'now-1h', to: 'now' };
        await loader.reloadDashboard(params);

        expect(loader.state.loadError).toBeDefined();
        expect(loader.state.loadError?.message).toBe('Failed to load dashboard');
      });

      it('should handle DashboardVersionError during reload', async () => {
        const getDashSpy = jest.fn();
        setupDashboardAPI(
          {
            access: {},
            apiVersion: 'v2beta1',
            kind: 'DashboardWithAccessInfo',
            metadata: {
              name: 'fake-dash',
              creationTimestamp: '',
              resourceVersion: '1',
              generation: 1,
            },
            spec: { ...defaultDashboardV2Spec() },
          },
          getDashSpy
        );

        const loader = new DashboardScenePageStateManagerV2({});
        await loader.loadDashboard({ uid: 'fake-dash', route: DashboardRoutes.Normal });

        const mockLoader = {
          loadDashboard: jest.fn().mockRejectedValue(new DashboardVersionError('v2beta1')),
        };

        loader['dashboardLoader'] = mockLoader as unknown as DashboardLoaderSrvV2;

        const params = { version: 2, scopes: [], from: 'now-1h', to: 'now' };

        await expect(loader.reloadDashboard(params)).rejects.toThrow(DashboardVersionError);
      });
    });

    describe('reloadDashboardsOnParamsChange feature toggle', () => {
      const setupGetDashboardDTOMock = () => {
        const getDashboardDTOMock = jest.fn().mockResolvedValue({
          access: {},
          apiVersion: 'v2beta1',
          kind: 'DashboardWithAccessInfo',
          metadata: {
            name: 'fake-dash',
            creationTimestamp: '',
            resourceVersion: '1',
          },
          spec: { ...defaultDashboardV2Spec() },
        });

        (getDashboardAPI as jest.Mock).mockImplementation(() =>
          Promise.resolve({
            getDashboardDTO: getDashboardDTOMock,
            deleteDashboard: jest.fn(),
            saveDashboard: jest.fn(),
          })
        );

        return getDashboardDTOMock;
      };

      it(
        'should process query params when enabled',
        withFeatureToggle(true, async () => {
          const cleanup = mockTimeAndLocation(MOCK_NOW, {
            from: 'now-1h',
            to: 'now',
            timezone: 'UTC',
            extraParam: 'shouldBeRemoved',
          });

          const expectedFromISO = '2023-10-01T06:00:00.000Z';
          const expectedToISO = '2023-10-01T12:00:00.000Z';

          const getDashboardDTOMock = setupGetDashboardDTOMock();

          const loader = new DashboardScenePageStateManagerV2({});
          await loader.loadDashboard({ uid: 'fake-dash', route: DashboardRoutes.Normal });

          expect(getDashboardDTOMock).toHaveBeenCalledWith(
            'fake-dash',
            expect.objectContaining({
              from: expectedFromISO,
              to: expectedToISO,
            })
          );

          const callArgs = getDashboardDTOMock.mock.calls[0][1];
          expect(callArgs).not.toHaveProperty('extraParam');
          expect(callArgs).not.toHaveProperty('timezone');

          cleanup();
        })
      );

      it(
        'should pass undefined query params when disabled',
        withFeatureToggle(false, async () => {
          const getDashboardDTOMock = setupGetDashboardDTOMock();

          const loader = new DashboardScenePageStateManagerV2({});
          await loader.loadDashboard({ uid: 'fake-dash', route: DashboardRoutes.Normal });

          expect(getDashboardDTOMock).toHaveBeenCalledWith('fake-dash', undefined);
        })
      );

      it(
        'should filter parameters correctly when enabled',
        withFeatureToggle(true, async () => {
          const cleanup = mockTimeAndLocation(MOCK_NOW, {
            from: 'now-6h',
            to: 'now',
            'var-server': 'web-01',
            'var-env': 'production',
            scopes: 'scope1,scope2',
            version: '2',
            refresh: '5s',
            theme: 'dark',
            kiosk: 'true',
          });

          const expectedFromISO = '2023-10-01T06:00:00.000Z';
          const expectedToISO = '2023-10-01T12:00:00.000Z';

          const getDashboardDTOMock = setupGetDashboardDTOMock();

          const loader = new DashboardScenePageStateManagerV2({});
          await loader.loadDashboard({ uid: 'fake-dash', route: DashboardRoutes.Normal });

          const callArgs = getDashboardDTOMock.mock.calls[0][1];

          expect(callArgs).toEqual(
            expect.objectContaining({
              from: expectedFromISO,
              to: expectedToISO,
              'var-server': 'web-01',
              'var-env': 'production',
              scopes: 'scope1,scope2',
              version: '2',
            })
          );

          expect(callArgs).toEqual(
            expect.not.objectContaining({
              refresh: expect.anything(),
              theme: expect.anything(),
              kiosk: expect.anything(),
            })
          );

          cleanup();
        })
      );
    });
  });

  describe('Template route', () => {
    const fakeTemplateResource = {
      apiVersion: 'v0alpha1',
      kind: 'DashboardTemplate',
      metadata: {
        name: 'tpl-1',
        resourceVersion: '7',
        creationTimestamp: '',
      },
      spec: {
        title: 'My Template',
        description: '',
        tags: [],
        dashboardVersion: '2',
        dashboard: { ...defaultDashboardV2Spec(), title: 'Embedded' },
      },
    };

    let loadTemplateSpy: jest.Mock;

    beforeEach(() => {
      loadTemplateSpy = jest.fn().mockResolvedValue(fakeTemplateResource);
      jest.mocked(DashboardTemplateExtensionModule.getDashboardTemplateExtension).mockReturnValue({
        loadTemplate: loadTemplateSpy,
        listHistory: jest.fn(),
        restore: jest.fn(),
      });
    });

    afterEach(async () => {
      jest.restoreAllMocks();
      setTestFlags({});
    });

    it('edit-template flow: sets isDashboardTemplate + dashboardTemplateUid, scene is clean', async () => {
      setTestFlags({ 'grafana.customDashboardTemplates': true });

      const loader = new DashboardScenePageStateManagerV2({});
      await loader.loadDashboard({
        uid: '',
        route: DashboardRoutes.Template,
        dashboardTemplateUid: 'tpl-1',
        editTemplate: true,
      });

      const scene = loader.state.dashboard!;
      expect(loadTemplateSpy).toHaveBeenCalledWith('tpl-1');
      expect(scene.state.meta.isDashboardTemplate).toBe(true);
      expect(scene.state.meta.dashboardTemplateUid).toBe('tpl-1');
      expect(scene.state.isEditing).toBe(true);
      expect(scene.state.isDirty).toBeFalsy();
    });

    it('use-template flow: does not set template meta and scene is marked dirty', async () => {
      setTestFlags({ 'grafana.customDashboardTemplates': true });

      const loader = new DashboardScenePageStateManagerV2({});
      await loader.loadDashboard({
        uid: '',
        route: DashboardRoutes.Template,
        dashboardTemplateUid: 'tpl-1',
        editTemplate: false,
      });

      const scene = loader.state.dashboard!;
      expect(loadTemplateSpy).toHaveBeenCalledWith('tpl-1');
      expect(scene.state.meta.isDashboardTemplate).toBeFalsy();
      expect(scene.state.meta.dashboardTemplateUid).toBeUndefined();
      expect(scene.state.isEditing).toBe(true);
      expect(scene.state.isDirty).toBe(true);
    });

    it('throws DashboardVersionError when the feature flag is off', async () => {
      setTestFlags({ 'grafana.customDashboardTemplates': false });

      const loader = new DashboardScenePageStateManagerV2({});

      await expect(
        loader.loadDashboard({
          uid: '',
          route: DashboardRoutes.Template,
          dashboardTemplateUid: 'tpl-1',
          editTemplate: true,
        })
      ).rejects.toThrow(DashboardVersionError);

      expect(loadTemplateSpy).not.toHaveBeenCalled();
    });

    it('redirects to /dashboards instead of auto-entering edit mode when the viewport is mobile-sized', async () => {
      setTestFlags({ 'grafana.customDashboardTemplates': true });
      setMobileViewport();
      const replaceSpy = jest.spyOn(locationService, 'replace');

      const loader = new DashboardScenePageStateManagerV2({});
      await loader.loadDashboard({
        uid: '',
        route: DashboardRoutes.Template,
        dashboardTemplateUid: 'tpl-1',
        editTemplate: true,
      });

      const scene = loader.state.dashboard!;
      expect(replaceSpy).toHaveBeenCalledWith('/dashboards');
      expect(scene.state.isEditing).toBeFalsy();
      expect(scene.state.meta.isDashboardTemplate).toBeFalsy();
    });
  });
});

describe('UnifiedDashboardScenePageStateManager', () => {
  afterEach(() => {
    store.delete(DASHBOARD_FROM_LS_KEY);
    setTestFlags({});
  });

  describe('when fetching/loading a dashboard', () => {
    it('should use v1 manager and handle v1 dashboards when dashboardNewLayouts is disabled', async () => {
      setTestFlags({ dashboardNewLayouts: false });
      const loadDashboardMock = setupLoadDashboardMock({ dashboard: { uid: 'fake-dash', editable: true }, meta: {} });

      const manager = new UnifiedDashboardScenePageStateManager({});
      await manager.loadDashboard({ uid: 'fake-dash', route: DashboardRoutes.Normal });

      expect(loadDashboardMock).toHaveBeenCalledWith('db', '', 'fake-dash', undefined, { alertNotFound: true });
      expect(manager['activeManager']).toBeInstanceOf(DashboardScenePageStateManager);
    });

    it('should switch to v2 manager when loading v2 dashboard', async () => {
      setTestFlags({ dashboardNewLayouts: false });
      const getDashSpy = setupV1FailureV2Success();

      const manager = new UnifiedDashboardScenePageStateManager({});
      await manager.loadDashboard({ uid: 'fake-dash', route: DashboardRoutes.Normal });

      expect(manager['activeManager']).toBeInstanceOf(DashboardScenePageStateManagerV2);
      expect(getDashSpy).toHaveBeenCalledTimes(1);
    });

    describe('when captured by the image renderer', () => {
      let messageChannel: jest.Mock;

      beforeEach(() => {
        messageChannel = jest.fn();
        window.__grafanaImageRendererMessageChannel = messageChannel;
      });

      afterEach(() => {
        delete (window as Record<string, unknown>).__grafanaImageRendererMessageChannel;
      });

      it('does not report a failure when the v1 attempt only redirects to v2 and v2 loads', async () => {
        setTestFlags({ dashboardNewLayouts: false });
        setupV1FailureV2Success();

        const manager = new UnifiedDashboardScenePageStateManager({});
        await manager.loadDashboard({ uid: 'fake-dash', route: DashboardRoutes.Normal });

        expect(manager.state.dashboard).toBeDefined();
        expect(messageChannel).not.toHaveBeenCalled();
      });

      it('reports one failure when the v2 load fails after the redirect', async () => {
        const consoleError = jest.spyOn(console, 'error').mockImplementation(() => {});
        setTestFlags({ dashboardNewLayouts: false });
        setupLoadDashboardMockReject(new DashboardVersionError('v2beta1'));
        setupDashboardAPI(undefined, jest.fn(), () => {
          throw {
            status: 404,
            statusText: 'Not Found',
            data: { message: 'Dashboard not found' },
            config: { method: 'GET', url: 'x', retry: 0, headers: {}, hideFromInspector: true },
            isHandled: true,
          };
        });

        const manager = new UnifiedDashboardScenePageStateManager({});
        await manager.loadDashboard({ uid: 'fake-dash', route: DashboardRoutes.Normal });

        expect(messageChannel).toHaveBeenCalledTimes(1);
        expect(JSON.parse(messageChannel.mock.calls[0][0])).toEqual({
          type: 'REPORT_RENDER_COMPLETE',
          data: { success: false, error: { status: 404, message: 'Dashboard not found' } },
        });
        consoleError.mockRestore();
      });
    });

    it('should resolve legacy datasource names for v1 dashboards only', async () => {
      setTestFlags({ dashboardNewLayouts: false });
      const dashboard = { uid: 'fake-dash', editable: true };
      setupLoadDashboardMock({ dashboard, meta: {} });

      const v1Manager = new UnifiedDashboardScenePageStateManager({});
      await v1Manager.loadDashboard({ uid: 'fake-dash', route: DashboardRoutes.Normal });
      expect(mockResolveLegacyDatasourceNames).toHaveBeenCalledWith(expect.objectContaining(dashboard));

      mockResolveLegacyDatasourceNames.mockClear();
      setupV1FailureV2Success();

      const v2Manager = new UnifiedDashboardScenePageStateManager({});
      await v2Manager.loadDashboard({ uid: 'fake-dash', route: DashboardRoutes.Normal });
      expect(v2Manager['activeManager']).toBeInstanceOf(DashboardScenePageStateManagerV2);
      expect(mockResolveLegacyDatasourceNames).not.toHaveBeenCalled();
    });

    it('should keep v2 manager state in sync after loadDashboard', async () => {
      setupV1FailureV2Success();

      const manager = new UnifiedDashboardScenePageStateManager({});
      await manager.loadDashboard({ uid: 'fake-dash', route: DashboardRoutes.Normal });

      expect(manager['activeManager']).toBeInstanceOf(DashboardScenePageStateManagerV2);
      const v2Manager = manager['v2Manager'] as DashboardScenePageStateManagerV2;
      v2Manager.clearState();
      expect(v2Manager.state.dashboard).toBeUndefined();

      const getDashSpy = jest.fn();
      setupDashboardAPI(
        {
          access: {},
          apiVersion: 'v2beta1',
          kind: 'DashboardWithAccessInfo',
          metadata: {
            name: 'linked-dash',
            creationTimestamp: '',
            resourceVersion: '2',
            generation: 2,
          },
          spec: { ...defaultDashboardV2Spec(), title: 'Linked dashboard' },
        },
        getDashSpy
      );

      await manager.loadDashboard({ uid: 'linked-dash', route: DashboardRoutes.Normal });

      expect(getDashSpy).toHaveBeenCalledTimes(1);
      expect(manager.state.dashboard?.state.uid).toBe('linked-dash');
      expect(v2Manager.state.dashboard?.state.uid).toBe('linked-dash');
    });

    it('clears the previous dashboard when a later load fails', async () => {
      setTestFlags({ dashboardNewLayouts: true });
      setupV1FailureV2Success();

      const manager = new UnifiedDashboardScenePageStateManager({});
      await manager.loadDashboard({ uid: 'fake-dash', route: DashboardRoutes.Normal });

      expect(manager.state.dashboard?.state.uid).toBe('fake-dash');
      expect(manager['v2Manager'].state.dashboard?.state.uid).toBe('fake-dash');

      const notFound = {
        status: 404,
        statusText: 'Not Found',
        data: { message: 'Dashboard not found' },
        config: { method: 'GET', url: 'api/dashboards/uid/missing-dash' },
        isHandled: true,
      };
      manager['v2Manager']['dashboardLoader'] = {
        loadDashboard: jest.fn().mockRejectedValue(notFound),
        loadSnapshot: jest.fn(),
      } as unknown as DashboardLoaderSrvV2;

      await manager.loadDashboard({ uid: 'missing-dash', route: DashboardRoutes.Normal });

      expect(manager.state.dashboard).toBeUndefined();
      expect(manager.state.isLoading).toBe(false);
      expect(manager.state.loadError?.status).toBe(404);
      expect(manager.state.loadError?.message).toBe('Dashboard not found');
    });

    describe('pending changes to a saved dashboard', () => {
      const saved = {
        access: { canEdit: true, canSave: true },
        apiVersion: 'v2beta1',
        kind: 'DashboardWithAccessInfo',
        metadata: { name: 'fake-dash', creationTimestamp: '', resourceVersion: '4', generation: 4 },
        spec: { ...defaultDashboardV2Spec(), title: 'Saved' },
      } satisfies DashboardWithAccessInfo<DashboardV2Spec>;
      const proposal = (history?: PendingChangesHistory): PendingChangePreview => ({
        id: 'chat-1',
        previewing: true,
        pending: {
          baseGeneration: 4,
          proposed: { ...defaultDashboardV2Spec(), title: 'Proposed' },
          apply: jest.fn(),
          discard: jest.fn(),
          history,
        },
      });
      const history: PendingChangesHistory = {
        record: jest.fn(),
        undo: jest.fn(),
        redo: jest.fn(),
        getState: () => ({}),
        subscribe: () => () => {},
      };

      async function loadWithPendingChanges(preview: PendingChangePreview, route = DashboardRoutes.Normal) {
        setTestFlags({ dashboardNewLayouts: false });
        setupV1FailureV2Success(saved);
        const manager = new UnifiedDashboardScenePageStateManager({});
        jest.mocked(loadPendingChangePreview).mockResolvedValueOnce(preview);
        // The page's registry holds what the load asked for, as loadPendingChangePreview records it.
        jest.mocked(getScenePendingChangePreview).mockReturnValue(preview);
        await manager.loadDashboard({ uid: 'fake-dash', route, pendingChanges: 'chat-1' });
        return manager.state.dashboard!;
      }

      afterEach(() => {
        jest
          .mocked(getScenePendingChangePreview)
          .mockImplementation(jest.requireActual('../lifecycle/pendingChangePreview').getScenePendingChangePreview);
      });

      it('opens them in edit mode on the page, as unsaved changes to the saved version', async () => {
        const preview = proposal(history);
        const scene = await loadWithPendingChanges(preview);

        expect(scene.state.title).toBe('Proposed');
        expect(scene.state.isEditing).toBe(true);
        expect(preview.saved).toEqual({ spec: saved.spec, generation: 4 });
        // Save would save the pending changes over the saved version.
        expect(Object.keys(scene.getDashboardChanges().diffs)).toEqual(['title']);
      });

      it('keeps them read-only where their plugin keeps no history to record edits in', async () => {
        const scene = await loadWithPendingChanges(proposal());

        expect(scene.state.title).toBe('Proposed');
        expect(Boolean(scene.state.isEditing)).toBe(false);
      });

      it('shows no earlier dashboard while they load', async () => {
        // With new layouts, the v2 manager loads every dashboard and keeps the one it loaded last.
        setTestFlags({ dashboardNewLayouts: true });
        setupV1FailureV2Success({ ...saved, spec: { ...saved.spec, title: 'Earlier' } });
        const manager = new UnifiedDashboardScenePageStateManager({});
        await manager.loadDashboard({ uid: 'other-dash', route: DashboardRoutes.Normal });
        expect(manager.state.dashboard?.state.title).toBe('Earlier');

        setupV1FailureV2Success(saved);
        let showPreview: (preview: PendingChangePreview) => void = () => {};
        jest.mocked(loadPendingChangePreview).mockReturnValueOnce(new Promise((resolve) => (showPreview = resolve)));
        const shown: Array<string | undefined> = [];
        const subscription = manager.subscribeToState({
          next: (state) => {
            shown.push(state.dashboard?.state.title);
          },
        });
        const loading = manager.loadDashboard({
          uid: 'fake-dash',
          route: DashboardRoutes.Normal,
          pendingChanges: 'chat-1',
        });
        // The saved dashboard has loaded by now, and the page waits for the pending changes.
        await new Promise((resolve) => setTimeout(resolve, 0));
        expect(manager.state).toMatchObject({ dashboard: undefined, isLoading: true });

        showPreview(proposal());
        await loading;
        subscription.unsubscribe();
        expect(manager.state.dashboard?.state.title).toBe('Proposed');
        expect(shown).not.toContain('Earlier');
      });

      it('keeps the earlier dashboard when their load is cancelled', async () => {
        setTestFlags({ dashboardNewLayouts: true });
        setupV1FailureV2Success({ ...saved, spec: { ...saved.spec, title: 'Earlier' } });
        const manager = new UnifiedDashboardScenePageStateManager({});
        await manager.loadDashboard({ uid: 'other-dash', route: DashboardRoutes.Normal });

        (getDashboardAPI as jest.Mock).mockImplementation(() =>
          Promise.resolve({
            getDashboardDTO: async () => {
              throw { status: -1, data: {}, cancelled: true };
            },
          })
        );
        // The loader reports the cancelled request.
        const consoleError = jest.spyOn(console, 'error').mockImplementation();
        try {
          await manager.loadDashboard({ uid: 'fake-dash', route: DashboardRoutes.Normal, pendingChanges: 'chat-1' });
        } finally {
          consoleError.mockRestore();
        }

        expect(manager.state.dashboard?.state.title).toBe('Earlier');
        expect(manager.state.isLoading).toBe(false);
      });
    });

    describe('a new dashboard proposed as pending changes', () => {
      const notFound = {
        status: 404,
        statusText: 'Not Found',
        data: { message: 'Dashboard not found' },
        config: { method: 'GET', url: 'api/dashboards/uid/new-dash' },
        isHandled: true,
      };
      const proposal = (baseGeneration: number) => ({
        id: 'chat-1',
        previewing: true,
        pending: {
          baseGeneration,
          proposed: { ...defaultDashboardV2Spec(), title: 'Proposed' },
          apply: jest.fn(),
          discard: jest.fn(),
        },
      });

      async function loadMissingDashboard(baseGeneration: number, route = DashboardRoutes.Normal) {
        setTestFlags({ dashboardNewLayouts: false });
        setupV1FailureV2Success();
        const manager = new UnifiedDashboardScenePageStateManager({});
        await manager.loadDashboard({ uid: 'fake-dash', route: DashboardRoutes.Normal });
        const loadDashboard = jest.fn().mockRejectedValue(notFound);
        manager['v2Manager']['dashboardLoader'] = {
          loadDashboard,
          loadSnapshot: jest.fn(),
        } as unknown as DashboardLoaderSrvV2;
        jest.mocked(loadPendingChangePreview).mockResolvedValueOnce(proposal(baseGeneration));
        // A load of the same dashboard started meanwhile has replaced the registry's entry: the
        // scene is built from the preview the response carries.
        jest.mocked(getPendingChangePreview).mockReturnValue(undefined);

        await manager.loadDashboard({ uid: 'new-dash', route, pendingChanges: 'chat-1' });
        jest
          .mocked(getPendingChangePreview)
          .mockImplementation(jest.requireActual('../lifecycle/pendingChangePreview').getPendingChangePreview);
        return { manager, loadDashboard };
      }

      it('opens unsaved, showing the proposal, and saves under the uid it was proposed for', async () => {
        const { manager, loadDashboard } = await loadMissingDashboard(0);

        // The pending changes may propose the missing dashboard, so the loader doesn't alert it.
        expect(loadDashboard.mock.calls[0][4]).toEqual({ alertNotFound: false });

        const scene = manager.state.dashboard;
        expect(manager.state.loadError).toBeUndefined();
        expect(scene?.state.uid).toBe('');
        expect(scene?.state.title).toBe('Proposed');
        expect(scene?.state.meta.newDashboardUid).toBe('new-dash');
        expect(scene?.state.meta.canSave).toBe(true);
      });

      // The embedded canvas stays view-only; its save drawer owns a temporary edit session.
      it('opens view-only where it is embedded', async () => {
        const { manager } = await loadMissingDashboard(0, DashboardRoutes.Embedded);

        const scene = manager.state.dashboard;
        expect(scene?.state.title).toBe('Proposed');
        expect(scene?.state.meta.isEmbedded).toBe(true);
        expect(scene?.canEditDashboard()).toBe(false);
      });

      it('shows the saved dashboard once the proposed one exists', async () => {
        setTestFlags({ dashboardNewLayouts: false });
        setupV1FailureV2Success();
        const manager = new UnifiedDashboardScenePageStateManager({});
        const spent = proposal(0);
        jest.mocked(loadPendingChangePreview).mockResolvedValueOnce(spent);

        await manager.loadDashboard({ uid: 'fake-dash', route: DashboardRoutes.Normal, pendingChanges: 'chat-1' });

        // The proposal is discarded, so it isn't offered on the next visit.
        expect(spent.pending.discard).toHaveBeenCalled();
        expect(manager.state.dashboard?.state.uid).toBe('fake-dash');
        expect(manager.state.dashboard?.state.title).not.toBe('Proposed');
        expect(manager.state.dashboard?.state.meta.newDashboardUid).toBeUndefined();
      });

      // A superseded or cancelled load returns no dashboard; the proposal must survive it.
      it('keeps the proposal when the load returns no dashboard', async () => {
        const manager = new UnifiedDashboardScenePageStateManager({});
        const kept = proposal(0);
        jest.mocked(loadPendingChangePreview).mockResolvedValueOnce(kept);
        jest.spyOn(manager['activeManager'], 'fetchDashboard').mockResolvedValueOnce(null);

        await expect(
          manager.fetchDashboard({ uid: 'new-dash', route: DashboardRoutes.Normal, pendingChanges: 'chat-1' })
        ).resolves.toBeNull();

        expect(kept.pending.discard).not.toHaveBeenCalled();
      });

      it('still reports a missing dashboard when its pending changes are to a saved one', async () => {
        const { manager } = await loadMissingDashboard(3);

        expect(manager.state.dashboard).toBeUndefined();
        expect(manager.state.loadError?.status).toBe(404);
      });
    });

    it('should not sync state back to v1 manager after loadDashboard', async () => {
      setTestFlags({ dashboardNewLayouts: false });
      setupLoadDashboardMock({ dashboard: { uid: 'fake-dash', editable: true }, meta: {} });

      const manager = new UnifiedDashboardScenePageStateManager({});
      const v1SetStateSpy = jest.spyOn(manager['v1Manager'], 'setState');

      await manager.loadDashboard({ uid: 'fake-dash', route: DashboardRoutes.Normal });

      expect(manager['activeManager']).toBeInstanceOf(DashboardScenePageStateManager);
      expect(v1SetStateSpy).not.toHaveBeenCalled();
    });

    it('should maintain active manager state between operations', async () => {
      setupV1FailureV2Success();

      const manager = new UnifiedDashboardScenePageStateManager({});

      // First load switches to v2
      await manager.loadDashboard({ uid: 'fake-dash', route: DashboardRoutes.Normal });
      expect(manager['activeManager']).toBeInstanceOf(DashboardScenePageStateManagerV2);

      // Cache should use the active v2 manager
      const cachedDash = manager.getDashboardFromCache('fake-dash');
      expect(cachedDash).toBeDefined();
    });

    it('should keep v2 manager state in sync after loadSnapshot', async () => {
      setupV1FailureV2Success();

      const manager = new UnifiedDashboardScenePageStateManager({});
      await manager.loadDashboard({ uid: 'fake-dash', route: DashboardRoutes.Normal });
      manager.setActiveManager('v2');

      const v2Manager = manager['v2Manager'] as DashboardScenePageStateManagerV2;
      v2Manager.clearState();
      expect(v2Manager.state.dashboard).toBeUndefined();

      jest.spyOn(manager, 'loadSnapshotScene').mockResolvedValue(manager.state.dashboard!);

      await manager.loadSnapshot('snapshot-slug');

      expect(v2Manager.state.dashboard).toBeDefined();
      expect(v2Manager.state.dashboard?.state.uid).toBe(manager.state.dashboard?.state.uid);
    });

    it('should handle dashboard reloading with current active manager', async () => {
      setupV1FailureV2Success();

      const manager = new UnifiedDashboardScenePageStateManager({});

      // Initial load with v2 dashboard
      await manager.loadDashboard({ uid: 'fake-dash', route: DashboardRoutes.Normal });
      expect(manager['activeManager']).toBeInstanceOf(DashboardScenePageStateManagerV2);

      // Reload should now work with v2 manager
      const params = { version: 1, scopes: [], from: 'now-1h', to: 'now' };

      // Mock the fetchDashboard method to return a dashboard
      const v2Manager = manager['activeManager'] as DashboardScenePageStateManagerV2;
      const originalFetchDashboard = v2Manager.fetchDashboard;
      v2Manager.fetchDashboard = jest.fn().mockResolvedValue({
        access: {},
        apiVersion: 'v2beta1',
        kind: 'DashboardWithAccessInfo',
        metadata: {
          name: 'fake-dash',
          creationTimestamp: '',
          resourceVersion: '2',
          generation: 2,
        },
        spec: { ...defaultDashboardV2Spec() },
      });

      await manager.reloadDashboard(params);

      // Restore the original method
      v2Manager.fetchDashboard = originalFetchDashboard;

      // Verify that the dashboard was reloaded
      expect(manager.state.dashboard).toBeDefined();
    });

    it('should transform responses correctly based on dashboard version', async () => {
      setTestFlags({ dashboardNewLayouts: false });
      const manager = new UnifiedDashboardScenePageStateManager({});

      // V1 dashboard response
      const v1Response: DashboardDTO = {
        dashboard: { uid: 'v1-dash', title: 'V1 Dashboard' } as DashboardDataDTO,
        meta: {},
      };

      const v1Scene = manager.transformResponseToScene(v1Response, { uid: 'v1-dash', route: DashboardRoutes.Normal });
      expect(v1Scene).toBeInstanceOf(DashboardScene);
      expect(manager['activeManager']).toBeInstanceOf(DashboardScenePageStateManager);

      // V2 dashboard response
      const v2Response: DashboardWithAccessInfo<DashboardV2Spec> = {
        access: {},
        apiVersion: 'v2beta1',
        kind: 'DashboardWithAccessInfo',
        metadata: {
          name: 'v2-dash',
          creationTimestamp: '',
          resourceVersion: '1',
        },
        spec: { ...defaultDashboardV2Spec() },
      };

      const v2Scene = manager.transformResponseToScene(v2Response, { uid: 'v2-dash', route: DashboardRoutes.Normal });
      expect(v2Scene).toBeInstanceOf(DashboardScene);
      expect(manager['activeManager']).toBeInstanceOf(DashboardScenePageStateManagerV2);
    });

    it('should switch to v2 manager when AssistantPreview contains v2 dashboard', async () => {
      setTestFlags({ dashboardNewLayouts: false });
      mockUserStorageGetItem.mockResolvedValue(JSON.stringify(defaultDashboardV2Spec()));

      const manager = new UnifiedDashboardScenePageStateManager({});
      await manager.loadDashboard({ uid: btoa('preview-key'), route: DashboardRoutes.AssistantPreview });

      expect(manager['activeManager']).toBeInstanceOf(DashboardScenePageStateManagerV2);
      expect(manager.state.dashboard).toBeDefined();
    });
  });

  describe('reloadDashboard', () => {
    it('should reload v1 dashboard with v1 manager', async () => {
      setTestFlags({ dashboardNewLayouts: false });
      const loadDashboardMock = setupLoadDashboardMock({ dashboard: { uid: 'fake-dash', editable: true }, meta: {} });

      const manager = new UnifiedDashboardScenePageStateManager({});

      await manager.loadDashboard({ uid: 'fake-dash', route: DashboardRoutes.Normal });

      expect(loadDashboardMock).toHaveBeenCalledWith('db', '', 'fake-dash', undefined, { alertNotFound: true });
      expect(manager['activeManager']).toBeInstanceOf(DashboardScenePageStateManager);

      const reloadMock = jest.fn();
      manager['activeManager'].reloadDashboard = reloadMock;

      const params = { version: 2, scopes: [], from: 'now-1h', to: 'now' };
      await manager.reloadDashboard(params);

      expect(reloadMock).toHaveBeenCalledTimes(1);
    });

    it('keeps a pending changes preview instead of reloading the saved dashboard', async () => {
      setTestFlags({ dashboardNewLayouts: false });
      setupLoadDashboardMock({ dashboard: { uid: 'fake-dash', editable: true }, meta: {} });
      const manager = new UnifiedDashboardScenePageStateManager({});
      await manager.loadDashboard({ uid: 'fake-dash', route: DashboardRoutes.Normal });
      const reloadMock = jest.fn();
      manager['activeManager'].reloadDashboard = reloadMock;
      jest.mocked(isPreviewingPendingChanges).mockReturnValueOnce(true);

      await manager.reloadDashboard({ version: 2, scopes: [], from: 'now-1h', to: 'now' });

      expect(isPreviewingPendingChanges).toHaveBeenCalledWith('fake-dash');
      expect(reloadMock).not.toHaveBeenCalled();
    });

    it('should reload v2 dashboard with v2 manager', async () => {
      setupV1FailureV2Success();

      const manager = new UnifiedDashboardScenePageStateManager({});
      await manager.loadDashboard({ uid: 'fake-dash', route: DashboardRoutes.Normal });

      expect(manager['activeManager']).toBeInstanceOf(DashboardScenePageStateManagerV2);

      const params = { version: 2, scopes: [], from: 'now-1h', to: 'now' };

      try {
        await manager.reloadDashboard(params);
      } catch (e) {
        expect(e).toBeInstanceOf(Error);
        expect((e as Error).message).toBe('Method not implemented.');
      }

      expect(manager['activeManager']).toBeInstanceOf(DashboardScenePageStateManagerV2);
    });

    it('should sync state to active manager before reloading', async () => {
      setupV1FailureV2Success();

      const manager = new UnifiedDashboardScenePageStateManager({});
      await manager.loadDashboard({ uid: 'fake-dash', route: DashboardRoutes.Normal });

      expect(manager['activeManager']).toBeInstanceOf(DashboardScenePageStateManagerV2);
      expect(manager.state.dashboard).toBeDefined();

      const v2Manager = manager['activeManager'] as DashboardScenePageStateManagerV2;

      // Clear the active manager's state to simulate the bug scenario where
      // the unified manager has the dashboard but the active manager does not
      v2Manager.clearState();
      expect(v2Manager.state.dashboard).toBeUndefined();

      const setStateSpy = jest.spyOn(v2Manager, 'setState');

      v2Manager.fetchDashboard = jest.fn().mockResolvedValue({
        access: {},
        apiVersion: 'v2beta1',
        kind: 'DashboardWithAccessInfo',
        metadata: {
          name: 'fake-dash',
          creationTimestamp: '',
          resourceVersion: '2',
          generation: 2,
        },
        spec: { ...defaultDashboardV2Spec() },
      });

      const params = { version: 2, scopes: [], from: 'now-1h', to: 'now' };
      await manager.reloadDashboard(params);

      // Verify setState was called on the active manager to sync unified state
      // before the reload operation
      expect(setStateSpy).toHaveBeenCalled();
      const firstSetStateCall = setStateSpy.mock.calls[0][0];
      expect(firstSetStateCall).toHaveProperty('dashboard');
    });

    it('should not use cache if cache version and current dashboard state version differ in v1', async () => {
      setTestFlags({ dashboardNewLayouts: false });
      const loadDashboardMock = setupLoadDashboardMock({
        dashboard: { uid: 'fake-dash', editable: true, version: 0 },
        meta: {},
      });

      const manager = new UnifiedDashboardScenePageStateManager({});
      await manager.loadDashboard({ uid: 'fake-dash', route: DashboardRoutes.Normal });

      expect(loadDashboardMock).toHaveBeenCalledWith('db', '', 'fake-dash', undefined, { alertNotFound: true });
      expect(manager['activeManager']).toBeInstanceOf(DashboardScenePageStateManager);

      const mockDashboard: DashboardDTO = {
        dashboard: {
          uid: 'fake-dash',
          version: 2,
          title: 'fake-dash',
        } as DashboardDataDTO,
        meta: {},
      };

      loadDashboardMock.mockResolvedValue(mockDashboard);

      // mimic navigating from db1 to db2 and then back to db1, which maintains the cache. but on
      // db1 load the initial version will be 1. Since the cache is set we also need to verify against the
      // current dashboard state whether we should reload or not
      manager.setSceneCache('fake-dash', manager.state.dashboard!.clone({ version: 2 }));

      const params = { version: 2, scopes: [], from: 'now-1h', to: 'now' };
      await manager.reloadDashboard(params);

      expect(loadDashboardMock).toHaveBeenCalledTimes(2);
      expect(manager.state.dashboard?.state.version).toBe(2);
    });

    it('should use v1 reloadDashboard implementation and update unified state', async () => {
      setTestFlags({ dashboardNewLayouts: false });
      const loadDashboardMock = setupLoadDashboardMock({
        dashboard: { uid: 'fake-dash', editable: true, version: 1 },
        meta: {},
      });

      const manager = new UnifiedDashboardScenePageStateManager({});
      await manager.loadDashboard({ uid: 'fake-dash', route: DashboardRoutes.Normal });

      loadDashboardMock.mockResolvedValue({
        dashboard: { uid: 'fake-dash', editable: true, version: 3, title: 'fake-dash' } as DashboardDataDTO,
        meta: {},
      });

      await manager.reloadDashboard({ version: 3, scopes: [], from: 'now-1h', to: 'now' });

      expect(manager['activeManager']).toBeInstanceOf(DashboardScenePageStateManager);
      expect(loadDashboardMock).toHaveBeenCalledTimes(2);
      expect(manager.state.dashboard?.state.version).toBe(3);
    });
  });

  describe('Home dashboard', () => {
    it('should handle home dashboard redirect', async () => {
      setBackendSrv({
        get: () => Promise.resolve({ redirectUri: '/d/asd' }),
      } as unknown as BackendSrv);

      const loader = new UnifiedDashboardScenePageStateManager({});
      await loader.loadDashboard({ uid: '', route: DashboardRoutes.Home });

      expect(loader.state.dashboard).toBeUndefined();
      expect(loader.state.loadError).toBeUndefined();
      expect(locationService.getLocation().pathname).toBe('/d/asd');
    });

    it('should preserve query params when redirecting to custom home dashboard', async () => {
      const mockLocationService = locationService as jest.Mocked<typeof locationService>;
      const originalReplace = locationService.replace;
      const originalGetLocation = locationService.getLocation;

      try {
        mockLocationService.replace = jest.fn();
        mockLocationService.getLocation = jest.fn().mockReturnValue({
          pathname: '/',
          search: '?doc=some-query-value',
          hash: '',
          state: {},
        });

        setBackendSrv({
          get: () => Promise.resolve({ redirectUri: '/a/custom-home-plugin?tab=recent' }),
        } as unknown as BackendSrv);

        const loader = new UnifiedDashboardScenePageStateManager({});
        await loader.loadDashboard({ uid: '', route: DashboardRoutes.Home });

        expect(mockLocationService.replace).toHaveBeenCalledWith(
          markAsUrlRewrite('/a/custom-home-plugin?tab=recent&doc=some-query-value')
        );
        expect(loader.state.dashboard).toBeUndefined();
      } finally {
        locationService.replace = originalReplace;
        locationService.getLocation = originalGetLocation;
      }
    });

    it('should handle invalid home dashboard request', async () => {
      setBackendSrv({
        get: () =>
          Promise.reject({
            status: 500,
            data: { message: 'Failed to load home dashboard' },
          }),
      } as unknown as BackendSrv);

      const loader = new UnifiedDashboardScenePageStateManager({});
      await loader.loadDashboard({ uid: '', route: DashboardRoutes.Home });

      expect(loader.state.dashboard).toBeUndefined();
      expect(loader.state.loadError).toEqual({
        message: 'Failed to load home dashboard',
        messageId: undefined,
        status: 500,
      });
    });

    it('should handle custom v1 home dashboard ', async () => {
      setBackendSrv({
        get: () => Promise.resolve({ dashboard: customHomeDashboardV1Spec, meta: {} }),
      } as unknown as BackendSrv);

      const loader = new UnifiedDashboardScenePageStateManager({});
      await loader.loadDashboard({ uid: '', route: DashboardRoutes.Home });

      expect(loader.state.dashboard).toBeDefined();
      expect(loader.state.dashboard!.serializer.initialSaveModel).toEqual(customHomeDashboardV1Spec);
    });

    it('should render v2 custom home dashboard natively via the v2 scene builder', async () => {
      // Backend now returns the k8s resource verbatim with an injected access
      // block when default_home_dashboard_path points at a
      // dashboard.grafana.app/* manifest.
      setBackendSrv({
        get: () =>
          Promise.resolve({
            kind: 'Dashboard',
            apiVersion: 'dashboard.grafana.app/v2beta1',
            metadata: {
              name: 'custom-home-v2',
              creationTimestamp: '',
              resourceVersion: '0',
              generation: 0,
            },
            spec: customHomeDashboardV2Spec,
            access: {
              canSave: false,
              canShare: false,
              canStar: false,
              canEdit: false,
              canDelete: false,
              canAdmin: false,
            },
          }),
      } as unknown as BackendSrv);

      const loader = new UnifiedDashboardScenePageStateManager({});
      await loader.loadDashboard({ uid: '', route: DashboardRoutes.Home });

      expect(loader.state.dashboard).toBeDefined();
      // When rendered natively as v2 the initial save model is the v2 spec, not
      // a down-converted v1 payload.
      expect(loader.state.dashboard!.serializer.initialSaveModel).toEqual(customHomeDashboardV2Spec);
      expect(loader.state.dashboard!.state.title).toBe(customHomeDashboardV2Spec.title);
    });

    it('should render v2 custom home dashboard with non-GridLayout layouts', async () => {
      const v2WithRowsLayout = {
        ...customHomeDashboardV2Spec,
        layout: {
          kind: 'RowsLayout',
          spec: {
            rows: [
              {
                kind: 'RowsLayoutRow',
                spec: {
                  title: 'Row 1',
                  collapse: false,
                  layout: {
                    kind: 'GridLayout',
                    spec: {
                      items: [
                        {
                          kind: 'GridLayoutItem',
                          spec: {
                            x: 0,
                            y: 0,
                            width: 12,
                            height: 6,
                            element: { kind: 'ElementReference', name: 'text_panel' },
                          },
                        },
                      ],
                    },
                  },
                },
              },
            ],
          },
        },
      };

      setBackendSrv({
        get: () =>
          Promise.resolve({
            kind: 'Dashboard',
            apiVersion: 'dashboard.grafana.app/v2beta1',
            metadata: {
              name: 'custom-home-v2-rows',
              creationTimestamp: '',
              resourceVersion: '0',
              generation: 0,
            },
            spec: v2WithRowsLayout,
            access: {
              canSave: false,
              canShare: false,
              canStar: false,
              canEdit: false,
              canDelete: false,
              canAdmin: false,
            },
          }),
      } as unknown as BackendSrv);

      const loader = new UnifiedDashboardScenePageStateManager({});
      await loader.loadDashboard({ uid: '', route: DashboardRoutes.Home });

      // Previously this would throw "Cannot convert non-GridLayout layout to v1"
      // because the home path force-converted v2 into v1. With native v2
      // rendering it should succeed.
      expect(loader.state.dashboard).toBeDefined();
      expect(loader.state.loadError).toBeUndefined();
    });

    it('should render v1 k8s home dashboard by unwrapping spec to the classic path', async () => {
      setBackendSrv({
        get: () =>
          Promise.resolve({
            kind: 'Dashboard',
            apiVersion: 'dashboard.grafana.app/v1beta1',
            metadata: {
              name: 'custom-home-v1',
              creationTimestamp: '',
              resourceVersion: '0',
              generation: 0,
            },
            spec: customHomeDashboardV1Spec,
            access: {
              canSave: false,
              canShare: false,
              canStar: false,
              canEdit: false,
              canDelete: false,
              canAdmin: false,
            },
          }),
      } as unknown as BackendSrv);

      const loader = new UnifiedDashboardScenePageStateManager({});
      await loader.loadDashboard({ uid: '', route: DashboardRoutes.Home });

      expect(loader.state.dashboard).toBeDefined();
      expect(loader.state.dashboard!.serializer.initialSaveModel).toEqual(customHomeDashboardV1Spec);
    });
  });

  describe('Provisioned dashboard', () => {
    it('should load a provisioned v1 dashboard', async () => {
      fetchMock.mockImplementation(() => of(createFetchResponse(v1ProvisionedDashboardResource)));

      const loader = new UnifiedDashboardScenePageStateManager({});
      await loader.loadDashboard({ uid: 'blah-blah', route: DashboardRoutes.Provisioning });

      expect(loader.state.dashboard).toBeDefined();
      expect(loader.state.dashboard!.serializer.initialSaveModel).toEqual({
        ...v1ProvisionedDashboardResource.resource.dryRun.spec,
        version: v1ProvisionedDashboardResource.resource.dryRun.metadata.generation || 0,
      });
    });

    it('should load a provisioned v2 dashboard', async () => {
      fetchMock.mockImplementation(() => of(createFetchResponse(v2ProvisionedDashboardResource)));

      const loader = new UnifiedDashboardScenePageStateManager({});
      await loader.loadDashboard({ uid: 'blah-blah', route: DashboardRoutes.Provisioning });

      expect(loader.state.dashboard).toBeDefined();
      expect(loader.state.dashboard!.serializer.initialSaveModel).toEqual(
        v2ProvisionedDashboardResource.resource.dryRun.spec
      );
    });

    it('should append the loaded ref to the sourcePath annotation for v2 previews', async () => {
      fetchMock.mockImplementation(() => of(createFetchResponse(v2ProvisionedDashboardResource)));

      const originalLocation = window.location;
      Object.defineProperty(window, 'location', {
        value: { ...originalLocation, search: '?ref=my-ref' },
        writable: true,
      });

      try {
        const loader = new UnifiedDashboardScenePageStateManager({});
        await loader.loadDashboard({ uid: 'blah-blah', route: DashboardRoutes.Provisioning });

        expect(loader.state.dashboard!.getPath()).toBe('blah-blah#my-ref');
      } finally {
        Object.defineProperty(window, 'location', { value: originalLocation, writable: true });
      }
    });

    it('should keep the sourcePath annotation unchanged for v2 previews without a ref', async () => {
      fetchMock.mockImplementation(() => of(createFetchResponse(v2ProvisionedDashboardResource)));

      const loader = new UnifiedDashboardScenePageStateManager({});
      await loader.loadDashboard({ uid: 'blah-blah', route: DashboardRoutes.Provisioning });

      expect(loader.state.dashboard!.getPath()).toBe('v2dashboards/new-dashboard-2025-04-09-nTqgq.json');
    });

    // skipSceneCache is implemented separately in the v1 and v2 managers, so cover both.
    // The fixtures are declared below this block, so resolve them inside the test body.
    it.each(['v1', 'v2'] as const)(
      'should not cache the previewed %s scene, so navigating back to the real dashboard is never served stale preview content',
      async (version) => {
        const resource = version === 'v1' ? v1ProvisionedDashboardResource : v2ProvisionedDashboardResource;
        fetchMock.mockImplementation(() => of(createFetchResponse(resource)));

        const loader = new UnifiedDashboardScenePageStateManager({});
        await loader.loadDashboard({ uid: 'blah-blah', route: DashboardRoutes.Provisioning });

        expect(loader.state.dashboard).toBeDefined();
        expect(loader.getSceneFromCache('blah-blah')).toBeFalsy();
      }
    );
  });

  describe('New dashboards', () => {
    it('should use v1 manager for new dashboards when dashboardNewLayouts feature toggle is disabled', async () => {
      setTestFlags({ dashboardNewLayouts: false });
      const manager = new UnifiedDashboardScenePageStateManager({});
      manager.setActiveManager('v2');
      expect(manager['activeManager']).toBeInstanceOf(DashboardScenePageStateManagerV2);

      await manager.loadDashboard({ uid: '', route: DashboardRoutes.New });

      expect(manager['activeManager']).toBeInstanceOf(DashboardScenePageStateManager);
      expect(manager.state.dashboard).toBeDefined();
      expect(manager.state.dashboard?.state.title).toBe('New dashboard');
    });

    it('should use v2 manager for new dashboards by default', async () => {
      const manager = new UnifiedDashboardScenePageStateManager({});
      manager.setActiveManager('v1');
      expect(manager['activeManager']).toBeInstanceOf(DashboardScenePageStateManager);

      await manager.loadDashboard({ uid: '', route: DashboardRoutes.New });

      expect(manager['activeManager']).toBeInstanceOf(DashboardScenePageStateManagerV2);
      expect(manager.state.dashboard).toBeDefined();
      expect(manager.state.dashboard?.state.title).toBe('New dashboard');
    });

    it('should maintain manager version for subsequent loads based on feature toggle', async () => {
      setTestFlags({ dashboardNewLayouts: false });
      const manager1 = new UnifiedDashboardScenePageStateManager({});
      manager1.setActiveManager('v2');
      await manager1.loadDashboard({ uid: '', route: DashboardRoutes.New });
      expect(manager1['activeManager']).toBeInstanceOf(DashboardScenePageStateManager);

      manager1.setActiveManager('v2');
      await manager1.loadDashboard({ uid: '', route: DashboardRoutes.New });
      expect(manager1['activeManager']).toBeInstanceOf(DashboardScenePageStateManager);

      setTestFlags({ dashboardNewLayouts: true });
      const manager2 = new UnifiedDashboardScenePageStateManager({});
      manager2.setActiveManager('v1');
      await manager2.loadDashboard({ uid: '', route: DashboardRoutes.New });
      expect(manager2['activeManager']).toBeInstanceOf(DashboardScenePageStateManagerV2);

      manager2.setActiveManager('v1');
      await manager2.loadDashboard({ uid: '', route: DashboardRoutes.New });
      expect(manager2['activeManager']).toBeInstanceOf(DashboardScenePageStateManagerV2);
    });
  });

  describe('Dashboard templates', () => {
    let originalGetLocation: typeof locationService.getLocation;

    beforeEach(() => {
      originalGetLocation = locationService.getLocation;

      // Mock window.location.search for loadDashboardLibrary
      Object.defineProperty(window, 'location', {
        value: {
          search: '?gnetId=969&datasource=xpyRJd9Mz&mappings=%5B%5D',
        },
        writable: true,
      });
    });

    afterEach(() => {
      locationService.getLocation = originalGetLocation;
    });

    it('should always use v1 manager for Grafana dashboard templates', async () => {
      config.featureToggles.suggestedDashboards = true;

      // Mock location service with gnetId and mappings parameters
      locationService.getLocation = jest.fn().mockReturnValue({
        pathname: '/dashboard/template',
        search: '?gnetId=969&datasource=xpyRJd9Mz&mappings=%5B%5D',
      });

      // Mock the backend to return a community dashboard from grafana.com
      setBackendSrv({
        get: jest.fn((url: string) => {
          if (url.includes('/api/gnet/dashboards/')) {
            return Promise.resolve({
              json: {
                title: 'AWS ElastiCache Redis',
                uid: '',
                panels: [],
                schemaVersion: 40,
              },
            });
          }
          return Promise.reject(new Error('Not found'));
        }),
      } as unknown as BackendSrv);

      const manager = new UnifiedDashboardScenePageStateManager({});
      expect(manager['activeManager']).toBeInstanceOf(DashboardScenePageStateManagerV2);

      await manager.loadDashboard({ uid: '', route: DashboardRoutes.Template });

      // Should switch to V1 manager for Grafana dashboard templates
      expect(manager['activeManager']).toBeInstanceOf(DashboardScenePageStateManager);
    });

    it('redirects to /dashboards instead of auto-entering edit mode when the viewport is mobile-sized', async () => {
      config.featureToggles.suggestedDashboards = true;
      setMobileViewport();

      locationService.getLocation = jest.fn().mockReturnValue({
        pathname: '/dashboard/template',
        search: '?gnetId=969&datasource=xpyRJd9Mz&mappings=%5B%5D',
      });

      setBackendSrv({
        get: jest.fn((url: string) => {
          if (url.includes('/api/gnet/dashboards/')) {
            return Promise.resolve({
              json: {
                title: 'AWS ElastiCache Redis',
                uid: '',
                panels: [],
                schemaVersion: 40,
              },
            });
          }
          return Promise.reject(new Error('Not found'));
        }),
      } as unknown as BackendSrv);

      const replaceSpy = jest.spyOn(locationService, 'replace');
      const manager = new UnifiedDashboardScenePageStateManager({});

      await manager.loadDashboard({ uid: '', route: DashboardRoutes.Template });

      expect(replaceSpy).toHaveBeenCalledWith('/dashboards');
      expect(manager.state.dashboard?.state.isEditing).toBeFalsy();
      expect(manager.state.dashboard?.state.isDirty).toBeFalsy();

      setTestFlags({});
    });

    it('should reset to V2 manager when loading a new dashboard after template', async () => {
      setTestFlags({ dashboardNewLayouts: true });
      config.featureToggles.suggestedDashboards = true;

      // Mock locationService for this test too
      locationService.getLocation = jest.fn().mockReturnValue({
        pathname: '/dashboard/template',
        search: '?gnetId=969&datasource=xpyRJd9Mz&mappings=%5B%5D',
      });

      // Mock the backend for template load
      setBackendSrv({
        get: jest.fn((url: string) => {
          if (url.includes('/api/gnet/dashboards/')) {
            return Promise.resolve({
              json: {
                title: 'Dashboard Template',
                uid: '',
                panels: [],
                schemaVersion: 40,
              },
            });
          }
          return Promise.reject(new Error('Not found'));
        }),
      } as unknown as BackendSrv);

      const manager = new UnifiedDashboardScenePageStateManager({});

      // Load template - forces V1
      await manager.loadDashboard({ uid: '', route: DashboardRoutes.Template });
      expect(manager['activeManager']).toBeInstanceOf(DashboardScenePageStateManager);

      // Load new dashboard - should reset to V2 based on shouldForceV2API()
      await manager.loadDashboard({ uid: '', route: DashboardRoutes.New });
      // Should be back to V2 manager
      expect(manager['activeManager']).toBeInstanceOf(DashboardScenePageStateManagerV2);
    });

    it('uses V2 manager for Custom dashboard template route when dashboardTemplateUid is set', async () => {
      setTestFlags({ 'grafana.customDashboardTemplates': true });
      // Mock the template extension so the V2 manager's loadDashboardTemplate has something to consume.
      const fakeTemplateResource = {
        apiVersion: 'v0alpha1',
        kind: 'DashboardTemplate',
        metadata: { name: 'tpl-1', resourceVersion: '7', creationTimestamp: '' },
        spec: {
          title: 'My Template',
          description: '',
          tags: [],
          dashboardVersion: '2',
          dashboard: { ...defaultDashboardV2Spec(), title: 'Embedded' },
        },
      };
      jest.mocked(DashboardTemplateExtensionModule.getDashboardTemplateExtension).mockReturnValue({
        loadTemplate: jest.fn().mockResolvedValue(fakeTemplateResource),
        listHistory: jest.fn(),
        restore: jest.fn(),
      });

      const manager = new UnifiedDashboardScenePageStateManager({});

      await manager.loadDashboard({
        uid: '',
        route: DashboardRoutes.Template,
        dashboardTemplateUid: 'tpl-1',
        editTemplate: true,
      });

      expect(manager['activeManager']).toBeInstanceOf(DashboardScenePageStateManagerV2);

      jest.restoreAllMocks();
    });
  });
});

const customHomeDashboardV1Spec = {
  annotations: {
    list: [
      {
        builtIn: 1,
        datasource: {
          type: 'grafana',
          uid: '-- Grafana --',
        },
        enable: true,
        hide: true,
        iconColor: 'rgba(0, 211, 255, 1)',
        name: 'Annotations & Alerts',
        type: 'dashboard',
      },
    ],
  },
  editable: true,
  fiscalYearStartMonth: 0,
  graphTooltip: 0,
  links: [],
  panels: [
    {
      description: 'Welcome to the home dashboard!',
      fieldConfig: { defaults: {}, overrides: [] },
      gridPos: { h: 6, w: 12, x: 6, y: 0 },
      id: 0,
      links: [],
      options: {
        content: '# Welcome to the home dashboard!\n\n## Example of v2 schema home dashboard',
        mode: 'markdown',
      },
      pluginVersion: '1.0.0',
      targets: [{ refId: 'A' }],
      title: 'Welcome',
      transformations: [],
      type: 'text',
    },
  ],
  preload: false,
  refresh: '',
  schemaVersion: 40,
  tags: [],
  templating: { list: [] },
  time: { from: 'now-6h', to: 'now' },
  timepicker: {
    hidden: false,
    refresh_intervals: ['5s', '10s', '30s', '1m', '5m', '15m', '30m', '1h', '2h', '1d'],
  },
  timezone: 'browser',
  title: 'Home Dashboard v2 schema',
  uid: '',
  version: 0,
};

const customHomeDashboardV2Spec = {
  title: 'Home Dashboard v2 schema',
  cursorSync: 'Off',
  preload: false,
  editable: true,
  links: [],
  tags: [],
  timeSettings: {
    timezone: 'browser',
    from: 'now-6h',
    to: 'now',
    autoRefresh: '',
    autoRefreshIntervals: ['5s', '10s', '30s', '1m', '5m', '15m', '30m', '1h', '2h', '1d'],
    hideTimepicker: false,
    fiscalYearStartMonth: 0,
  },
  variables: [],
  elements: {
    text_panel: {
      kind: 'Panel',
      spec: {
        id: 0,
        title: 'Welcome',
        description: 'Welcome to the home dashboard!',
        links: [],
        data: {
          kind: 'QueryGroup',
          spec: {
            queries: [],
            transformations: [],
            queryOptions: {},
          },
        },
        vizConfig: {
          kind: 'VizConfig',
          version: '1.0.0',
          group: 'text',
          spec: {
            options: {
              mode: 'markdown',
              content: '# Welcome to the home dashboard!\n\n## Example of v2 schema home dashboard',
            },
            fieldConfig: {
              defaults: {},
              overrides: [],
            },
          },
        },
      },
    },
  },
  annotations: [],
  layout: {
    kind: 'GridLayout',
    spec: {
      items: [
        {
          kind: 'GridLayoutItem',
          spec: {
            x: 6,
            y: 0,
            width: 12,
            height: 6,
            element: {
              kind: 'ElementReference',
              name: 'text_panel',
            },
          },
        },
      ],
    },
  },
};

const v1ProvisionedDashboardResource = {
  kind: 'ResourceWrapper',
  apiVersion: 'provisioning.grafana.app/v0alpha1',
  path: 'new-dashboard.json',
  ref: 'dashboard/2025-04-11-nkXIe',
  hash: '28e6dd34e226ec27e19f9894270290fc105a77b0',
  repository: {
    type: 'github',
    title: 'https://github.com/dprokop/grafana-git-sync-test',
    namespace: 'default',
    name: 'repository-643e5fb',
  },
  urls: {
    sourceURL: 'https://github.com/dprokop/grafana-git-sync-test/blob/dashboard/2025-04-11-nkXIe/new-dashboard.json',
    repositoryURL: 'https://github.com/dprokop/grafana-git-sync-test',
    newPullRequestURL:
      'https://github.com/dprokop/grafana-git-sync-test/compare/main...dashboard/2025-04-11-nkXIe?quick_pull=1&labels=grafana',
    compareURL: 'https://github.com/dprokop/grafana-git-sync-test/compare/main...dashboard/2025-04-11-nkXIe',
  },
  resource: {
    type: {
      group: 'dashboard.grafana.app',
      version: 'v1beta1',
      kind: 'Dashboard',
      resource: 'dashboards',
    },
    file: {},
    existing: {},
    action: 'update',
    dryRun: {
      apiVersion: 'dashboard.grafana.app/v1beta1',
      kind: 'Dashboard',
      metadata: {
        annotations: {
          'grafana.app/managedBy': 'repo',
          'grafana.app/managerId': 'repository-643e5fb',
          'grafana.app/sourceChecksum': '28e6dd34e226ec27e19f9894270290fc105a77b0',
          'grafana.app/sourcePath': 'new-dashboard.json',
        },
        creationTimestamp: '2025-04-09T07:27:46Z',
        generation: 1,
        managedFields: [
          {
            apiVersion: 'dashboard.grafana.app/v1alpha1',
            fieldsType: 'FieldsV1',
            fieldsV1: {
              'f:metadata': {
                'f:annotations': {
                  '.': {},
                  'f:grafana.app/managedBy': {},
                  'f:grafana.app/managerId': {},
                  'f:grafana.app/sourceChecksum': {},
                  'f:grafana.app/sourcePath': {},
                },
              },
              'f:spec': {
                'f:annotations': {
                  '.': {},
                  'f:list': {},
                },
                'f:editable': {},
                'f:fiscalYearStartMonth': {},
                'f:graphTooltip': {},
                'f:links': {},
                'f:panels': {},
                'f:preload': {},
                'f:schemaVersion': {},
                'f:tags': {},
                'f:templating': {
                  '.': {},
                  'f:list': {},
                },
                'f:time': {
                  '.': {},
                  'f:from': {},
                  'f:to': {},
                },
                'f:timepicker': {},
                'f:timezone': {},
                'f:title': {},
              },
            },
            manager: 'grafana',
            operation: 'Update',
            time: '2025-04-11T10:35:05Z',
          },
        ],
        name: 'adsm7zf',
        namespace: 'default',
        resourceVersion: '1744183666927980',
        uid: 'ef523e2b-1e66-4921-b3f9-e7a9b215c988',
      },
      spec: {
        annotations: {
          list: [
            {
              builtIn: 1,
              datasource: {
                type: 'grafana',
                uid: '-- Grafana --',
              },
              enable: true,
              hide: true,
              iconColor: 'rgba(0, 211, 255, 1)',
              name: 'Annotations & Alerts',
              type: 'dashboard',
            },
          ],
        },
        editable: true,
        fiscalYearStartMonth: 0,
        graphTooltip: 0,
        links: [],
        panels: [
          {
            datasource: {
              type: 'grafana-testdata-datasource',
              uid: 'PD8C576611E62080A',
            },
            fieldConfig: {
              defaults: {
                color: {
                  mode: 'palette-classic',
                },
                custom: {
                  axisBorderShow: false,
                  axisCenteredZero: false,
                  axisColorMode: 'text',
                  axisLabel: '',
                  axisPlacement: 'auto',
                  barAlignment: 0,
                  barWidthFactor: 0.6,
                  drawStyle: 'line',
                  fillOpacity: 0,
                  gradientMode: 'none',
                  hideFrom: {
                    legend: false,
                    tooltip: false,
                    viz: false,
                  },
                  insertNulls: false,
                  lineInterpolation: 'linear',
                  lineWidth: 1,
                  pointSize: 5,
                  scaleDistribution: {
                    type: 'linear',
                  },
                  showPoints: 'auto',
                  spanNulls: false,
                  stacking: {
                    group: 'A',
                    mode: 'none',
                  },
                  thresholdsStyle: {
                    mode: 'off',
                  },
                },
                mappings: [],
                thresholds: {
                  mode: 'absolute',
                  steps: [
                    {
                      color: 'green',
                    },
                    {
                      color: 'red',
                      value: 80,
                    },
                  ],
                },
              },
              overrides: [],
            },
            gridPos: {
              h: 8,
              w: 10,
              x: 0,
              y: 0,
            },
            id: 1,
            options: {
              legend: {
                calcs: [],
                displayMode: 'list',
                placement: 'bottom',
                showLegend: true,
              },
              tooltip: {
                hideZeros: false,
                mode: 'single',
                sort: 'none',
              },
            },
            pluginVersion: '12.0.0-pre',
            targets: [
              {
                refId: 'A',
              },
            ],
            title: 'New panel',
            type: 'timeseries',
          },
        ],
        preload: false,
        schemaVersion: 42,
        tags: [],
        templating: {
          list: [],
        },
        time: {
          from: 'now-6h',
          to: 'now',
        },
        timepicker: {},
        timezone: 'browser',
        title: 'New dashboard',
      },
      status: {},
    },
    upsert: null,
  },
};

const v2ProvisionedDashboardResource = {
  kind: 'ResourceWrapper',
  apiVersion: 'provisioning.grafana.app/v0alpha1',
  path: 'v2dashboards/new-dashboard-2025-04-09-nTqgq.json',
  ref: 'dashboard/2025-04-11-FzFKZ',
  hash: '2d1c7981d4327f5c75afd920e910f1f82e9be706',
  repository: {
    type: 'github',
    title: 'https://github.com/dprokop/grafana-git-sync-test',
    namespace: 'default',
    name: 'repository-643e5fb',
  },
  urls: {
    sourceURL:
      'https://github.com/dprokop/grafana-git-sync-test/blob/dashboard/2025-04-11-FzFKZ/v2dashboards/new-dashboard-2025-04-09-nTqgq.json',
    repositoryURL: 'https://github.com/dprokop/grafana-git-sync-test',
    newPullRequestURL:
      'https://github.com/dprokop/grafana-git-sync-test/compare/main...dashboard/2025-04-11-FzFKZ?quick_pull=1&labels=grafana',
    compareURL: 'https://github.com/dprokop/grafana-git-sync-test/compare/main...dashboard/2025-04-11-FzFKZ',
  },
  resource: {
    type: {
      group: 'dashboard.grafana.app',
      version: 'v2beta1',
      kind: 'Dashboard',
      resource: 'dashboards',
    },
    file: {},
    existing: {},
    action: 'update',
    dryRun: {
      apiVersion: 'dashboard.grafana.app/v2beta1',
      kind: 'Dashboard',
      metadata: {
        annotations: {
          'grafana.app/folder': 'v2dashboards-8mdocprxtfyldpbpod3ayidiitt',
          'grafana.app/managedBy': 'repo',
          'grafana.app/managerId': 'repository-643e5fb',
          'grafana.app/sourceChecksum': '2d1c7981d4327f5c75afd920e910f1f82e9be706',
          'grafana.app/sourcePath': 'v2dashboards/new-dashboard-2025-04-09-nTqgq.json',
        },
        creationTimestamp: '2025-04-09T12:11:20Z',
        generation: 1,
        name: 'dfeidsuico01kwc',
        namespace: 'default',
        resourceVersion: '1744200680060000',
        uid: '47ed4201-a181-4d1c-b755-17548526d294',
      },
      spec: {
        annotations: [
          {
            kind: 'AnnotationQuery',
            spec: {
              builtIn: true,
              query: {
                kind: 'DataQuery',
                group: 'grafana',
                spec: {},
                version: 'v0',
              },
              enable: true,
              hide: true,
              iconColor: 'rgba(0, 211, 255, 1)',
              name: 'Annotations & Alerts',
            },
          },
        ],
        cursorSync: 'Off',
        description: '',
        editable: true,
        elements: {
          'panel-1': {
            kind: 'Panel',
            spec: {
              data: {
                kind: 'QueryGroup',
                spec: {
                  queries: [
                    {
                      kind: 'PanelQuery',
                      spec: {
                        hidden: false,
                        query: {
                          kind: 'DataQuery',
                          group: 'grafana-testdata-datasource',
                          version: 'v0',
                          datasource: {
                            name: 'PD8C576611E62080A',
                          },
                          spec: {
                            scenarioId: 'random_walk',
                            seriesCount: 2,
                          },
                        },
                        refId: 'A',
                      },
                    },
                  ],
                  queryOptions: {},
                  transformations: [],
                },
              },
              description: '',
              id: 1,
              links: [],
              title: 'New panel',
              vizConfig: {
                kind: 'timeseries',
                spec: {
                  fieldConfig: {
                    defaults: {
                      color: {
                        mode: 'palette-classic',
                      },
                      custom: {
                        axisBorderShow: false,
                        axisCenteredZero: false,
                        axisColorMode: 'text',
                        axisLabel: '',
                        axisPlacement: 'auto',
                        barAlignment: 0,
                        barWidthFactor: 0.6,
                        drawStyle: 'line',
                        fillOpacity: 0,
                        gradientMode: 'none',
                        hideFrom: {
                          legend: false,
                          tooltip: false,
                          viz: false,
                        },
                        insertNulls: false,
                        lineInterpolation: 'linear',
                        lineWidth: 1,
                        pointSize: 5,
                        scaleDistribution: {
                          type: 'linear',
                        },
                        showPoints: 'auto',
                        spanNulls: false,
                        stacking: {
                          group: 'A',
                          mode: 'none',
                        },
                        thresholdsStyle: {
                          mode: 'off',
                        },
                      },
                      thresholds: {
                        mode: 'absolute',
                        steps: [
                          {
                            color: 'green',
                            value: 0,
                          },
                          {
                            color: 'red',
                            value: 80,
                          },
                        ],
                      },
                    },
                    overrides: [],
                  },
                  options: {
                    legend: {
                      calcs: [],
                      displayMode: 'list',
                      placement: 'bottom',
                      showLegend: true,
                    },
                    tooltip: {
                      hideZeros: false,
                      mode: 'single',
                      sort: 'none',
                    },
                  },
                  pluginVersion: '12.0.0-pre',
                },
              },
            },
          },
        },
        layout: {
          kind: 'AutoGridLayout',
          spec: {
            columnWidthMode: 'standard',
            items: [
              {
                kind: 'AutoGridLayoutItem',
                spec: {
                  element: {
                    kind: 'ElementReference',
                    name: 'panel-1',
                  },
                },
              },
            ],
            maxColumnCount: 3,
            rowHeightMode: 'short',
          },
        },
        links: [],
        liveNow: false,
        preload: false,
        tags: [],
        timeSettings: {
          autoRefresh: '',
          autoRefreshIntervals: ['5s', '10s', '30s', '1m', '5m', '15m', '30m', '1h', '2h', '1d'],
          fiscalYearStartMonth: 0,
          from: 'now-6h',
          hideTimepicker: false,
          timezone: 'browser',
          to: 'now',
        },
        title: 'v2 test - auto grid',
        variables: [],
      },
      status: {},
    },
    upsert: null,
  },
};

// The scene's modules reach the page's reload through pendingChangesPageReload, which this module sets.
describe('reloading pending changes through the page', () => {
  it('loads the dashboard fresh and keeps the requester in edit mode', async () => {
    const manager = getDashboardScenePageStateManager();
    const reloaded = { state: { isEditing: false }, onEnterEditMode: jest.fn() };
    const reload = jest.spyOn(manager, 'reloadDashboardFresh').mockImplementation(async () => {
      manager.setState({ dashboard: reloaded as unknown as DashboardScene });
    });

    await reloadPendingChangesPage('abc', true);

    expect(reload).toHaveBeenCalledWith({ uid: 'abc', route: DashboardRoutes.Normal });
    expect(reloaded.onEnterEditMode).toHaveBeenCalled();
    reload.mockRestore();
  });
});
