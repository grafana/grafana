import { http, HttpResponse } from 'msw';

import { folderAPIVersionResolver } from '@grafana/api-clients/rtkq/folder/v1beta1';
import { AppEvents } from '@grafana/data';
import { setBackendSrv } from '@grafana/runtime';
import server, { setupMockServer } from '@grafana/test-utils/server';
import { appEvents } from 'app/core/app_events';
import { backendSrv } from 'app/core/services/backend_srv';
import { configureStore } from 'app/store/configureStore';

import { deleteFolderViaK8s, deleteFolderViaK8sAndWait, notifyBulkDeleteOutcomes } from './folderCascadeDelete';

setBackendSrv(backendSrv);
setupMockServer();

const FOLDER_URL = '/apis/folder.grafana.app/v1beta1/namespaces/:namespace/folders/:uid';

const terminatingFolder = (cascadeDelete: object) =>
  HttpResponse.json({
    apiVersion: 'folder.grafana.app/v1beta1',
    kind: 'Folder',
    metadata: { name: 'f1', deletionTimestamp: '2026-01-01T00:00:00Z' },
    spec: { title: 'F1' },
    status: { cascadeDelete },
  });

const notFound = () => HttpResponse.json({ kind: 'Status', code: 404, message: 'not found' }, { status: 404 });

const deletedToast = { type: AppEvents.alertSuccess.name, payload: ['Folder deleted'] };

