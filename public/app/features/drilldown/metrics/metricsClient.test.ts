import { getBackendSrv } from '@grafana/runtime';

import { fetchPrometheusSetting } from './metricsClient';

jest.mock('@grafana/runtime', () => ({
  ...jest.requireActual('@grafana/runtime'),
  getBackendSrv: jest.fn(),
}));

const getMock = jest.fn();

describe('fetchPrometheusSetting', () => {
  beforeEach(() => {
    getMock.mockReset();
    jest.mocked(getBackendSrv).mockReturnValue({ get: getMock } as unknown as ReturnType<typeof getBackendSrv>);
  });

  it('reads the setting through the datasource resource path without an error alert', async () => {
    getMock.mockResolvedValue({ promDatasourceName: 'prometheus' });

    await fetchPrometheusSetting('kg-1');

    expect(getMock).toHaveBeenCalledWith(
      '/api/datasources/uid/kg-1/resources/api-server/v1/config/datasource/prometheus',
      undefined,
      undefined,
      { showErrorAlert: false, abortSignal: undefined }
    );
  });

  it('encodes the datasource uid in the path', async () => {
    getMock.mockResolvedValue({});

    await fetchPrometheusSetting('kg/1');

    expect(getMock.mock.calls[0][0]).toBe(
      '/api/datasources/uid/kg%2F1/resources/api-server/v1/config/datasource/prometheus'
    );
  });

  it('returns the datasource name', async () => {
    getMock.mockResolvedValue({ promDatasourceName: 'grafanacloud-demo-prom' });

    await expect(fetchPrometheusSetting('kg-1')).resolves.toEqual({ status: 'ok', name: 'grafanacloud-demo-prom' });
  });

  it.each([
    { desc: 'an empty body', body: {} },
    { desc: 'a null body', body: null },
    { desc: 'an empty name', body: { promDatasourceName: '' } },
    { desc: 'a name that is not a string', body: { promDatasourceName: 5 } },
  ])('returns no name for $desc', async ({ body }) => {
    getMock.mockResolvedValue(body);

    await expect(fetchPrometheusSetting('kg-1')).resolves.toEqual({ status: 'ok', name: undefined });
  });

  it('reports the server message and status when the request fails with a FetchError', async () => {
    getMock.mockRejectedValue({ status: 403, statusText: 'Forbidden', data: { message: 'no access' } });

    await expect(fetchPrometheusSetting('kg-1')).resolves.toEqual({
      status: 'error',
      httpStatus: 403,
      message: 'no access',
    });
  });

  it('falls back to the status text, then to a thrown Error message', async () => {
    getMock.mockRejectedValueOnce({ status: 502, statusText: 'Bad Gateway', data: {} });
    getMock.mockRejectedValueOnce(new Error('network down'));

    await expect(fetchPrometheusSetting('kg-1')).resolves.toEqual({
      status: 'error',
      httpStatus: 502,
      message: 'Bad Gateway',
    });
    await expect(fetchPrometheusSetting('kg-1')).resolves.toEqual({ status: 'error', message: 'network down' });
  });

  it('forwards the abort signal and rethrows when the request was aborted', async () => {
    const controller = new AbortController();
    controller.abort();
    getMock.mockRejectedValue(new Error('aborted'));

    await expect(fetchPrometheusSetting('kg-1', controller.signal)).rejects.toThrow('aborted');
    expect(getMock.mock.calls[0][3]).toEqual({ showErrorAlert: false, abortSignal: controller.signal });
  });
});
