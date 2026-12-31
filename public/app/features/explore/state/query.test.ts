import { snakeCase } from 'lodash';
import { EMPTY, firstValueFrom, interval, lastValueFrom, Observable, of, throwError } from 'rxjs';
import { thunkTester } from 'test/core/thunk/thunkTester';
import { assertIsDefined } from 'test/helpers/asserts';

import {
  AbstractLabelOperator,
  type DataFrame,
  type DataQueryRequest,
  type DataQueryResponse,
  type DataSourceApi,
  type DataSourceJsonData,
  type DataSourcePluginMeta,
  type DataSourceWithQueryExportSupport,
  type DataSourceWithQueryImportSupport,
  type DataSourceWithSupplementaryQueriesSupport,
  LoadingState,
  type LogRowModel,
  MutableDataFrame,
  type RawTimeRange,
  SupplementaryQueryType,
} from '@grafana/data';
import { type DataQuery, type DataSourceRef } from '@grafana/schema';
import config from 'app/core/config';
import { dataFrameToLogsModel, queryLogsSample, queryLogsVolume } from 'app/features/logs/logsModel';
import { LokiQueryDirection, SupportingQueryType } from 'app/features/loki-helpers/types';
import { type ExploreItemState } from 'app/types/explore';
import { type StoreState, type ThunkDispatch } from 'app/types/store';

import { reducerTester } from '../../../../test/core/redux/reducerTester';
import * as richHistory from '../../../core/utils/richHistory';
import { configureStore } from '../../../store/configureStore';
import { setTimeSrv, type TimeSrv } from '../../dashboard/services/TimeSrv';
import { makeLogs } from '../mocks/makeLogs';
import { supplementaryQueryTypes } from '../utils/supplementaryQueries';

import { saveCorrelationsAction } from './explorePane';
import {
  addQueryRowAction,
  addResultsToCache,
  cancelQueries,
  cancelQueriesAction,
  cleanSupplementaryQueryAction,
  clearCache,
  importQueries,
  includeAdditionalLogs,
  queryReducer,
  runLoadMoreLogsQueries,
  runQueries,
  scanStartAction,
  scanStopAction,
  setSupplementaryQueryEnabled,
  addQueryRow,
  cleanSupplementaryQueryDataProviderAction,
  clearLogs,
  queryStreamUpdatedAction,
  type QueryEndedPayload,
  changeQueries,
} from './query';
import { createDefaultInitialState } from './testHelpers';
import * as queryStateUtils from './utils';
import { makeExplorePaneState } from './utils';

jest.mock('app/features/logs/logsModel');

jest.mock('../../../core/utils/richHistory', () => {
  const actual = jest.requireActual('../../../core/utils/richHistory');
  return jest.requireActual('test/helpers/partialMock').partialMock(actual, {
    addToRichHistory: jest.fn((...args) => actual.addToRichHistory(...args)),
  });
});

jest.mock('./utils', () => {
  const actual = jest.requireActual('./utils');
  return jest.requireActual('test/helpers/partialMock').partialMock(actual, {
    getCorrelationsData: jest.fn((...args) => actual.getCorrelationsData(...args)),
  });
});

const { testRange, defaultInitialState } = createDefaultInitialState();

const exploreId = 'left';
const cleanUpMock = jest.fn();
const datasources: DataSourceApi[] = [
  {
    name: 'testDs',
    type: 'postgres',
    uid: 'ds1',
    getRef: () => {
      return { type: 'postgres', uid: 'ds1' };
    },
    filterQuery: (query: DataQuery) => {
      return query.key === 'true';
    },
  } as DataSourceApi<DataQuery, DataSourceJsonData, {}>,
  {
    name: 'testDs2',
    type: 'mysql',
    uid: 'ds2',
    getRef: () => {
      return { type: 'mysql', uid: 'ds2' };
    },
  } as DataSourceApi<DataQuery, DataSourceJsonData, {}>,
  {
    name: 'promA',
    type: 'prometheus',
    uid: 'prom-a',
    meta: { id: 'prometheus' } as DataSourcePluginMeta,
    getRef: () => {
      return { type: 'prometheus', uid: 'prom-a' };
    },
  } as DataSourceApi<DataQuery, DataSourceJsonData, {}>,
  {
    name: 'promB',
    type: 'prometheus',
    uid: 'prom-b',
    meta: { id: 'prometheus' } as DataSourcePluginMeta,
    getRef: () => {
      return { type: 'prometheus', uid: 'prom-b' };
    },
  } as DataSourceApi<DataQuery, DataSourceJsonData, {}>,
];

jest.mock('app/features/dashboard/services/TimeSrv', () => ({
  ...jest.requireActual('app/features/dashboard/services/TimeSrv'),
  getTimeSrv: () => ({
    init: jest.fn(),
    timeRange: jest.fn().mockReturnValue({}),
  }),
}));

jest.mock('@grafana/runtime', () => ({
  ...jest.requireActual('@grafana/runtime'),
  getTemplateSrv: () => ({
    updateTimeRange: jest.fn(),
  }),
  getDataSourceSrv: () => {
    return {
      get: (ref?: DataSourceRef | string) => {
        if (!ref) {
          return datasources[0];
        }

        return (
          datasources.find((ds) => (typeof ref === 'string' ? ds.uid === ref : ds.uid === ref.uid)) || datasources[0]
        );
      },
    };
  },
  getDataSourceInstance: (ref?: DataSourceRef | string) => {
    if (!ref) {
      return Promise.resolve(datasources[0]);
    }

    return Promise.resolve(
      datasources.find((ds) => (typeof ref === 'string' ? ds.uid === ref : ds.uid === ref.uid)) || datasources[0]
    );
  },
}));

function setupQueryResponse(state: StoreState) {
  const leftDatasourceInstance = assertIsDefined(state.explore.panes.left!.datasourceInstance);

  jest.mocked(leftDatasourceInstance.query).mockReturnValueOnce(
    of({
      error: { message: 'test error' },
      data: [
        new MutableDataFrame({
          fields: [{ name: 'test', values: [] }],
          meta: {
            preferredVisualisationType: 'graph',
          },
        }),
      ],
    } as DataQueryResponse)
  );
}

async function setupStore(queries: DataQuery[], datasourceInstance: Partial<DataSourceApi>) {
  let dispatch: ThunkDispatch, getState: () => StoreState;

  const store: { dispatch: ThunkDispatch; getState: () => StoreState } = configureStore({
    ...defaultInitialState,
    explore: {
      panes: {
        [exploreId]: {
          ...defaultInitialState.explore.panes[exploreId],
          queries: queries,
          datasourceInstance: datasourceInstance,
        },
      },
    },
  } as unknown as Partial<StoreState>);

  dispatch = store.dispatch;
  getState = store.getState;

  setupQueryResponse(getState());

  await dispatch(addQueryRow(exploreId, 1));

  return getState;
}

describe('runQueries', () => {
  const setupTests = () => {
    setTimeSrv({ init() {} } as unknown as TimeSrv);
    return configureStore({
      ...defaultInitialState,
    } as unknown as Partial<StoreState>);
  };

  beforeEach(() => {
    config.queryHistoryEnabled = false;
    jest.clearAllMocks();
    jest.useRealTimers();
  });

  it('should pass dataFrames to state even if there is error in response', async () => {
    const { dispatch, getState } = setupTests();
    setupQueryResponse(getState());

    await dispatch(saveCorrelationsAction({ exploreId: 'left', correlations: [] }));
    await dispatch(runQueries({ exploreId: 'left' }));
    expect(getState().explore.panes.left!.showMetrics).toBeTruthy();
    expect(getState().explore.panes.left!.graphResult).toBeDefined();
  });

  it('should modify the request-id for all supplementary queries', async () => {
    const { dispatch, getState } = setupTests();
    setupQueryResponse(getState());
    dispatch(saveCorrelationsAction({ exploreId: 'left', correlations: [] }));
    await dispatch(runQueries({ exploreId: 'left' }));

    const state = getState().explore.panes.left!;
    expect(state.queryResponse.request?.requestId).toBe('explore_left');
    const datasource = state.datasourceInstance as unknown as DataSourceWithSupplementaryQueriesSupport<DataQuery>;
    for (const type of supplementaryQueryTypes) {
      expect(datasource.getDataProvider).toHaveBeenCalledWith(
        type,
        expect.objectContaining({
          requestId: `explore_left_${snakeCase(type)}_0`,
        })
      );
    }
  });

  it('should set state to done if query completes without emitting', async () => {
    jest.useFakeTimers();
    const { dispatch, getState } = setupTests();
    const leftDatasourceInstance = assertIsDefined(getState().explore.panes.left!.datasourceInstance);
    jest.mocked(leftDatasourceInstance.query).mockReturnValueOnce(EMPTY);
    await dispatch(saveCorrelationsAction({ exploreId: 'left', correlations: [] }));
    await dispatch(runQueries({ exploreId: 'left' }));
    await jest.advanceTimersByTimeAsync(500);
    expect(getState().explore.panes.left!.queryResponse.state).toBe(LoadingState.Done);
  });

  it('shows results only after correlations are loaded', async () => {
    jest.useFakeTimers();
    const { dispatch, getState } = setupTests();
    setupQueryResponse(getState());
    await dispatch(runQueries({ exploreId: 'left' }));
    expect(getState().explore.panes.left!.graphResult).not.toBeDefined();
    await dispatch(saveCorrelationsAction({ exploreId: 'left', correlations: [] }));
    await jest.advanceTimersByTimeAsync(500);
    expect(getState().explore.panes.left!.graphResult).toBeDefined();
  });

  it('should add history items to both local and remote storage with the flag enabled', async () => {
    config.queryHistoryEnabled = true;
    const { dispatch } = setupTests();
    jest.mocked(richHistory.addToRichHistory).mockClear();
    await dispatch(runQueries({ exploreId: 'left' }));
    expect((richHistory.addToRichHistory as jest.Mock).mock.calls).toHaveLength(2);
    expect((richHistory.addToRichHistory as jest.Mock).mock.calls[0][0].localOverride).toBeTruthy();
    expect((richHistory.addToRichHistory as jest.Mock).mock.calls[1][0].localOverride).toBeFalsy();
  });

  it('should add history items to local storage only with the flag disabled', async () => {
    const { dispatch } = setupTests();
    jest.mocked(richHistory.addToRichHistory).mockClear();
    await dispatch(runQueries({ exploreId: 'left' }));
    expect((richHistory.addToRichHistory as jest.Mock).mock.calls).toHaveLength(1);
    expect((richHistory.addToRichHistory as jest.Mock).mock.calls[0][0].localOverride).toBeTruthy();
  });

  /* the next two tests are for ensuring the query datasource's filterQuery function stops queries
    from being saved to rich history. We do that by setting a fake datasource in this test (datasources[0])
    to filter queries off their key value

    datasources[1] does not have filterQuery defined
  */
  it('with filterQuery defined, should not save filtered out queries to history', async () => {
    const { dispatch } = configureStore({
      ...defaultInitialState,
      explore: {
        panes: {
          left: {
            ...defaultInitialState.explore.panes.left,
            datasourceInstance: datasources[0],
            queries: [
              { refId: 'A', key: 'false' },
              { refId: 'B', key: 'true' },
            ],
          },
        },
      },
    } as unknown as Partial<StoreState>);
    jest.mocked(richHistory.addToRichHistory).mockClear();
    await dispatch(runQueries({ exploreId: 'left' }));
    const calls = (richHistory.addToRichHistory as jest.Mock).mock.calls;
    expect(calls).toHaveLength(1);
    expect(calls[0][0].queries).toHaveLength(1);
    expect(calls[0][0].queries[0].refId).toEqual('B');
  });

  it('with filterQuery not defined, all queries are saved', async () => {
    const { dispatch } = configureStore({
      ...defaultInitialState,
      explore: {
        panes: {
          left: {
            ...defaultInitialState.explore.panes.left,
            datasourceInstance: datasources[1],
            queries: [{ refId: 'A' }, { refId: 'B' }],
          },
        },
      },
    } as unknown as Partial<StoreState>);
    jest.mocked(richHistory.addToRichHistory).mockClear();
    await dispatch(runQueries({ exploreId: 'left' }));
    const calls = (richHistory.addToRichHistory as jest.Mock).mock.calls;
    expect(calls).toHaveLength(1);
    expect(calls[0][0].queries).toHaveLength(2);
  });
});

