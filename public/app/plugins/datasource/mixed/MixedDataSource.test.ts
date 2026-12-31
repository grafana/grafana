import { waitFor } from '@testing-library/react';
import { lastValueFrom, Observable, Subject } from 'rxjs';
import { getQueryOptions } from 'test/helpers/getQueryOptions';
import { DatasourceSrvMock, MockObservableDataSourceApi } from 'test/mocks/datasource_srv';

import {
  DataSourceApi,
  type DataQueryRequest,
  type DataQueryResponse,
  type DataSourceInstanceSettings,
  type DataSourceRef,
  type PanelData,
  type TestDataSourceResponse,
  LoadingState,
} from '@grafana/data';
import { type DataSourceSrv, setDataSourceSrv, setEchoSrv, setTemplateSrv } from '@grafana/runtime';
import { CustomVariable, SceneFlexLayout, SceneVariableSet } from '@grafana/scenes';

import { Echo } from '../../../core/services/echo/Echo';
import { runRequest } from '../../../features/query/state/runRequest';
import { TemplateSrv } from '../../../features/templating/template_srv';

import { MixedDatasource, MIXED_DATASOURCE_NAME } from './MixedDataSource';

jest.mock('app/core/services/backend_srv');
jest.mock('@grafana/runtime', () => {
  const actual = jest.requireActual('@grafana/runtime');
  return {
    ...actual,
    getDataSourceInstance: jest.fn((ref: DataSourceRef | string) => {
      // Most tests replace the runtime service, so resolve through it when available. A few
      // template-variable tests install a partial service and rely on this mock's defaults.
      const srv = actual.getDataSourceSrv() as DataSourceSrv | undefined;
      return srv && typeof srv.get === 'function' ? srv.get(ref) : datasourceSrv.get(ref);
    }),
  };
});

const defaultDS = new MockObservableDataSourceApi('DefaultDS', [{ data: ['DDD'] }]);
const datasourceSrv = new DatasourceSrvMock(defaultDS, {
  '-- Mixed --': new MockObservableDataSourceApi('mixed'),
  A: new MockObservableDataSourceApi('DSA', [{ data: ['AAAA'] }]),
  B: new MockObservableDataSourceApi('DSB', [{ data: ['BBBB'] }]),
  C: new MockObservableDataSourceApi('DSC', [{ data: ['CCCC'] }]),
  D: new MockObservableDataSourceApi('DSD', [{ data: [] }], undefined, 'syntax error near FROM'),
  E: new MockObservableDataSourceApi('DSE', [{ data: [] }], undefined, 'syntax error near WHERE'),
  Loki: new MockObservableDataSourceApi('Loki', [
    { data: ['A'], key: 'A' },
    { data: ['B'], key: 'B' },
  ]),
});

/**
 * Test-only datasource that emits the given responses and then intentionally never
 * completes, emulating a continuous streaming datasource (e.g. a Loki live/stream query).
 * Like a real streaming source it emits `LoadingState.Streaming` frames.
 */
class MockNeverCompletingDataSourceApi extends DataSourceApi {
  constructor(
    name: string,
    private emissions: DataQueryResponse[]
  ) {
    super({ name } as DataSourceInstanceSettings);
  }

  query(_request: DataQueryRequest): Observable<DataQueryResponse> {
    return new Observable<DataQueryResponse>((observer) => {
      this.emissions.forEach((response) => observer.next(response));
      // Deliberately never calls observer.complete()
    });
  }

  testDatasource(): Promise<TestDataSourceResponse> {
    return Promise.resolve({ message: '', status: '' });
  }
}

/**
 * Test-only datasource backed by a `Subject`, so a test can push responses at arbitrary
 * times (including long after subscription) and observe whether it is still subscribed.
 * Like a real streaming datasource it never completes on its own.
 */
class MockSubjectDataSourceApi extends DataSourceApi {
  constructor(
    name: string,
    public readonly stream: Subject<DataQueryResponse>
  ) {
    super({ name } as DataSourceInstanceSettings);
  }

  query(_request: DataQueryRequest): Observable<DataQueryResponse> {
    return this.stream.asObservable();
  }

  testDatasource(): Promise<TestDataSourceResponse> {
    return Promise.resolve({ message: '', status: '' });
  }
}

function setSrv(datasources?: Record<string, DataSourceApi>) {
  const srv = datasources ? new DatasourceSrvMock(defaultDS, datasources) : datasourceSrv;
  setDataSourceSrv({
    ...srv,
    get: (uid: DataSourceRef) => srv.get(uid),
    getInstanceSettings: jest.fn().mockReturnValue({ meta: {} }),
    getList: jest.fn(),
    reload: jest.fn(),
    registerRuntimeDataSource: jest.fn(),
  });
}

async function waitForSubscription(...streams: Array<Subject<DataQueryResponse>>) {
  await waitFor(() => {
    for (const stream of streams) {
      expect(stream.observed).toBe(true);
    }
  });
}

