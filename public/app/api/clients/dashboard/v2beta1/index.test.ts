import { configureStore } from '@reduxjs/toolkit';
import { http, HttpResponse } from 'msw';
import { waitFor } from 'test/test-utils';

import { setBackendSrv } from '@grafana/runtime';
import { DASHBOARD_PREFERENCES_URL } from '@grafana/test-utils/handlers';
import server, { setupMockServer } from '@grafana/test-utils/server';
import {
  getFolderFixtures,
  MOCK_DASHBOARD_PREFERENCES_USER_UID,
  mockDashboardPreferences,
  setMockDashboardPreferences,
} from '@grafana/test-utils/unstable';
import { appNotificationsReducer } from 'app/core/reducers/appNotification';
import { backendSrv } from 'app/core/services/backend_srv';

import { dashboardAPIv2beta1 } from './index';

setBackendSrv(backendSrv);
setupMockServer();

describe('dashboardAPIv2beta1 variable cache invalidation', () => {
  const createTestStore = () =>
    configureStore({
      reducer: {
        [dashboardAPIv2beta1.reducerPath]: dashboardAPIv2beta1.reducer,
      },
      middleware: (getDefaultMiddleware) =>
        getDefaultMiddleware({ serializableCheck: false, immutableCheck: false }).concat(
          dashboardAPIv2beta1.middleware
        ),
    });

  it('does not refetch an active getVariable subscription after deleting that variable', async () => {
    const store = createTestStore();
    const variableQueryArg = { name: 'region' };

    const getVariableSpy = jest.fn();
    const deleteVariableSpy = jest.fn();
    server.use(
      http.get('/apis/dashboard.grafana.app/v2beta1/namespaces/:namespace/variables/region', () => {
        getVariableSpy();
        return HttpResponse.json({ metadata: { name: 'region' } });
      }),
      http.delete('/apis/dashboard.grafana.app/v2beta1/namespaces/:namespace/variables/region', () => {
        deleteVariableSpy();
        return HttpResponse.json({});
      })
    );

    const subscription = store.dispatch(dashboardAPIv2beta1.endpoints.getVariable.initiate(variableQueryArg));
    await subscription;
    await store.dispatch(dashboardAPIv2beta1.endpoints.deleteVariable.initiate({ name: 'region' }));

    expect(getVariableSpy).toHaveBeenCalledTimes(1);
    expect(deleteVariableSpy).toHaveBeenCalledTimes(1);

    subscription.unsubscribe();
  });
});

