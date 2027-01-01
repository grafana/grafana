import { act, renderHook } from '@testing-library/react';
import { getWrapper } from 'test/test-utils';

import { configureStore } from 'app/store/configureStore';

import { ALERTMANAGER_PROVIDED_ENTITY_TAGS, alertmanagerApi } from '../../api/alertmanagerApi';
import { isNotFoundError } from '../../api/util';
import { setupMswServer } from '../../mockApi';
import {
  setupAutoSyncConfigAbsent,
  setupAutoSyncConfigWriteError,
  setupStatefulAutoSyncConfig,
} from '../../mocks/server/handlers/k8s/config.k8s';

import { useUpdateAutoSyncSource } from './useUpdateAutoSyncSource';

const server = setupMswServer();

// Spying on `invalidateTags` itself is not viable: RTKQ's middleware calls `.match()` on the action creator.
function renderUpdateHook() {
  const store = configureStore();
  const dispatchSpy = jest.spyOn(store, 'dispatch');
  const view = renderHook(() => useUpdateAutoSyncSource(), { wrapper: getWrapper({ store, renderWithRouter: true }) });
  const invalidatedTagSets = () =>
    dispatchSpy.mock.calls
      .map(([action]) => action)
      .filter((action) => alertmanagerApi.util.invalidateTags.match(action))
      .map((action) => action.payload);
  return { ...view, invalidatedTagSets };
}

describe('useUpdateAutoSyncSource', () => {
  it('sets the datasource UID with a spec-scoped patch', async () => {
    const { patchSpy } = setupStatefulAutoSyncConfig(server);
    const { result } = renderUpdateHook();

    await act(async () => result.current.setSource({ uid: 'mimir-uid' }));

    expect(patchSpy).toHaveBeenCalledWith([
      { op: 'add', path: '/spec/externalAlertmanagerSync', value: { datasourceUid: 'mimir-uid' } },
    ]);
  });

  it('clears the source with an empty value', async () => {
    const { patchSpy } = setupStatefulAutoSyncConfig(server, { specUid: 'mimir-uid' });
    const { result } = renderUpdateHook();

    await act(async () => result.current.clearSource());

    expect(patchSpy).toHaveBeenCalledWith([{ op: 'add', path: '/spec/externalAlertmanagerSync', value: {} }]);
  });

  it('invalidates the Alertmanager entity caches once the write is accepted', async () => {
    setupStatefulAutoSyncConfig(server);
    const { result, invalidatedTagSets } = renderUpdateHook();

    await act(async () => result.current.setSource({ uid: 'mimir-uid' }));

    expect(invalidatedTagSets()).toEqual([[...ALERTMANAGER_PROVIDED_ENTITY_TAGS]]);
  });

  it('rejects with the original error and invalidates nothing when the write fails', async () => {
    setupAutoSyncConfigAbsent(server);
    const { result, invalidatedTagSets } = renderUpdateHook();

    let failure: unknown;
    await act(async () => {
      failure = await result.current.setSource({ uid: 'mimir-uid' }).catch((error: unknown) => error);
    });

    expect(isNotFoundError(failure)).toBe(true);
    expect(invalidatedTagSets()).toEqual([]);
  });

  it('rejects when the write is refused', async () => {
    setupAutoSyncConfigWriteError(server, { code: 403, message: 'forbidden' });
    const { result, invalidatedTagSets } = renderUpdateHook();

    let failure: unknown;
    await act(async () => {
      failure = await result.current.setSource({ uid: 'mimir-uid' }).catch((error: unknown) => error);
    });

    expect(failure).toMatchObject({ status: 403 });
    expect(invalidatedTagSets()).toEqual([]);
  });

  it('reports loading while a write is in flight', async () => {
    setupStatefulAutoSyncConfig(server);
    const { result } = renderUpdateHook();
    expect(result.current.isLoading).toBe(false);

    let write!: Promise<void>;
    act(() => {
      write = result.current.setSource({ uid: 'mimir-uid' });
    });
    expect(result.current.isLoading).toBe(true);

    await act(async () => write);
    expect(result.current.isLoading).toBe(false);
  });

  it('returns the same functions across rerenders and while a write is in flight', async () => {
    setupStatefulAutoSyncConfig(server);
    const { result, rerender } = renderUpdateHook();
    const { setSource, clearSource } = result.current;

    rerender();
    let write!: Promise<void>;
    act(() => {
      write = result.current.setSource({ uid: 'mimir-uid' });
    });

    expect(result.current.isLoading).toBe(true);
    expect(result.current.setSource).toBe(setSource);
    expect(result.current.clearSource).toBe(clearSource);
    await act(async () => write);
  });
});
