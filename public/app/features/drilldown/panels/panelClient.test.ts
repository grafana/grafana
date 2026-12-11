import { getBackendSrv } from '@grafana/runtime';

import {
  fetchErrorLogSeries,
  fetchLatencySeries,
  fetchProfileSeries,
  fetchQuietLogSeries,
  fetchTraceSeries,
  type PanelRange,
} from './panelClient';

jest.mock('@grafana/runtime', () => ({
  ...jest.requireActual('@grafana/runtime'),
  getBackendSrv: jest.fn(),
}));

const getMock = jest.fn();
const postMock = jest.fn();

const range: PanelRange = { startMs: 1_700_000_040_500, endMs: 1_700_003_640_900 };
const OPTIONS = { showErrorAlert: false, abortSignal: undefined };

beforeEach(() => {
  getMock.mockReset();
  postMock.mockReset();
  jest
    .mocked(getBackendSrv)
    .mockReturnValue({ get: getMock, post: postMock } as unknown as ReturnType<typeof getBackendSrv>);
});

const matrix = (...rows: Array<Array<[number, string]>>) => ({
  status: 'success',
  data: { resultType: 'matrix', result: rows.map((values) => ({ metric: {}, values })) },
});

describe('fetchLatencySeries', () => {
  it('queries the Prometheus range API of the datasource in whole seconds', async () => {
    getMock.mockResolvedValue(matrix());

    await fetchLatencySeries('prom-1', 'max(x)', range);

    expect(getMock).toHaveBeenCalledWith(
      '/api/datasources/proxy/uid/prom-1/api/v1/query_range',
      { query: 'max(x)', start: 1_700_000_040, end: 1_700_003_640, step: 60 },
      undefined,
      OPTIONS
    );
  });

  it('turns a matrix into a series with times in milliseconds', async () => {
    getMock.mockResolvedValue(
      matrix([
        [1_700_000_040, '0.25'],
        [1_700_000_100, '0.5'],
      ])
    );

    await expect(fetchLatencySeries('prom-1', 'q', range)).resolves.toEqual({
      status: 'data',
      series: [{ name: 'p95', times: [1_700_000_040_000, 1_700_000_100_000], values: [0.25, 0.5] }],
    });
  });

  it('drops points that are not numbers, and is empty when none are left or there is no series', async () => {
    getMock.mockResolvedValueOnce(
      matrix([
        [1_700_000_040, 'NaN'],
        [1_700_000_100, '2'],
      ])
    );
    getMock.mockResolvedValueOnce(matrix([[1_700_000_040, 'NaN']]));
    getMock.mockResolvedValueOnce(matrix());

    await expect(fetchLatencySeries('prom-1', 'q', range)).resolves.toMatchObject({
      series: [{ times: [1_700_000_100_000], values: [2] }],
    });
    await expect(fetchLatencySeries('prom-1', 'q', range)).resolves.toEqual({ status: 'empty' });
    await expect(fetchLatencySeries('prom-1', 'q', range)).resolves.toEqual({ status: 'empty' });
  });

  it('reports an answer without status success as an error, with the message the datasource gave', async () => {
    getMock.mockResolvedValue({ status: 'error', error: 'bad query' });

    await expect(fetchLatencySeries('prom-1', 'q', range)).resolves.toEqual({ status: 'error', message: 'bad query' });
  });

  it('encodes the datasource uid in the path', async () => {
    getMock.mockResolvedValue(matrix());

    await fetchLatencySeries('prom/1', 'q', range);

    expect(getMock.mock.calls[0][0]).toBe('/api/datasources/proxy/uid/prom%2F1/api/v1/query_range');
  });
});

describe('fetchErrorLogSeries', () => {
  it('queries the Loki range API with nanosecond times', async () => {
    getMock.mockResolvedValue(matrix());

    await fetchErrorLogSeries('loki-1', 'sum(x)', range);

    expect(getMock).toHaveBeenCalledWith(
      '/api/datasources/proxy/uid/loki-1/loki/api/v1/query_range',
      { query: 'sum(x)', start: '1700000040000000000', end: '1700003640000000000', step: 60 },
      undefined,
      OPTIONS
    );
  });

  it('returns the counts as one series named errors', async () => {
    getMock.mockResolvedValue(
      matrix([
        [1_700_000_040, '3'],
        [1_700_000_100, '0'],
      ])
    );

    await expect(fetchErrorLogSeries('loki-1', 'q', range)).resolves.toEqual({
      status: 'data',
      series: [{ name: 'errors', times: [1_700_000_040_000, 1_700_000_100_000], values: [3, 0] }],
    });
  });
});