describe('runLoadMoreLogsQueries', () => {
  const logQuery = { refId: 'A', expr: '{job="varlogs"}' };
  const metricQuery = { refId: 'B', expr: 'count_over_time({job="varlogs"}[1m])' };

  function setup(logsFrames: Array<{ refId: string }> = [{ refId: 'A' }]) {
    const query = jest.fn().mockReturnValue(of({ data: [], state: LoadingState.Loading }));
    const { dispatch, getState } = configureStore({
      ...defaultInitialState,
      explore: {
        panes: {
          left: {
            ...defaultInitialState.explore.panes.left,
            correlations: [],
            datasourceInstance: {
              name: 'loki',
              type: 'loki',
              uid: 'loki-uid',
              query,
              getRef: () => ({ type: 'loki', uid: 'loki-uid' }),
              meta: { id: 'loki' },
            },
            queryResponse: {
              state: LoadingState.Done,
              // Needed so processQueryResponse's main branch runs, not its `!request` short-circuit.
              request: { intervalMs: 1000 },
              series: [],
              logsFrames,
              traceFrames: [],
              nodeGraphFrames: [],
              flameGraphFrames: [],
              rawPrometheusFrames: [],
              customFrames: [],
              logsResult: {
                hasUniqueLabels: false,
                rows: [],
                queries: [logQuery, metricQuery],
              },
            },
          },
        },
      },
    } as unknown as Partial<StoreState>);

    return { dispatch, getState, query };
  }

  it.each([
    {
      name: 'the older-logs endNs bound',
      range: { from: 1_000, to: 20_000, endNs: '20000000010' },
      nanoseconds: { endNs: '20000000010', direction: LokiQueryDirection.Backward },
    },
    {
      name: 'the newer-logs startNs bound',
      range: { from: 40_000, to: 100_000, startNs: '40000000001' },
      nanoseconds: { startNs: '40000000001', direction: LokiQueryDirection.Forward },
    },
    {
      name: 'no nanosecond bound',
      range: { from: 1_000, to: 20_000 },
      nanoseconds: {},
    },
  ])('sends only the log query with $name', async ({ range, nanoseconds }) => {
    const { dispatch, getState, query } = setup();

    await dispatch(runLoadMoreLogsQueries({ exploreId: 'left', absoluteRange: range }));

    expect(query).toHaveBeenCalledTimes(1);
    const request = query.mock.calls[0][0];
    expect(request.targets).toEqual([
      {
        refId: 'A',
        expr: '{job="varlogs"}',
        datasource: { type: 'loki', uid: 'loki-uid' },
        supportingQueryType: SupportingQueryType.InfiniteScroll,
        ...nanoseconds,
      },
    ]);
    expect(request.range.from.valueOf()).toBe(range.from);
    expect(request.range.to.valueOf()).toBe(range.to);
    expect(getState().explore.panes.left!.queryResponse.state).toBe(LoadingState.Done);
  });

  it('does not query when there are no log frames', async () => {
    const { dispatch, getState, query } = setup([]);

    await dispatch(runLoadMoreLogsQueries({ exploreId: 'left', absoluteRange: { from: 1_000, to: 20_000 } }));

    expect(query).not.toHaveBeenCalled();
    expect(getState().explore.panes.left!.queryResponse.state).toBe(LoadingState.Done);
  });

  it('merges a real Done response into the existing series', async () => {
    const newFrame = { refId: 'A', fields: [], length: 0, meta: { preferredVisualisationType: 'logs' } };
    const { dispatch, getState, query } = setup();
    query.mockReturnValue(of({ data: [newFrame], state: LoadingState.Done }));

    // next() dispatches asynchronously - let the pipeline settle before asserting on the dispatched result.
    await dispatch(runLoadMoreLogsQueries({ exploreId: 'left', absoluteRange: { from: 1_000, to: 20_000 } }));
    await new Promise((resolve) => setTimeout(resolve, 0));

    expect(getState().explore.panes.left!.queryResponse.series).toEqual([newFrame]);
    expect(getState().explore.panes.left!.queryResponse.state).toBe(LoadingState.Done);
    expect(getState().explore.panes.left!.logsResultChangeSource).toBe('loadMore');
  });

  it('rebuilds the merged logs result from all queries, with deduplication', async () => {
    const newFrame = { refId: 'A', fields: [], length: 0, meta: { preferredVisualisationType: 'logs' } };
    const { dispatch, query } = setup();
    query.mockReturnValue(of({ data: [newFrame], state: LoadingState.Done }));

    await dispatch(runLoadMoreLogsQueries({ exploreId: 'left', absoluteRange: { from: 1_000, to: 20_000 } }));
    await new Promise((resolve) => setTimeout(resolve, 0));

    // All of logsResult's queries, not just the log queries sent with the request.
    const [, , , queries, deduplicate] = jest.mocked(dataFrameToLogsModel).mock.calls.at(-1)!;
    expect(queries).toEqual([logQuery, metricQuery]);
    expect(deduplicate).toBe(true);
  });
});

