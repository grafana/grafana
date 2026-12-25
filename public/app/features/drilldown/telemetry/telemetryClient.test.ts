import { getBackendSrv } from '@grafana/runtime';

import { fetchTelemetryConfigs } from './telemetryClient';

jest.mock('@grafana/runtime', () => ({
  ...jest.requireActual('@grafana/runtime'),
  getBackendSrv: jest.fn(),
}));

const getMock = jest.fn();

const BASE = '/api/datasources/uid/kg-1/resources/api-server/v2/config';

function respondWith(bodies: Partial<Record<string, unknown>>) {
  getMock.mockImplementation((url: string) => {
    const signal = url.slice(url.lastIndexOf('/') + 1);
    return Promise.resolve(bodies[signal]);
  });
}

describe('fetchTelemetryConfigs', () => {
  beforeEach(() => {
    getMock.mockReset();
    jest.mocked(getBackendSrv).mockReturnValue({ get: getMock } as unknown as ReturnType<typeof getBackendSrv>);
  });

  it('requests each signal through the datasource resource path without an error alert', async () => {
    respondWith({});

    await fetchTelemetryConfigs('kg-1');

    expect(getMock.mock.calls.map((call) => call[0]).sort()).toEqual([
      `${BASE}/log`,
      `${BASE}/metric`,
      `${BASE}/profile`,
      `${BASE}/trace`,
    ]);
    expect(getMock).toHaveBeenCalledWith(`${BASE}/log`, undefined, undefined, {
      showErrorAlert: false,
      abortSignal: undefined,
    });
  });

  it('encodes the datasource uid in the path', async () => {
    respondWith({});

    await fetchTelemetryConfigs('kg/1');

    expect(getMock.mock.calls[0][0]).toMatch(/^\/api\/datasources\/uid\/kg%2F1\/resources\//);
  });

  it('folds the per-signal mapping field into labelMapping and keeps field mappings for logs only', async () => {
    respondWith({
      log: {
        logDrilldownConfigs: [
          {
            name: 'loki',
            match: [{ property: 'asserts_env', op: '=', values: ['prod'] }],
            defaultConfig: false,
            dataSourceUid: 'loki-1',
            priority: 2,
            errorLabel: 'level',
            entityPropertyToLogLabelMapping: { service_name: 'app' },
            entityPropertyToLogFieldMapping: { trace_id: 'traceId' },
          },
        ],
      },
      trace: {
        traceDrilldownConfigs: [
          {
            name: 'tempo',
            match: [],
            defaultConfig: true,
            dataSourceUid: 'tempo-1',
            priority: 1,
            entityPropertyToTraceLabelMapping: { name: 'resource.service.name' },
            entityPropertyToLogFieldMapping: { ignored: 'x' },
          },
        ],
      },
      profile: {
        profileDrilldownConfigs: [
          {
            name: 'pyro',
            match: [],
            defaultConfig: false,
            dataSourceUid: 'pyro-1',
            priority: 3,
            entityPropertyToProfileLabelMapping: { namespace: 'namespace' },
          },
        ],
      },
      metric: {
        metricDrilldownConfigs: [
          {
            name: 'prom',
            match: [{ property: 'type', op: 'IS NOT NULL' }],
            defaultConfig: false,
            dataSourceUid: 'prom-1',
            priority: 4,
            entityPropertyToMetricLabelMapping: { name: 'service' },
          },
        ],
      },
    });

    const result = await fetchTelemetryConfigs('kg-1');

    expect(result).toEqual({
      log: {
        status: 'ok',
        configs: [
          {
            name: 'loki',
            match: [{ property: 'asserts_env', op: '=', values: ['prod'] }],
            defaultConfig: false,
            dataSourceUid: 'loki-1',
            priority: 2,
            labelMapping: { service_name: 'app' },
            fieldMapping: { trace_id: 'traceId' },
          },
        ],
      },
      trace: {
        status: 'ok',
        configs: [
          {
            name: 'tempo',
            match: [],
            defaultConfig: true,
            dataSourceUid: 'tempo-1',
            priority: 1,
            labelMapping: { name: 'resource.service.name' },
            fieldMapping: {},
          },
        ],
      },
      profile: {
        status: 'ok',
        configs: [
          {
            name: 'pyro',
            match: [],
            defaultConfig: false,
            dataSourceUid: 'pyro-1',
            priority: 3,
            labelMapping: { namespace: 'namespace' },
            fieldMapping: {},
          },
        ],
      },
      metric: {
        status: 'ok',
        configs: [
          {
            name: 'prom',
            match: [{ property: 'type', op: 'IS NOT NULL', values: undefined }],
            defaultConfig: false,
            dataSourceUid: 'prom-1',
            priority: 4,
            labelMapping: { name: 'service' },
            fieldMapping: {},
          },
        ],
      },
    });
  });

  it('reports no configs for an empty or unexpected body', async () => {
    respondWith({ log: {}, trace: null, profile: { profileDrilldownConfigs: 'nope' }, metric: undefined });

    const result = await fetchTelemetryConfigs('kg-1');

    expect(result).toEqual({
      log: { status: 'ok', configs: [] },
      trace: { status: 'ok', configs: [] },
      profile: { status: 'ok', configs: [] },
      metric: { status: 'ok', configs: [] },
    });
  });

  it.each([
    { desc: 'is not an object', raw: 'config' },
    { desc: 'has no name', raw: { dataSourceUid: 'u', match: [] } },
    { desc: 'has no datasource uid', raw: { name: 'a', match: [] } },
    { desc: 'has an empty datasource uid', raw: { name: 'a', dataSourceUid: '', match: [] } },
    { desc: 'has a matcher without an operator', raw: { name: 'a', dataSourceUid: 'u', match: [{ property: 'p' }] } },
  ])('skips a config that $desc', async ({ raw }) => {
    respondWith({
      trace: {
        traceDrilldownConfigs: [raw, { name: 'ok', dataSourceUid: 'tempo-1', match: [], priority: 1 }],
      },
    });

    const result = await fetchTelemetryConfigs('kg-1');

    expect(result.trace.status === 'ok' && result.trace.configs.map((config) => config.name)).toEqual(['ok']);
  });

  it('ranks a config without a numeric priority after every config that has one', async () => {
    respondWith({
      trace: { traceDrilldownConfigs: [{ name: 'a', dataSourceUid: 'u', match: [], priority: '1' }] },
    });

    const result = await fetchTelemetryConfigs('kg-1');

    expect(result.trace.status === 'ok' && result.trace.configs[0].priority).toBe(Number.MAX_SAFE_INTEGER);
  });

  it('drops mapping entries whose label is not a string', async () => {
    respondWith({
      trace: {
        traceDrilldownConfigs: [
          {
            name: 'a',
            dataSourceUid: 'u',
            match: [],
            priority: 1,
            entityPropertyToTraceLabelMapping: { name: 'service', bad: 5 },
          },
        ],
      },
    });

    const result = await fetchTelemetryConfigs('kg-1');

    expect(result.trace.status === 'ok' && result.trace.configs[0].labelMapping).toEqual({ name: 'service' });
  });

  it('reports a failed signal on its own and still returns the others', async () => {
    getMock.mockImplementation((url: string) =>
      url.endsWith('/log')
        ? Promise.reject({ status: 403, statusText: 'Forbidden', data: { message: 'no access' } })
        : Promise.resolve({})
    );

    const result = await fetchTelemetryConfigs('kg-1');

    expect(result.log).toEqual({ status: 'error', httpStatus: 403, message: 'no access' });
    expect(result.trace).toEqual({ status: 'ok', configs: [] });
  });

  it('falls back to the status text, then to a thrown Error message', async () => {
    getMock.mockImplementation((url: string) =>
      url.endsWith('/log')
        ? Promise.reject({ status: 502, statusText: 'Bad Gateway', data: {} })
        : url.endsWith('/trace')
          ? Promise.reject(new Error('network down'))
          : Promise.resolve({})
    );

    const result = await fetchTelemetryConfigs('kg-1');

    expect(result.log).toEqual({ status: 'error', httpStatus: 502, message: 'Bad Gateway' });
    expect(result.trace).toEqual({ status: 'error', message: 'network down' });
  });

  it('forwards the abort signal and rethrows when the request was aborted', async () => {
    const controller = new AbortController();
    controller.abort();
    getMock.mockRejectedValue(new Error('aborted'));

    await expect(fetchTelemetryConfigs('kg-1', controller.signal)).rejects.toThrow('aborted');
    expect(getMock.mock.calls[0][3]).toEqual({ showErrorAlert: false, abortSignal: controller.signal });
  });
});