describe('fetchQuietLogSeries', () => {
  const streams = (...lines: string[]) => ({
    status: 'success',
    data: {
      resultType: 'streams',
      result: lines.map((line) => ({ stream: {}, values: [['1700000100000000000', line]] })),
    },
  });

  it('asks Loki for one line of the stream, with nanosecond times', async () => {
    getMock.mockResolvedValue(streams());

    await fetchQuietLogSeries('loki-1', '{service_name="banking"}', range);

    expect(getMock).toHaveBeenCalledWith(
      '/api/datasources/proxy/uid/loki-1/loki/api/v1/query_range',
      {
        query: '{service_name="banking"}',
        start: '1700000040000000000',
        end: '1700003640000000000',
        limit: 1,
        direction: 'backward',
      },
      undefined,
      OPTIONS
    );
  });

  it('answers with a count of zero at every minute of the range when the stream has a line', async () => {
    getMock.mockResolvedValue(streams('level=info'));

    const result = await fetchQuietLogSeries('loki-1', 'q', range);

    expect(result.status).toBe('data');
    const series = result.status === 'data' ? result.series : [];
    expect(series).toHaveLength(1);
    expect(series[0].name).toBe('errors');
    expect(series[0].times).toHaveLength(61);
    expect(series[0].times[0]).toBe(1_700_000_040_000);
    expect(series[0].times[1]).toBe(1_700_000_100_000);
    expect(series[0].times.at(-1)).toBe(1_700_003_640_000);
    expect(series[0].values).toEqual(new Array(61).fill(0));
  });

  it('is empty when the stream has no line', async () => {
    getMock.mockResolvedValue(streams());

    await expect(fetchQuietLogSeries('loki-1', 'q', range)).resolves.toEqual({ status: 'empty' });
  });

  it('reports an answer without status success as an error', async () => {
    getMock.mockResolvedValue({ status: 'error', error: 'parse error' });

    await expect(fetchQuietLogSeries('loki-1', 'q', range)).resolves.toEqual({
      status: 'error',
      message: 'parse error',
    });
  });
});

describe('fetchTraceSeries', () => {
  const sample = (timestampMs: string, value?: number) => ({ timestampMs, ...(value === undefined ? {} : { value }) });
  const status = (name: string, samples: unknown[]) => ({
    labels: [{ key: 'status', value: { stringValue: name } }],
    samples,
  });

  it('queries the Tempo metrics API in whole seconds with a step in seconds', async () => {
    getMock.mockResolvedValue({});

    await fetchTraceSeries('tempo-1', '{ a }', range);

    expect(getMock).toHaveBeenCalledWith(
      '/api/datasources/proxy/uid/tempo-1/api/metrics/query_range',
      { q: '{ a }', start: 1_700_000_040, end: 1_700_003_640, step: '60s' },
      undefined,
      OPTIONS
    );
  });

  it('returns one series per status, counting a missing value as zero and sorting by time', async () => {
    getMock.mockResolvedValue({
      series: [
        status('error', [sample('1700000100000', 2), sample('1700000040000')]),
        status('ok', [sample('1700000040000', 5)]),
      ],
    });

    await expect(fetchTraceSeries('tempo-1', 'q', range)).resolves.toEqual({
      status: 'data',
      series: [
        { name: 'error', times: [1_700_000_040_000, 1_700_000_100_000], values: [0, 2] },
        { name: 'ok', times: [1_700_000_040_000], values: [5] },
      ],
    });
  });

  it('adds spans with no status to the ok series, point by point', async () => {
    getMock.mockResolvedValue({
      series: [
        status('ok', [sample('1700000040000', 5), sample('1700000100000', 1)]),
        status('unset', [sample('1700000040000', 2)]),
      ],
    });

    await expect(fetchTraceSeries('tempo-1', 'q', range)).resolves.toEqual({
      status: 'data',
      series: [{ name: 'ok', times: [1_700_000_040_000, 1_700_000_100_000], values: [7, 1] }],
    });
  });

  it('names a series without a status label spans, and is empty when there are no series', async () => {
    getMock.mockResolvedValueOnce({ series: [{ labels: [], samples: [sample('1700000040000', 1)] }] });
    getMock.mockResolvedValueOnce({ series: [] });
    getMock.mockResolvedValueOnce(null);

    await expect(fetchTraceSeries('tempo-1', 'q', range)).resolves.toMatchObject({ series: [{ name: 'spans' }] });
    await expect(fetchTraceSeries('tempo-1', 'q', range)).resolves.toEqual({ status: 'empty' });
    await expect(fetchTraceSeries('tempo-1', 'q', range)).resolves.toEqual({ status: 'empty' });
  });
});

