import { firstValueFrom, of, throwError } from 'rxjs';
import { toArray } from 'rxjs/operators';

import {
  CoreApp,
  type DataQuery,
  type DataQueryRequest,
  type DataQueryResponseData,
  type DataSourceInstanceSettings,
  type DataSourceJsonData,
  type DataSourcePluginMeta,
  type DataSourceRef,
  createDataFrame,
  type AdHocVariableFilter,
  type ScopedVars,
  getDefaultTimeRange,
} from '@grafana/data';

import { config } from '../config';
import { type BackendSrv, type BackendSrvRequest, type FetchResponse } from '../services';
import { invalidateAPIDiscovery, setAPIDiscoveryForTesting } from '../services/apiDiscovery/discovery';
import { type APIGroupInfo } from '../services/apiDiscovery/types';

import {
  DataSourceWithBackend,
  getDataSourceEndpoint,
  type HealthCheckResult,
  HealthStatus,
  resetDataSourceEndpointVersionsForTesting,
  standardStreamOptionsProvider,
  toStreamingDataResponse,
} from './DataSourceWithBackend';
import { publicDashboardQueryHandler } from './publicDashboardQueryHandler';

interface MyQuery extends DataQuery {
  filters?: AdHocVariableFilter[];
  applyTemplateVariablesCalled?: boolean;
}

class MyDataSource extends DataSourceWithBackend<MyQuery, DataSourceJsonData> {
  constructor(instanceSettings: DataSourceInstanceSettings<DataSourceJsonData>) {
    super(instanceSettings);
  }

  applyTemplateVariables(query: MyQuery, scopedVars: ScopedVars, filters?: AdHocVariableFilter[] | undefined): MyQuery {
    return { ...query, applyTemplateVariablesCalled: true, filters };
  }

  async getValue(key: string) {
    return await this.userStorage.getItem(key);
  }

  async setValue(key: string, value: string) {
    await this.userStorage.setItem(key, value);
  }
}

const mockDatasourceRequest = jest.fn<Promise<FetchResponse>, BackendSrvRequest[]>();
const mockChunkedRequest = jest.fn();

const backendSrv = {
  fetch: (options: BackendSrvRequest) => {
    return of(mockDatasourceRequest(options));
  },
  chunked: (options: BackendSrvRequest) => mockChunkedRequest(options),
} as unknown as BackendSrv;

jest.mock('../services', () => ({
  ...jest.requireActual('../services'),
  getBackendSrv: () => backendSrv,
  getDataSourceSrv: () => {
    return {
      getInstanceSettings: (ref?: DataSourceRef) => ({
        type: ref?.type ?? '<mocktype>',
        uid: ref?.uid ?? '<mockuid>',
      }),
    };
  },
}));
type MockSettings = { type: string; uid: string } | undefined;
const defaultInstanceSettings = (ref?: DataSourceRef): MockSettings => ({
  type: ref?.type ?? '<mocktype>',
  uid: ref?.uid ?? '<mockuid>',
});
const mockGetDataSourceInstanceSettings = jest.fn<MockSettings | Promise<MockSettings>, [DataSourceRef?]>(
  defaultInstanceSettings
);
jest.mock('../services/dataSource/settings', () => ({
  ...jest.requireActual('../services/dataSource/settings'),
  getDataSourceInstanceSettings: (ref?: DataSourceRef) => mockGetDataSourceInstanceSettings(ref),
}));
jest.mock('./publicDashboardQueryHandler');

const mockIsQueryServiceCompatible = jest.fn().mockReturnValue(false);
jest.mock('./qscheck', () => ({
  ...jest.requireActual('./qscheck'),
  isQueryServiceCompatible: (a: unknown, b: unknown) => mockIsQueryServiceCompatible(a, b),
}));

const mockGetBooleanValue = jest.fn().mockReturnValue(false);
const mockGetObjectValue = jest.fn().mockReturnValue({ types: ['prometheus'] });
jest.mock('../internal/openFeature', () => ({
  ...jest.requireActual('../internal/openFeature'),
  getFeatureFlagClient: () => ({
    getBooleanValue: mockGetBooleanValue,
    getObjectValue: mockGetObjectValue,
  }),
}));

describe('getDataSourceEndpoint', () => {
  test('uses the canonical plugin ID and requested API version for an enabled proxy', () => {
    const { ds } = createMockDatasource({ meta: { id: 'canonical-id' } as DataSourcePluginMeta });
    mockGetObjectValue.mockReturnValueOnce({ proxy: ['canonical-id'] });

    expect(getDataSourceEndpoint('proxy', ds.datasourceInstanceSettings, 'v1')).toEqual({
      url: '/apis/canonical-id.datasource.grafana.app/v1/namespaces/default/datasources/abc/proxy',
      useNewApi: true,
    });
  });

  test('keeps the legacy proxy URL when only other endpoints are enabled', () => {
    const { ds } = createMockDatasource();
    mockGetObjectValue.mockReturnValueOnce({ resources: ['*'], health: ['*'] });

    expect(getDataSourceEndpoint('proxy', ds.datasourceInstanceSettings)).toEqual({
      url: '/api/datasources/proxy/uid/abc',
      useNewApi: false,
    });
  });

  test('keeps OAuth passthrough on the legacy proxy even with a wildcard', () => {
    const { ds } = createMockDatasource();
    mockGetObjectValue.mockReturnValueOnce({ proxy: ['*'] });
    const settings = {
      ...ds.datasourceInstanceSettings,
      jsonData: { ...ds.datasourceInstanceSettings.jsonData, oauthPassThru: true },
    };

    expect(getDataSourceEndpoint('proxy', settings).url).toBe('/api/datasources/proxy/uid/abc');
  });
});