describe('MixedDatasource', () => {
  beforeEach(() => {
    jest.clearAllMocks();
    setEchoSrv(new Echo());
    setSrv();
    setTemplateSrv(new TemplateSrv());
  });

  describe('with no errors', () => {
    it('direct query should return results', async () => {
      const ds = new MixedDatasource({} as DataSourceInstanceSettings);
      const requestMixed = getQueryOptions({
        targets: [
          { refId: 'QA', datasource: { uid: 'A' } }, // 1
          { refId: 'QB', datasource: { uid: 'B' } }, // 2
          { refId: 'QC', datasource: { uid: 'C' } }, // 3
        ],
      });

      await expect(ds.query(requestMixed)).toEmitValuesWith((results) => {
        expect(results).toHaveLength(4);
        expect(results[3]).toEqual({ ...results[2], state: LoadingState.Done });
        expect(results[0].data).toEqual(['AAAA']);
        expect(results[0].state).toEqual(LoadingState.Streaming);
        expect(results[1].data).toEqual(['BBBB']);
        expect(results[2].data).toEqual(['CCCC']);
        expect(results[2].state).toEqual(LoadingState.Streaming);
      });
    });
  });

  describe('with errors', () => {
    it('direct query should return results', async () => {
      const ds = new MixedDatasource({} as DataSourceInstanceSettings);
      const requestMixed = getQueryOptions({
        targets: [
          { refId: 'QA', datasource: { uid: 'A' } }, // 1
          { refId: 'QD', datasource: { uid: 'D' } }, // 2
          { refId: 'QB', datasource: { uid: 'B' } }, // 3
          { refId: 'QE', datasource: { uid: 'E' } }, // 4
          { refId: 'QC', datasource: { uid: 'C' } }, // 5
        ],
      });

      await expect(ds.query(requestMixed)).toEmitValuesWith((results) => {
        // Failed sources emit their own error packet alongside the healthy data, and the first
        // error is repeated after completion so the panel surfaces it (legacy behaviour).
        expect(results).toHaveLength(6);
        expect(results[0].data).toEqual(['AAAA']);
        expect(results[0].state).toEqual(LoadingState.Streaming);
        expect(results[1].data).toEqual([]);
        expect(results[1].state).toEqual(LoadingState.Error);
        expect(results[1].error).toEqual({ message: 'DSD: syntax error near FROM' });
        expect(results[2].data).toEqual(['BBBB']);
        expect(results[2].state).toEqual(LoadingState.Streaming);
        expect(results[3].data).toEqual([]);
        expect(results[3].state).toEqual(LoadingState.Error);
        expect(results[3].error).toEqual({ message: 'DSE: syntax error near WHERE' });
        expect(results[4].data).toEqual(['CCCC']);
        expect(results[4].state).toEqual(LoadingState.Streaming);
        expect(results[5].data).toEqual([]);
        expect(results[5].state).toEqual(LoadingState.Error);
        expect(results[5].error).toEqual({ message: 'DSD: syntax error near FROM' });
      });
    });
  });

  describe('with multi template variable', () => {
    beforeAll(() => {
      setDataSourceSrv({
        getInstanceSettings() {
          return {};
        },
      } as DataSourceSrv);
    });

    const scene = new SceneFlexLayout({
      children: [],
      $variables: new SceneVariableSet({
        variables: [new CustomVariable({ name: 'ds', value: ['B', 'C'] })],
      }),
    });

    it('should run query for each datasource when there is a multi value template variable', async () => {
      const ds = new MixedDatasource({} as DataSourceInstanceSettings);

      const request = {
        targets: [{ refId: 'AA', datasource: { uid: '$ds' } }],
        scopedVars: {
          __sceneObject: { value: scene },
        },
      } as unknown as DataQueryRequest;

      await expect(ds.query(request)).toEmitValuesWith((results) => {
        expect(results).toHaveLength(3);
        expect(results.at(-1)?.state).toBe(LoadingState.Done);
        expect(results[0].key).toBe('mixed-0-');
        expect(results[0].state).toBe(LoadingState.Streaming);
        expect(results[1].key).toBe('mixed-1-');
        expect(results[1].state).toBe(LoadingState.Streaming);
      });
    });

    it('should set the variable display name from the loaded data source', async () => {
      const ds = new MixedDatasource({} as DataSourceInstanceSettings);
      const querySpyB = jest.spyOn(datasourceSrv['datasources'].B, 'query');
      const querySpyC = jest.spyOn(datasourceSrv['datasources'].C, 'query');

      const request = {
        targets: [{ refId: 'AA', datasource: { uid: '$ds' } }],
        scopedVars: {
          __sceneObject: { value: scene },
        },
      } as unknown as DataQueryRequest;

      await lastValueFrom(ds.query(request));

      expect(querySpyB.mock.calls[0][0].scopedVars.ds).toEqual({ value: 'B', text: 'DSB' });
      expect(querySpyC.mock.calls[0][0].scopedVars.ds).toEqual({ value: 'C', text: 'DSC' });
    });

    it('should run query for picked datasource and template variable datasource', async () => {
      const ds = new MixedDatasource({} as DataSourceInstanceSettings);
      const request = {
        targets: [
          { refId: 'AA', datasource: { uid: '$ds' } },
          { refId: 'BB', datasource: { uid: 'Loki' } },
        ],
        scopedVars: {
          __sceneObject: { value: scene },
        },
      } as unknown as DataQueryRequest;

      await expect(ds.query(request)).toEmitValuesWith((results) => {
        // Responses are forwarded as each source resolves, so only the set of packets is ordered.
        expect(results).toHaveLength(5);
        expect(results.at(-1)?.state).toBe(LoadingState.Done);
        expect(
          results
            .slice(0, -1)
            .map((r) => r.key)
            .sort()
        ).toEqual(['mixed-0-', 'mixed-1-', 'mixed-2-A', 'mixed-2-B']);
        expect(results.slice(0, -1).every((r) => r.state === LoadingState.Streaming)).toBe(true);
      });
    });
  });

  describe('with single value template variable', () => {
    beforeAll(() => {
      setDataSourceSrv({
        getInstanceSettings() {
          return {};
        },
      } as DataSourceSrv);
    });

    const scene = new SceneFlexLayout({
      children: [],
      $variables: new SceneVariableSet({
        variables: [new CustomVariable({ name: 'ds', value: 'B' })],
      }),
    });

    it('should run query for correct datasource', async () => {
      const ds = new MixedDatasource({} as DataSourceInstanceSettings);

      const request = {
        targets: [{ refId: 'AA', datasource: { uid: '$ds' } }],
        scopedVars: {
          __sceneObject: { value: scene },
        },
      } as unknown as DataQueryRequest;

      await expect(ds.query(request)).toEmitValuesWith((results) => {
        expect(results).toHaveLength(2);
        expect(results.at(-1)?.state).toBe(LoadingState.Done);
        expect(results[0].data).toEqual(['BBBB']);
      });
    });
  });

  it('should return both query results from the same data source', async () => {
    const ds = new MixedDatasource({} as DataSourceInstanceSettings);
    const request = {
      targets: [
        { refId: 'A', datasource: { uid: 'Loki' } },
        { refId: 'B', datasource: { uid: 'Loki' } },
        { refId: 'C', datasource: { uid: 'A' } },
      ],
    } as DataQueryRequest;

    await expect(ds.query(request)).toEmitValuesWith((results) => {
      expect(results).toHaveLength(4);
      expect(results.at(-1)?.state).toBe(LoadingState.Done);
      expect(results[0].key).toBe('mixed-0-A');
      expect(results[1].key).toBe('mixed-0-B');
      expect(results[1].state).toBe(LoadingState.Streaming);
      expect(results[2].key).toBe('mixed-1-');
      expect(results[2].state).toBe(LoadingState.Streaming);
    });
  });

  it('should not return the error for the second time', async () => {
    const ds = new MixedDatasource({} as DataSourceInstanceSettings);
    const request = {
      targets: [
        { refId: 'A', datasource: 'Loki' },
        { refId: 'DD', datasource: 'D' },
        { refId: 'C', datasource: 'A' },
      ],
    } as unknown as DataQueryRequest;

    await lastValueFrom(ds.query(request));

    await expect(
      ds.query({
        targets: [
          { refId: 'QA', datasource: { uid: 'A' } },
          { refId: 'QB', datasource: { uid: 'B' } },
        ],
      } as DataQueryRequest)
    ).toEmitValuesWith((results) => {
      expect(results).toHaveLength(3);
      expect(results.at(-1)?.state).toBe(LoadingState.Done);
      expect(results[0].key).toBe('mixed-0-');
      expect(results[1].key).toBe('mixed-1-');
      expect(results[1].state).toBe(LoadingState.Streaming);
    });
  });

  it('should return an error only for the batch whose data source fails to load', async () => {
    const ds = new MixedDatasource({} as DataSourceInstanceSettings);
    const request = {
      targets: [
        { refId: 'QA', datasource: { uid: 'A' } },
        { refId: 'QX', datasource: { uid: 'missing' } },
        { refId: 'QB', datasource: { uid: 'B' } },
      ],
    } as DataQueryRequest;

    await expect(ds.query(request)).toEmitValuesWith((results) => {
      expect(results[0].data).toEqual(['AAAA']);
      expect(results[1].state).toBe(LoadingState.Error);
      expect(results[1].key).toBe('mixed-1-');
      expect(results[1].error?.message).toBe('missing: Unknown Datasource: "missing"');
      expect(results[2].data).toEqual(['BBBB']);
      // The first error is repeated last so the panel shows it.
      expect(results[3].state).toBe(LoadingState.Error);
    });
  });

  it.each([{ uid: MIXED_DATASOURCE_NAME }, { type: 'mixed' }])(
    'should filter out MixedDataSource queries with reference %j',
    async (datasource) => {
      const ds = new MixedDatasource({} as DataSourceInstanceSettings);

      await expect(
        ds.query({
          targets: [{ refId: 'A', datasource }],
        } as DataQueryRequest)
      ).toEmitValuesWith((results) => {
        expect(results).toHaveLength(1);
        expect(results[0].data).toHaveLength(0);
      });
    }
  );

  describe('finite and streaming datasources', () => {
    const mixedRequest = () =>
      getQueryOptions({
        targets: [
          { refId: 'HIST', datasource: { uid: 'HIST' } },
          { refId: 'STREAM', datasource: { uid: 'STREAM' } },
        ],
      });

    it('surfaces historical and streaming data without waiting for the stream to terminate', async () => {
      setSrv({
        HIST: new MockObservableDataSourceApi('Historical', [{ data: ['HISTORICAL'] }]),
        STREAM: new MockNeverCompletingDataSourceApi('Streaming', [
          { data: ['STREAM-1'], state: LoadingState.Streaming },
        ]),
      });

      const ds = new MixedDatasource({} as DataSourceInstanceSettings);
      const received: DataQueryResponse[] = [];
      const subscription = ds.query(mixedRequest()).subscribe((response) => received.push(response));

      await waitFor(() => expect(received).toHaveLength(2));
      subscription.unsubscribe();

      const history = received.find((r) => r.data?.[0] === 'HISTORICAL');
      const streamed = received.find((r) => r.data?.[0] === 'STREAM-1');
      expect(history).toBeDefined();
      expect(history?.state).toBe(LoadingState.Streaming);
      expect(streamed?.state).toBe(LoadingState.Streaming);
    });

    it('returns both datasets when the stream emits before the history resolves', async () => {
      const stream = new Subject<DataQueryResponse>();
      const history = new Subject<DataQueryResponse>();
      setSrv({
        HIST: new MockSubjectDataSourceApi('Historical', history),
        STREAM: new MockSubjectDataSourceApi('Streaming', stream),
      });

      const ds = new MixedDatasource({} as DataSourceInstanceSettings);
      const received: DataQueryResponse[] = [];
      const subscription = ds.query(mixedRequest()).subscribe((response) => received.push(response));

      await waitForSubscription(stream, history);
      stream.next({ data: ['STREAM-FIRST'], state: LoadingState.Streaming });

      // The stream's early frame is available before the finite source resolves.
      expect(received.map((r) => r.data?.[0])).toEqual(['STREAM-FIRST']);

      history.next({ data: ['HISTORICAL'], state: LoadingState.Done });
      history.complete();
      expect(received.map((r) => r.data?.[0])).toEqual(['STREAM-FIRST', 'HISTORICAL']);
      expect(received.map((r) => r.state)).toEqual([LoadingState.Streaming, LoadingState.Streaming]);

      subscription.unsubscribe();
    });

    it('does not wait for a delayed first streaming emission before surfacing historical data', async () => {
      const stream = new Subject<DataQueryResponse>();
      setSrv({
        HIST: new MockObservableDataSourceApi('Historical', [{ data: ['HISTORICAL'] }]),
        STREAM: new MockSubjectDataSourceApi('Streaming', stream),
      });

      const ds = new MixedDatasource({} as DataSourceInstanceSettings);
      const received: DataQueryResponse[] = [];
      const subscription = ds.query(mixedRequest()).subscribe((response) => received.push(response));

      // The streaming datasource has not emitted anything yet.
      await waitForSubscription(stream);
      expect(received.map((r) => r.data?.[0])).toEqual(['HISTORICAL']);

      stream.next({ data: ['STREAM-LATE'], state: LoadingState.Streaming });
      expect(received.map((r) => r.data?.[0])).toEqual(['HISTORICAL', 'STREAM-LATE']);

      subscription.unsubscribe();
    });

    it('forwards frames from multiple continuous streams and keeps them streaming', async () => {
      const stream0 = new Subject<DataQueryResponse>();
      const stream1 = new Subject<DataQueryResponse>();
      setSrv({
        STREAM0: new MockSubjectDataSourceApi('Streaming0', stream0),
        STREAM1: new MockSubjectDataSourceApi('Streaming1', stream1),
      });

      const ds = new MixedDatasource({} as DataSourceInstanceSettings);
      const received: DataQueryResponse[] = [];
      const subscription = ds
        .query(
          getQueryOptions({
            targets: [
              { refId: 'S0', datasource: { uid: 'STREAM0' } },
              { refId: 'S1', datasource: { uid: 'STREAM1' } },
            ],
          })
        )
        .subscribe((response) => received.push(response));

      // Wait for the datasources to resolve and subscribe before pushing frames.
      await waitForSubscription(stream0, stream1);
      stream0.next({ data: ['S0-1'], state: LoadingState.Streaming });
      stream1.next({ data: ['S1-1'], state: LoadingState.Streaming });

      expect(received.map((r) => r.data?.[0])).toEqual(expect.arrayContaining(['S0-1', 'S1-1']));
      // Neither stream has completed, so every frame must stay streaming (never Loading,
      // which would hide the data, and never Done, which would imply completion).
      expect(received.every((r) => r.state === LoadingState.Streaming)).toBe(true);

      subscription.unsubscribe();
      expect(stream0.observed).toBe(false);
      expect(stream1.observed).toBe(false);
    });

    it('isolates a streaming error while still emitting the historical data', async () => {
      const stream = new Subject<DataQueryResponse>();
      setSrv({
        HIST: new MockObservableDataSourceApi('Historical', [{ data: ['HISTORICAL'] }]),
        STREAM: new MockSubjectDataSourceApi('Streaming', stream),
      });

      const ds = new MixedDatasource({} as DataSourceInstanceSettings);
      const received: DataQueryResponse[] = [];
      const subscription = ds.query(mixedRequest()).subscribe((response) => received.push(response));

      await waitForSubscription(stream);
      stream.error(new Error('stream failed'));
      subscription.unsubscribe();

      expect(received.some((r) => r.data?.[0] === 'HISTORICAL')).toBe(true);
      const error = received.find((r) => r.state === LoadingState.Error);
      expect(error?.error?.message).toBe('Streaming: stream failed');
      expect(received.at(-1)?.state).toBe(LoadingState.Error);
    });

    it('keeps a healthy stream running when a finite datasource errors', async () => {
      const stream = new Subject<DataQueryResponse>();
      setSrv({
        BROKEN: new MockObservableDataSourceApi('Broken', undefined, undefined, 'boom'),
        STREAM: new MockSubjectDataSourceApi('Streaming', stream),
      });

      const ds = new MixedDatasource({} as DataSourceInstanceSettings);
      const received: DataQueryResponse[] = [];
      const subscription = ds
        .query(
          getQueryOptions({
            targets: [
              { refId: 'BROKEN', datasource: { uid: 'BROKEN' } },
              { refId: 'STREAM', datasource: { uid: 'STREAM' } },
            ],
          })
        )
        .subscribe((response) => received.push(response));

      await waitForSubscription(stream);
      const error = received.find((r) => r.state === LoadingState.Error);
      expect(error?.error?.message).toBe('Broken: boom');

      stream.next({ data: ['STREAM-AFTER-ERROR'], state: LoadingState.Streaming });

      expect(received.some((r) => r.data?.[0] === 'STREAM-AFTER-ERROR')).toBe(true);
      // The failing source must not have torn down the streaming subscription.
      expect(stream.observed).toBe(true);

      subscription.unsubscribe();
      expect(stream.observed).toBe(false);
    });

    it('unsubscribes from the streaming source when the mixed subscription is cancelled', async () => {
      const stream = new Subject<DataQueryResponse>();
      setSrv({
        HIST: new MockObservableDataSourceApi('Historical', [{ data: ['HISTORICAL'] }]),
        STREAM: new MockSubjectDataSourceApi('Streaming', stream),
      });

      const ds = new MixedDatasource({} as DataSourceInstanceSettings);
      const received: DataQueryResponse[] = [];
      const subscription = ds.query(mixedRequest()).subscribe((response) => received.push(response));

      await waitForSubscription(stream);
      expect(stream.observed).toBe(true);

      subscription.unsubscribe();
      expect(stream.observed).toBe(false);
      expect(received.map((response) => response.state)).toEqual([LoadingState.Streaming]);
    });

    it('cleans up the previous subscription when the query is re-run', async () => {
      const firstStream = new Subject<DataQueryResponse>();
      setSrv({
        HIST: new MockObservableDataSourceApi('Historical', [{ data: ['HISTORICAL'] }]),
        STREAM: new MockSubjectDataSourceApi('Streaming', firstStream),
      });

      const ds = new MixedDatasource({} as DataSourceInstanceSettings);

      const first = ds.query(mixedRequest()).subscribe(() => {});
      await waitForSubscription(firstStream);
      expect(firstStream.observed).toBe(true);

      // A refresh starts a new query and tears the old one down.
      first.unsubscribe();
      const secondStream = new Subject<DataQueryResponse>();
      setSrv({
        HIST: new MockObservableDataSourceApi('Historical', [{ data: ['HISTORICAL'] }]),
        STREAM: new MockSubjectDataSourceApi('Streaming', secondStream),
      });
      const second = ds.query(mixedRequest()).subscribe(() => {});
      await waitForSubscription(secondStream);

      expect(firstStream.observed).toBe(false);
      expect(secondStream.observed).toBe(true);

      second.unsubscribe();
      expect(secondStream.observed).toBe(false);
    });

    it('keeps response keys stable and does not accumulate across repeated stream updates', async () => {
      const stream = new Subject<DataQueryResponse>();
      setSrv({
        HIST: new MockObservableDataSourceApi('Historical', [{ data: ['HISTORICAL'] }]),
        STREAM: new MockSubjectDataSourceApi('Streaming', stream),
      });

      const ds = new MixedDatasource({} as DataSourceInstanceSettings);
      const received: DataQueryResponse[] = [];
      const subscription = ds.query(mixedRequest()).subscribe((response) => received.push(response));

      await waitForSubscription(stream);

      const updates = 50;
      for (let i = 0; i < updates; i++) {
        stream.next({ data: [`STREAM-${i}`], state: LoadingState.Streaming });
      }
      subscription.unsubscribe();

      const streamingResponses = received.filter((r) => r.data?.[0] !== 'HISTORICAL');
      // One forwarded packet per emission — no buffering or batching accumulates frames.
      expect(streamingResponses).toHaveLength(updates);
      // Every streaming frame shares the single stable key for that batch, so `runRequest`
      // replaces rather than appends packets.
      expect(new Set(streamingResponses.map((r) => r.key))).toEqual(new Set(['mixed-1-']));
    });
  });

  describe('downstream response lifecycle', () => {
    it('makes historical frames displayable while a live stream stays open', async () => {
      const stream = new Subject<DataQueryResponse>();
      setSrv({
        HIST: new MockObservableDataSourceApi('Historical', [{ data: ['HISTORICAL'] }]),
        STREAM: new MockSubjectDataSourceApi('Streaming', stream),
      });

      const ds = new MixedDatasource({} as DataSourceInstanceSettings);
      const request = getQueryOptions({
        targets: [
          { refId: 'HIST', datasource: { uid: 'HIST' } },
          { refId: 'STREAM', datasource: { uid: 'STREAM' } },
        ],
      });

      const panelData: PanelData[] = [];
      // SceneQueryRunner only renders a panel once it has carried non-loading data
      // (`_hasFetchedData`). Mirror that gate here to prove the mixed response is renderable
      // while the stream is still open.
      let hasFetchedData = false;
      const subscription = runRequest(ds, request).subscribe((data) => {
        if (data.state !== LoadingState.Loading) {
          hasFetchedData = true;
        }
        panelData.push(data);
      });

      await waitForSubscription(stream);

      expect(hasFetchedData).toBe(true);
      const latest = panelData[panelData.length - 1];
      expect(latest.state).toBe(LoadingState.Streaming);
      expect(latest.series).toContain('HISTORICAL');

      // The stream keeps updating after the history completed, retaining the earlier frames.
      stream.next({ data: ['STREAM-1'], state: LoadingState.Streaming });

      const afterStream = panelData[panelData.length - 1];
      expect(afterStream.state).toBe(LoadingState.Streaming);
      expect(afterStream.series).toEqual(expect.arrayContaining(['HISTORICAL', 'STREAM-1']));

      subscription.unsubscribe();
      expect(stream.observed).toBe(false);
    });

    it('reports an error without discarding a healthy source in the aggregated panel data', async () => {
      setSrv({
        BROKEN: new MockObservableDataSourceApi('Broken', undefined, undefined, 'boom'),
        HEALTHY: new MockObservableDataSourceApi('Healthy', [{ data: ['HEALTHY'] }]),
      });

      const ds = new MixedDatasource({} as DataSourceInstanceSettings);
      const request = getQueryOptions({
        targets: [
          { refId: 'BROKEN', datasource: { uid: 'BROKEN' } },
          { refId: 'HEALTHY', datasource: { uid: 'HEALTHY' } },
        ],
      });

      const panelData: PanelData[] = [];
      const subscription = runRequest(ds, request).subscribe((data) => panelData.push(data));
      await waitFor(() => expect(subscription.closed).toBe(true));
      subscription.unsubscribe();

      const latest = panelData[panelData.length - 1];
      expect(latest.state).toBe(LoadingState.Error);
      expect(latest.error?.message).toBe('Broken: boom');
      // The successful datasource's frame survives the failure of the other.
      expect(latest.series).toContain('HEALTHY');
    });

    it('keeps the combined state Streaming when a delayed history Done arrives while a live stream is open', async () => {
      const stream = new Subject<DataQueryResponse>();
      const history = new Subject<DataQueryResponse>();
      setSrv({
        HIST: new MockSubjectDataSourceApi('Historical', history),
        STREAM: new MockSubjectDataSourceApi('Streaming', stream),
      });

      const ds = new MixedDatasource({} as DataSourceInstanceSettings);
      const request = getQueryOptions({
        targets: [
          { refId: 'HIST', datasource: { uid: 'HIST' } },
          { refId: 'STREAM', datasource: { uid: 'STREAM' } },
        ],
      });

      const states: LoadingState[] = [];
      const seriesSnapshots: string[][] = [];
      const subscription = runRequest(ds, request).subscribe((data) => {
        states.push(data.state);
        seriesSnapshots.push((data.series as unknown as string[]).map(String));
      });

      await waitForSubscription(stream, history);

      stream.next({ data: ['STREAM-1'], state: LoadingState.Streaming });

      expect(states[states.length - 1]).toBe(LoadingState.Streaming);

      // The delayed historical datasource emits its Done packet.
      history.next({ data: ['HISTORICAL'], state: LoadingState.Done });
      history.complete();

      expect(seriesSnapshots[seriesSnapshots.length - 1]).toEqual(expect.arrayContaining(['STREAM-1', 'HISTORICAL']));

      expect(states[states.length - 1]).toBe(LoadingState.Streaming);

      // A new live frame replaces the previous streaming frame and keeps both datasets.
      stream.next({ data: ['STREAM-2'], state: LoadingState.Streaming });
      expect(states[states.length - 1]).toBe(LoadingState.Streaming);
      expect(seriesSnapshots[seriesSnapshots.length - 1]).toEqual(expect.arrayContaining(['STREAM-2', 'HISTORICAL']));

      subscription.unsubscribe();
      expect(stream.observed).toBe(false);
    });
  });

  describe('combined lifecycle states', () => {
    const run = (targets: Array<{ refId: string; uid: string }>) => {
      const ds = new MixedDatasource({} as DataSourceInstanceSettings);
      const request = getQueryOptions({
        targets: targets.map((t) => ({ refId: t.refId, datasource: { uid: t.uid } })),
      });
      const states: LoadingState[] = [];
      const seriesSnapshots: string[][] = [];
      const subscription = runRequest(ds, request).subscribe((data) => {
        states.push(data.state);
        seriesSnapshots.push((data.series as unknown as string[]).map(String));
      });
      return {
        subscription,
        states,
        seriesSnapshots,
        lastState: () => states[states.length - 1],
        lastSeries: () => seriesSnapshots[seriesSnapshots.length - 1],
      };
    };

    it('renders historical data immediately when the live source has not started', async () => {
      const stream = new Subject<DataQueryResponse>();
      setSrv({
        HIST: new MockObservableDataSourceApi('Historical', [{ data: ['HISTORICAL'] }]),
        STREAM: new MockSubjectDataSourceApi('Streaming', stream),
      });

      const r = run([
        { refId: 'HIST', uid: 'HIST' },
        { refId: 'STREAM', uid: 'STREAM' },
      ]);
      await waitForSubscription(stream);

      expect(r.lastState()).toBe(LoadingState.Streaming);
      expect(r.lastSeries()).toContain('HISTORICAL');

      r.subscription.unsubscribe();
      expect(stream.observed).toBe(false);
    });

    it('stays Streaming after a history Done when multiple live sources are open', async () => {
      const stream0 = new Subject<DataQueryResponse>();
      const stream1 = new Subject<DataQueryResponse>();
      const history = new Subject<DataQueryResponse>();
      setSrv({
        HIST: new MockSubjectDataSourceApi('Historical', history),
        STREAM0: new MockSubjectDataSourceApi('Streaming0', stream0),
        STREAM1: new MockSubjectDataSourceApi('Streaming1', stream1),
      });

      const r = run([
        { refId: 'HIST', uid: 'HIST' },
        { refId: 'S0', uid: 'STREAM0' },
        { refId: 'S1', uid: 'STREAM1' },
      ]);
      await waitForSubscription(stream0, stream1, history);

      stream0.next({ data: ['S0-1'], state: LoadingState.Streaming });
      stream1.next({ data: ['S1-1'], state: LoadingState.Streaming });
      expect(r.lastState()).toBe(LoadingState.Streaming);

      // History resolves while both streams remain open.
      history.next({ data: ['HISTORICAL'], state: LoadingState.Done });
      history.complete();
      expect(r.lastState()).toBe(LoadingState.Streaming);
      expect(r.lastSeries()).toEqual(expect.arrayContaining(['S0-1', 'S1-1', 'HISTORICAL']));

      r.subscription.unsubscribe();
      expect(stream0.observed).toBe(false);
      expect(stream1.observed).toBe(false);
    });

    it('preserves Loading both before and after a streaming frame', async () => {
      const stream = new Subject<DataQueryResponse>();
      setSrv({ STREAM: new MockSubjectDataSourceApi('Streaming', stream) });

      const r = run([{ refId: 'STREAM', uid: 'STREAM' }]);
      await waitForSubscription(stream);

      stream.next({ data: ['WARMUP'], state: LoadingState.Loading });
      expect(r.lastState()).toBe(LoadingState.Loading);

      stream.next({ data: ['LIVE'], state: LoadingState.Streaming });
      expect(r.lastState()).toBe(LoadingState.Streaming);

      stream.next({ data: [], state: LoadingState.Loading });
      expect(r.lastState()).toBe(LoadingState.Loading);

      r.subscription.unsubscribe();
      expect(stream.observed).toBe(false);
    });

    it('reports Done when a streaming source genuinely completes', async () => {
      const stream = new Subject<DataQueryResponse>();
      setSrv({
        HIST: new MockObservableDataSourceApi('Historical', [{ data: ['HISTORICAL'] }]),
        STREAM: new MockSubjectDataSourceApi('Streaming', stream),
      });

      const r = run([
        { refId: 'HIST', uid: 'HIST' },
        { refId: 'STREAM', uid: 'STREAM' },
      ]);
      await waitForSubscription(stream);

      stream.next({ data: ['LIVE-1'], state: LoadingState.Streaming });
      expect(r.lastState()).toBe(LoadingState.Streaming);

      // The stream terminates normally; with every source completed the query is done.
      stream.complete();

      expect(r.lastState()).toBe(LoadingState.Done);
      expect(r.lastSeries()).toEqual(expect.arrayContaining(['LIVE-1', 'HISTORICAL']));
    });

    it('renders a fast finite result but waits for the slow source to complete before reporting Done', async () => {
      const fast = new Subject<DataQueryResponse>();
      const slow = new Subject<DataQueryResponse>();
      setSrv({
        A: new MockSubjectDataSourceApi('A', fast),
        B: new MockSubjectDataSourceApi('B', slow),
      });
      const r = run([
        { refId: 'A', uid: 'A' },
        { refId: 'B', uid: 'B' },
      ]);
      await waitForSubscription(fast, slow);

      fast.next({ data: ['FAST'], state: LoadingState.Done });
      fast.complete();
      expect(r.lastSeries()).toEqual(['FAST']);
      expect(r.lastState()).toBe(LoadingState.Streaming);

      slow.next({ data: ['SLOW'] });
      expect(r.lastSeries()).toEqual(['FAST', 'SLOW']);
      expect(r.states).not.toContain(LoadingState.Done);

      slow.complete();
      expect(r.lastState()).toBe(LoadingState.Done);
      expect(r.lastSeries()).toEqual(['FAST', 'SLOW']);
      expect(r.subscription.closed).toBe(true);
    });

    it('completes a finite-only query with terminal Done and all frames retained', async () => {
      setSrv({
        A: new MockObservableDataSourceApi('A', [{ data: ['AAAA'] }]),
        B: new MockObservableDataSourceApi('B', [{ data: ['BBBB'] }]),
      });

      const r = run([
        { refId: 'A', uid: 'A' },
        { refId: 'B', uid: 'B' },
      ]);
      await waitFor(() => expect(r.subscription.closed).toBe(true));

      expect(r.lastState()).toBe(LoadingState.Done);
      expect(r.lastSeries()).toEqual(expect.arrayContaining(['AAAA', 'BBBB']));
      r.subscription.unsubscribe();
    });
  });

  describe('subscription isolation (resubscribing the same observable)', () => {
    /**
     * Datasource whose `query()` hands back a fresh `Subject` on every subscription, so two
     * subscribers of the same Mixed observable each get their own independent stream.
     */
    class PerCallSubjectDataSourceApi extends DataSourceApi {
      public readonly streams: Array<Subject<DataQueryResponse>> = [];

      constructor(name: string) {
        super({ name } as DataSourceInstanceSettings);
      }

      query(_request: DataQueryRequest): Observable<DataQueryResponse> {
        const stream = new Subject<DataQueryResponse>();
        this.streams.push(stream);
        return stream.asObservable();
      }

      testDatasource(): Promise<TestDataSourceResponse> {
        return Promise.resolve({ message: '', status: '' });
      }
    }

    it('does not leak streaming lifecycle between two subscribers of the same observable', async () => {
      const histDS = new PerCallSubjectDataSourceApi('Historical');
      const streamDS = new PerCallSubjectDataSourceApi('Streaming');
      setSrv({ HIST: histDS, STREAM: streamDS });

      const ds = new MixedDatasource({} as DataSourceInstanceSettings);
      const request = getQueryOptions({
        targets: [
          { refId: 'HIST', datasource: { uid: 'HIST' } },
          { refId: 'STREAM', datasource: { uid: 'STREAM' } },
        ],
      });

      // ONE Mixed observable, shared by two independent `runRequest` pipelines that each
      // subscribe to it. This is the exact re-subscription shape under investigation: the two
      // subscribers must not share `MixedDatasource.batchQueries` lifecycle bookkeeping.
      const shared = ds.query(request);
      const wrapper = {
        name: 'SharedMixed',
        uid: 'shared-mixed',
        type: 'mixed',
        meta: {},
        query: () => shared,
      } as unknown as DataSourceApi;

      const aStates: LoadingState[] = [];
      const aSeries: string[][] = [];
      const bStates: LoadingState[] = [];
      const bSeries: string[][] = [];
      const subA = runRequest(wrapper, request).subscribe((d) => {
        aStates.push(d.state);
        aSeries.push((d.series as unknown as string[]).map(String));
      });
      const subB = runRequest(wrapper, request).subscribe((d) => {
        bStates.push(d.state);
        bSeries.push((d.series as unknown as string[]).map(String));
      });

      await waitFor(() => expect(streamDS.streams).toHaveLength(2));
      // Each subscriber created its own inner streams.
      expect(histDS.streams.length).toBe(2);
      expect(streamDS.streams.length).toBe(2);

      // A is the first subscriber, B the second.
      // Subscriber A receives a Streaming packet.
      streamDS.streams[0].next({ data: ['A-LIVE'], state: LoadingState.Streaming });
      expect(aStates[aStates.length - 1]).toBe(LoadingState.Streaming);

      // Subscriber B receives only a historical Done packet (B never emitted Streaming).
      histDS.streams[1].next({ data: ['B-HIST'], state: LoadingState.Done });

      // Subscriber B must not be influenced by subscriber A's streaming lifecycle.
      expect(bStates[bStates.length - 1]).toBe(LoadingState.Streaming);
      expect(bSeries[bSeries.length - 1]).toContain('B-HIST');
      expect(bSeries[bSeries.length - 1]).not.toContain('A-LIVE');

      // Subscriber A completes (all of its sources finish); only A closes.
      streamDS.streams[0].complete();
      histDS.streams[0].complete();
      expect(subA.closed).toBe(true);
      expect(aStates.at(-1)).toBe(LoadingState.Done);
      expect(aSeries.at(-1)).toEqual(['A-LIVE']);
      expect(bStates).not.toContain(LoadingState.Done);
      expect(subB.closed).toBe(false);

      // Subscriber B's subsequent frames remain correct. The new packet uses the same
      // response key as B-HIST, so `runRequest` replaces it (that is the documented
      // key-based aggregation), leaving only the freshest frame for that key.
      histDS.streams[1].next({ data: ['B-HIST-2'], state: LoadingState.Done });
      expect(bStates[bStates.length - 1]).toBe(LoadingState.Streaming);
      expect(bSeries[bSeries.length - 1]).toContain('B-HIST-2');
      expect(bSeries[bSeries.length - 1]).not.toContain('B-HIST');
      expect(bSeries[bSeries.length - 1]).not.toContain('A-LIVE');

      // Subscriber B completes and terminates cleanly.
      histDS.streams[1].complete();
      streamDS.streams[1].complete();
      const bTerminal = bStates[bStates.length - 1];
      expect(bTerminal).toBe(LoadingState.Done);
      expect(subB.closed).toBe(true);

      subA.unsubscribe();
      subB.unsubscribe();
    });
  });
});
