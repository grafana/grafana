import { getBackendSrv } from '@grafana/runtime';

import { fetchPyroscopeLabelValues } from '../telemetry/pyroscopeLabelValues';

import { discoverServices } from './discoverServices';

jest.mock('@grafana/runtime', () => ({
  ...jest.requireActual('@grafana/runtime'),
  getBackendSrv: jest.fn(),
}));
jest.mock('../telemetry/pyroscopeLabelValues', () => ({ fetchPyroscopeLabelValues: jest.fn() }));

const get = jest.fn();
const pyroscope = jest.mocked(fetchPyroscopeLabelValues);

const range = { startMs: 1_700_000_040_000, endMs: 1_700_003_640_000 };
const noAbort = { showErrorAlert: false, abortSignal: undefined };

describe('discoverServices', () => {
  beforeEach(() => {
    get.mockReset();
    pyroscope.mockReset();
    jest.mocked(getBackendSrv).mockReturnValue({ get } as unknown as ReturnType<typeof getBackendSrv>);
  });

  it('asks Prometheus for the values of the label in whole seconds', async () => {
    get.mockResolvedValue({ status: 'success', data: ['shop/payments', 'shop/banking'] });

    await expect(
      discoverServices({ signal: 'metrics', datasourceUid: 'prom-1', label: 'job', range })
    ).resolves.toEqual({ status: 'ok', values: ['shop/banking', 'shop/payments'] });

    expect(get).toHaveBeenCalledWith(
      '/api/datasources/proxy/uid/prom-1/api/v1/label/job/values',
      { start: 1_700_000_040, end: 1_700_003_640 },
      undefined,
      noAbort
    );
  });

  it('asks Loki for the values of the label in nanoseconds', async () => {
    get.mockResolvedValue({ status: 'success', data: ['banking'] });

    await discoverServices({ signal: 'logs', datasourceUid: 'loki-1', label: 'service_name', range });

    expect(get).toHaveBeenCalledWith(
      '/api/datasources/proxy/uid/loki-1/loki/api/v1/label/service_name/values',
      { start: '1700000040000000000', end: '1700003640000000000' },
      undefined,
      noAbort
    );
  });

  it('asks Tempo for the values of the scoped attribute, and reads the values out of the typed entries', async () => {
    get.mockResolvedValue({
      tagValues: [
        { type: 'string', value: 'payments' },
        { type: 'string', value: 'banking' },
      ],
    });

    await expect(
      discoverServices({ signal: 'traces', datasourceUid: 'tempo-1', label: 'resource.service.name', range })
    ).resolves.toEqual({ status: 'ok', values: ['banking', 'payments'] });

    expect(get).toHaveBeenCalledWith(
      '/api/datasources/proxy/uid/tempo-1/api/v2/search/tag/resource.service.name/values',
      { start: 1_700_000_040, end: 1_700_003_640 },
      undefined,
      noAbort
    );
  });

  it('asks Pyroscope through its datasource for the values of the label', async () => {
    pyroscope.mockResolvedValue(['banking']);

    await expect(
      discoverServices({ signal: 'profiles', datasourceUid: 'pyro-1', label: 'service_name', range })
    ).resolves.toEqual({ status: 'ok', values: ['banking'] });

    expect(pyroscope).toHaveBeenCalledWith('pyro-1', 'service_name', range.startMs, range.endMs);
  });

  it('says so when Pyroscope does not answer', async () => {
    pyroscope.mockResolvedValue(undefined);

    await expect(
      discoverServices({ signal: 'profiles', datasourceUid: 'pyro-1', label: 'service_name', range })
    ).resolves.toEqual({ status: 'error', message: 'Pyroscope did not answer' });
  });

  it('encodes a label that holds a character a path reads', async () => {
    get.mockResolvedValue({ status: 'success', data: [] });

    await discoverServices({ signal: 'metrics', datasourceUid: 'prom/1', label: 'a/b', range });

    expect(get.mock.calls[0][0]).toBe('/api/datasources/proxy/uid/prom%2F1/api/v1/label/a%2Fb/values');
  });

  it('lists each value once, trimmed, in alphabetical order, and leaves out blank values', async () => {
    get.mockResolvedValue({ status: 'success', data: ['b', ' a ', 'a', '', '  ', 'c'] });

    await expect(
      discoverServices({ signal: 'logs', datasourceUid: 'loki-1', label: 'service_name', range })
    ).resolves.toEqual({ status: 'ok', values: ['a', 'b', 'c'] });
  });

  it('is ok with no values when the data source holds none', async () => {
    get.mockResolvedValue({ status: 'success', data: [] });

    await expect(
      discoverServices({ signal: 'metrics', datasourceUid: 'prom-1', label: 'service_name', range })
    ).resolves.toEqual({ status: 'ok', values: [] });
  });

  it('is an error when the answer is not a success, with the message the data source gave', async () => {
    get.mockResolvedValue({ status: 'error', error: 'bad label' });

    await expect(
      discoverServices({ signal: 'metrics', datasourceUid: 'prom-1', label: 'service_name', range })
    ).resolves.toEqual({ status: 'error', message: 'bad label' });
  });

  it('is an error when Tempo answers with something else than values', async () => {
    get.mockResolvedValue({ unexpected: true });

    await expect(
      discoverServices({ signal: 'traces', datasourceUid: 'tempo-1', label: 'resource.service.name', range })
    ).resolves.toEqual({ status: 'error', message: 'Unexpected response' });
  });

  it('returns a failed request as an error with its status and message', async () => {
    get.mockRejectedValue({ status: 502, statusText: 'Bad Gateway', data: { message: 'loki down' } });

    await expect(
      discoverServices({ signal: 'logs', datasourceUid: 'loki-1', label: 'service_name', range })
    ).resolves.toEqual({ status: 'error', httpStatus: 502, message: 'loki down' });
  });

  it('returns an error that is not a fetch error with its message', async () => {
    get.mockRejectedValue(new Error('network'));

    await expect(
      discoverServices({ signal: 'metrics', datasourceUid: 'prom-1', label: 'service_name', range })
    ).resolves.toEqual({ status: 'error', message: 'network' });
  });

  it('rethrows when the request was aborted', async () => {
    const controller = new AbortController();
    controller.abort();
    get.mockRejectedValue(new Error('aborted'));

    await expect(
      discoverServices({
        signal: 'metrics',
        datasourceUid: 'prom-1',
        label: 'service_name',
        range,
        abortSignal: controller.signal,
      })
    ).rejects.toThrow('aborted');
  });
});