describe('includeAdditionalLogs', () => {
  function setup() {
    return configureStore({
      ...defaultInitialState,
      explore: {
        panes: {
          left: {
            ...defaultInitialState.explore.panes.left,
            correlations: [],
            queryResponse: {
              state: LoadingState.Done,
              series: [],
              logsFrames: [{ refId: 'A' }],
              logsResult: {
                hasUniqueLabels: false,
                rows: [],
                queries: [{ refId: 'A', expr: '{job="varlogs"}' }],
              },
            },
          },
        },
      },
    } as unknown as Partial<StoreState>);
  }

  // dataFrameToLogsModel is auto-mocked file-wide; these tests control its return value directly.
  const stubLogsFrame = { refId: 'A', fields: [], length: 0, meta: { preferredVisualisationType: 'logs' as const } };
  // The merge delta is computed by row identity (rowId), so fixtures need distinct ids, not interchangeable blank rows.
  const mockRow = (rowId: string): LogRowModel => ({ dataFrame: { refId: 'A' }, rowId }) as unknown as LogRowModel;
  const baselineRows = [mockRow('baseline-0'), mockRow('baseline-1')];

  function setupWithBaseline() {
    // Shared by reference between the pane's top-level field and queryResponse, matching a real dispatch.
    const logsResult = {
      hasUniqueLabels: false,
      rows: baselineRows,
      queries: [{ refId: 'A', expr: '{job="varlogs"}' }],
      visibleRange: { from: 100_000, to: 400_000 },
      bucketSize: 1000,
    };
    return configureStore({
      ...defaultInitialState,
      explore: {
        panes: {
          left: {
            ...defaultInitialState.explore.panes.left,
            correlations: [],
            includedAdditionalLogsCount: 0,
            logsResult,
            queryResponse: {
              state: LoadingState.Done,
              request: { intervalMs: 1000 },
              series: [stubLogsFrame],
              logsFrames: [{ refId: 'A' }],
              logsResult,
            },
          },
        },
      },
    } as unknown as Partial<StoreState>);
  }

  afterEach(() => {
    jest.mocked(dataFrameToLogsModel).mockReset();
  });

  it('merges externally-sourced frames into the existing series', async () => {
    const { dispatch, getState } = setupWithBaseline();
    jest.mocked(dataFrameToLogsModel).mockReturnValueOnce({
      hasUniqueLabels: false,
      rows: [...baselineRows, mockRow('new-1')],
      meta: [],
      series: [],
      queries: [],
    });

    const result = await firstValueFrom(
      dispatch(includeAdditionalLogs({ exploreId: 'left', frames$: of([stubLogsFrame]) }))
    );

    expect(result).toEqual({ status: 'success', addedUniqueLogs: 1, totalUniqueLogs: 1 });
    // Confirms the thunk actually dispatched (not just combinePanelData's in-place series mutation).
    const { logsResult, logsResultChangeSource, includedAdditionalLogsCount } = getState().explore.panes.left!;
    expect(logsResultChangeSource).toBe('includeAdditionalLogs');
    expect(includedAdditionalLogsCount).toBe(1);
    expect(logsResult!.rows.length).toBe(3);
  });

  it('freezes visibleRange/bucketSize from before the merge, regardless of what the merged result recomputes', async () => {
    const { dispatch, getState } = setupWithBaseline();

    // Deliberately different from the baseline - proves this recompute gets overridden by the pre-merge values.
    jest.mocked(dataFrameToLogsModel).mockReturnValueOnce({
      hasUniqueLabels: false,
      rows: [...baselineRows, mockRow('new-1'), mockRow('new-2')],
      meta: [],
      series: [],
      queries: [],
      visibleRange: { from: -1_000_000_000, to: 5_000_000_000 },
      bucketSize: 999,
    });

    await firstValueFrom(dispatch(includeAdditionalLogs({ exploreId: 'left', frames$: of([stubLogsFrame]) })));

    const { logsResult, includedAdditionalLogsCount, logsResultChangeSource } = getState().explore.panes.left!;
    expect(logsResult!.rows.length).toBe(4);
    expect(logsResult!.visibleRange).toEqual({ from: 100_000, to: 400_000 });
    expect(logsResult!.bucketSize).toBe(1000);
    expect(includedAdditionalLogsCount).toBe(2);
    expect(logsResultChangeSource).toBe('includeAdditionalLogs');
  });

  it('skips dispatching entirely when an include adds no new unique rows', async () => {
    const { dispatch, getState } = setupWithBaseline();
    const logsResultBefore = getState().explore.panes.left!.logsResult;
    // Simulates the merge's own dedup dropping every row in the included frame as a duplicate.
    jest.mocked(dataFrameToLogsModel).mockReturnValueOnce({
      hasUniqueLabels: false,
      rows: baselineRows,
      meta: [],
      series: [],
      queries: [],
    });

    const result = await firstValueFrom(
      dispatch(includeAdditionalLogs({ exploreId: 'left', frames$: of([stubLogsFrame]) }))
    );

    expect(result).toEqual({ status: 'success', addedUniqueLogs: 0, totalUniqueLogs: 0 });
    const { logsResult, includedAdditionalLogsCount } = getState().explore.panes.left!;
    // Same object reference as before - nothing was dispatched, so logsResult never got a needless new identity.
    expect(logsResult).toBe(logsResultBefore);
    expect(includedAdditionalLogsCount).toBe(0);
  });

  it('accumulates includedAdditionalLogsCount correctly across two sequential includes', async () => {
    const { dispatch, getState } = setupWithBaseline();
    const firstMergeRows = [...baselineRows, mockRow('a-1'), mockRow('a-2'), mockRow('a-3')];
    jest.mocked(dataFrameToLogsModel).mockReturnValueOnce({
      hasUniqueLabels: false,
      rows: firstMergeRows,
      meta: [],
      series: [],
      queries: [],
    });
    await firstValueFrom(dispatch(includeAdditionalLogs({ exploreId: 'left', frames$: of([stubLogsFrame]) })));

    // A second include, now merging on top of the first merge's own (already-larger) result.
    jest.mocked(dataFrameToLogsModel).mockReturnValueOnce({
      hasUniqueLabels: false,
      rows: [...firstMergeRows, mockRow('b-1'), mockRow('b-2'), mockRow('b-3'), mockRow('b-4')],
      meta: [],
      series: [],
      queries: [],
    });
    const result = await firstValueFrom(
      dispatch(includeAdditionalLogs({ exploreId: 'left', frames$: of([stubLogsFrame]) }))
    );

    expect(result).toEqual({ status: 'success', addedUniqueLogs: 4, totalUniqueLogs: 7 });
    expect(getState().explore.panes.left!.includedAdditionalLogsCount).toBe(7);
  });

  function setupWithQueryResponse(queryResponse: Record<string, unknown>) {
    const { dispatch, getState } = configureStore({
      ...defaultInitialState,
      explore: {
        panes: {
          left: {
            ...defaultInitialState.explore.panes.left,
            correlations: [],
            queryResponse: { series: [], logsFrames: [], ...queryResponse },
          },
        },
      },
    } as unknown as Partial<StoreState>);
    return { dispatch, getState };
  }

  const logsResult = { hasUniqueLabels: false, rows: [], queries: [{ refId: 'A' }] };

  it.each([LoadingState.Loading, LoadingState.Streaming])(
    'cancels instead of merging while a query or load-more is in flight (%s)',
    async (state) => {
      const { dispatch, getState } = setupWithQueryResponse({ state, logsResult });
      const before = getState().explore.panes.left!.queryResponse;

      const result = await lastValueFrom(dispatch(includeAdditionalLogs({ exploreId: 'left', frames$: of([]) })));

      expect(result).toEqual({ status: 'cancelled' });
      expect(getState().explore.panes.left!.queryResponse).toBe(before);
    }
  );

  it('cancels when there is no logs result to merge into', async () => {
    const { dispatch } = setupWithQueryResponse({ state: LoadingState.Done, logsResult: null });

    const result = await lastValueFrom(dispatch(includeAdditionalLogs({ exploreId: 'left', frames$: of([]) })));

    expect(result).toEqual({ status: 'cancelled' });
  });

  it('cancels instead of overwriting when the logs result is replaced while merging', async () => {
    const { dispatch, getState } = setupWithBaseline();
    const replacement = { hasUniqueLabels: false, rows: [mockRow('fresh-query-0')], queries: [] };
    jest.mocked(dataFrameToLogsModel).mockImplementationOnce(() => {
      // A new query result lands while the include is still merging.
      dispatch(
        queryStreamUpdatedAction({
          exploreId: 'left',
          response: {
            ...getState().explore.panes.left!.queryResponse,
            logsResult: replacement,
            traceFrames: [],
            nodeGraphFrames: [],
            rawPrometheusFrames: [],
            flameGraphFrames: [],
          } as unknown as QueryEndedPayload['response'],
        })
      );
      return { hasUniqueLabels: false, rows: [...baselineRows, mockRow('new-1')], meta: [], series: [], queries: [] };
    });

    const result = await firstValueFrom(
      dispatch(includeAdditionalLogs({ exploreId: 'left', frames$: of([stubLogsFrame]) }))
    );

    expect(result).toEqual({ status: 'cancelled' });
    expect(getState().explore.panes.left!.queryResponse.logsResult).toBe(replacement);
    expect(getState().explore.panes.left!.includedAdditionalLogsCount).toBe(0);
  });

  it('merges the included frames with deduplication against the current rows', async () => {
    const { dispatch } = setupWithBaseline();
    jest.mocked(dataFrameToLogsModel).mockReturnValueOnce({
      hasUniqueLabels: false,
      rows: [...baselineRows, mockRow('new-1')],
      meta: [],
      series: [],
      queries: [],
    });

    await firstValueFrom(dispatch(includeAdditionalLogs({ exploreId: 'left', frames$: of([stubLogsFrame]) })));

    const [, , , queries, deduplicate] = jest.mocked(dataFrameToLogsModel).mock.calls.at(-1)!;
    expect(queries).toEqual([{ refId: 'A', expr: '{job="varlogs"}' }]);
    expect(deduplicate).toBe(true);
  });

  it('skips dispatching when the merged frames contain no log-type frame at all', async () => {
    const { dispatch, getState } = setup();
    const nonLogFrame = { refId: 'A', fields: [], length: 0, meta: { preferredVisualisationType: 'trace' as const } };

    const result = await firstValueFrom(
      dispatch(includeAdditionalLogs({ exploreId: 'left', frames$: of([nonLogFrame]) }))
    );

    expect(result).toEqual({ status: 'success', addedUniqueLogs: 0, totalUniqueLogs: 0 });
    expect(getState().explore.panes.left!.includedAdditionalLogsCount).toBeFalsy();
  });

  it.each([
    {
      name: 'frames$ errors',
      message: 'fetch failed',
      arrangeFrames$: () => throwError(() => new Error('fetch failed')),
    },
    {
      name: 'getCorrelationsData rejects',
      message: 'correlations setup failed',
      arrangeFrames$: () => {
        jest.mocked(queryStateUtils.getCorrelationsData).mockRejectedValueOnce(new Error('correlations setup failed'));
        return of([stubLogsFrame]);
      },
    },
    {
      name: 'the merge throws',
      message: 'boom',
      arrangeFrames$: () => {
        jest.mocked(dataFrameToLogsModel).mockImplementationOnce(() => {
          throw new Error('boom');
        });
        return of([stubLogsFrame]);
      },
    },
  ])('passes the error to the caller, without notifying, when $name', async ({ message, arrangeFrames$ }) => {
    const { dispatch, getState } = setupWithBaseline();

    await expect(
      firstValueFrom(dispatch(includeAdditionalLogs({ exploreId: 'left', frames$: arrangeFrames$() })))
    ).rejects.toThrow(message);

    expect(Object.values(getState().appNotifications.byId)).toEqual([]);
  });

  it('does not subscribe to frames$ until its own result is subscribed', () => {
    const { dispatch } = setupWithBaseline();
    const subscribeToFrames = jest.fn();

    const result$ = dispatch(
      includeAdditionalLogs({ exploreId: 'left', frames$: new Observable<DataFrame[]>(subscribeToFrames) })
    );
    expect(subscribeToFrames).not.toHaveBeenCalled();

    const subscription = result$.subscribe();
    expect(subscribeToFrames).toHaveBeenCalledTimes(1);
    subscription.unsubscribe();
  });

  it('unsubscribes frames$ when its result is unsubscribed', () => {
    const { dispatch } = setupWithBaseline();
    const teardownFrames = jest.fn();

    const subscription = dispatch(
      includeAdditionalLogs({ exploreId: 'left', frames$: new Observable<DataFrame[]>(() => teardownFrames) })
    ).subscribe();
    subscription.unsubscribe();

    expect(teardownFrames).toHaveBeenCalledTimes(1);
  });
});

