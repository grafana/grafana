import { getBackendSrv } from '@grafana/runtime';

import { discoverLabels } from './discoverLabels';

jest.mock('@grafana/runtime', () => ({
  ...jest.requireActual('@grafana/runtime'),
  getBackendSrv: jest.fn(),
}));

const get = jest.fn();
const post = jest.fn();

const range = { startMs: 1_700_000_040_000, endMs: 1_700_003_640_000 };
const noAbort = { showErrorAlert: false, abortSignal: undefined };

beforeEach(() => {
  get.mockReset();
  post.mockReset();
  jest.mocked(getBackendSrv).mockReturnValue({ get, post } as unknown as ReturnType<typeof getBackendSrv>);
});

describe('discoverLabels', () => {
  it('asks Prometheus for its label names in whole seconds', async () => {
    get.mockResolvedValue({ status: 'success', data: ['service', 'job', 'job'] });

    await expect(discoverLabels({ signal: 'metrics', datasourceUid: 'prom-1', range })).resolves.toEqual({
      status: 'ok',
      labels: ['job', 'service'],
    });

    expect(get).toHaveBeenCalledWith(
      '/api/datasources/proxy/uid/prom-1/api/v1/labels',
      { start: 1_700_000_040, end: 1_700_003_640 },
      undefined,
      noAbort
    );
  });

  it('asks Loki for its label names in nanoseconds', async () => {
    get.mockResolvedValue({ status: 'success', data: ['service_name'] });

    await discoverLabels({ signal: 'logs', datasourceUid: 'loki-1', range });

    expect(get).toHaveBeenCalledWith(
      '/api/datasources/proxy/uid/loki-1/loki/api/v1/labels',
      { start: '1700000040000000000', end: '1700003640000000000' },
      undefined,
      noAbort
    );
  });

  it('asks Tempo for the resource and the span scope, and puts the scope in front of each name', async () => {
    get.mockImplementation(async (_url: string, params: { scope: string }) => ({
      scopes: [{ name: params.scope, tags: params.scope === 'resource' ? ['service.name'] : ['service_name'] }],
    }));

    await expect(discoverLabels({ signal: 'traces', datasourceUid: 'tempo-1', range })).resolves.toEqual({
      status: 'ok',
      labels: ['resource.service.name', 'span.service_name'],
    });

    expect(get).toHaveBeenCalledTimes(2);
    expect(get).toHaveBeenCalledWith(
      '/api/datasources/proxy/uid/tempo-1/api/v2/search/tags',
      { scope: 'resource', start: 1_700_000_040, end: 1_700_003_640 },
      undefined,
      noAbort
    );
  });

  it('asks Pyroscope for its label names in milliseconds', async () => {
    post.mockResolvedValue({ names: ['service_name', 5, 'app'] });

    await expect(discoverLabels({ signal: 'profiles', datasourceUid: 'pyro-1', range })).resolves.toEqual({
      status: 'ok',
      labels: ['app', 'service_name'],
    });

    expect(post).toHaveBeenCalledWith(
      '/api/datasources/proxy/uid/pyro-1/querier.v1.QuerierService/LabelNames',
      { matchers: [], start: range.startMs, end: range.endMs },
      noAbort
    );
  });

  it.each([
    { signal: 'metrics' as const, body: { status: 'error', error: 'bad' }, message: 'bad' },
    { signal: 'traces' as const, body: { unexpected: true }, message: 'Unexpected response' },
    { signal: 'profiles' as const, body: { unexpected: true }, message: 'Unexpected response' },
  ])('is an error for an answer the $signal data source should not give', async ({ signal, body, message }) => {
    get.mockResolvedValue(body);
    post.mockResolvedValue(body);

    await expect(discoverLabels({ signal, datasourceUid: 'x', range })).resolves.toEqual({ status: 'error', message });
  });

  it('returns a failed request with its status, and rethrows an abort', async () => {
    get.mockRejectedValue({ status: 502, statusText: 'Bad Gateway', data: { message: 'loki down' } });
    await expect(discoverLabels({ signal: 'logs', datasourceUid: 'loki-1', range })).resolves.toEqual({
      status: 'error',
      httpStatus: 502,
      message: 'loki down',
    });

    const controller = new AbortController();
    controller.abort();
    get.mockRejectedValue(new Error('aborted'));
    await expect(
      discoverLabels({ signal: 'logs', datasourceUid: 'loki-1', range, abortSignal: controller.signal })
    ).rejects.toThrow('aborted');
  });
});
