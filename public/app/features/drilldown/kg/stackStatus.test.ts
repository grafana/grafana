import { getBackendSrv } from '@grafana/runtime';

import { fetchStackReadiness } from './stackStatus';

jest.mock('@grafana/runtime', () => ({
  ...jest.requireActual('@grafana/runtime'),
  getBackendSrv: jest.fn(),
}));

const getMock = jest.fn();

describe('fetchStackReadiness', () => {
  beforeEach(() => {
    getMock.mockReset();
    jest.mocked(getBackendSrv).mockReturnValue({ get: getMock } as unknown as ReturnType<typeof getBackendSrv>);
  });

  it('reads the status through the datasource resource path without an error alert', async () => {
    getMock.mockResolvedValue({ status: 'complete', enabled: true });

    await fetchStackReadiness('kg-1');

    expect(getMock).toHaveBeenCalledWith(
      '/api/datasources/uid/kg-1/resources/api-server/v1/stack/status',
      undefined,
      undefined,
      { showErrorAlert: false, abortSignal: undefined }
    );
  });

  it('encodes the datasource uid in the path', async () => {
    getMock.mockResolvedValue({ status: 'complete', enabled: true });

    await fetchStackReadiness('kg/1');

    expect(getMock.mock.calls[0][0]).toBe('/api/datasources/uid/kg%2F1/resources/api-server/v1/stack/status');
  });

  it('is ready when the graph is complete and enabled', async () => {
    getMock.mockResolvedValue({ status: 'complete', enabled: true, version: 2, graphInstanceCreated: true });

    await expect(fetchStackReadiness('kg-1')).resolves.toEqual({ state: 'ready' });
  });

  it.each([
    { desc: 'enabled but still building', body: { status: 'pending', enabled: true } },
    { desc: 'processing', body: { status: 'processing_pending', enabled: true } },
    { desc: 'awaiting readiness', body: { status: 'awaiting_readiness', enabled: true } },
    { desc: 'not initialized', body: { status: 'not_initialized', enabled: false } },
    { desc: 'complete but disabled', body: { status: 'complete', enabled: false } },
    { desc: 'complete with enabled missing', body: { status: 'complete' } },
    {
      desc: 'complete but held for manual approval',
      body: { status: 'complete', enabled: true, blockedOnManualIntervention: true },
    },
    { desc: 'an empty body', body: {} },
    { desc: 'a null body', body: null },
  ])('is unavailable when the graph is $desc', async ({ body }) => {
    getMock.mockResolvedValue(body);

    await expect(fetchStackReadiness('kg-1')).resolves.toEqual({ state: 'unavailable' });
  });

  it.each([401, 403])('is unavailable when the user is refused with HTTP %s', async (status) => {
    getMock.mockRejectedValue({ status, statusText: 'Forbidden', data: {} });

    await expect(fetchStackReadiness('kg-1')).resolves.toEqual({ state: 'unavailable' });
  });

  it('reports the server message when the request fails with a FetchError', async () => {
    getMock.mockRejectedValue({ status: 500, statusText: 'Internal Server Error', data: { message: 'graph db down' } });

    await expect(fetchStackReadiness('kg-1')).resolves.toEqual({ state: 'error', message: 'graph db down' });
  });

  it('falls back to the status text when a FetchError carries no message', async () => {
    getMock.mockRejectedValue({ status: 502, statusText: 'Bad Gateway', data: {} });

    await expect(fetchStackReadiness('kg-1')).resolves.toEqual({ state: 'error', message: 'Bad Gateway' });
  });

  it('reports the message of a thrown Error', async () => {
    getMock.mockRejectedValue(new Error('network down'));

    await expect(fetchStackReadiness('kg-1')).resolves.toEqual({ state: 'error', message: 'network down' });
  });

  it('rethrows when the request was aborted', async () => {
    const controller = new AbortController();
    const abortError = new DOMException('aborted', 'AbortError');
    getMock.mockImplementation(() => {
      controller.abort();
      return Promise.reject(abortError);
    });

    await expect(fetchStackReadiness('kg-1', controller.signal)).rejects.toBe(abortError);
  });
});