describe('fetchProfileSeries', () => {
  it('posts the CPU profile query to Pyroscope in milliseconds with a step in seconds', async () => {
    postMock.mockResolvedValue({});

    await fetchProfileSeries('pyro-1', '{service_name="banking"}', range);

    expect(postMock).toHaveBeenCalledWith(
      '/api/datasources/proxy/uid/pyro-1/querier.v1.QuerierService/SelectSeries',
      {
        profileTypeID: 'process_cpu:cpu:nanoseconds:cpu:nanoseconds',
        labelSelector: '{service_name="banking"}',
        start: 1_700_000_040_500,
        end: 1_700_003_640_900,
        step: 60,
        groupBy: [],
      },
      OPTIONS
    );
  });

  it('turns CPU nanoseconds per step into cores, counting a missing value as zero', async () => {
    postMock.mockResolvedValue({
      series: [
        {
          labels: [],
          points: [
            { timestamp: '1700000040000', value: 30e9 },
            { timestamp: '1700000100000', value: 120e9 },
            { timestamp: '1700000160000' },
          ],
        },
      ],
    });

    await expect(fetchProfileSeries('pyro-1', '{}', range)).resolves.toEqual({
      status: 'data',
      series: [{ name: 'cpu', times: [1_700_000_040_000, 1_700_000_100_000, 1_700_000_160_000], values: [0.5, 2, 0] }],
    });
  });

  it('is empty when Pyroscope holds no series', async () => {
    postMock.mockResolvedValue({ series: [] });

    await expect(fetchProfileSeries('pyro-1', '{}', range)).resolves.toEqual({ status: 'empty' });
  });
});

describe.each([
  { name: 'fetchLatencySeries', call: () => fetchLatencySeries('u', 'q', range), mock: getMock },
  { name: 'fetchErrorLogSeries', call: () => fetchErrorLogSeries('u', 'q', range), mock: getMock },
  { name: 'fetchTraceSeries', call: () => fetchTraceSeries('u', 'q', range), mock: getMock },
  { name: 'fetchProfileSeries', call: () => fetchProfileSeries('u', 'q', range), mock: postMock },
])('$name failures', ({ call, mock }) => {
  it('reports the server message and status of a FetchError', async () => {
    mock.mockRejectedValue({ status: 500, statusText: 'Internal Server Error', data: { message: 'datasource down' } });

    await expect(call()).resolves.toEqual({ status: 'error', httpStatus: 500, message: 'datasource down' });
  });

  it('reports the error field a Prometheus-style body carries, then the status text', async () => {
    mock.mockRejectedValueOnce({ status: 400, statusText: 'Bad Request', data: { error: 'parse error' } });
    mock.mockRejectedValueOnce({ status: 502, statusText: 'Bad Gateway', data: {} });

    await expect(call()).resolves.toEqual({ status: 'error', httpStatus: 400, message: 'parse error' });
    await expect(call()).resolves.toEqual({ status: 'error', httpStatus: 502, message: 'Bad Gateway' });
  });

  it('reports the message of a thrown Error', async () => {
    mock.mockRejectedValue(new Error('network down'));

    await expect(call()).resolves.toEqual({ status: 'error', message: 'network down' });
  });
});

it('forwards the abort signal and rethrows when the request was aborted', async () => {
  const controller = new AbortController();
  controller.abort();
  getMock.mockRejectedValue(new Error('aborted'));

  await expect(fetchLatencySeries('prom-1', 'q', range, controller.signal)).rejects.toThrow('aborted');
  expect(getMock.mock.calls[0][3]).toEqual({ showErrorAlert: false, abortSignal: controller.signal });
});