describe('dashboardAPIv2beta1 dashboard preferences', () => {
  const [, { folderA, folderA_folderB }] = getFolderFixtures();
  const userTier = `user-${MOCK_DASHBOARD_PREFERENCES_USER_UID}`;

  const createTestStore = () =>
    configureStore({
      reducer: {
        [dashboardAPIv2beta1.reducerPath]: dashboardAPIv2beta1.reducer,
        appNotifications: appNotificationsReducer,
      },
      middleware: (getDefaultMiddleware) =>
        getDefaultMiddleware({ serializableCheck: false, immutableCheck: false }).concat(
          dashboardAPIv2beta1.middleware
        ),
    });

  const notificationTitles = (store: ReturnType<typeof createTestStore>) =>
    Object.values(store.getState().appNotifications.byId).map((n) => n.title);

  const requestLog: string[] = [];
  const logRequest = ({ request }: { request: Request }) => {
    requestLog.push(`${request.method} ${new URL(request.url).pathname.split('/dashboardpreferences')[1]}`);
  };

  beforeEach(() => {
    // The notifications reducer restores its state from localStorage.
    window.localStorage.clear();
    requestLog.length = 0;
    server.events.on('request:start', logRequest);
  });

  afterEach(() => {
    server.events.removeListener('request:start', logRequest);
  });

  it('creates a missing tier through PATCH, sent as a merge patch', async () => {
    const store = createTestStore();

    await store
      .dispatch(
        dashboardAPIv2beta1.endpoints.updateDashboardPreferences.initiate({
          name: 'namespace',
          patch: { spec: { dashboard: { preload: true } } },
        })
      )
      .unwrap();

    // The mock answers anything but application/merge-patch+json with a 415.
    expect(mockDashboardPreferences.namespace).toEqual({ dashboard: { preload: true } });
  });

  it('refetches the merged preferences and the written tier after a PATCH, but not other tiers', async () => {
    setMockDashboardPreferences('namespace', { dashboard: { cursorSync: 'Crosshair' } });
    setMockDashboardPreferences(`folder-${folderA.item.uid}`, { dashboard: { preload: false } });
    const store = createTestStore();
    const mergedArg = { folder: folderA.item.uid };
    const subscriptions = [
      store.dispatch(dashboardAPIv2beta1.endpoints.getMergedDashboardPreferences.initiate(mergedArg)),
      store.dispatch(dashboardAPIv2beta1.endpoints.getDashboardPreferences.initiate({ name: 'namespace' })),
      store.dispatch(
        dashboardAPIv2beta1.endpoints.getDashboardPreferences.initiate({ name: `folder-${folderA.item.uid}` })
      ),
    ];
    await Promise.all(subscriptions);
    requestLog.length = 0;

    await store
      .dispatch(
        dashboardAPIv2beta1.endpoints.updateDashboardPreferences.initiate({
          name: 'namespace',
          patch: { spec: { dashboard: { cursorSync: 'Tooltip' } } },
        })
      )
      .unwrap();

    await waitFor(() =>
      expect(
        dashboardAPIv2beta1.endpoints.getMergedDashboardPreferences.select(mergedArg)(store.getState()).data?.spec
      ).toEqual({ dashboard: { preload: false, cursorSync: 'Tooltip' } })
    );
    await waitFor(() => expect(requestLog).toContain('GET /namespace'));
    expect(requestLog.sort()).toEqual(['GET /merged', 'GET /namespace', 'PATCH /namespace']);

    subscriptions.forEach((subscription) => subscription.unsubscribe());
  });

  it('refetches a tier that was missing once a PATCH creates it', async () => {
    const store = createTestStore();
    const subscription = store.dispatch(
      dashboardAPIv2beta1.endpoints.getDashboardPreferences.initiate({ name: userTier })
    );
    await subscription;
    expect(
      dashboardAPIv2beta1.endpoints.getDashboardPreferences.select({ name: userTier })(store.getState()).error
    ).toMatchObject({ status: 404 });

    await store
      .dispatch(
        dashboardAPIv2beta1.endpoints.updateDashboardPreferences.initiate({
          name: userTier,
          patch: { spec: { dashboard: { autoRefresh: '1m' } } },
        })
      )
      .unwrap();

    await waitFor(() =>
      expect(
        dashboardAPIv2beta1.endpoints.getDashboardPreferences.select({ name: userTier })(store.getState()).data?.spec
      ).toEqual({ dashboard: { autoRefresh: '1m' } })
    );

    subscription.unsubscribe();
  });

  it('refetches a subscribed list after a create adds a tier', async () => {
    setMockDashboardPreferences('namespace', { dashboard: { preload: true } });
    const store = createTestStore();
    const listNames = () =>
      dashboardAPIv2beta1.endpoints.listDashboardPreferences
        .select({})(store.getState())
        .data?.items.map((item) => item.metadata.name);
    const subscription = store.dispatch(dashboardAPIv2beta1.endpoints.listDashboardPreferences.initiate({}));
    await subscription;
    expect(listNames()).toEqual(['namespace']);

    const folderTier = `folder-${folderA.item.uid}`;
    await store
      .dispatch(
        dashboardAPIv2beta1.endpoints.createDashboardPreferences.initiate({
          dashboardPreferences: {
            apiVersion: 'dashboard.grafana.app/v2beta1',
            kind: 'DashboardPreferences',
            metadata: { name: folderTier },
            spec: { dashboard: { preload: false } },
          },
        })
      )
      .unwrap();

    await waitFor(() => expect(listNames()).toEqual([folderTier, 'namespace']));

    subscription.unsubscribe();
  });

  it('shows a success notification after saving and an error notification with the reason when saving fails', async () => {
    const store = createTestStore();
    await store.dispatch(
      dashboardAPIv2beta1.endpoints.replaceDashboardPreferences.initiate({
        name: 'namespace',
        dashboardPreferences: {
          apiVersion: 'dashboard.grafana.app/v2beta1',
          kind: 'DashboardPreferences',
          metadata: { name: 'namespace' },
          spec: { dashboard: { preload: true } },
        },
      })
    );
    expect(notificationTitles(store)).toEqual(['Dashboard preferences saved']);

    server.use(
      http.patch(`${DASHBOARD_PREFERENCES_URL}/:name`, () =>
        HttpResponse.json(
          { kind: 'Status', apiVersion: 'v1', status: 'Failure', code: 422, message: 'autoRefresh is too short' },
          { status: 422 }
        )
      )
    );
    await store.dispatch(
      dashboardAPIv2beta1.endpoints.updateDashboardPreferences.initiate({
        name: 'namespace',
        patch: { spec: { dashboard: { autoRefresh: '1s' } } },
      })
    );

    const failure = Object.values(store.getState().appNotifications.byId).find(
      (n) => n.title === 'Failed to save dashboard preferences'
    );
    expect(failure?.text).toBe('autoRefresh is too short');
  });

  it('shows a cleared notification and refetches the merged preferences after a delete', async () => {
    setMockDashboardPreferences('namespace', { dashboard: { preload: true } });
    const store = createTestStore();
    const subscription = store.dispatch(dashboardAPIv2beta1.endpoints.getMergedDashboardPreferences.initiate({}));
    await subscription;

    await store.dispatch(dashboardAPIv2beta1.endpoints.deleteDashboardPreferences.initiate({ name: 'namespace' }));

    expect(notificationTitles(store)).toEqual(['Dashboard preferences cleared']);
    await waitFor(() =>
      expect(dashboardAPIv2beta1.endpoints.getMergedDashboardPreferences.select({})(store.getState()).data).toEqual(
        expect.objectContaining({ spec: {}, sources: {} })
      )
    );

    subscription.unsubscribe();
  });

  it('resolves merged preferences from the user, the folder, its parent and the org, and stops at a reset', async () => {
    setMockDashboardPreferences('namespace', {
      dashboard: {
        preload: true,
        cursorSync: 'Crosshair',
        autoRefresh: '5m',
        timeRange: { from: 'now-7d', to: 'now' },
      },
    });
    setMockDashboardPreferences(`folder-${folderA.item.uid}`, { dashboard: { cursorSync: 'Tooltip' } });
    setMockDashboardPreferences(`folder-${folderA_folderB.item.uid}`, {
      dashboard: { timeRange: { from: 'now-1h', to: 'now' } },
      reset: ['dashboard.autoRefresh'],
    });
    setMockDashboardPreferences(userTier, { dashboard: { preload: false } });
    const store = createTestStore();

    const merged = await store
      .dispatch(
        dashboardAPIv2beta1.endpoints.getMergedDashboardPreferences.initiate({ folder: folderA_folderB.item.uid })
      )
      .unwrap();

    expect(merged.spec).toEqual({
      dashboard: { preload: false, cursorSync: 'Tooltip', timeRange: { from: 'now-1h', to: 'now' } },
    });
    expect(merged.sources).toEqual({
      'dashboard.preload': { tier: 'user', name: userTier },
      'dashboard.autoRefresh': { tier: 'folder', name: `folder-${folderA_folderB.item.uid}`, reset: true },
      'dashboard.timeRange': { tier: 'folder', name: `folder-${folderA_folderB.item.uid}` },
      'dashboard.cursorSync': { tier: 'folder', name: `folder-${folderA.item.uid}` },
    });
  });
});