describe('includeAdditionalLogs / queryStreamUpdatedAction reducer', () => {
  const logsUpdate = (
    rowCount: number,
    payload: Pick<QueryEndedPayload, 'includedAdditionalLogsDelta' | 'logsResultChangeSource'> = {}
  ) =>
    queryStreamUpdatedAction({
      exploreId: 'left',
      response: {
        request: { intervalMs: 1000 },
        logsResult: { hasUniqueLabels: false, rows: new Array(rowCount).fill({}), queries: [] },
        traceFrames: [],
        nodeGraphFrames: [],
        rawPrometheusFrames: [],
        flameGraphFrames: [],
      } as unknown as QueryEndedPayload['response'],
      ...payload,
    });

  it('keeps includedAdditionalLogsCount on a loadMore update', () => {
    reducerTester<ExploreItemState>()
      .givenReducer(queryReducer, {
        ...makeExplorePaneState(),
        includedAdditionalLogsCount: 3,
      } as unknown as ExploreItemState)
      .whenActionIsDispatched(logsUpdate(20, { logsResultChangeSource: 'loadMore' }))
      .thenStatePredicateShouldEqual((state) => state.includedAdditionalLogsCount === 3);
  });

  it('counts includes on both sides of a loadMore', () => {
    reducerTester<ExploreItemState>()
      .givenReducer(queryReducer, {
        ...makeExplorePaneState(),
        includedAdditionalLogsCount: 0,
      } as unknown as ExploreItemState)
      .whenActionIsDispatched(
        logsUpdate(1100, { includedAdditionalLogsDelta: 100, logsResultChangeSource: 'includeAdditionalLogs' })
      )
      .whenActionIsDispatched(logsUpdate(2100, { logsResultChangeSource: 'loadMore' }))
      .whenActionIsDispatched(
        logsUpdate(2200, { includedAdditionalLogsDelta: 100, logsResultChangeSource: 'includeAdditionalLogs' })
      )
      .thenStatePredicateShouldEqual((state) => state.includedAdditionalLogsCount === 200);
  });

  it('resets includedAdditionalLogsCount on a real query update', () => {
    reducerTester<ExploreItemState>()
      .givenReducer(queryReducer, {
        ...makeExplorePaneState(),
        includedAdditionalLogsCount: 3,
      } as unknown as ExploreItemState)
      .whenActionIsDispatched(logsUpdate(10))
      .thenStatePredicateShouldEqual((state) => state.includedAdditionalLogsCount === 0);
  });

  it('accumulates includedAdditionalLogsCount on an include update', () => {
    reducerTester<ExploreItemState>()
      .givenReducer(queryReducer, {
        ...makeExplorePaneState(),
        includedAdditionalLogsCount: 3,
      } as unknown as ExploreItemState)
      .whenActionIsDispatched(
        logsUpdate(7, { includedAdditionalLogsDelta: 2, logsResultChangeSource: 'includeAdditionalLogs' })
      )
      .thenStatePredicateShouldEqual((state) => state.includedAdditionalLogsCount === 5);
  });

  it('defaults logsResultChangeSource to query when the dispatch does not say otherwise', () => {
    reducerTester<ExploreItemState>()
      .givenReducer(queryReducer, {
        ...makeExplorePaneState(),
        logsResultChangeSource: 'includeAdditionalLogs',
      } as unknown as ExploreItemState)
      .whenActionIsDispatched(
        queryStreamUpdatedAction({
          exploreId: 'left',
          response: {
            request: { intervalMs: 1000 },
            logsResult: { hasUniqueLabels: false, rows: new Array(10).fill({}), queries: [] },
            traceFrames: [],
            nodeGraphFrames: [],
            rawPrometheusFrames: [],
            flameGraphFrames: [],
          } as unknown as QueryEndedPayload['response'],
        })
      )
      .thenStatePredicateShouldEqual((state) => state.logsResultChangeSource === 'query');
  });

  it('stores the explicit logsResultChangeSource from an includeAdditionalLogs dispatch', () => {
    reducerTester<ExploreItemState>()
      .givenReducer(queryReducer, makeExplorePaneState() as unknown as ExploreItemState)
      .whenActionIsDispatched(
        queryStreamUpdatedAction({
          exploreId: 'left',
          response: {
            request: { intervalMs: 1000 },
            logsResult: { hasUniqueLabels: false, rows: new Array(7).fill({}), queries: [] },
            traceFrames: [],
            nodeGraphFrames: [],
            rawPrometheusFrames: [],
            flameGraphFrames: [],
          } as unknown as QueryEndedPayload['response'],
          includedAdditionalLogsDelta: 2,
          logsResultChangeSource: 'includeAdditionalLogs',
        })
      )
      .thenStatePredicateShouldEqual((state) => state.logsResultChangeSource === 'includeAdditionalLogs');
  });

  it('stores the explicit logsResultChangeSource from a loadMore dispatch', () => {
    reducerTester<ExploreItemState>()
      .givenReducer(queryReducer, makeExplorePaneState() as unknown as ExploreItemState)
      .whenActionIsDispatched(
        queryStreamUpdatedAction({
          exploreId: 'left',
          response: {
            request: { intervalMs: 1000 },
            logsResult: { hasUniqueLabels: false, rows: new Array(7).fill({}), queries: [] },
            traceFrames: [],
            nodeGraphFrames: [],
            rawPrometheusFrames: [],
            flameGraphFrames: [],
          } as unknown as QueryEndedPayload['response'],
          logsResultChangeSource: 'loadMore',
        })
      )
      .thenStatePredicateShouldEqual((state) => state.logsResultChangeSource === 'loadMore');
  });
});

describe('running queries', () => {
  it('should cancel running query when cancelQueries is dispatched', async () => {
    const unsubscribable = interval(1000);
    unsubscribable.subscribe();
    const exploreId = 'left';
    const initialState = {
      explore: {
        panes: {
          [exploreId]: {
            datasourceInstance: { name: 'testDs' },
            initialized: true,
            loading: true,
            querySubscription: unsubscribable,
            queries: ['A'],
            range: testRange,
            supplementaryQueries: {
              [SupplementaryQueryType.LogsVolume]: { enabled: true },
              [SupplementaryQueryType.LogsSample]: { enabled: true },
            },
          },
        },
      },

      user: {
        orgId: 'A',
      },
    };

    const dispatchedActions = await thunkTester(initialState)
      .givenThunk(cancelQueries)
      .whenThunkIsDispatched(exploreId);

    expect(dispatchedActions).toEqual([
      scanStopAction({ exploreId }),
      cancelQueriesAction({ exploreId }),
      cleanSupplementaryQueryDataProviderAction({ exploreId, type: SupplementaryQueryType.LogsVolume }),
      cleanSupplementaryQueryAction({ exploreId, type: SupplementaryQueryType.LogsVolume }),
      cleanSupplementaryQueryDataProviderAction({ exploreId, type: SupplementaryQueryType.LogsSample }),
      cleanSupplementaryQueryAction({ exploreId, type: SupplementaryQueryType.LogsSample }),
    ]);
  });
  it('should cancel running queries when a new query is issued', async () => {
    const initialState = {
      ...makeExplorePaneState(),
    };
    const dispatchedActions = await thunkTester(initialState)
      .givenThunk(runQueries)
      .whenThunkIsDispatched({ exploreId });

    expect(dispatchedActions).toContainEqual(cancelQueriesAction({ exploreId }));
  });
  it('should not cancel running queries when scanning', async () => {
    const initialState = {
      ...makeExplorePaneState(),
      explore: {
        panes: {
          [exploreId]: {
            scanning: true,
          },
        },
      },
    };
    const dispatchedActions = await thunkTester(initialState)
      .givenThunk(runQueries)
      .whenThunkIsDispatched({ exploreId });

    expect(dispatchedActions).not.toContainEqual(cancelQueriesAction({ exploreId }));
  });
});

describe('changeQueries', () => {
  describe('dispatches the correct actions', () => {
    it('should import queries when datasource is changed', async () => {
      const originalQueries = [{ refId: 'A', datasource: datasources[0].getRef() }];
      const importQueries = jest.fn().mockResolvedValue([{ refId: 'A', imported: true }]);
      const originalMeta = datasources[1].meta;
      datasources[1].meta = { id: 'mysql' } as DataSourcePluginMeta;
      datasources[1].importQueries = importQueries;

      try {
        const dispatchedActions = await thunkTester({
          ...defaultInitialState,
          explore: {
            panes: {
              left: {
                ...defaultInitialState.explore.panes.left,
                datasourceInstance: datasources[0],
                queries: originalQueries,
              },
            },
          },
        })
          .givenThunk(changeQueries)
          .whenThunkIsDispatched({
            queries: [{ refId: 'A', datasource: datasources[1].getRef() }],
            exploreId: 'left',
          });

        expect(dispatchedActions).not.toContainEqual(expect.objectContaining({ type: 'explore/changeQueries' }));
        expect(importQueries).toHaveBeenCalledWith(originalQueries, datasources[0]);
        expect(dispatchedActions).toContainEqual({
          type: 'explore/queriesImported',
          payload: {
            exploreId: 'left',
            queries: [expect.objectContaining({ refId: 'A', imported: true, datasource: datasources[1].getRef() })],
          },
        });
      } finally {
        datasources[1].meta = originalMeta;
        delete datasources[1].importQueries;
      }
    });

    it.each([
      { name: 'datasource is not changed', source: 0, target: 0, options: undefined },
      { name: 'skipAutoImport is true', source: 0, target: 1, options: { skipAutoImport: true } },
      { name: 'datasource UID changes within the same plugin type', source: 2, target: 3, options: undefined },
    ])('should not import queries when $name', async ({ source, target, options }) => {
      const queries = [
        {
          refId: 'A',
          datasource: datasources[target].getRef(),
          ...(source === 0 ? { queryType: 'someValue' } : {}),
        },
      ];
      const dispatchedActions = await thunkTester({
        ...defaultInitialState,
        explore: {
          panes: {
            left: {
              ...defaultInitialState.explore.panes.left,
              datasourceInstance: datasources[source],
              queries: [{ refId: 'A', datasource: datasources[source].getRef() }],
            },
          },
        },
      })
        .givenThunk(changeQueries)
        .whenThunkIsDispatched({ queries, exploreId: 'left', options });

      expect(dispatchedActions).toContainEqual({
        type: 'explore/changeQueries',
        payload: { exploreId: 'left', queries },
      });
      expect(dispatchedActions).not.toContainEqual(expect.objectContaining({ type: 'explore/queriesImported' }));
    });
  });

  describe('correctly modifies the state', () => {
    it('should import queries when datasource is changed', async () => {
      const originalQueries = [{ refId: 'A', datasource: datasources[0].getRef() }];

      const { dispatch, getState } = configureStore({
        ...defaultInitialState,
        explore: {
          panes: {
            left: {
              ...defaultInitialState.explore.panes.left,
              datasourceInstance: datasources[0],
              queries: originalQueries,
            },
          },
        },
      } as unknown as Partial<StoreState>);

      await dispatch(
        changeQueries({
          queries: [{ refId: 'A', datasource: datasources[1].getRef() }],
          exploreId: 'left',
        })
      );

      expect(getState().explore.panes.left!.queries[0]).toHaveProperty('refId', 'A');
      expect(getState().explore.panes.left!.queries[0]).toHaveProperty('datasource', datasources[1].getRef());
    });

    it('should not import queries when datasource is not changed', async () => {
      const { dispatch, getState } = configureStore({
        ...defaultInitialState,
        explore: {
          panes: {
            left: {
              ...defaultInitialState.explore.panes.left,
              datasourceInstance: datasources[0],
              queries: [{ refId: 'A', datasource: datasources[0].getRef() }],
            },
          },
        },
      } as unknown as Partial<StoreState>);

      await dispatch(
        changeQueries({
          queries: [{ refId: 'A', datasource: datasources[0].getRef(), queryType: 'someValue' }],
          exploreId: 'left',
        })
      );

      expect(getState().explore.panes.left!.queries[0]).toHaveProperty('refId', 'A');
      expect(getState().explore.panes.left!.queries[0]).toHaveProperty('datasource', datasources[0].getRef());
      expect(getState().explore.panes.left!.queries[0]).toEqual({
        refId: 'A',
        datasource: datasources[0].getRef(),
        queryType: 'someValue',
      });
    });

    it('should update query datasource ref when datasource UID changes within the same plugin type', async () => {
      const { dispatch, getState } = configureStore({
        ...defaultInitialState,
        explore: {
          panes: {
            left: {
              ...defaultInitialState.explore.panes.left,
              datasourceInstance: datasources[2],
              queries: [{ refId: 'A', datasource: datasources[2].getRef() }],
            },
          },
        },
      } as unknown as Partial<StoreState>);

      await dispatch(
        changeQueries({
          queries: [{ refId: 'A', datasource: { uid: 'prom-b' } }],
          exploreId: 'left',
        })
      );

      expect(getState().explore.panes.left!.queries[0]).toHaveProperty('refId', 'A');
      expect(getState().explore.panes.left!.queries[0]).toHaveProperty('datasource', datasources[3].getRef());
    });
  });

  it('runs remaining queries when one query is removed', async () => {
    const originalQueries = [
      { refId: 'A', datasource: datasources[0].getRef() },
      { refId: 'B', datasource: datasources[0].getRef() },
    ];

    const dispatchedActions = await thunkTester({
      ...defaultInitialState,
      explore: {
        panes: {
          left: {
            ...defaultInitialState.explore.panes.left,
            datasourceInstance: datasources[0],
            queries: originalQueries,
          },
        },
      },
    })
      .givenThunk(changeQueries)
      .whenThunkIsDispatched({
        queries: [originalQueries[0]],
        exploreId: 'left',
      });

    expect(dispatchedActions).toContainEqual(expect.objectContaining({ type: 'explore/runQueries/pending' }));
  });
});