describe('DataSourceWithBackend', () => {
  beforeEach(async () => {
    jest.useFakeTimers();
    jest.setSystemTime(new Date('2023-10-13'));
  });

  afterEach(() => {
    jest.useRealTimers();
    resetDataSourceEndpointVersionsForTesting();
  });

  test('check the executed queries', async () => {
    const { mock, ds } = createMockDatasource();
    await firstValueFrom(
      ds.query({
        maxDataPoints: 10,
        intervalMs: 5000,
        targets: [{ refId: 'A' }, { refId: 'B', datasource: { type: 'sample' } }],
        dashboardUID: 'dashA',
        panelId: 123,
        filters: [{ key: 'key1', operator: '=', value: 'val1' }],
        range: getDefaultTimeRange(),
        queryGroupId: 'abc',
      } as DataQueryRequest)
    );

    const args = mock.calls[0][0];

    expect(mock.calls.length).toBe(1);
    expect(args).toMatchInlineSnapshot(`
      {
        "data": {
          "from": "1697133600000",
          "queries": [
            {
              "applyTemplateVariablesCalled": true,
              "datasource": {
                "type": "dummy",
                "uid": "abc",
              },
              "datasourceId": 1234,
              "filters": [
                {
                  "key": "key1",
                  "operator": "=",
                  "value": "val1",
                },
              ],
              "intervalMs": 5000,
              "maxDataPoints": 10,
              "queryCachingTTL": undefined,
              "refId": "A",
            },
            {
              "datasource": {
                "type": "sample",
                "uid": "<mockuid>",
              },
              "datasourceId": undefined,
              "intervalMs": 5000,
              "maxDataPoints": 10,
              "queryCachingTTL": undefined,
              "refId": "B",
            },
          ],
          "to": "1697155200000",
        },
        "headers": {
          "X-Dashboard-Uid": "dashA",
          "X-Datasource-Uid": "abc, <mockuid>",
          "X-Panel-Id": "123",
          "X-Plugin-Id": "dummy, sample",
          "X-Query-Group-Id": "abc",
        },
        "hideFromInspector": false,
        "method": "POST",
        "requestId": undefined,
        "url": "/api/ds/query?ds_type=dummy",
      }
    `);
  });

  test('surfaces an error when a query targets an unknown datasource', async () => {
    const { ds } = createMockDatasource();
    // the async settings lookup returning undefined means the datasource does not exist
    mockGetDataSourceInstanceSettings.mockReturnValueOnce(undefined);

    await expect(
      firstValueFrom(
        ds.query({
          maxDataPoints: 10,
          intervalMs: 5000,
          targets: [{ refId: 'A', datasource: { type: 'unknown', uid: 'does-not-exist' } }],
          range: getDefaultTimeRange(),
        } as DataQueryRequest)
      )
    ).rejects.toThrow('Unknown Datasource');
  });

  test('does not prepare the request until the observable is subscribed to', async () => {
    const { mock, ds } = createMockDatasource();

    const observable = ds.query({
      maxDataPoints: 10,
      intervalMs: 5000,
      targets: [{ refId: 'A', datasource: { type: 'sample', uid: 'sample' } }],
      range: getDefaultTimeRange(),
    } as DataQueryRequest);

    expect(mockGetDataSourceInstanceSettings).not.toHaveBeenCalled();
    expect(mock.calls.length).toBe(0);

    await firstValueFrom(observable);

    expect(mockGetDataSourceInstanceSettings).toHaveBeenCalled();
    expect(mock.calls.length).toBe(1);
  });

  test('keeps the routing headers in query order when the settings lookups resolve out of order', async () => {
    const { mock, ds } = createMockDatasource();
    mockGetDataSourceInstanceSettings.mockImplementation(async (ref) => {
      if (ref?.uid === 'slow') {
        // yield a few times so this lookup settles after the one for the second query
        await Promise.resolve();
        await Promise.resolve();
        await Promise.resolve();
      }
      return defaultInstanceSettings(ref);
    });

    await firstValueFrom(
      ds.query({
        maxDataPoints: 10,
        intervalMs: 5000,
        targets: [
          { refId: 'A', datasource: { type: 'slow-type', uid: 'slow' } },
          { refId: 'B', datasource: { type: 'fast-type', uid: 'fast' } },
        ],
        range: getDefaultTimeRange(),
      } as DataQueryRequest)
    );

    const args = mock.calls[0][0];
    expect(args.headers?.['X-Datasource-Uid']).toBe('slow, fast');
    expect(args.headers?.['X-Plugin-Id']).toBe('slow-type, fast-type');
  });

  test('correctly passes datasource headers', async () => {
    const { mock, ds } = createMockDatasource();
    await firstValueFrom(
      ds.query({
        maxDataPoints: 10,
        intervalMs: 5000,
        targets: [{ refId: 'A' }, { refId: 'B', datasource: { type: 'sample' } }],
        dashboardUID: 'dashA',
        panelId: 123,
        filters: [{ key: 'key1', operator: '=', value: 'val1' }],
        range: getDefaultTimeRange(),
        queryGroupId: 'abc',
        interval: '5s',
        scopedVars: {},
        timezone: '',
        requestId: 'request-123',
        startTime: 0,
        app: '',
        headers: {
          'X-Test-Header': 'test',
        },
      })
    );

    const args = mock.calls[0][0];

    expect(mock.calls.length).toBe(1);
    expect(args).toMatchInlineSnapshot(`
      {
        "data": {
          "from": "1697133600000",
          "queries": [
            {
              "applyTemplateVariablesCalled": true,
              "datasource": {
                "type": "dummy",
                "uid": "abc",
              },
              "datasourceId": 1234,
              "filters": [
                {
                  "key": "key1",
                  "operator": "=",
                  "value": "val1",
                },
              ],
              "intervalMs": 5000,
              "maxDataPoints": 10,
              "queryCachingTTL": undefined,
              "refId": "A",
            },
            {
              "datasource": {
                "type": "sample",
                "uid": "<mockuid>",
              },
              "datasourceId": undefined,
              "intervalMs": 5000,
              "maxDataPoints": 10,
              "queryCachingTTL": undefined,
              "refId": "B",
            },
          ],
          "to": "1697155200000",
        },
        "headers": {
          "X-Dashboard-Uid": "dashA",
          "X-Datasource-Uid": "abc, <mockuid>",
          "X-Panel-Id": "123",
          "X-Plugin-Id": "dummy, sample",
          "X-Query-Group-Id": "abc",
          "X-Test-Header": "test",
        },
        "hideFromInspector": false,
        "method": "POST",
        "requestId": "request-123",
        "url": "/api/ds/query?ds_type=dummy&requestId=request-123",
      }
    `);
  });

  test('correctly passes dashboard and panel headers', async () => {
    const { mock, ds } = createMockDatasource();
    await firstValueFrom(
      ds.query({
        maxDataPoints: 10,
        intervalMs: 5000,
        targets: [{ refId: 'A' }],
        dashboardUID: 'dashA',
        dashboardTitle: 'My Test Dashboard',
        panelId: 123,
        panelName: 'CPU Usage Panel',
        range: getDefaultTimeRange(),
      } as DataQueryRequest)
    );

    const args = mock.calls[0][0];

    expect(mock.calls.length).toBe(1);
    expect(args).toMatchInlineSnapshot(`
      {
        "data": {
          "from": "1697133600000",
          "queries": [
            {
              "applyTemplateVariablesCalled": true,
              "datasource": {
                "type": "dummy",
                "uid": "abc",
              },
              "datasourceId": 1234,
              "filters": undefined,
              "intervalMs": 5000,
              "maxDataPoints": 10,
              "queryCachingTTL": undefined,
              "refId": "A",
            },
          ],
          "to": "1697155200000",
        },
        "headers": {
          "X-Dashboard-Title": "My Test Dashboard",
          "X-Dashboard-Uid": "dashA",
          "X-Datasource-Uid": "abc",
          "X-Panel-Id": "123",
          "X-Panel-Title": "CPU Usage Panel",
          "X-Plugin-Id": "dummy",
        },
        "hideFromInspector": false,
        "method": "POST",
        "requestId": undefined,
        "url": "/api/ds/query?ds_type=dummy",
      }
    `);
  });

  test('correctly creates expression queries', async () => {
    const { mock, ds } = createMockDatasource();
    await firstValueFrom(
      ds.query({
        maxDataPoints: 10,
        intervalMs: 5000,
        targets: [{ refId: 'A' }, { refId: 'B', datasource: { type: '__expr__' } }],
        dashboardUID: 'dashA',
        panelId: 123,
        range: getDefaultTimeRange(),
        queryGroupId: 'abc',
      } as DataQueryRequest)
    );

    const args = mock.calls[0][0];

    expect(mock.calls.length).toBe(1);
    expect(args).toMatchInlineSnapshot(`
      {
        "data": {
          "from": "1697133600000",
          "queries": [
            {
              "applyTemplateVariablesCalled": true,
              "datasource": {
                "type": "dummy",
                "uid": "abc",
              },
              "datasourceId": 1234,
              "filters": undefined,
              "intervalMs": 5000,
              "maxDataPoints": 10,
              "queryCachingTTL": undefined,
              "refId": "A",
            },
            {
              "datasource": {
                "name": "Expression",
                "type": "__expr__",
                "uid": "__expr__",
              },
              "refId": "B",
            },
          ],
          "to": "1697155200000",
        },
        "headers": {
          "X-Dashboard-Uid": "dashA",
          "X-Datasource-Uid": "abc",
          "X-Grafana-From-Expr": "true",
          "X-Panel-Id": "123",
          "X-Plugin-Id": "dummy",
          "X-Query-Group-Id": "abc",
        },
        "hideFromInspector": false,
        "method": "POST",
        "requestId": undefined,
        "url": "/api/ds/query?ds_type=dummy&expression=true",
      }
    `);
  });

  test('should apply template variables only for the current data source', async () => {
    const { mock, ds } = createMockDatasource();
    ds.applyTemplateVariables = jest.fn();
    await firstValueFrom(
      ds.query({
        maxDataPoints: 10,
        intervalMs: 5000,
        range: getDefaultTimeRange(),
        targets: [{ refId: 'A' }, { refId: 'B', datasource: { type: 'sample' } }],
      } as DataQueryRequest)
    );

    expect(mock.calls.length).toBe(1);
    expect(ds.applyTemplateVariables).toHaveBeenCalledTimes(1);
  });

  test('check that the executed queries is hidden from inspector', async () => {
    const { mock, ds } = createMockDatasource();
    await firstValueFrom(
      ds.query({
        maxDataPoints: 10,
        intervalMs: 5000,
        targets: [{ refId: 'A' }, { refId: 'B', datasource: { type: 'sample' } }],
        hideFromInspector: true,
        dashboardUID: 'dashA',
        range: getDefaultTimeRange(),
        panelId: 123,
      } as DataQueryRequest)
    );

    const args = mock.calls[0][0];

    expect(mock.calls.length).toBe(1);
    expect(args).toMatchInlineSnapshot(`
      {
        "data": {
          "from": "1697133600000",
          "queries": [
            {
              "applyTemplateVariablesCalled": true,
              "datasource": {
                "type": "dummy",
                "uid": "abc",
              },
              "datasourceId": 1234,
              "filters": undefined,
              "intervalMs": 5000,
              "maxDataPoints": 10,
              "queryCachingTTL": undefined,
              "refId": "A",
            },
            {
              "datasource": {
                "type": "sample",
                "uid": "<mockuid>",
              },
              "datasourceId": undefined,
              "intervalMs": 5000,
              "maxDataPoints": 10,
              "queryCachingTTL": undefined,
              "refId": "B",
            },
          ],
          "to": "1697155200000",
        },
        "headers": {
          "X-Dashboard-Uid": "dashA",
          "X-Datasource-Uid": "abc, <mockuid>",
          "X-Panel-Id": "123",
          "X-Plugin-Id": "dummy, sample",
        },
        "hideFromInspector": true,
        "method": "POST",
        "requestId": undefined,
        "url": "/api/ds/query?ds_type=dummy",
      }
    `);
  });

  test('it converts results with channels to streaming queries', () => {
    const request: DataQueryRequest = {
      intervalMs: 100,
    } as DataQueryRequest;

    const rsp: DataQueryResponseData = {
      data: [],
    };

    // Simple empty query
    let obs = toStreamingDataResponse(rsp, request, standardStreamOptionsProvider);
    expect(obs).toBeDefined();

    let frame = createDataFrame({
      meta: {
        channel: 'a/b/c',
      },
      fields: [],
    });
    rsp.data = [frame];
    obs = toStreamingDataResponse(rsp, request, standardStreamOptionsProvider);
    expect(obs).toBeDefined();
  });

  test('check that getResource uses the data source UID', () => {
    const { mock, ds } = createMockDatasource();
    ds.getResource('foo');

    const args = mock.calls[0][0];

    expect(mock.calls.length).toBe(1);
    expect(args).toMatchObject({
      headers: {
        'X-Datasource-Uid': 'abc',
        'X-Plugin-Id': 'dummy',
      },
      method: 'GET',
      url: '/api/datasources/uid/abc/resources/foo',
    });
  });

  test('check that postResource uses the data source UID', () => {
    const { mock, ds } = createMockDatasource();
    ds.postResource('foo');

    const args = mock.calls[0][0];

    expect(mock.calls.length).toBe(1);
    expect(args).toMatchObject({
      headers: {
        'X-Datasource-Uid': 'abc',
        'X-Plugin-Id': 'dummy',
      },
      method: 'POST',
      url: '/api/datasources/uid/abc/resources/foo',
    });
  });

  describe('callHealthCheck', () => {
    beforeEach(() => {
      mockGetObjectValue.mockImplementation((key, defaultValue) =>
        key === 'datasources.apiserver.fe-allowed-types' ? { health: [], resources: [] } : defaultValue
      );
    });

    afterEach(() => {
      mockGetObjectValue.mockReturnValue({ types: ['prometheus'] });
    });

    test('check that callHealthCheck uses the data source UID', () => {
      const { mock, ds } = createMockDatasource();
      ds.callHealthCheck();

      const args = mock.calls[0][0];

      expect(mock.calls.length).toBe(1);
      expect(args).toMatchObject({
        headers: {
          'X-Datasource-Uid': 'abc',
          'X-Plugin-Id': 'dummy',
        },
        method: 'GET',
        url: '/api/datasources/uid/abc/health',
      });
    });

    test('uses the new URL when the plugin is in the health list', async () => {
      mockGetObjectValue.mockImplementation((key, defaultValue) =>
        key === 'datasources.apiserver.fe-allowed-types' ? { health: ['dummy', 'canonical-id'] } : defaultValue
      );
      const { mock, ds } = createMockDatasource();
      await ds.callHealthCheck();

      expect(mock.calls.length).toBe(1);
      expect(mock.calls[0][0].url).toEqual(
        '/apis/dummy.datasource.grafana.app/v0alpha1/namespaces/default/datasources/abc/health'
      );
    });

    test('uses the legacy URL when the health list is empty', () => {
      const { mock, ds } = createMockDatasource();
      ds.callHealthCheck();

      expect(mock.calls.length).toBe(1);
      expect(mock.calls[0][0].url).toEqual('/api/datasources/uid/abc/health');
    });

    test.each([{ health: ['*'] }, { health: ['prometheus', '*'] }])(
      'uses the new health URL with wildcard list $health',
      async ({ health }) => {
        mockGetObjectValue.mockReturnValue({ health, resources: [] });
        const { mock, ds } = createMockDatasource({ type: 'community-datasource' });
        await ds.callHealthCheck();

        expect(mock.calls[0][0].url).toEqual(
          '/apis/community-datasource.datasource.grafana.app/v0alpha1/namespaces/default/datasources/abc/health'
        );
      }
    );

    test.each([{ health: ['prometheus'] }, { resources: ['dummy'] }, { resources: ['*'] }, { health: '*' }, {}, null])(
      'keeps health calls on the legacy API when the plugin is not allowed: %j',
      (allowedTypes) => {
        mockGetObjectValue.mockReturnValue(allowedTypes);
        const { mock, ds } = createMockDatasource();
        ds.callHealthCheck();

        expect(mock.calls[0][0].url).toEqual('/api/datasources/uid/abc/health');
      }
    );

    test('uses meta.id over type in the new URL when meta is present', async () => {
      mockGetObjectValue.mockImplementation((key, defaultValue) =>
        key === 'datasources.apiserver.fe-allowed-types' ? { health: ['dummy', 'canonical-id'] } : defaultValue
      );
      const { mock, ds } = createMockDatasource({ meta: { id: 'canonical-id' } as DataSourcePluginMeta });
      await ds.callHealthCheck();

      expect(mock.calls.length).toBe(1);
      expect(mock.calls[0][0].url).toEqual(
        '/apis/canonical-id.datasource.grafana.app/v0alpha1/namespaces/default/datasources/abc/health'
      );
    });

    test('falls back to type in the new URL when meta is not present', async () => {
      mockGetObjectValue.mockImplementation((key, defaultValue) =>
        key === 'datasources.apiserver.fe-allowed-types' ? { health: ['dummy', 'canonical-id'] } : defaultValue
      );
      const { mock, ds } = createMockDatasource({ meta: undefined });
      await ds.callHealthCheck();

      expect(mock.calls.length).toBe(1);
      expect(mock.calls[0][0].url).toEqual(
        '/apis/dummy.datasource.grafana.app/v0alpha1/namespaces/default/datasources/abc/health'
      );
    });

    test('parses legacy API OK response (status, message, details)', async () => {
      const response: HealthCheckResult = {
        status: HealthStatus.OK,
        message: 'Data source is working',
        details: { version: '1.0', latencyMs: 42 },
      };
      const { ds } = createMockDatasource();
      mockDatasourceRequest.mockResolvedValueOnce({ data: response } as FetchResponse);

      const result = await ds.callHealthCheck();

      expect(result).toEqual(response);
      expect(result.status).toBe(HealthStatus.OK);
      expect(result.message).toBe('Data source is working');
      expect(result.details).toEqual({ version: '1.0', latencyMs: 42 });
    });

    test('parses legacy API ERROR response', async () => {
      const response: HealthCheckResult = {
        status: HealthStatus.Error,
        message: 'Connection refused',
        details: { endpoint: 'http://localhost:9090' },
      };
      const { ds } = createMockDatasource();
      mockDatasourceRequest.mockResolvedValueOnce({ data: response } as FetchResponse);

      const result = await ds.callHealthCheck();

      expect(result.status).toBe(HealthStatus.Error);
      expect(result.message).toBe('Connection refused');
      expect(result.details).toEqual({ endpoint: 'http://localhost:9090' });
    });

    test('parses new API response via toHealthCheckResult (OK)', async () => {
      mockGetObjectValue.mockImplementation((key, defaultValue) =>
        key === 'datasources.apiserver.fe-allowed-types' ? { health: ['dummy', 'canonical-id'] } : defaultValue
      );
      const { ds } = createMockDatasource();
      mockDatasourceRequest.mockResolvedValueOnce({
        data: {
          kind: 'HealthCheckResult',
          apiVersion: 'v0alpha1',
          status: HealthStatus.OK,
          message: 'OK',
          details: { checkedAt: '2023-10-13' },
        },
      } as FetchResponse);

      const result = await ds.callHealthCheck();

      expect(result).toEqual({
        status: HealthStatus.OK,
        message: 'OK',
        details: { checkedAt: '2023-10-13' },
      });
    });

    test('parses new API response and maps unknown status to HealthStatus.Unknown', async () => {
      mockGetObjectValue.mockImplementation((key, defaultValue) =>
        key === 'datasources.apiserver.fe-allowed-types' ? { health: ['dummy', 'canonical-id'] } : defaultValue
      );
      const { ds } = createMockDatasource();
      mockDatasourceRequest.mockResolvedValueOnce({
        data: {
          status: 'CUSTOM_STATUS',
          message: 'Unknown state',
          details: undefined,
        },
      } as FetchResponse);

      const result = await ds.callHealthCheck();

      expect(result.status).toBe(HealthStatus.Unknown);
      expect(result.message).toBe('Unknown state');
      expect(result.details).toBeUndefined();
    });

    test('returns err.data when legacy API fetch rejects', async () => {
      const errorData: HealthCheckResult = {
        status: HealthStatus.Error,
        message: 'Network error',
        details: {},
      };
      const { ds } = createMockDatasource();
      mockDatasourceRequest.mockRejectedValueOnce({ data: errorData });

      const result = await ds.callHealthCheck();

      expect(result).toEqual(errorData);
      expect(result.status).toBe(HealthStatus.Error);
      expect(result.message).toBe('Network error');
    });

    test('returns err.data when new API fetch rejects', async () => {
      mockGetObjectValue.mockImplementation((key, defaultValue) =>
        key === 'datasources.apiserver.fe-allowed-types' ? { health: ['dummy', 'canonical-id'] } : defaultValue
      );
      const errorData = {
        status: HealthStatus.Error,
        message: 'Service unavailable',
        details: { code: 503 },
      };
      const { ds } = createMockDatasource();
      mockDatasourceRequest.mockRejectedValueOnce({ data: errorData });

      const result = await ds.callHealthCheck();

      expect(result).toEqual(errorData);
      expect(result.status).toBe(HealthStatus.Error);
      expect(result.message).toBe('Service unavailable');
    });
  });

  describe('data source API version', () => {
    const group = 'dummy.datasource.grafana.app';
    const endpoints = [
      ['callHealthCheck', (ds: MyDataSource) => ds.callHealthCheck(), 'health', '/api/datasources/uid/abc/health'],
      [
        'getResource',
        (ds: MyDataSource) => ds.getResource('foo'),
        'resources/foo',
        '/api/datasources/uid/abc/resources/foo',
      ],
      [
        'postResource',
        (ds: MyDataSource) => ds.postResource('foo'),
        'resources/foo',
        '/api/datasources/uid/abc/resources/foo',
      ],
    ] as const;

    function served(versions: string[]): APIGroupInfo {
      return { group, versions, preferredVersion: versions[0] };
    }

    beforeEach(() => {
      mockGetObjectValue.mockImplementation((key, defaultValue) =>
        key === 'datasources.apiserver.fe-allowed-types' ? { health: ['*'], resources: ['*'] } : defaultValue
      );
    });

    afterEach(() => {
      mockGetObjectValue.mockReturnValue({ types: ['prometheus'] });
      invalidateAPIDiscovery();
    });

    test.each(endpoints)('%s calls the version the group prefers', async (_, call, path) => {
      setAPIDiscoveryForTesting([served(['v0alpha2', 'v0alpha1'])]);
      const { mock, ds } = createMockDatasource();

      await call(ds);

      expect(mock.calls[0][0].url).toBe(`/apis/${group}/v0alpha2/namespaces/default/datasources/abc/${path}`);
    });

    test.each(endpoints)('%s calls v0alpha1 when the group is not served', async (_, call, path) => {
      setAPIDiscoveryForTesting([]);
      const { mock, ds } = createMockDatasource();

      await call(ds);

      expect(mock.calls[0][0].url).toBe(`/apis/${group}/v0alpha1/namespaces/default/datasources/abc/${path}`);
    });

    test.each(endpoints)('%s calls v0alpha1 when discovery cannot answer', async (_, call, path) => {
      invalidateAPIDiscovery();
      const { mock, ds } = createMockDatasource();

      await call(ds);

      expect(mock.calls[0][0].url).toBe(`/apis/${group}/v0alpha1/namespaces/default/datasources/abc/${path}`);
    });

    test.each(endpoints)(
      '%s keeps the legacy URL when the data source API is not selected',
      (_, call, __, legacyURL) => {
        mockGetObjectValue.mockReturnValue({ health: [], resources: [] });
        setAPIDiscoveryForTesting([served(['v0alpha2', 'v0alpha1'])]);
        const { mock, ds } = createMockDatasource();

        // Not awaited: the request must not wait for discovery.
        call(ds);

        expect(mock.calls[0][0].url).toBe(legacyURL);
      }
    );

    test('reuses the version a group resolved instead of asking discovery again', async () => {
      setAPIDiscoveryForTesting([served(['v0alpha2', 'v0alpha1'])]);
      const { mock, ds } = createMockDatasource();
      await ds.callHealthCheck();

      setAPIDiscoveryForTesting([served(['v0alpha1'])]);
      await ds.getResource('foo');

      expect(mock.calls[1][0].url).toBe(`/apis/${group}/v0alpha2/namespaces/default/datasources/abc/resources/foo`);
    });

    test('buildResourcesDatasourceUrl uses the version a request resolved', async () => {
      setAPIDiscoveryForTesting([served(['v0alpha2', 'v0alpha1'])]);
      const { ds } = createMockDatasource();
      await ds.callHealthCheck();

      expect(ds.buildResourcesDatasourceUrl('/bar')).toBe(
        `/apis/${group}/v0alpha2/namespaces/default/datasources/abc/resources/bar`
      );
    });

    test('buildResourcesDatasourceUrl starts resolving the version, so later calls use it', async () => {
      setAPIDiscoveryForTesting([served(['v0alpha2', 'v0alpha1'])]);
      const { ds } = createMockDatasource();

      expect(ds.buildResourcesDatasourceUrl('bar')).toBe(
        `/apis/${group}/v0alpha1/namespaces/default/datasources/abc/resources/bar`
      );
      await jest.advanceTimersByTimeAsync(0);

      expect(ds.buildResourcesDatasourceUrl('bar')).toBe(
        `/apis/${group}/v0alpha2/namespaces/default/datasources/abc/resources/bar`
      );
    });
  });

  test('check that queries can skip the query cache', async () => {
    const { mock, ds } = createMockDatasource();
    await firstValueFrom(
      ds.query({
        maxDataPoints: 10,
        intervalMs: 5000,
        targets: [{ refId: 'A' }],
        dashboardUID: 'dashA',
        panelId: 123,
        range: getDefaultTimeRange(),
        skipQueryCache: true,
        requestId: 'request-123',
        interval: '5s',
        scopedVars: {},
        timezone: '',
        app: '',
        startTime: 0,
      })
    );

    const args = mock.calls[0][0];

    expect(mock.calls.length).toBe(1);
    expect(args).toMatchInlineSnapshot(`
      {
        "data": {
          "from": "1697133600000",
          "queries": [
            {
              "applyTemplateVariablesCalled": true,
              "datasource": {
                "type": "dummy",
                "uid": "abc",
              },
              "datasourceId": 1234,
              "filters": undefined,
              "intervalMs": 5000,
              "maxDataPoints": 10,
              "queryCachingTTL": undefined,
              "refId": "A",
            },
          ],
          "to": "1697155200000",
        },
        "headers": {
          "X-Cache-Skip": "true",
          "X-Dashboard-Uid": "dashA",
          "X-Datasource-Uid": "abc",
          "X-Panel-Id": "123",
          "X-Plugin-Id": "dummy",
        },
        "hideFromInspector": false,
        "method": "POST",
        "requestId": "request-123",
        "url": "/api/ds/query?ds_type=dummy&requestId=request-123",
      }
    `);
  });

  describe('public dashboard scope', () => {
    test("check public dashboard handler is not executed when it's not public dashboard scope", () => {
      const { ds } = createMockDatasource();

      const request = {
        maxDataPoints: 10,
        intervalMs: 5000,
        targets: [{ refId: 'A' }, { refId: 'B', datasource: { type: 'sample' } }],
        dashboardUID: 'dashA',
        panelId: 123,
        queryGroupId: 'abc',
        range: getDefaultTimeRange(),
      } as DataQueryRequest;

      ds.query(request);

      expect(publicDashboardQueryHandler).not.toHaveBeenCalledWith(request);
    });

    test("check public dashboard handler is executed when it's public dashboard scope", () => {
      const oldValue = config.publicDashboardAccessToken;
      config.publicDashboardAccessToken = 'abc123';
      const { ds } = createMockDatasource();

      const request = {
        maxDataPoints: 10,
        intervalMs: 5000,
        targets: [{ refId: 'A' }, { refId: 'B', datasource: { type: 'sample' } }],
        dashboardUID: 'dashA',
        panelId: 123,
        queryGroupId: 'abc',
        range: getDefaultTimeRange(),
      } as DataQueryRequest;

      ds.query(request);

      config.publicDashboardAccessToken = oldValue;
      expect(publicDashboardQueryHandler).toHaveBeenCalledWith(request);
    });
  });

  describe('user storage', () => {
    test('sets and gets a value', async () => {
      const { ds } = createMockDatasource();

      await ds.setValue('multiplier', '1');
      expect(await ds.getValue('multiplier')).toBe('1');
    });
  });

  describe('buildResourcesDatasourceUrl', () => {
    beforeEach(() => {
      mockGetObjectValue.mockImplementation((key, defaultValue) =>
        key === 'datasources.apiserver.fe-allowed-types' ? { resources: ['dummy', 'canonical-id'] } : defaultValue
      );
    });

    afterEach(() => {
      mockGetObjectValue.mockReturnValue({ types: ['prometheus'] });
    });

    test('uses the new URL when the plugin is in the resources list', () => {
      const url = createMockDatasource().ds.buildResourcesDatasourceUrl('api/v1/labels');
      expect(url).toBe(
        '/apis/dummy.datasource.grafana.app/v0alpha1/namespaces/default/datasources/abc/resources/api/v1/labels'
      );
    });

    test('uses the legacy URL when the resources list is empty', () => {
      mockGetObjectValue.mockReturnValue({ resources: [] });
      const url = createMockDatasource().ds.buildResourcesDatasourceUrl('api/v1/labels');
      expect(url).toBe('/api/datasources/uid/abc/resources/api/v1/labels');
    });

    test.each([{ resources: ['*'] }, { resources: ['prometheus', '*'] }])(
      'uses the new resources URL with wildcard list $resources',
      ({ resources }) => {
        mockGetObjectValue.mockReturnValue({ resources, health: [] });
        const url = createMockDatasource({ type: 'community-datasource' }).ds.buildResourcesDatasourceUrl(
          'api/v1/labels'
        );

        expect(url).toBe(
          '/apis/community-datasource.datasource.grafana.app/v0alpha1/namespaces/default/datasources/abc/resources/api/v1/labels'
        );
      }
    );

    test.each([{ resources: ['prometheus'] }, { health: ['dummy'] }, { health: ['*'] }, { resources: '*' }, {}, null])(
      'keeps resource calls on the legacy API when the plugin is not allowed: %j',
      (allowedTypes) => {
        mockGetObjectValue.mockReturnValue(allowedTypes);
        const url = createMockDatasource().ds.buildResourcesDatasourceUrl('api/v1/labels');

        expect(url).toBe('/api/datasources/uid/abc/resources/api/v1/labels');
      }
    );

    test.each([true, false])('strips leading slashes from the path (new APIs: %s)', (enabled) => {
      mockGetObjectValue.mockReturnValue({ resources: enabled ? ['dummy'] : [] });
      const { ds } = createMockDatasource();
      const expectedUrl = enabled
        ? '/apis/dummy.datasource.grafana.app/v0alpha1/namespaces/default/datasources/abc/resources/api/v1/labels'
        : '/api/datasources/uid/abc/resources/api/v1/labels';
      expect(ds.buildResourcesDatasourceUrl('/api/v1/labels')).toBe(expectedUrl);
      expect(ds.buildResourcesDatasourceUrl('//api/v1/labels')).toBe(expectedUrl);
    });

    test('prefers meta.id over type when meta is present', () => {
      const { ds } = createMockDatasource({ meta: { id: 'canonical-id' } as DataSourcePluginMeta });
      const url = ds.buildResourcesDatasourceUrl('api/v1/labels');
      expect(url).toBe(
        '/apis/canonical-id.datasource.grafana.app/v0alpha1/namespaces/default/datasources/abc/resources/api/v1/labels'
      );
    });

    test('falls back to type when meta is not present', () => {
      const url = createMockDatasource({ meta: undefined }).ds.buildResourcesDatasourceUrl('api/v1/labels');
      expect(url).toBe(
        '/apis/dummy.datasource.grafana.app/v0alpha1/namespaces/default/datasources/abc/resources/api/v1/labels'
      );
    });
  });

  describe('queryServiceDecision', () => {
    afterEach(() => {
      mockGetBooleanValue.mockReset().mockReturnValue(false);
      mockGetObjectValue.mockReset().mockReturnValue({ types: ['prometheus'] });
      mockIsQueryServiceCompatible.mockReset().mockReturnValue(false);
      mockChunkedRequest.mockReset();
    });

    const prometheus = {
      name: 'prm',
      id: 1,
      uid: 'p',
      type: 'prometheus',
      jsonData: {},
    } as DataSourceInstanceSettings;

    const loki = {
      name: 'lk',
      id: 2,
      uid: 'l',
      type: 'loki',
      jsonData: {},
    } as DataSourceInstanceSettings;

    it('uses query.grafana.app when the new-name flag is disabled', async () => {
      mockIsQueryServiceCompatible.mockReturnValue(true);
      mockGetBooleanValue.mockReturnValue(false);

      const { ds, mock } = createMockDatasource();

      await firstValueFrom(
        ds.query({
          maxDataPoints: 10,
          intervalMs: 5000,
          targets: [{ refId: 'A' }],
          range: getDefaultTimeRange(),
        } as DataQueryRequest)
      );

      expect(mock.calls[0][0].url).toBe('/apis/query.grafana.app/v0alpha1/namespaces/default/query?ds_type=dummy');
      expect(mockGetBooleanValue).toHaveBeenCalledWith('datasources.querier.newName', false);
    });

    it('uses datasource.grafana.app when the new-name flag is enabled', async () => {
      mockIsQueryServiceCompatible.mockReturnValue(true);
      mockGetBooleanValue.mockReturnValue(true);

      const { ds, mock } = createMockDatasource();

      await firstValueFrom(
        ds.query({
          maxDataPoints: 10,
          intervalMs: 5000,
          targets: [{ refId: 'A' }],
          range: getDefaultTimeRange(),
        } as DataQueryRequest)
      );

      expect(mock.calls[0][0].url).toBe('/apis/datasource.grafana.app/v0alpha1/namespaces/default/query?ds_type=dummy');
      expect(mockGetBooleanValue).toHaveBeenCalledWith('datasources.querier.newName', false);
    });

    it('uses chunked query streaming when every datasource type is enabled', async () => {
      mockIsQueryServiceCompatible.mockReturnValue(true);
      mockGetObjectValue.mockImplementation((key: string) => {
        if (key === 'datasources.querier.fe-chunked-types') {
          return { types: ['dummy'] };
        }
        return { types: ['dummy'] };
      });
      mockChunkedRequest.mockReturnValue(
        of({
          data: new TextEncoder().encode('{"refId":"A","frame":{"schema":{"fields":[]},"data":{"values":[]}}}\n'),
          status: 200,
          statusText: 'OK',
          ok: true,
          headers: new Headers(),
          redirected: false,
          type: 'basic',
          url: '/query',
          config: { url: '/query' },
        })
      );

      const { ds, mock } = createMockDatasource();
      await firstValueFrom(
        ds.query({
          maxDataPoints: 10,
          intervalMs: 5000,
          app: CoreApp.Dashboard,
          targets: [{ refId: 'A' }],
          range: getDefaultTimeRange(),
        } as DataQueryRequest)
      );

      expect(mock.calls).toHaveLength(0);
      expect(mockChunkedRequest).toHaveBeenCalledWith(
        expect.objectContaining({
          headers: expect.objectContaining({ Accept: 'text/jsonl' }),
          url: '/apis/query.grafana.app/v0alpha1/namespaces/default/query?ds_type=dummy',
        })
      );
    });

    it('does not add Accept to the headers object of the caller', async () => {
      mockIsQueryServiceCompatible.mockReturnValue(true);
      mockGetObjectValue.mockReturnValue({ types: ['dummy'] });
      mockChunkedRequest.mockReturnValue(
        of({
          data: new TextEncoder().encode('{"refId":"A","frame":{"schema":{"fields":[]},"data":{"values":[]}}}\n'),
          status: 200,
          statusText: 'OK',
          ok: true,
          headers: new Headers(),
          redirected: false,
          type: 'basic',
          url: '/query',
          config: { url: '/query' },
        })
      );
      const callerHeaders: Record<string, string> = { 'X-Custom': 'yes' };

      const { ds } = createMockDatasource();
      await firstValueFrom(
        ds.query({
          maxDataPoints: 10,
          intervalMs: 5000,
          app: CoreApp.Dashboard,
          targets: [{ refId: 'A' }],
          range: getDefaultTimeRange(),
          headers: callerHeaders,
        } as DataQueryRequest)
      );

      expect(mockChunkedRequest.mock.calls[0][0].headers).toMatchObject({ Accept: 'text/jsonl', 'X-Custom': 'yes' });
      expect(callerHeaders).toEqual({ 'X-Custom': 'yes' });
    });

    it('does not use chunked query streaming when the datasource type is not enabled', async () => {
      mockIsQueryServiceCompatible.mockReturnValue(true);
      mockGetObjectValue.mockImplementation((key: string) => {
        if (key === 'datasources.querier.fe-chunked-types') {
          return { types: ['prometheus'] };
        }
        return { types: ['dummy'] };
      });

      const { ds, mock } = createMockDatasource();
      await firstValueFrom(
        ds.query({
          maxDataPoints: 10,
          intervalMs: 5000,
          app: CoreApp.Dashboard,
          targets: [{ refId: 'A' }],
          range: getDefaultTimeRange(),
        } as DataQueryRequest)
      );

      expect(mock.calls[0][0]).toMatchObject({
        headers: expect.not.objectContaining({ Accept: 'text/jsonl' }),
        url: '/apis/query.grafana.app/v0alpha1/namespaces/default/query?ds_type=dummy',
      });
      expect(mockChunkedRequest).not.toHaveBeenCalled();
    });

    it('returns a query error response when a chunked request fails', async () => {
      mockIsQueryServiceCompatible.mockReturnValue(true);
      mockGetObjectValue.mockReturnValue({ types: ['dummy'] });
      mockChunkedRequest.mockReturnValue(
        of({
          data: undefined,
          status: 502,
          statusText: 'Bad Gateway',
          ok: false,
          headers: new Headers(),
          redirected: false,
          type: 'basic',
          url: '/query',
          config: { url: '/query' },
        })
      );

      const { ds } = createMockDatasource();
      const responses = await firstValueFrom(
        ds
          .query({
            maxDataPoints: 10,
            intervalMs: 5000,
            app: CoreApp.Dashboard,
            targets: [{ refId: 'A' }],
            range: getDefaultTimeRange(),
          } as DataQueryRequest)
          .pipe(toArray())
      );

      expect(responses).toEqual([
        expect.objectContaining({
          data: [],
          state: 'Error',
          error: expect.objectContaining({ status: 502, statusText: 'Bad Gateway' }),
        }),
      ]);
    });

    it('falls back to the regular query when a chunked request fails before it delivered anything', async () => {
      mockIsQueryServiceCompatible.mockReturnValue(true);
      mockGetObjectValue.mockReturnValue({ types: ['dummy'] });
      mockChunkedRequest.mockReturnValue(throwError(() => new Error('network down')));

      const { ds, mock } = createMockDatasource();
      await firstValueFrom(
        ds.query({
          maxDataPoints: 10,
          intervalMs: 5000,
          app: CoreApp.Dashboard,
          targets: [{ refId: 'A' }],
          range: getDefaultTimeRange(),
        } as DataQueryRequest)
      );

      expect(mockChunkedRequest).toHaveBeenCalledTimes(1);
      expect(mockChunkedRequest.mock.calls[0][0].headers).toMatchObject({ Accept: 'text/jsonl' });
      expect(mock.calls).toHaveLength(1);
      expect(mock.calls[0][0].headers).not.toHaveProperty('Accept');
      expect(mock.calls[0][0]).toMatchObject({
        url: '/apis/query.grafana.app/v0alpha1/namespaces/default/query?ds_type=dummy',
        method: 'POST',
      });
    });

    it('keeps the one-shot response when the request contains an expression', async () => {
      mockIsQueryServiceCompatible.mockReturnValue(true);
      mockGetObjectValue.mockReturnValue({ types: ['dummy'] });

      const { ds, mock } = createMockDatasource();
      await firstValueFrom(
        ds.query({
          ...chunkedRequest,
          targets: [{ refId: 'A' }, { refId: 'B', datasource: { type: '__expr__' } }],
        })
      );

      expect(mockChunkedRequest).not.toHaveBeenCalled();
      expect(mock.calls[0][0].headers).not.toHaveProperty('Accept');
      expect(mock.calls[0][0].url).toBe(
        '/apis/query.grafana.app/v0alpha1/namespaces/default/query?ds_type=dummy&expression=true'
      );
    });

    it('keeps the one-shot response when the datasource is not query-service compatible', async () => {
      mockIsQueryServiceCompatible.mockReturnValue(false);
      mockGetObjectValue.mockReturnValue({ types: ['dummy'] });

      const { ds, mock } = createMockDatasource();
      await firstValueFrom(ds.query(chunkedRequest));

      expect(mockChunkedRequest).not.toHaveBeenCalled();
      expect(mock.calls[0][0].url).toBe('/api/ds/query?ds_type=dummy');
    });

    it('uses the legacy endpoint when the datasource is not query-service compatible', async () => {
      mockIsQueryServiceCompatible.mockReturnValue(false);
      mockGetBooleanValue.mockReturnValue(true);

      const { ds, mock } = createMockDatasource();

      await firstValueFrom(
        ds.query({
          maxDataPoints: 10,
          intervalMs: 5000,
          targets: [{ refId: 'A' }],
          range: getDefaultTimeRange(),
        } as DataQueryRequest)
      );

      expect(mock.calls[0][0].url).toBe('/api/ds/query?ds_type=dummy');
      expect(mockGetBooleanValue).not.toHaveBeenCalledWith('datasources.querier.newName', false);
    });

    it.each([
      [
        'handle per-query data source references',
        [
          { refId: 'A', datasource: prometheus },
          { refId: 'B', datasource: loki },
        ],
        ['prometheus', 'loki'],
      ],
      ['handle no per-query data source references', [{ refId: 'A' }, { refId: 'B' }], ['dummy', 'dummy']],
      [
        'handle a mix of query and no-query data source references',
        [{ refId: 'A' }, { refId: 'B', datasource: loki }],
        ['dummy', 'loki'],
      ],
      [
        'handle a mix of query and no-query data source references, per-query first',
        [{ refId: 'A', datasource: loki }, { refId: 'B' }],
        ['loki', 'dummy'],
      ],
    ])('%s', async (_, targets, expectedTypes) => {
      const { ds } = createMockDatasource();

      await firstValueFrom(
        ds.query({
          maxDataPoints: 10,
          intervalMs: 5000,
          targets,
          range: getDefaultTimeRange(),
        } as DataQueryRequest)
      );

      const { calls } = mockIsQueryServiceCompatible.mock;
      expect(calls).toHaveLength(1);

      const [datasources, compatibilityFlag] = calls[0];
      expect(mockGetObjectValue).toHaveBeenCalledWith('datasources.querier.fe-allowed-types', { types: [] });
      expect(compatibilityFlag).toEqual({ types: ['prometheus'] });
      expect((datasources as Array<{ type: string }>).map((ds) => ds.type)).toStrictEqual(expectedTypes);
    });
  });
});

const chunkedRequest = {
  maxDataPoints: 10,
  intervalMs: 5000,
  app: CoreApp.Dashboard,
  targets: [{ refId: 'A' }],
  range: getDefaultTimeRange(),
} as DataQueryRequest;

function createMockDatasource(settingsOverrides: Partial<DataSourceInstanceSettings<DataSourceJsonData>> = {}) {
  const settings = {
    name: 'test',
    id: 1234,
    uid: 'abc',
    type: 'dummy',
    jsonData: {},
    ...settingsOverrides,
  } as DataSourceInstanceSettings<DataSourceJsonData>;

  mockDatasourceRequest.mockReset();
  mockDatasourceRequest.mockReturnValue(Promise.resolve({} as FetchResponse));
  mockGetDataSourceInstanceSettings.mockReset().mockImplementation(defaultInstanceSettings);

  const ds = new MyDataSource(settings);
  return { ds, mock: mockDatasourceRequest.mock };
}
