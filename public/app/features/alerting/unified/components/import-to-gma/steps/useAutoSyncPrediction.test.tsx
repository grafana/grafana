import { HttpResponse, http } from 'msw';
import { act, getWrapper, renderHook, testWithFeatureToggles, waitFor } from 'test/test-utils';

import { generatedAPI as routingTreeApi } from '@grafana/api-clients/rtkq/notifications.alerting/v1beta1';
import { configureStore } from 'app/store/configureStore';
import { AccessControlAction } from 'app/types/accessControl';

import { configApi } from '../../../api/configApi';
import { setupMswServer } from '../../../mockApi';
import { grantUserPermissions } from '../../../mocks';
import {
  mimirAlertmanagerDataSourcePayload,
  setupDatasourcesEndpoint,
} from '../../../mocks/server/configure/datasources';
import { captureRequests } from '../../../mocks/server/events';
import { setupAutoSyncConfig } from '../../../mocks/server/handlers/k8s/config.k8s';
import { ALERTING_API_SERVER_BASE_URL } from '../../../mocks/server/utils';

import { useAutoSyncPrediction } from './useAutoSyncPrediction';

const server = setupMswServer();

const MIMIR = mimirAlertmanagerDataSourcePayload({ uid: 'mimir-uid', name: 'Mimir Alertmanager' });

function renderPrediction() {
  const store = configureStore();
  const view = renderHook(() => useAutoSyncPrediction(true, MIMIR.uid, MIMIR.name), {
    wrapper: getWrapper({ store, renderWithRouter: true }),
  });
  return { ...view, store };
}

function setupPolicyTrees(...names: string[]) {
  server.use(
    http.get(`${ALERTING_API_SERVER_BASE_URL}/namespaces/:namespace/routingtrees`, () =>
      HttpResponse.json({
        kind: 'RoutingTreeList',
        metadata: {},
        items: names.map((name) => ({ metadata: { name }, spec: { defaults: {}, routes: [] } })),
      })
    )
  );
}

testWithFeatureToggles({ enable: ['alerting.syncExternalAlertmanager'] });

beforeEach(() => {
  grantUserPermissions([AccessControlAction.ActionAlertingNotificationsConfigRead]);
  setupAutoSyncConfig(server);
  setupDatasourcesEndpoint(server, [MIMIR]);
});

afterEach(() => {
  server.events.removeAllListeners();
});

describe('useAutoSyncPrediction', () => {
  it('does not request the datasource list, which it never reads', async () => {
    const requests = await captureRequests();

    const { result } = renderPrediction();
    await waitFor(() => expect(result.current).toBeDefined());

    expect(requests.map(({ url }) => new URL(url).pathname)).not.toContain('/api/datasources');
  });

  it('predicts the name the first sync would use once everything has loaded', async () => {
    const { result } = renderPrediction();

    await waitFor(() => expect(result.current).toEqual({ identifier: 'mimir-alertmanager' }));
  });

  it('reports a conflict when a policy tree already has the name the sync would use', async () => {
    setupPolicyTrees('other-tree', 'mimir-alertmanager');
    const { result } = renderPrediction();

    await waitFor(() => expect(result.current).toEqual({ identifier: 'mimir-alertmanager', conflict: 'policy-tree' }));
  });

  it('keeps the UID as the name when a policy tree already uses it', async () => {
    setupPolicyTrees('other-tree', MIMIR.uid);
    const { result } = renderPrediction();

    await waitFor(() => expect(result.current).toEqual({ identifier: MIMIR.uid }));
  });

  it('picks up a policy tree that takes the name after loading', async () => {
    setupPolicyTrees('other-tree');
    const { result, store } = renderPrediction();
    await waitFor(() => expect(result.current).toEqual({ identifier: 'mimir-alertmanager' }));

    setupPolicyTrees('other-tree', 'mimir-alertmanager');
    act(() => {
      store.dispatch(routingTreeApi.util.invalidateTags(['RoutingTree']));
    });

    await waitFor(() => expect(result.current).toEqual({ identifier: 'mimir-alertmanager', conflict: 'policy-tree' }));
  });

  it('drops the conflict once the Config records the name the sync uses', async () => {
    setupPolicyTrees('mimir-alertmanager');
    const { result, store } = renderPrediction();
    await waitFor(() => expect(result.current?.conflict).toBe('policy-tree'));

    setupAutoSyncConfig(server, { statusUid: MIMIR.uid, statusIdentifier: 'mimir-alertmanager' });
    act(() => {
      store.dispatch(configApi.util.invalidateTags(['Config']));
    });

    await waitFor(() => expect(result.current).toEqual({ identifier: 'mimir-alertmanager' }));
  });

  it('returns the same prediction across rerenders while its inputs are unchanged', async () => {
    const { result, rerender } = renderPrediction();
    await waitFor(() => expect(result.current).toBeDefined());
    const before = result.current;

    rerender();

    expect(result.current).toBe(before);
  });
});