describe('importing queries', () => {
  describe('when importing queries between the same type of data source', () => {
    it('remove datasource property from all of the queries', async () => {
      const { dispatch, getState }: { dispatch: ThunkDispatch; getState: () => StoreState } = configureStore({
        ...defaultInitialState,
        explore: {
          panes: {
            left: {
              ...defaultInitialState.explore.panes.left,
              datasourceInstance: datasources[0],
            },
          },
        },
      } as unknown as Partial<StoreState>);

      await dispatch(
        importQueries(
          'left',
          [
            { datasource: { type: 'postgresql', uid: 'ds1' }, refId: 'refId_A' },
            { datasource: { type: 'postgresql', uid: 'ds1' }, refId: 'refId_B' },
          ],
          datasources[0],
          datasources[1]
        )
      );

      expect(getState().explore.panes.left!.queries[0]).toHaveProperty('refId', 'refId_A');
      expect(getState().explore.panes.left!.queries[1]).toHaveProperty('refId', 'refId_B');
      expect(getState().explore.panes.left!.queries[0]).toHaveProperty('datasource.uid', 'ds2');
      expect(getState().explore.panes.left!.queries[1]).toHaveProperty('datasource.uid', 'ds2');
    });
  });

  describe('when importing queries from mixed data source', () => {
    it('should convert mixed queries to target datasource when switching to a single datasource', async () => {
      const mixedDS = {
        name: '-- Mixed --',
        type: 'mixed',
        uid: '-- Mixed --',
        meta: { id: 'mixed', mixed: true },
        getRef: () => ({ type: 'mixed', uid: '-- Mixed --' }),
      } as unknown as DataSourceApi;

      const targetDS = datasources[2]; // prom-a

      const { dispatch, getState }: { dispatch: ThunkDispatch; getState: () => StoreState } = configureStore({
        ...defaultInitialState,
        explore: {
          panes: {
            left: {
              ...defaultInitialState.explore.panes.left,
              datasourceInstance: mixedDS,
            },
          },
        },
      } as unknown as Partial<StoreState>);

      const initialQueries = [
        { refId: 'A', datasource: { uid: 'prom-a', type: 'prometheus' }, expr: 'up' },
        { refId: 'B', datasource: { uid: 'ds1', type: 'postgres' }, rawSql: 'SELECT 1' },
      ];

      await dispatch(importQueries('left', initialQueries, mixedDS, targetDS));

      const resultQueries = getState().explore.panes.left!.queries;
      expect(resultQueries).toHaveLength(1);
      expect(resultQueries[0]).toMatchObject({
        refId: 'A',
        datasource: targetDS.getRef(),
        expr: 'up',
      });
    });
  });

  describe('when importing queries with abstract query support', () => {
    const promDS = {
      name: 'Prometheus',
      type: 'prometheus',
      uid: 'prom-abstract',
      meta: { id: 'prometheus' } as DataSourcePluginMeta,
      getRef: () => ({ type: 'prometheus', uid: 'prom-abstract' }),
      exportToAbstractQueries: jest.fn(),
    } as unknown as DataSourceApi & DataSourceWithQueryExportSupport<DataQuery>;

    const lokiDS = {
      name: 'Loki',
      type: 'loki',
      uid: 'loki-abstract',
      meta: { id: 'loki' } as DataSourcePluginMeta,
      getRef: () => ({ type: 'loki', uid: 'loki-abstract' }),
      getDefaultQuery: () => ({ expr: '' }),
      importFromAbstractQueries: jest.fn(),
    } as unknown as DataSourceApi & DataSourceWithQueryImportSupport<DataQuery>;

    const targetPromDS = {
      name: 'Amazon Prometheus',
      type: 'grafana-amazonprometheus-datasource',
      uid: 'amazonprom-abstract',
      meta: { id: 'grafana-amazonprometheus-datasource' } as DataSourcePluginMeta,
      getRef: () => ({ type: 'grafana-amazonprometheus-datasource', uid: 'amazonprom-abstract' }),
      importFromAbstractQueries: jest.fn(),
    } as unknown as DataSourceApi & DataSourceWithQueryImportSupport<DataQuery>;

    const graphiteSourceDS = {
      name: 'Graphite',
      type: 'graphite',
      uid: 'graphite-source-abstract',
      meta: { id: 'graphite' } as DataSourcePluginMeta,
      getRef: () => ({ type: 'graphite', uid: 'graphite-source-abstract' }),
      exportToAbstractQueries: jest.fn(),
    } as unknown as DataSourceApi & DataSourceWithQueryExportSupport<DataQuery>;

    beforeAll(() => {
      datasources.push(promDS, lokiDS, targetPromDS, graphiteSourceDS);
    });

    afterAll(() => {
      const uidsToRemove = ['prom-abstract', 'loki-abstract', 'amazonprom-abstract', 'graphite-source-abstract'];
      const indices = datasources
        .map((ds, i) => (uidsToRemove.includes(ds.uid) ? i : -1))
        .filter((i) => i !== -1)
        .reverse();
      for (const idx of indices) {
        datasources.splice(idx, 1);
      }
    });

    it('should reset to default query without calling importer when switching from Prometheus with metric name only to a non-Prometheus datasource', async () => {
      const { dispatch, getState }: { dispatch: ThunkDispatch; getState: () => StoreState } = configureStore({
        ...defaultInitialState,
        explore: {
          panes: {
            left: {
              ...defaultInitialState.explore.panes.left,
              datasourceInstance: promDS,
            },
          },
        },
      } as unknown as Partial<StoreState>);

      jest.mocked(promDS.exportToAbstractQueries).mockResolvedValue([
        {
          refId: 'A',
          labelMatchers: [{ name: '__name__', operator: AbstractLabelOperator.Equal, value: 'up' }],
        },
      ]);
      jest.mocked(lokiDS.importFromAbstractQueries).mockClear();

      await dispatch(
        importQueries('left', [{ refId: 'A', datasource: promDS.getRef(), expr: 'up' }], promDS, lokiDS)
      );

      expect(lokiDS.importFromAbstractQueries).not.toHaveBeenCalled();
      const resultQueries = getState().explore.panes.left!.queries;
      expect(resultQueries).toHaveLength(1);
      expect(resultQueries[0]).toMatchObject({
        refId: 'A',
        datasource: lokiDS.getRef(),
        expr: '',
      });
      expect(resultQueries[0]).not.toHaveProperty('__name__');
    });

    it('should preserve refId with a default query for metric-only rows alongside labeled queries', async () => {
      const { dispatch, getState }: { dispatch: ThunkDispatch; getState: () => StoreState } = configureStore({
        ...defaultInitialState,
        explore: {
          panes: {
            left: {
              ...defaultInitialState.explore.panes.left,
              datasourceInstance: promDS,
            },
          },
        },
      } as unknown as Partial<StoreState>);

      jest.mocked(promDS.exportToAbstractQueries).mockResolvedValue([
        {
          refId: 'A',
          labelMatchers: [{ name: '__name__', operator: AbstractLabelOperator.Equal, value: 'up' }],
        },
        {
          refId: 'B',
          labelMatchers: [
            { name: '__name__', operator: AbstractLabelOperator.Equal, value: 'http_requests_total' },
            { name: 'job', operator: AbstractLabelOperator.Equal, value: 'grafana' },
          ],
        },
      ]);
      jest.mocked(lokiDS.importFromAbstractQueries).mockClear();
      jest.mocked(lokiDS.importFromAbstractQueries).mockResolvedValue([
        { refId: 'B', expr: '{job="grafana"}' } as DataQuery,
      ]);

      await dispatch(
        importQueries(
          'left',
          [
            { refId: 'A', datasource: promDS.getRef(), expr: 'up' },
            { refId: 'B', datasource: promDS.getRef(), expr: 'http_requests_total{job="grafana"}' },
          ],
          promDS,
          lokiDS
        )
      );

      expect(lokiDS.importFromAbstractQueries).toHaveBeenCalledWith([
        {
          refId: 'B',
          labelMatchers: [{ name: 'job', operator: AbstractLabelOperator.Equal, value: 'grafana' }],
        },
      ]);
      const resultQueries = getState().explore.panes.left!.queries;
      expect(resultQueries).toHaveLength(2);
      expect(resultQueries[0]).toMatchObject({ refId: 'A', datasource: lokiDS.getRef(), expr: '' });
      expect(resultQueries[1]).toMatchObject({ refId: 'B', datasource: lokiDS.getRef(), expr: '{job="grafana"}' });
    });

    it('should strip __name__ and import valid label matchers when switching from Prometheus with labels to a non-Prometheus datasource', async () => {
      const { dispatch, getState }: { dispatch: ThunkDispatch; getState: () => StoreState } = configureStore({
        ...defaultInitialState,
        explore: {
          panes: {
            left: {
              ...defaultInitialState.explore.panes.left,
              datasourceInstance: promDS,
            },
          },
        },
      } as unknown as Partial<StoreState>);

      jest.mocked(promDS.exportToAbstractQueries).mockResolvedValue([
        {
          refId: 'A',
          labelMatchers: [
            { name: '__name__', operator: AbstractLabelOperator.Equal, value: 'up' },
            { name: 'job', operator: AbstractLabelOperator.Equal, value: 'grafana' },
          ],
        },
      ]);

      jest.mocked(lokiDS.importFromAbstractQueries).mockResolvedValue([
        { refId: 'A', expr: '{job="grafana"}' } as DataQuery,
      ]);

      await dispatch(
        importQueries(
          'left',
          [{ refId: 'A', datasource: promDS.getRef(), expr: 'up{job="grafana"}' }],
          promDS,
          lokiDS
        )
      );

      expect(lokiDS.importFromAbstractQueries).toHaveBeenCalledWith([
        {
          refId: 'A',
          labelMatchers: [{ name: 'job', operator: AbstractLabelOperator.Equal, value: 'grafana' }],
        },
      ]);
      const resultQueries = getState().explore.panes.left!.queries;
      expect(resultQueries[0]).toMatchObject({
        refId: 'A',
        datasource: lokiDS.getRef(),
        expr: '{job="grafana"}',
      });
    });

    it('should preserve __name__ when switching to another Prometheus flavor', async () => {
      const { dispatch, getState }: { dispatch: ThunkDispatch; getState: () => StoreState } = configureStore({
        ...defaultInitialState,
        explore: {
          panes: {
            left: {
              ...defaultInitialState.explore.panes.left,
              datasourceInstance: promDS,
            },
          },
        },
      } as unknown as Partial<StoreState>);

      jest.mocked(promDS.exportToAbstractQueries).mockResolvedValue([
        {
          refId: 'A',
          labelMatchers: [{ name: '__name__', operator: AbstractLabelOperator.Equal, value: 'up' }],
        },
      ]);

      jest.mocked(targetPromDS.importFromAbstractQueries).mockResolvedValue([
        { refId: 'A', expr: 'up' } as DataQuery,
      ]);

      await dispatch(
        importQueries('left', [{ refId: 'A', datasource: promDS.getRef(), expr: 'up' }], promDS, targetPromDS)
      );

      expect(targetPromDS.importFromAbstractQueries).toHaveBeenCalledWith([
        {
          refId: 'A',
          labelMatchers: [{ name: '__name__', operator: AbstractLabelOperator.Equal, value: 'up' }],
        },
      ]);
      const resultQueries = getState().explore.panes.left!.queries;
      expect(resultQueries[0]).toMatchObject({
        refId: 'A',
        datasource: targetPromDS.getRef(),
        expr: 'up',
      });
    });

    it('should keep __name__ when the source is not a Prometheus datasource', async () => {
      const { dispatch }: { dispatch: ThunkDispatch; getState: () => StoreState } = configureStore({
        ...defaultInitialState,
      } as Partial<StoreState>);

      jest.mocked(graphiteSourceDS.exportToAbstractQueries).mockResolvedValue([
        {
          refId: 'A',
          labelMatchers: [{ name: '__name__', operator: AbstractLabelOperator.Equal, value: 'server' }],
        },
      ]);
      jest.mocked(lokiDS.importFromAbstractQueries).mockClear();
      jest
        .mocked(lokiDS.importFromAbstractQueries)
        .mockResolvedValue([{ refId: 'A', expr: '{app="frontend"}' } as DataQuery]);

      await dispatch(
        importQueries(
          'left',
          [{ refId: 'A', datasource: graphiteSourceDS.getRef(), expr: 'server' }],
          graphiteSourceDS,
          lokiDS
        )
      );

      expect(lokiDS.importFromAbstractQueries).toHaveBeenCalledWith([
        {
          refId: 'A',
          labelMatchers: [{ name: '__name__', operator: AbstractLabelOperator.Equal, value: 'server' }],
        },
      ]);
    });

    it('should pass an empty matcher list to the importer unchanged', async () => {
      const { dispatch }: { dispatch: ThunkDispatch; getState: () => StoreState } = configureStore({
        ...defaultInitialState,
      } as Partial<StoreState>);

      jest.mocked(promDS.exportToAbstractQueries).mockResolvedValue([{ refId: 'A', labelMatchers: [] }]);
      jest.mocked(lokiDS.importFromAbstractQueries).mockClear();
      jest.mocked(lokiDS.importFromAbstractQueries).mockResolvedValue([{ refId: 'A', expr: '' } as DataQuery]);

      await dispatch(
        importQueries('left', [{ refId: 'A', datasource: promDS.getRef(), expr: 'up' }], promDS, lokiDS)
      );

      expect(lokiDS.importFromAbstractQueries).toHaveBeenCalledWith([{ refId: 'A', labelMatchers: [] }]);
    });
  });
});

