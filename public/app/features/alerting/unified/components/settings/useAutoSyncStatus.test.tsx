import { act, getWrapper, renderHook, testWithFeatureToggles, waitFor } from 'test/test-utils';

import { configureStore } from 'app/store/configureStore';
import { AccessControlAction } from 'app/types/accessControl';

import { setupMswServer } from '../../mockApi';
import { grantUserPermissions } from '../../mocks';
import { captureRequests } from '../../mocks/server/events';
import {
  SYNC_SUCCEEDED_CONDITION,
  setupAutoSyncConfig,
  setupAutoSyncConfigAbsent,
} from '../../mocks/server/handlers/k8s/config.k8s';
import { AUTO_SYNC_CONFIG_POLL_INTERVAL_MS } from '../../utils/constants';

import { useAutoSyncStatus } from './useAutoSyncStatus';

const server = setupMswServer();

function renderStatus(options?: Parameters<typeof useAutoSyncStatus>[0], store = configureStore()) {
  return renderHook(() => useAutoSyncStatus(options), { wrapper: getWrapper({ store, renderWithRouter: true }) });
}

testWithFeatureToggles({ enable: ['alerting.syncExternalAlertmanager'] });

beforeEach(() => {
  grantUserPermissions([AccessControlAction.ActionAlertingNotificationsConfigRead]);
});

// Only the polling test fakes timers, and the request spy is registered per test.
afterEach(() => {
  jest.useRealTimers();
  server.events.removeAllListeners();
});

describe('useAutoSyncStatus', () => {
  it('reports the source, health and last synced datasource of a healthy sync', async () => {
    setupAutoSyncConfig(server, { specUid: 'mimir-uid', statusUid: 'mimir-uid', condition: SYNC_SUCCEEDED_CONDITION });

    const { result } = renderStatus();

    await waitFor(() => expect(result.current.isReady).toBe(true));
    expect(result.current.source).toEqual({ uid: 'mimir-uid', isIniManaged: false });
    expect(result.current.syncHealth).toEqual({ kind: 'healthy' });
    expect(result.current.lastSyncedUid).toBe('mimir-uid');
  });

  it('is loaded, but not ready, while the singleton has not been seeded', async () => {
    setupAutoSyncConfigAbsent(server);

    const { result } = renderStatus();

    await waitFor(() => expect(result.current.isLoading).toBe(false));
    expect(result.current.isReady).toBe(false);
    expect(result.current.notReadyMessage).toBeDefined();
  });

  it('makes no request for the datasource list', async () => {
    setupAutoSyncConfig(server, { specUid: 'mimir-uid' });
    const requests = await captureRequests();

    const { result } = renderStatus();
    await waitFor(() => expect(result.current.isReady).toBe(true));

    expect(requests.map(({ url }) => new URL(url).pathname)).not.toContain('/api/datasources');
  });

  it('becomes ready without a remount once the sync worker seeds the singleton', async () => {
    jest.useFakeTimers();
    setupAutoSyncConfigAbsent(server);

    const { result } = renderStatus();
    await waitFor(() => expect(result.current.isLoading).toBe(false));
    expect(result.current.isReady).toBe(false);

    setupAutoSyncConfig(server, { specUid: 'mimir-uid' });
    await act(async () => {
      jest.advanceTimersByTime(AUTO_SYNC_CONFIG_POLL_INTERVAL_MS);
    });

    await waitFor(() => expect(result.current.isReady).toBe(true));
  });

  it('makes no request while skipped', async () => {
    setupAutoSyncConfig(server, { specUid: 'mimir-uid' });
    const requests = await captureRequests();

    const { result } = renderStatus({ skip: true });

    // Absence of a request cannot be waited for, so give a stray one time to arrive.
    await new Promise((resolve) => setTimeout(resolve, 100));
    expect(requests).toEqual([]);
    expect(result.current.isReady).toBe(false);
  });

  it('reads the Config again on a later mount instead of trusting the cache', async () => {
    const store = configureStore();
    setupAutoSyncConfig(server, { specUid: 'first-uid' });
    const { result: firstResult, unmount } = renderStatus(undefined, store);
    await waitFor(() => expect(firstResult.current.source.uid).toBe('first-uid'));
    unmount();

    setupAutoSyncConfig(server, { specUid: 'second-uid' });
    const { result: secondResult } = renderStatus(undefined, store);

    await waitFor(() => expect(secondResult.current.source.uid).toBe('second-uid'));
  });

  it('catches up as soon as the tab regains focus', async () => {
    setupAutoSyncConfig(server, { specUid: 'first-uid' });
    const { result } = renderStatus();
    await waitFor(() => expect(result.current.source.uid).toBe('first-uid'));

    setupAutoSyncConfig(server, { specUid: 'second-uid' });
    act(() => {
      window.dispatchEvent(new Event('focus'));
    });

    await waitFor(() => expect(result.current.source.uid).toBe('second-uid'));
  });

  it('keeps the same functions across rerenders while the Config is unchanged', async () => {
    setupAutoSyncConfig(server, { specUid: 'mimir-uid' });
    const { result, rerender } = renderStatus();
    await waitFor(() => expect(result.current.isReady).toBe(true));
    const before = result.current;

    rerender();

    expect(result.current.getSyncIdentifier).toBe(before.getSyncIdentifier);
    expect(result.current.predictSyncIdentifier).toBe(before.predictSyncIdentifier);
    expect(result.current.notifyNotReady).toBe(before.notifyNotReady);
  });
});