describe('folder cascade delete', () => {
  let publishSpy: jest.SpyInstance;

  beforeEach(() => {
    publishSpy = jest.spyOn(appEvents, 'publish');
    folderAPIVersionResolver.set('v1beta1');
    jest.useFakeTimers({ doNotFake: ['nextTick', 'setImmediate', 'queueMicrotask'] });
  });

  afterEach(() => {
    publishSpy.mockRestore();
    jest.useRealTimers();
  });

  describe('deleteFolderViaK8s', () => {
    const run = async () => {
      const { dispatch } = configureStore();
      const promise = deleteFolderViaK8s(dispatch, 'f1');
      // Covers the single wait before the follow-up read
      await jest.advanceTimersByTimeAsync(1000);
      return promise;
    };

    it('deletes with gracePeriodSeconds=0 and treats 200 as the classic delete without reading the folder', async () => {
      const getSpy = jest.fn();
      let grace: string | null = null;
      server.use(
        http.delete(FOLDER_URL, ({ request }) => {
          grace = new URL(request.url).searchParams.get('gracePeriodSeconds');
          return HttpResponse.json({ kind: 'Status', status: 'Success' });
        }),
        http.get(FOLDER_URL, () => {
          getSpy();
          return notFound();
        })
      );

      expect(await run()).toEqual({ data: { kind: 'deleted' } });
      expect(publishSpy).toHaveBeenCalledWith(deletedToast);
      expect(grace).toBe('0');
      expect(getSpy).not.toHaveBeenCalled();
    });

    it('treats 202 followed by a 404 as the classic delete', async () => {
      server.use(
        http.delete(FOLDER_URL, () => HttpResponse.json({ kind: 'Status' }, { status: 202 })),
        http.get(FOLDER_URL, notFound)
      );

      expect(await run()).toEqual({ data: { kind: 'deleted' } });
      expect(publishSpy).toHaveBeenCalledWith(deletedToast);
    });

    it('reports progress when 202 is followed by a terminating folder', async () => {
      const cascade = { state: 'InProgress', total: 50, remaining: 30 };
      server.use(
        http.delete(FOLDER_URL, () => HttpResponse.json({ kind: 'Status' }, { status: 202 })),
        http.get(FOLDER_URL, () => terminatingFolder(cascade))
      );

      expect(await run()).toEqual({ data: { kind: 'inProgress', cascade } });
      expect(publishSpy).not.toHaveBeenCalled();
    });

    it('reports the errors when the cascade state is Failed', async () => {
      server.use(
        http.delete(FOLDER_URL, () => HttpResponse.json({ kind: 'Status' }, { status: 202 })),
        http.get(FOLDER_URL, () => terminatingFolder({ state: 'Failed', total: 2, remaining: 1, errors: ['boom'] }))
      );

      expect(await run()).toEqual({ data: { kind: 'failed', errors: ['boom'] } });
      expect(publishSpy).not.toHaveBeenCalled();
    });

    it('still reports in progress when the follow-up read fails', async () => {
      server.use(
        http.delete(FOLDER_URL, () => HttpResponse.json({ kind: 'Status' }, { status: 202 })),
        http.get(FOLDER_URL, () => HttpResponse.json({ message: 'down' }, { status: 500 }))
      );

      expect(await run()).toEqual({ data: { kind: 'inProgress', cascade: undefined } });
    });

    it('returns an error for a 404 on delete', async () => {
      server.use(http.delete(FOLDER_URL, notFound));

      const result = await run();

      expect(result).toEqual({ error: expect.objectContaining({ status: 404 }) });
      expect(publishSpy).not.toHaveBeenCalled();
    });

    it('returns an error for a success status other than 200 and 202', async () => {
      server.use(http.delete(FOLDER_URL, () => new HttpResponse(null, { status: 204 })));

      const result = await run();

      expect(result).toEqual({ error: expect.any(Error) });
    });
  });

  describe('deleteFolderViaK8sAndWait', () => {
    const queueGets = (...responses: Array<() => Response>) => {
      const getSpy = jest.fn();
      server.use(
        http.get(FOLDER_URL, () => {
          getSpy();
          return (responses[Math.min(getSpy.mock.calls.length - 1, responses.length - 1)] ?? notFound)();
        })
      );
      return getSpy;
    };

    const accepted = () => http.delete(FOLDER_URL, () => HttpResponse.json({ kind: 'Status' }, { status: 202 }));
    const inProgress = () => terminatingFolder({ state: 'InProgress', total: 2, remaining: 1 });

    it('polls every second until the folder is gone', async () => {
      server.use(accepted());
      const getSpy = queueGets(inProgress, inProgress, notFound);
      const promise = deleteFolderViaK8sAndWait(configureStore().dispatch, 'f1');

      await jest.advanceTimersByTimeAsync(1000);
      expect(getSpy).toHaveBeenCalledTimes(1);
      await jest.advanceTimersByTimeAsync(2000);

      expect(await promise).toEqual({ outcome: { kind: 'deleted' } });
      expect(getSpy).toHaveBeenCalledTimes(3);
      expect(publishSpy).toHaveBeenCalledWith(deletedToast);
    });

    it('stops polling when the cascade state is Failed', async () => {
      server.use(accepted());
      const getSpy = queueGets(() => terminatingFolder({ state: 'Failed', errors: ['boom'] }));
      const promise = deleteFolderViaK8sAndWait(configureStore().dispatch, 'f1');

      await jest.advanceTimersByTimeAsync(5000);

      expect(await promise).toEqual({ outcome: { kind: 'failed', errors: ['boom'] } });
      expect(getSpy).toHaveBeenCalledTimes(1);
      expect(publishSpy).not.toHaveBeenCalled();
    });

    it('keeps polling through read errors and reports in progress at the deadline', async () => {
      server.use(accepted());
      const getSpy = queueGets(() => HttpResponse.json({ message: 'down' }, { status: 500 }));
      const promise = deleteFolderViaK8sAndWait(configureStore().dispatch, 'f1');

      await jest.advanceTimersByTimeAsync(61_000);

      expect(await promise).toEqual({ outcome: { kind: 'inProgress', cascade: undefined } });
      expect(getSpy.mock.calls.length).toBeGreaterThanOrEqual(59);
      expect(getSpy.mock.calls.length).toBeLessThanOrEqual(61);
      expect(publishSpy).not.toHaveBeenCalled();
    });

    it('reports the last cascade status at the deadline', async () => {
      server.use(accepted());
      queueGets(inProgress);
      const promise = deleteFolderViaK8sAndWait(configureStore().dispatch, 'f1');

      await jest.advanceTimersByTimeAsync(61_000);

      expect(await promise).toEqual({
        outcome: { kind: 'inProgress', cascade: expect.objectContaining({ state: 'InProgress', remaining: 1 }) },
      });
    });

    it('stops waiting at the shared bulk deadline', async () => {
      server.use(accepted());
      const getSpy = queueGets(inProgress);
      const promise = deleteFolderViaK8sAndWait(configureStore().dispatch, 'f1', Date.now() + 3000);

      await jest.advanceTimersByTimeAsync(10_000);

      expect(await promise).toEqual({ outcome: expect.objectContaining({ kind: 'inProgress' }) });
      expect(getSpy.mock.calls.length).toBeLessThanOrEqual(3);
    });

    it('still sends the delete but does not poll once the bulk deadline has passed', async () => {
      server.use(accepted());
      const getSpy = queueGets(notFound);

      expect(await deleteFolderViaK8sAndWait(configureStore().dispatch, 'f1', Date.now() - 1)).toEqual({
        outcome: { kind: 'inProgress', cascade: undefined },
      });
      expect(getSpy).not.toHaveBeenCalled();
    });

    it('does not poll when the backend deletes synchronously', async () => {
      server.use(http.delete(FOLDER_URL, () => HttpResponse.json({ kind: 'Status' })));
      const getSpy = queueGets(notFound);

      expect(await deleteFolderViaK8sAndWait(configureStore().dispatch, 'f1')).toEqual({
        outcome: { kind: 'deleted' },
      });
      expect(getSpy).not.toHaveBeenCalled();
      expect(publishSpy).toHaveBeenCalledWith(deletedToast);
    });

    it('returns the delete error without polling', async () => {
      server.use(http.delete(FOLDER_URL, notFound));
      const getSpy = queueGets(notFound);

      expect(await deleteFolderViaK8sAndWait(configureStore().dispatch, 'f1')).toEqual({
        error: expect.objectContaining({ status: 404 }),
      });
      expect(getSpy).not.toHaveBeenCalled();
    });
  });

  describe('notifyBulkDeleteOutcomes', () => {
    it('publishes nothing when every folder was deleted', () => {
      notifyBulkDeleteOutcomes([], 0);

      expect(publishSpy).not.toHaveBeenCalled();
    });

    it('publishes the cascade errors and the in-progress count', () => {
      notifyBulkDeleteOutcomes([['boom'], ['bang']], 2);

      expect(publishSpy).toHaveBeenCalledWith({
        type: AppEvents.alertError.name,
        payload: ['Some folders hit errors while being deleted', 'boom\nbang'],
      });
      expect(publishSpy).toHaveBeenCalledWith({
        type: AppEvents.alertInfo.name,
        payload: ['Folder deletion in progress', 'Folders still being deleted in the background: 2.'],
      });
    });
  });
});