describe('adding new query rows', () => {
  it('should add another query row if there are two rows already', async () => {
    const queries = [
      {
        datasource: { type: 'loki', uid: 'ds3' },
        refId: 'C',
      },
      {
        datasource: { type: 'loki', uid: 'ds4' },
        refId: 'D',
      },
    ];
    const datasourceInstance = {
      query: jest.fn(),
      getRef: jest.fn(),
      meta: {
        id: 'loki',
        mixed: false,
      } as unknown as DataSourcePluginMeta<{}>,
    };
    const getState = await setupStore(queries, datasourceInstance);

    expect(getState().explore.panes[exploreId]!.datasourceInstance?.meta?.id).toBe('loki');
    expect(getState().explore.panes[exploreId]!.datasourceInstance?.meta?.mixed).toBe(false);
    expect(getState().explore.panes[exploreId]!.queries).toHaveLength(3);
    expect(getState().explore.panes[exploreId]!.queryKeys).toEqual(['ds3-0', 'ds4-1', 'ds4-2']);
  });

  it('should add query row whith root ds (without overriding the default ds) when there is not yet a row', async () => {
    const queries: DataQuery[] = [];
    const datasourceInstance = {
      query: jest.fn(),
      getRef: jest.fn(),
      meta: {
        id: 'mixed',
        mixed: true,
      } as unknown as DataSourcePluginMeta<{}>,
    };

    const getState = await setupStore(queries, datasourceInstance);

    expect(getState().explore.panes[exploreId]!.datasourceInstance?.meta?.id).toBe('mixed');
    expect(getState().explore.panes[exploreId]!.datasourceInstance?.meta?.mixed).toBe(true);
    expect(getState().explore.panes[exploreId]!.queries).toHaveLength(1);
    expect(getState().explore.panes[exploreId]!.queries[0]?.datasource?.type).toBe('postgres');
    expect(getState().explore.panes[exploreId]!.queryKeys).toEqual(['ds1-0']);
  });

  it('should add query row whith root ds (with overriding the default ds) when there is not yet a row', async () => {
    const queries: DataQuery[] = [];
    const datasourceInstance = {
      query: jest.fn(),
      getRef: () => {
        return { type: 'loki', uid: 'uid-loki' };
      },
      meta: {
        id: 'loki',
        mixed: false,
      } as unknown as DataSourcePluginMeta<{}>,
    };

    const getState = await setupStore(queries, datasourceInstance);

    expect(getState().explore.panes[exploreId]!.datasourceInstance?.meta?.id).toBe('loki');
    expect(getState().explore.panes[exploreId]!.datasourceInstance?.meta?.mixed).toBe(false);
    expect(getState().explore.panes[exploreId]!.queries).toHaveLength(1);
    expect(getState().explore.panes[exploreId]!.queries[0]?.datasource?.type).toBe('loki');
    expect(getState().explore.panes[exploreId]!.queryKeys).toEqual(['uid-loki-0']);
  });

  it('should add another query row if there are two rows already', async () => {
    const queries = [
      {
        datasource: { type: 'postgres', uid: 'ds3' },
        refId: 'C',
      },
      {
        datasource: { type: 'loki', uid: 'ds4' },
        refId: 'D',
      },
    ];
    const datasourceInstance = {
      query: jest.fn(),
      getRef: jest.fn(),
      meta: {
        id: 'mixed',
        mixed: true,
      } as unknown as DataSourcePluginMeta<{}>,
    };

    const getState = await setupStore(queries, datasourceInstance);

    expect(getState().explore.panes[exploreId]!.datasourceInstance?.meta?.id).toBe('mixed');
    expect(getState().explore.panes[exploreId]!.datasourceInstance?.meta?.mixed).toBe(true);
    expect(getState().explore.panes[exploreId]!.queries).toHaveLength(3);
    expect(getState().explore.panes[exploreId]!.queries[2]?.datasource?.type).toBe('loki');
    expect(getState().explore.panes[exploreId]!.queryKeys).toEqual(['ds3-0', 'ds4-1', 'ds4-2']);
  });
});

describe('reducer', () => {
  describe('scanning', () => {
    it('should start scanning', () => {
      const initialState: ExploreItemState = {
        ...makeExplorePaneState(),
        scanning: false,
      };

      reducerTester<ExploreItemState>()
        .givenReducer(queryReducer, initialState)
        .whenActionIsDispatched(scanStartAction({ exploreId: 'left' }))
        .thenStateShouldEqual({
          ...initialState,
          scanning: true,
        });
    });
    it('should stop scanning', () => {
      const initialState = {
        ...makeExplorePaneState(),
        scanning: true,
        scanRange: {} as RawTimeRange,
      };

      reducerTester<ExploreItemState>()
        .givenReducer(queryReducer, initialState)
        .whenActionIsDispatched(scanStopAction({ exploreId: 'left' }))
        .thenStateShouldEqual({
          ...initialState,
          scanning: false,
          scanRange: undefined,
        });
    });
  });

  describe('query rows', () => {
    it('should add query row when there is no query row yet', () => {
      reducerTester<ExploreItemState>()
        .givenReducer(queryReducer, {
          queries: [],
        } as unknown as ExploreItemState)
        .whenActionIsDispatched(
          addQueryRowAction({
            exploreId: 'left',
            query: { refId: 'A', key: 'mockKey' },
            index: 0,
          })
        )
        .thenStateShouldEqual({
          queries: [{ refId: 'A', key: 'mockKey' }],
          queryKeys: ['mockKey-0'],
        } as unknown as ExploreItemState);
    });
    it('should add query row when there is already one query row', () => {
      reducerTester<ExploreItemState>()
        .givenReducer(queryReducer, {
          queries: [{ refId: 'A', key: 'initialRow', datasource: { type: 'loki' } }],
        } as unknown as ExploreItemState)
        .whenActionIsDispatched(
          addQueryRowAction({
            exploreId: 'left',
            query: { refId: 'B', key: 'mockKey', datasource: { type: 'loki' } },
            index: 0,
          })
        )
        .thenStateShouldEqual({
          queries: [
            { refId: 'A', key: 'initialRow', datasource: { type: 'loki' } },
            { refId: 'B', key: 'mockKey', datasource: { type: 'loki' } },
          ],
          queryKeys: ['initialRow-0', 'mockKey-1'],
        } as unknown as ExploreItemState);
    });

    describe('addQueryRow', () => {
      it('adds a query from root datasource if root is not mixed and there are no queries', async () => {
        const { dispatch, getState }: { dispatch: ThunkDispatch; getState: () => StoreState } = configureStore({
          ...defaultInitialState,
          explore: {
            ...defaultInitialState.explore,
            panes: {
              left: {
                ...defaultInitialState.explore.panes.left,
                queries: [],
                datasourceInstance: {
                  meta: {
                    mixed: false,
                  },
                  getRef() {
                    return { type: 'loki', uid: 'uid-loki' };
                  },
                },
              },
            },
          },
        } as unknown as Partial<StoreState>);

        await dispatch(addQueryRow('left', 0));

        expect(getState().explore.panes.left?.queries).toEqual([
          expect.objectContaining({ datasource: { type: 'loki', uid: 'uid-loki' } }),
        ]);
      });

      it('adds a query from root datasource if root is not mixed and there are queries without a datasource specified', async () => {
        const { dispatch, getState }: { dispatch: ThunkDispatch; getState: () => StoreState } = configureStore({
          ...defaultInitialState,
          explore: {
            panes: {
              left: {
                ...defaultInitialState.explore.panes.left,
                queries: [{ expr: 1 }],
                datasourceInstance: {
                  meta: {
                    mixed: false,
                  },
                  getRef() {
                    return { type: 'loki', uid: 'uid-loki' };
                  },
                },
              },
            },
          },
        } as unknown as Partial<StoreState>);

        await dispatch(addQueryRow('left', 0));

        expect(getState().explore.panes.left?.queries).toEqual([
          expect.anything(),
          expect.objectContaining({ datasource: { type: 'loki', uid: 'uid-loki' } }),
        ]);
      });

      it('adds a query from default datasource if root is mixed and there are no queries', async () => {
        const { dispatch, getState }: { dispatch: ThunkDispatch; getState: () => StoreState } = configureStore({
          ...defaultInitialState,
          explore: {
            panes: {
              left: {
                ...defaultInitialState.explore.panes.left,
                queries: [],
                datasourceInstance: {
                  meta: {
                    mixed: true,
                  },
                  getRef() {
                    return { type: 'mixed', uid: '-- Mixed --' };
                  },
                },
              },
            },
          },
        } as unknown as Partial<StoreState>);

        await dispatch(addQueryRow('left', 0));

        expect(getState().explore.panes.left?.queries).toEqual([
          expect.objectContaining({ datasource: { type: 'postgres', uid: 'ds1' } }),
        ]);
      });
    });
  });

  describe('caching', () => {
    it('should add response to cache', async () => {
      const { dispatch, getState }: { dispatch: ThunkDispatch; getState: () => StoreState } = configureStore({
        ...defaultInitialState,
        explore: {
          panes: {
            left: {
              ...defaultInitialState.explore.panes.left,
              queryResponse: {
                series: [{ name: 'test name' }],
                state: LoadingState.Done,
              },
              absoluteRange: { from: 1621348027000, to: 1621348050000 },
            },
          },
        },
      } as unknown as Partial<StoreState>);

      await dispatch(addResultsToCache('left'));

      expect(getState().explore.panes.left!.cache).toEqual([
        { key: 'from=1621348027000&to=1621348050000', value: { series: [{ name: 'test name' }], state: 'Done' } },
      ]);
    });

    it('should not add response to cache if response is still loading', async () => {
      const { dispatch, getState }: { dispatch: ThunkDispatch; getState: () => StoreState } = configureStore({
        ...defaultInitialState,
        explore: {
          panes: {
            left: {
              ...defaultInitialState.explore.panes.left,
              queryResponse: { series: [{ name: 'test name' }], state: LoadingState.Loading },
              absoluteRange: { from: 1621348027000, to: 1621348050000 },
            },
          },
        },
      } as unknown as Partial<StoreState>);

      await dispatch(addResultsToCache('left'));

      expect(getState().explore.panes.left!.cache).toEqual([]);
    });

    it('should not add duplicate response to cache', async () => {
      const { dispatch, getState }: { dispatch: ThunkDispatch; getState: () => StoreState } = configureStore({
        ...defaultInitialState,
        explore: {
          panes: {
            left: {
              ...defaultInitialState.explore.panes.left,
              queryResponse: {
                series: [{ name: 'test name' }],
                state: LoadingState.Done,
              },
              absoluteRange: { from: 1621348027000, to: 1621348050000 },
              cache: [
                {
                  key: 'from=1621348027000&to=1621348050000',
                  value: { series: [{ name: 'old test name' }], state: LoadingState.Done },
                },
              ],
            },
          },
        },
      } as unknown as Partial<StoreState>);

      await dispatch(addResultsToCache('left'));

      expect(getState().explore.panes.left!.cache).toHaveLength(1);
      expect(getState().explore.panes.left!.cache).toEqual([
        { key: 'from=1621348027000&to=1621348050000', value: { series: [{ name: 'old test name' }], state: 'Done' } },
      ]);
    });

    it('should clear cache', async () => {
      const { dispatch, getState }: { dispatch: ThunkDispatch; getState: () => StoreState } = configureStore({
        ...defaultInitialState,
        explore: {
          panes: {
            left: {
              ...defaultInitialState.explore.panes.left,
              cache: [
                {
                  key: 'from=1621348027000&to=1621348050000',
                  value: { series: [{ name: 'old test name' }], state: 'Done' },
                },
              ],
            },
          },
        },
      } as unknown as Partial<StoreState>);

      await dispatch(clearCache('left'));

      expect(getState().explore.panes.left!.cache).toEqual([]);
    });
  });

  describe('when data source does not support log volume supplementary query', () => {
    it('cleans up query subscription correctly (regression #70049)', async () => {
      const store: { dispatch: ThunkDispatch; getState: () => StoreState } = configureStore({
        ...defaultInitialState,
        explore: {
          panes: {
            left: {
              ...defaultInitialState.explore.panes.left,
              datasourceInstance: {
                getRef: jest.fn(),
                meta: {
                  id: 'something',
                },
                query(
                  request: DataQueryRequest<DataQuery>
                ): Promise<DataQueryResponse> | Observable<DataQueryResponse> {
                  return new Observable(() => cleanUpMock);
                },
              },
            },
          },
        },
      } as unknown as Partial<StoreState>);

      const dispatch = store.dispatch;

      cleanUpMock.mockClear();
      await dispatch(runQueries({ exploreId: 'left' }));
      await dispatch(cancelQueries('left'));
      expect(cleanUpMock).toBeCalledTimes(1);
    });
  });

  describe('legacy supplementary queries', () => {
    let dispatch: ThunkDispatch,
      getState: () => StoreState,
      unsubscribes: Function[],
      mockDataProvider: () => Observable<DataQueryResponse>;

    beforeEach(() => {
      unsubscribes = [];
      mockDataProvider = () => {
        return {
          subscribe: () => {
            const unsubscribe = jest.fn();
            unsubscribes.push(unsubscribe);
            return {
              unsubscribe,
            };
          },
        } as unknown as Observable<DataQueryResponse>;
      };

      const store: { dispatch: ThunkDispatch; getState: () => StoreState } = configureStore({
        ...defaultInitialState,
        explore: {
          panes: {
            left: {
              ...defaultInitialState.explore.panes.left,
              datasourceInstance: {
                query: jest.fn(),
                getRef: jest.fn(),
                meta: {
                  id: 'something',
                },
                getDataProvider: (_: SupplementaryQueryType, request: DataQueryRequest<DataQuery>) => {
                  return mockDataProvider();
                },
                getSupportedSupplementaryQueryTypes: () => [
                  SupplementaryQueryType.LogsVolume,
                  SupplementaryQueryType.LogsSample,
                ],
                getSupplementaryQuery: jest.fn(),
              },
            },
          },
        },
      } as unknown as Partial<StoreState>);

      dispatch = store.dispatch;
      getState = store.getState;

      setupQueryResponse(getState());
    });

    it('should load supplementary queries after running the query', async () => {
      await dispatch(runQueries({ exploreId: 'left' }));
      expect(unsubscribes).toHaveLength(2);
    });
  });

  describe('supplementary queries', () => {
    let dispatch: ThunkDispatch,
      getState: () => StoreState,
      unsubscribes: Function[],
      mockDataProvider: () => Observable<DataQueryResponse>;

    beforeEach(() => {
      unsubscribes = [];
      mockDataProvider = () => {
        return {
          subscribe: () => {
            const unsubscribe = jest.fn();
            unsubscribes.push(unsubscribe);
            return {
              unsubscribe,
            };
          },
        } as unknown as Observable<DataQueryResponse>;
      };

      jest.mocked(queryLogsVolume).mockImplementation(() => mockDataProvider());
      jest.mocked(queryLogsSample).mockImplementation(() => mockDataProvider());

      const store: { dispatch: ThunkDispatch; getState: () => StoreState } = configureStore({
        ...defaultInitialState,
        explore: {
          panes: {
            left: {
              ...defaultInitialState.explore.panes.left,
              datasourceInstance: {
                query: jest.fn(),
                getRef: jest.fn(),
                meta: {
                  id: 'something',
                },
                getSupplementaryRequest: (_: SupplementaryQueryType, request: DataQueryRequest<DataQuery>) => {
                  return request;
                },
                getSupportedSupplementaryQueryTypes: () => [
                  SupplementaryQueryType.LogsVolume,
                  SupplementaryQueryType.LogsSample,
                ],
                getSupplementaryQuery: jest.fn(),
              },
            },
          },
        },
      } as unknown as Partial<StoreState>);

      dispatch = store.dispatch;
      getState = store.getState;

      setupQueryResponse(getState());
    });

    it('should cancel any unfinished supplementary queries when a new query is run', async () => {
      await dispatch(runQueries({ exploreId: 'left' }));
      // first query is run automatically
      // loading in progress - subscriptions for both supplementary queries are created, not cleaned up yet
      expect(unsubscribes).toHaveLength(2);
      expect(unsubscribes[0]).not.toBeCalled();
      expect(unsubscribes[1]).not.toBeCalled();

      setupQueryResponse(getState());
      await dispatch(runQueries({ exploreId: 'left' }));
      // a new query is run while supplementary queries are not resolve yet...
      expect(unsubscribes[0]).toBeCalled();
      expect(unsubscribes[1]).toBeCalled();
      // first subscriptions are cleaned up, a new subscriptions are created automatically
      expect(unsubscribes).toHaveLength(4);
      expect(unsubscribes[2]).not.toBeCalled();
      expect(unsubscribes[3]).not.toBeCalled();
    });

    it('should cancel all supported supplementary queries when the main query is canceled', async () => {
      await dispatch(runQueries({ exploreId: 'left' }));
      expect(unsubscribes).toHaveLength(2);
      expect(unsubscribes[0]).not.toBeCalled();
      expect(unsubscribes[1]).not.toBeCalled();

      dispatch(cancelQueries('left'));
      expect(unsubscribes).toHaveLength(2);
      expect(unsubscribes[0]).toBeCalled();
      expect(unsubscribes[1]).toBeCalled();

      for (const type of supplementaryQueryTypes) {
        expect(getState().explore.panes.left!.supplementaryQueries[type].data).toBeUndefined();
        expect(getState().explore.panes.left!.supplementaryQueries[type].dataProvider).toBeUndefined();
      }
    });

    it('should load supplementary queries after running the query', async () => {
      await dispatch(runQueries({ exploreId: 'left' }));
      expect(unsubscribes).toHaveLength(2);
    });

    it('should clean any incomplete supplementary queries data when main query is canceled', async () => {
      mockDataProvider = () => {
        return of({ state: LoadingState.Loading, error: undefined, data: [] });
      };
      await dispatch(runQueries({ exploreId: 'left' }));

      for (const type of supplementaryQueryTypes) {
        expect(getState().explore.panes.left!.supplementaryQueries[type].data).toBeDefined();
        expect(getState().explore.panes.left!.supplementaryQueries[type].data!.state).toBe(LoadingState.Loading);
        expect(getState().explore.panes.left!.supplementaryQueries[type].dataProvider).toBeDefined();
      }
      for (const type of supplementaryQueryTypes) {
        expect(getState().explore.panes.left!.supplementaryQueries[type].data).toBeDefined();
        expect(getState().explore.panes.left!.supplementaryQueries[type].data!.state).toBe(LoadingState.Loading);
        expect(getState().explore.panes.left!.supplementaryQueries[type].dataProvider).toBeDefined();
      }

      dispatch(cancelQueries('left'));
      for (const type of supplementaryQueryTypes) {
        expect(getState().explore.panes.left!.supplementaryQueries[type].data).toBeUndefined();
        expect(getState().explore.panes.left!.supplementaryQueries[type].data).toBeUndefined();
      }
    });

    it('keeps complete supplementary data when main query is canceled', async () => {
      mockDataProvider = () => {
        return of(
          { state: LoadingState.Loading, error: undefined, data: [] },
          { state: LoadingState.Done, error: undefined, data: [{}] }
        );
      };
      await dispatch(runQueries({ exploreId: 'left' }));

      for (const types of supplementaryQueryTypes) {
        expect(getState().explore.panes.left!.supplementaryQueries[types].data).toBeDefined();
        expect(getState().explore.panes.left!.supplementaryQueries[types].data!.state).toBe(LoadingState.Done);
        expect(getState().explore.panes.left!.supplementaryQueries[types].dataProvider).toBeDefined();
      }

      dispatch(cancelQueries('left'));

      for (const types of supplementaryQueryTypes) {
        expect(getState().explore.panes.left!.supplementaryQueries[types].data).toBeDefined();
        expect(getState().explore.panes.left!.supplementaryQueries[types].data!.state).toBe(LoadingState.Done);
        expect(getState().explore.panes.left!.supplementaryQueries[types].dataProvider).toBeUndefined();
      }
    });

    it('do not load disabled supplementary query data', async () => {
      mockDataProvider = () => {
        return of({ state: LoadingState.Done, error: undefined, data: [{}] });
      };
      // turn logs volume off (but keep logs sample on)
      dispatch(setSupplementaryQueryEnabled('left', false, SupplementaryQueryType.LogsVolume));
      expect(getState().explore.panes.left!.supplementaryQueries[SupplementaryQueryType.LogsVolume].enabled).toBe(
        false
      );
      expect(getState().explore.panes.left!.supplementaryQueries[SupplementaryQueryType.LogsSample].enabled).toBe(true);

      // verify that if we run a query, it will: 1) not do logs volume, 2) do logs sample 3) provider will still be set for both
      await dispatch(runQueries({ exploreId: 'left' }));

      expect(
        getState().explore.panes.left!.supplementaryQueries[SupplementaryQueryType.LogsVolume].data
      ).toBeUndefined();
      expect(
        getState().explore.panes.left!.supplementaryQueries[SupplementaryQueryType.LogsVolume].dataSubscription
      ).toBeUndefined();
      expect(
        getState().explore.panes.left!.supplementaryQueries[SupplementaryQueryType.LogsVolume].dataProvider
      ).toBeDefined();

      expect(getState().explore.panes.left!.supplementaryQueries[SupplementaryQueryType.LogsSample].data).toBeDefined();
      expect(
        getState().explore.panes.left!.supplementaryQueries[SupplementaryQueryType.LogsSample].dataSubscription
      ).toBeDefined();
      expect(
        getState().explore.panes.left!.supplementaryQueries[SupplementaryQueryType.LogsSample].dataProvider
      ).toBeDefined();
    });

    it('load data of supplementary query that gets enabled', async () => {
      // first we start with both supplementary queries disabled
      dispatch(setSupplementaryQueryEnabled('left', false, SupplementaryQueryType.LogsVolume));
      dispatch(setSupplementaryQueryEnabled('left', false, SupplementaryQueryType.LogsSample));

      // runQueries sets up providers, but does not run queries
      await dispatch(runQueries({ exploreId: 'left' }));
      expect(
        getState().explore.panes.left!.supplementaryQueries[SupplementaryQueryType.LogsVolume].dataProvider
      ).toBeDefined();
      expect(
        getState().explore.panes.left!.supplementaryQueries[SupplementaryQueryType.LogsSample].dataProvider
      ).toBeDefined();

      // we turn 1 supplementary query (logs volume) on
      dispatch(setSupplementaryQueryEnabled('left', true, SupplementaryQueryType.LogsVolume));

      // verify it was turned on
      expect(getState().explore.panes.left!.supplementaryQueries[SupplementaryQueryType.LogsVolume].enabled).toBe(true);
      // verify that other stay off
      expect(getState().explore.panes.left!.supplementaryQueries[SupplementaryQueryType.LogsSample].enabled).toBe(
        false
      );

      expect(
        getState().explore.panes.left!.supplementaryQueries[SupplementaryQueryType.LogsVolume].dataSubscription
      ).toBeDefined();

      expect(
        getState().explore.panes.left!.supplementaryQueries[SupplementaryQueryType.LogsSample].dataSubscription
      ).toBeUndefined();
    });
  });
  describe('clear live logs', () => {
    it('should clear current log rows', async () => {
      const logRows = makeLogs(10);

      const { dispatch, getState }: { dispatch: ThunkDispatch; getState: () => StoreState } = configureStore({
        ...defaultInitialState,
        explore: {
          panes: {
            ['left']: {
              ...defaultInitialState.explore.panes['left'],
              queryResponse: {
                state: LoadingState.Streaming,
              },
              logsResult: {
                hasUniqueLabels: false,
                rows: logRows,
              },
            },
          },
        },
      } as unknown as Partial<StoreState>);
      expect(getState().explore.panes['left']?.logsResult?.rows.length).toBe(logRows.length);

      await dispatch(clearLogs({ exploreId: 'left' }));

      expect(getState().explore.panes['left']?.logsResult?.rows.length).toBe(0);
      expect(getState().explore.panes['left']?.clearedAtIndex).toBe(logRows.length - 1);
    });

    it('should filter new log rows', async () => {
      const oldLogRows = makeLogs(10);
      const newLogRows = makeLogs(5);
      const allLogRows = [...oldLogRows, ...newLogRows];

      const { dispatch, getState }: { dispatch: ThunkDispatch; getState: () => StoreState } = configureStore({
        ...defaultInitialState,
        explore: {
          panes: {
            ['left']: {
              ...defaultInitialState.explore.panes['left'],
              isLive: true,
              queryResponse: {
                state: LoadingState.Streaming,
              },
              logsResult: {
                hasUniqueLabels: false,
                rows: oldLogRows,
              },
            },
          },
        },
      } as unknown as Partial<StoreState>);

      expect(getState().explore.panes['left']?.logsResult?.rows.length).toBe(oldLogRows.length);

      await dispatch(clearLogs({ exploreId: 'left' }));
      await dispatch(
        queryStreamUpdatedAction({
          exploreId: 'left',
          response: {
            request: true,
            traceFrames: [],
            nodeGraphFrames: [],
            rawPrometheusFrames: [],
            flameGraphFrames: [],
            logsResult: {
              hasUniqueLabels: false,
              rows: allLogRows,
            },
          },
        } as unknown as QueryEndedPayload)
      );

      expect(getState().explore.panes['left']?.logsResult?.rows.length).toBe(newLogRows.length);
      expect(getState().explore.panes['left']?.clearedAtIndex).toBe(oldLogRows.length - 1);
    });
  });
});
