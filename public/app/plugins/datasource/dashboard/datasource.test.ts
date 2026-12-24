import { first, lastValueFrom, ReplaySubject } from 'rxjs';
import { MockObservableDataSourceApi } from 'test/mocks/datasource_srv';

import {
  arrayToDataFrame,
  dateTime,
  type DataQueryRequest,
  type DataQueryResponse,
  type DataSourceInstanceSettings,
  getDefaultTimeRange,
  LoadingState,
  type PanelData,
  standardTransformersRegistry,
  FieldType,
  type DataFrame,
  type AdHocVariableFilter,
  DataTopic,
  type Field,
  type FieldConfigSource,
} from '@grafana/data';
import { getPanelPlugin } from '@grafana/data/test';
import { getDataSourceInstance, setPluginImportUtils, setTemplateSrv } from '@grafana/runtime';
import {
  SafeSerializableSceneObject,
  type SceneDataProviderResult,
  SceneDataNode,
  SceneDataTransformer,
  SceneFlexItem,
  SceneFlexLayout,
  type SceneObject,
  SceneTimeRange,
  VizPanel,
} from '@grafana/scenes';
import { getVizPanelKeyForPanelId } from 'app/features/dashboard-scene/utils/utils-panels';
import { runRequest } from 'app/features/query/state/runRequest';
import { TemplateSrv } from 'app/features/templating/template_srv';
import { getStandardTransformers } from 'app/features/transformers/standardTransformers';

import { MIXED_REQUEST_PREFIX, MixedDatasource, mixedRequestId } from '../mixed/MixedDataSource';

import { SHARED_DASHBOARD_QUERY } from './constants';
import { DashboardDatasource } from './datasource';
import { type DashboardQuery } from './types';

jest.mock('rxjs', () => {
  const original = jest.requireActual('rxjs');
  return {
    ...original,
    first: jest.fn(original.first),
  };
});

jest.mock('@grafana/runtime', () => ({
  ...jest.requireActual('@grafana/runtime'),
  getDataSourceInstance: jest.fn(),
}));

standardTransformersRegistry.setInit(getStandardTransformers);
setPluginImportUtils({
  importPanelPlugin: (id: string) => Promise.resolve(getPanelPlugin({})),
  getPanelPluginFromCache: (id: string) => undefined,
});

describe('DashboardDatasource', () => {
  beforeEach(() => {
    jest.clearAllMocks();
  });

  it("should look up the other panel and subscribe to it's data", async () => {
    const { observable } = setup({ refId: 'A', panelId: 1 });

    let rsp: DataQueryResponse | undefined;

    observable.subscribe({ next: (data) => (rsp = data) });

    expect(rsp?.data[0].fields[0].values).toEqual([1, 2, 3]);
  });

  it('should always set response key', async () => {
    const { observable } = setup({ refId: 'A', panelId: 1 });

    let rsp: DataQueryResponse | undefined;

    observable.subscribe({ next: (data) => (rsp = data) });

    expect(rsp?.key).toEqual('source-ds-provider');
  });

  it('Can subscribe to panel data + transforms', async () => {
    const { observable } = setup({ refId: 'A', panelId: 1, withTransforms: true });

    const rsp = await new Promise<DataQueryResponse | undefined>((r) =>
      observable.subscribe({
        next: r,
      })
    );

    expect(rsp?.data[0].fields[1].values).toEqual([3]);
  });

  it('Should activate source provder on observable subscribe and deactivate when completed (if only activator)', async () => {
    const { observable, sourceData } = setup({ refId: 'A', panelId: 1, withTransforms: true });

    const test = observable.subscribe({ next: () => {} });

    expect(sourceData.isActive).toBe(true);

    test.unsubscribe();

    expect(sourceData.isActive).toBe(false);
  });

  it('Should emit only the first value and complete if used within MixedDS', async () => {
    const { observable } = setup({ refId: 'A', panelId: 1 }, `${MIXED_REQUEST_PREFIX}1`);

    observable.subscribe({ next: () => {} });

    expect(first).toHaveBeenCalled();
  });

  it('Should not get the first emission if requestId does not contain the MixedDS prefix', async () => {
    const { observable } = setup({ refId: 'A', panelId: 1 });

    observable.subscribe({ next: () => {} });

    expect(first).not.toHaveBeenCalled();
  });

  it('Should skip the stale Done replayed by the upstream ReplaySubject on time-range change in MixedDS', async () => {
    // The upstream SceneQueryRunner exposes its results via a ReplaySubject(1)
    // that synchronously replays the previous range's Done state on subscribe.
    // The Mixed-DS operator's `first(Done || Error)` used to match that stale
    // Done and complete the substream before the upstream re-ran for the new
    // range, so the chain panel rendered with stale data and never re-rendered
    // when the real Done arrived seconds later.
    const oldRange = makeRange('2026-05-01T00:00:00Z', '2026-05-08T00:00:00Z');
    const newRange = makeRange('2026-05-04T00:00:00Z', '2026-05-08T00:00:00Z');

    const { observable, upstreamStream } = setupWithControllableUpstream(
      { refId: 'A', panelId: 1 },
      `${MIXED_REQUEST_PREFIX}1`,
      newRange
    );

    // Prime the ReplaySubject with the stale Done BEFORE subscribing, so it gets
    // replayed synchronously on subscribe — exactly the production scenario.
    upstreamStream.next(makeResult(LoadingState.Done, arrayToDataFrame([1]), oldRange));

    const emissions: DataQueryResponse[] = [];
    observable.subscribe({ next: (data) => emissions.push(data) });

    await waitForDebounce();
    expect(emissions).toEqual([]);

    // Upstream now re-runs for the new range: Loading then Done.
    upstreamStream.next(makeResult(LoadingState.Loading, arrayToDataFrame([1]), newRange));
    upstreamStream.next(makeResult(LoadingState.Done, arrayToDataFrame([2, 3]), newRange));

    await waitForDebounce();
    expect(emissions).toHaveLength(1);
    expect(emissions[0].state).toBe(LoadingState.Done);
    expect(emissions[0].data[0].fields[0].values).toEqual([2, 3]);
  });

  it('Should still emit the only Done when ranges match (Mixed editor-add path)', async () => {
    // The filter must not skip the editor-add case: same range, single Done emission.
    const range = makeRange('2026-05-04T00:00:00Z', '2026-05-08T00:00:00Z');

    const { observable, upstreamStream } = setupWithControllableUpstream(
      { refId: 'A', panelId: 1 },
      `${MIXED_REQUEST_PREFIX}1`,
      range
    );

    upstreamStream.next(makeResult(LoadingState.Done, arrayToDataFrame([7, 8, 9]), range));

    const emissions: DataQueryResponse[] = [];
    observable.subscribe({ next: (data) => emissions.push(data) });

    await waitForDebounce();
    expect(emissions).toHaveLength(1);
    expect(emissions[0].state).toBe(LoadingState.Done);
    expect(emissions[0].data[0].fields[0].values).toEqual([7, 8, 9]);
  });

  it('Should not drop Done when the chain panel has a different range than the upstream (non-Mixed PanelTimeRange override)', async () => {
    // Regression guard: a chain panel with a PanelTimeRange override (timeFrom,
    // timeShift, ...) legitimately observes ranges that differ from the upstream.
    // The range-mismatch filter only runs on the Mixed-DS path; the non-Mixed
    // path must keep forwarding terminal emissions regardless of range.
    const chainRange = makeRange('2026-05-04T00:00:00Z', '2026-05-08T00:00:00Z');
    const upstreamRange = makeRange('2026-04-27T00:00:00Z', '2026-05-04T00:00:00Z');

    const { observable, upstreamStream } = setupWithControllableUpstream(
      { refId: 'A', panelId: 1 },
      /* non-Mixed requestId */ 'panel-1',
      chainRange
    );

    upstreamStream.next(makeResult(LoadingState.Done, arrayToDataFrame([42]), upstreamRange));

    const emissions: DataQueryResponse[] = [];
    observable.subscribe({ next: (data) => emissions.push(data) });

    await waitForDebounce();
    expect(emissions).toHaveLength(1);
    expect(emissions[0].state).toBe(LoadingState.Done);
    expect(emissions[0].data[0].fields[0].values).toEqual([42]);
  });

  it('Once a stale Done is latched, a later fresh frame on the same stream is dropped', async () => {
    // A chained dashboard-DS panel re-stamps a stale frame with the current range,
    // so it passes the Mixed stale-Done filter and is latched by first(Done). A
    // later fresh frame on the same (completed) stream is then dropped, so recovery
    // must come from DashboardDatasourceBehaviour re-running the consumer.
    const range = makeRange('2026-05-04T00:00:00Z', '2026-05-08T00:00:00Z');

    const { observable, upstreamStream } = setupWithControllableUpstream(
      { refId: 'A', panelId: 1 },
      `${MIXED_REQUEST_PREFIX}1`,
      range
    );

    // Stale content stamped with the current range: kept by the filter, latched by first(Done).
    upstreamStream.next(makeResult(LoadingState.Done, arrayToDataFrame([1]), range));

    const emissions: DataQueryResponse[] = [];
    observable.subscribe({ next: (data) => emissions.push(data) });

    await waitForDebounce();

    expect(emissions).toHaveLength(1);
    expect(emissions[0].state).toBe(LoadingState.Done);
    expect(emissions[0].data[0].fields[0].values).toEqual([1]);

    // A later fresh frame on the same (completed) substream is dropped: the consumer stays stale.
    upstreamStream.next(makeResult(LoadingState.Done, arrayToDataFrame([2, 3]), range));

    await waitForDebounce();

    expect(emissions).toHaveLength(1);
    expect(emissions[0].data[0].fields[0].values).toEqual([1]);
  });

  it('Should still emit Done on the Mixed path when the source range differs from the chain (PanelTimeRange override, #22618)', async () => {
    // Regression for #22618: a Mixed chain panel where the source (or the chain)
    // carries a `PanelTimeRange` override observes an upstream range that
    // legitimately differs from the chain request range. The terminal Done is
    // fresh — it matches the source panel's own current range — so it must be
    // emitted. Before the fix it was compared against the chain request range,
    // never matched, was dropped, and the panel hung in permanent loading.
    const chainRange = makeRange('2026-05-04T00:00:00Z', '2026-05-08T00:00:00Z');
    const sourceRange = makeRange('2026-05-04T01:00:00Z', '2026-05-08T01:00:00Z'); // shifted +1h

    const { observable, upstreamStream } = setupWithControllableUpstream(
      { refId: 'A', panelId: 1 },
      `${MIXED_REQUEST_PREFIX}1`,
      chainRange,
      sourceRange
    );

    const emissions: DataQueryResponse[] = [];
    observable.subscribe({ next: (data) => emissions.push(data) });

    // Upstream runs for the source's own (shifted) range: Loading then Done.
    upstreamStream.next(makeResult(LoadingState.Loading, arrayToDataFrame([1]), sourceRange));
    upstreamStream.next(makeResult(LoadingState.Done, arrayToDataFrame([2, 3]), sourceRange));

    await waitForDebounce();
    expect(emissions).toHaveLength(1);
    expect(emissions[0].state).toBe(LoadingState.Done);
    expect(emissions[0].data[0].fields[0].values).toEqual([2, 3]);
  });

  it('Should not mutate field state in dataframe', async () => {
    const { observable } = setup({ refId: 'A', panelId: 1, withTransforms: true });

    const r = await new Promise<DataQueryResponse | undefined>((resolve) => {
      const test = observable.subscribe({
        next: (data) => {
          test.unsubscribe();
          resolve(data);
        },
      });
    });

    // modifying series in dashboard DS should not affect the original dataframe
    r!.data[0].fields[0].state = {
      calcs: { sum: 3 },
    };

    const r2 = await new Promise<DataQueryResponse | undefined>((resolve) => observable.subscribe({ next: resolve }));

    // on further emissions the result should be the unmodified original dataframe
    expect(r2!.data[0].fields[0].state).toEqual({});
  });

  describe('AdHoc Filtering', () => {
    // Shared test utilities
    interface TestField {
      name: string;
      type: FieldType;
      values: unknown[];
    }

    function createTestFrame(fields: TestField[]) {
      return {
        name: 'TestData',
        fields: fields.map((field) => ({
          name: field.name,
          type: field.type,
          values: field.values,
          config: {},
          state: {},
        })),
        length: fields[0]?.values.length || 0,
        refId: 'A',
      };
    }

    function createQueryRequest(filters: AdHocVariableFilter[], scene: SceneObject, adHocFiltersEnabled?: boolean) {
      return {
        timezone: 'utc',
        targets: [{ refId: 'A', panelId: 1, adHocFiltersEnabled }],
        requestId: '',
        interval: '',
        intervalMs: 0,
        range: getDefaultTimeRange(),
        scopedVars: {
          __sceneObject: new SafeSerializableSceneObject(scene),
        },
        app: '',
        startTime: 0,
        filters: filters,
      };
    }

    // Test AdHoc filtering via the Public API first, to ensure Integration
    describe('Integration (Public API)', () => {
      it('should apply basic filtering end-to-end through public query method', async () => {
        const testFrame = createTestFrame([
          { name: 'name', type: FieldType.string, values: ['John', 'Jane', 'Bob'] },
          { name: 'age', type: FieldType.number, values: [25, 30, 35] },
        ]);

        const scene = new SceneFlexLayout({
          children: [
            new SceneFlexItem({
              body: new VizPanel({
                key: getVizPanelKeyForPanelId(1),
                $data: new SceneDataNode({
                  data: {
                    series: [testFrame],
                    state: LoadingState.Done,
                    timeRange: getDefaultTimeRange(),
                  },
                }),
              }),
            }),
          ],
        });

        const ds = new DashboardDatasource({} as DataSourceInstanceSettings);
        const filters: AdHocVariableFilter[] = [{ key: 'name', operator: '=', value: 'John' }];

        const observable = ds.query(createQueryRequest(filters, scene, true));

        let result: DataQueryResponse | undefined;
        observable.subscribe({ next: (data) => (result = data) });

        expect(result?.data[0].fields[0].values).toEqual(['John']);
        expect(result?.data[0].fields[1].values).toEqual([25]);
        expect(result?.data[0].length).toBe(1);
      });

      it('should respect per-panel adHocFiltersEnabled setting and not filter when disabled', async () => {
        const testFrame = createTestFrame([
          { name: 'name', type: FieldType.string, values: ['John', 'Jane', 'Bob'] },
          { name: 'age', type: FieldType.number, values: [25, 30, 35] },
        ]);

        const scene = new SceneFlexLayout({
          children: [
            new SceneFlexItem({
              body: new VizPanel({
                key: getVizPanelKeyForPanelId(1),
                $data: new SceneDataNode({
                  data: {
                    series: [testFrame],
                    state: LoadingState.Done,
                    timeRange: getDefaultTimeRange(),
                  },
                }),
              }),
            }),
          ],
        });

        const ds = new DashboardDatasource({} as DataSourceInstanceSettings);
        const filters: AdHocVariableFilter[] = [{ key: 'name', operator: '=', value: 'John' }];

        // Test with adHocFiltersEnabled explicitly set to false
        const observable = ds.query(createQueryRequest(filters, scene, false));

        let result: DataQueryResponse | undefined;
        observable.subscribe({ next: (data) => (result = data) });

        // Should return unfiltered data since per-panel setting is disabled
        expect(result?.data[0].fields[0].values).toEqual(['John', 'Jane', 'Bob']);
        expect(result?.data[0].fields[1].values).toEqual([25, 30, 35]);
        expect(result?.data[0].length).toBe(3);
      });

      it('should not filter when adHocFiltersEnabled is undefined (default behavior)', async () => {
        const testFrame = createTestFrame([
          { name: 'name', type: FieldType.string, values: ['John', 'Jane', 'Bob'] },
          { name: 'age', type: FieldType.number, values: [25, 30, 35] },
        ]);

        const scene = new SceneFlexLayout({
          children: [
            new SceneFlexItem({
              body: new VizPanel({
                key: getVizPanelKeyForPanelId(1),
                $data: new SceneDataNode({
                  data: {
                    series: [testFrame],
                    state: LoadingState.Done,
                    timeRange: getDefaultTimeRange(),
                  },
                }),
              }),
            }),
          ],
        });

        const ds = new DashboardDatasource({} as DataSourceInstanceSettings);
        const filters: AdHocVariableFilter[] = [{ key: 'name', operator: '=', value: 'John' }];

        // Test with adHocFiltersEnabled undefined (should default to not filtering)
        const observable = ds.query(createQueryRequest(filters, scene));

        let result: DataQueryResponse | undefined;
        observable.subscribe({ next: (data) => (result = data) });

        // Should return unfiltered data since adHocFiltersEnabled is not set
        expect(result?.data[0].fields[0].values).toEqual(['John', 'Jane', 'Bob']);
        expect(result?.data[0].fields[1].values).toEqual([25, 30, 35]);
        expect(result?.data[0].length).toBe(3);
      });

      it('should apply filtering when adHocFiltersEnabled is explicitly enabled', async () => {
        const testFrame = createTestFrame([
          { name: 'name', type: FieldType.string, values: ['John', 'Jane', 'Bob'] },
          { name: 'age', type: FieldType.number, values: [25, 30, 35] },
        ]);

        const scene = new SceneFlexLayout({
          children: [
            new SceneFlexItem({
              body: new VizPanel({
                key: getVizPanelKeyForPanelId(1),
                $data: new SceneDataNode({
                  data: {
                    series: [testFrame],
                    state: LoadingState.Done,
                    timeRange: getDefaultTimeRange(),
                  },
                }),
              }),
            }),
          ],
        });

        const ds = new DashboardDatasource({} as DataSourceInstanceSettings);
        const filters: AdHocVariableFilter[] = [{ key: 'name', operator: '=', value: 'John' }];

        // Test with adHocFiltersEnabled explicitly set to true
        const observable = ds.query(createQueryRequest(filters, scene, true));

        let result: DataQueryResponse | undefined;
        observable.subscribe({ next: (data) => (result = data) });

        // Should return filtered data since adHocFiltersEnabled is enabled
        expect(result?.data[0].fields[0].values).toEqual(['John']);
        expect(result?.data[0].fields[1].values).toEqual([25]);
        expect(result?.data[0].length).toBe(1);
      });

      it('should apply not-equal filtering when adHocFiltersEnabled is enabled', async () => {
        const testFrame = createTestFrame([
          { name: 'name', type: FieldType.string, values: ['John', 'Jane', 'Bob'] },
          { name: 'age', type: FieldType.number, values: [25, 30, 35] },
        ]);

        const scene = new SceneFlexLayout({
          children: [
            new SceneFlexItem({
              body: new VizPanel({
                key: getVizPanelKeyForPanelId(1),
                $data: new SceneDataNode({
                  data: {
                    series: [testFrame],
                    state: LoadingState.Done,
                    timeRange: getDefaultTimeRange(),
                  },
                }),
              }),
            }),
          ],
        });

        const ds = new DashboardDatasource({} as DataSourceInstanceSettings);
        const filters: AdHocVariableFilter[] = [{ key: 'name', operator: '!=', value: 'John' }];

        // Test with adHocFiltersEnabled explicitly set to true
        const observable = ds.query(createQueryRequest(filters, scene, true));

        let result: DataQueryResponse | undefined;
        observable.subscribe({ next: (data) => (result = data) });

        // Should return filtered data excluding 'John'
        expect(result?.data[0].fields[0].values).toEqual(['Jane', 'Bob']);
        expect(result?.data[0].fields[1].values).toEqual([30, 35]);
        expect(result?.data[0].length).toBe(2);
      });

      it('should apply multiple filters with AND logic through public API', async () => {
        const testFrame = createTestFrame([
          { name: 'name', type: FieldType.string, values: ['John', 'Jane', 'Bob'] },
          { name: 'status', type: FieldType.string, values: ['active', 'active', 'inactive'] },
        ]);

        const scene = new SceneFlexLayout({
          children: [
            new SceneFlexItem({
              body: new VizPanel({
                key: getVizPanelKeyForPanelId(1),
                $data: new SceneDataNode({
                  data: {
                    series: [testFrame],
                    state: LoadingState.Done,
                    timeRange: getDefaultTimeRange(),
                  },
                }),
              }),
            }),
          ],
        });

        const ds = new DashboardDatasource({} as DataSourceInstanceSettings);
        const filters: AdHocVariableFilter[] = [
          { key: 'name', operator: '!=', value: 'John' },
          { key: 'status', operator: '=', value: 'active' },
        ];

        const observable = ds.query(createQueryRequest(filters, scene, true));

        let result: DataQueryResponse | undefined;
        observable.subscribe({ next: (data) => (result = data) });

        expect(result?.data[0].fields[0].values).toEqual(['Jane']);
        expect(result?.data[0].fields[1].values).toEqual(['active']);
        expect(result?.data[0].length).toBe(1);
      });
    });

    // Now test AdHoc filtering with unit-tests to test all aspects of behaviour.
    // Here we test a private method, which allows for smaller, simpler,
    // faster tests.
    // This is the bottom of the 'Test Pyramid'
    describe('Algorithm (but by testing a Private Method)', () => {
      const ds = new DashboardDatasource({} as DataSourceInstanceSettings);

      // Type-safe interface for accessing private methods in tests
      interface DashboardDatasourceWithPrivateMethods {
        applyAdHocFilters: (frame: DataFrame, filters: AdHocVariableFilter[]) => DataFrame;
      }

      it('should apply equality filter correctly', () => {
        const frame = createTestFrame([
          { name: 'name', type: FieldType.string, values: ['John', 'Jane', 'Bob'] },
          { name: 'age', type: FieldType.number, values: [25, 30, 35] },
        ]);

        const result = (ds as unknown as DashboardDatasourceWithPrivateMethods).applyAdHocFilters(frame, [
          { key: 'name', operator: '=', value: 'John' },
        ]);

        expect(result.fields[0].values).toEqual(['John']);
        expect(result.fields[1].values).toEqual([25]);
        expect(result.length).toBe(1);
      });

      it('should apply not-equal filter correctly', () => {
        const frame = createTestFrame([
          { name: 'name', type: FieldType.string, values: ['John', 'Jane', 'Bob'] },
          { name: 'age', type: FieldType.number, values: [25, 30, 35] },
        ]);

        const result = (ds as unknown as DashboardDatasourceWithPrivateMethods).applyAdHocFilters(frame, [
          { key: 'name', operator: '!=', value: 'John' },
        ]);

        expect(result.fields[0].values).toEqual(['Jane', 'Bob']);
        expect(result.fields[1].values).toEqual([30, 35]);
        expect(result.length).toBe(2);
      });

      it('should apply multiple filters with AND logic', () => {
        const frame = createTestFrame([
          { name: 'name', type: FieldType.string, values: ['John', 'Jane', 'Bob'] },
          { name: 'status', type: FieldType.string, values: ['active', 'active', 'inactive'] },
        ]);

        const result = (ds as unknown as DashboardDatasourceWithPrivateMethods).applyAdHocFilters(frame, [
          { key: 'name', operator: '!=', value: 'John' },
          { key: 'status', operator: '=', value: 'active' },
        ]);

        expect(result.fields[0].values).toEqual(['Jane']);
        expect(result.fields[1].values).toEqual(['active']);
        expect(result.length).toBe(1);
      });

      it('should handle null values correctly', () => {
        const frame = createTestFrame([
          { name: 'name', type: FieldType.string, values: ['John', null, 'Bob'] },
          { name: 'age', type: FieldType.number, values: [25, 30, 35] },
        ]);

        const result = (ds as unknown as DashboardDatasourceWithPrivateMethods).applyAdHocFilters(frame, [
          { key: 'name', operator: '!=', value: 'John' },
        ]);

        expect(result.fields[0].values).toEqual([null, 'Bob']);
        expect(result.fields[1].values).toEqual([30, 35]);
        expect(result.length).toBe(2);
      });

      it('should apply equality filter on numeric fields', () => {
        const frame = createTestFrame([
          { name: 'name', type: FieldType.string, values: ['John', 'Jane', 'Bob'] },
          { name: 'age', type: FieldType.number, values: [25, 30, 35] },
        ]);

        const result = (ds as unknown as DashboardDatasourceWithPrivateMethods).applyAdHocFilters(frame, [
          { key: 'age', operator: '=', value: '30' },
        ]);

        expect(result.fields[0].values).toEqual(['Jane']);
        expect(result.fields[1].values).toEqual([30]);
        expect(result.length).toBe(1);
      });

      it('should apply not-equal filter on numeric fields', () => {
        const frame = createTestFrame([
          { name: 'name', type: FieldType.string, values: ['John', 'Jane', 'Bob'] },
          { name: 'age', type: FieldType.number, values: [25, 30, 35] },
        ]);

        const result = (ds as unknown as DashboardDatasourceWithPrivateMethods).applyAdHocFilters(frame, [
          { key: 'age', operator: '!=', value: '30' },
        ]);

        expect(result.fields[0].values).toEqual(['John', 'Bob']);
        expect(result.fields[1].values).toEqual([25, 35]);
        expect(result.length).toBe(2);
      });

      it('should handle numeric fields with null values', () => {
        const frame = createTestFrame([
          { name: 'name', type: FieldType.string, values: ['John', 'Jane', 'Bob'] },
          { name: 'age', type: FieldType.number, values: [25, null, 35] },
        ]);

        const result = (ds as unknown as DashboardDatasourceWithPrivateMethods).applyAdHocFilters(frame, [
          { key: 'age', operator: '!=', value: '25' },
        ]);

        expect(result.fields[0].values).toEqual(['Jane', 'Bob']);
        expect(result.fields[1].values).toEqual([null, 35]);
        expect(result.length).toBe(2);
      });

      it('should handle mixed string and numeric filtering', () => {
        const frame = createTestFrame([
          { name: 'name', type: FieldType.string, values: ['John', 'Jane', 'Bob', 'Alice'] },
          { name: 'age', type: FieldType.number, values: [25, 30, 25, 35] },
        ]);

        const result = (ds as unknown as DashboardDatasourceWithPrivateMethods).applyAdHocFilters(frame, [
          { key: 'name', operator: '!=', value: 'Bob' },
          { key: 'age', operator: '=', value: '25' },
        ]);

        // Should match: name != 'Bob' AND age = 25
        // John: !Bob + 25 ✓
        // Jane: !Bob + 30 ✗
        // Bob: Bob + 25 ✗
        // Alice: !Bob + 35 ✗
        expect(result.fields[0].values).toEqual(['John']);
        expect(result.fields[1].values).toEqual([25]);
        expect(result.length).toBe(1);
      });

      it('should handle floating point numbers correctly', () => {
        const frame = createTestFrame([
          { name: 'name', type: FieldType.string, values: ['Alice', 'Bob', 'Charlie', 'Diana'] },
          { name: 'score', type: FieldType.number, values: [95.5, 87.25, 95.5, 92.0] },
        ]);

        const result = (ds as unknown as DashboardDatasourceWithPrivateMethods).applyAdHocFilters(frame, [
          { key: 'score', operator: '=', value: '95.5' },
        ]);

        expect(result.fields[0].values).toEqual(['Alice', 'Charlie']);
        expect(result.fields[1].values).toEqual([95.5, 95.5]);
        expect(result.length).toBe(2);
      });

      it('should handle floating point numbers with != operator', () => {
        const frame = createTestFrame([
          { name: 'name', type: FieldType.string, values: ['Alice', 'Bob', 'Charlie'] },
          { name: 'temperature', type: FieldType.number, values: [98.6, 99.1, 98.6] },
        ]);

        const result = (ds as unknown as DashboardDatasourceWithPrivateMethods).applyAdHocFilters(frame, [
          { key: 'temperature', operator: '!=', value: '98.6' },
        ]);

        expect(result.fields[0].values).toEqual(['Bob']);
        expect(result.fields[1].values).toEqual([99.1]);
        expect(result.length).toBe(1);
      });

      it('should handle precision edge cases with floats', () => {
        const frame = createTestFrame([
          { name: 'name', type: FieldType.string, values: ['Test1', 'Test2', 'Test3'] },
          { name: 'value', type: FieldType.number, values: [0.1 + 0.2, 0.3, 1.0000001] },
        ]);

        // Note: 0.1 + 0.2 !== 0.3 in JavaScript due to floating point precision
        const result = (ds as unknown as DashboardDatasourceWithPrivateMethods).applyAdHocFilters(frame, [
          { key: 'value', operator: '=', value: '0.3' },
        ]);

        // Should only match the exact 0.3, not the computed 0.1 + 0.2
        expect(result.fields[0].values).toEqual(['Test2']);
        expect(result.fields[1].values).toEqual([0.3]);
        expect(result.length).toBe(1);
      });

      it('should handle empty data frames', () => {
        const frame = createTestFrame([
          { name: 'name', type: FieldType.string, values: [] },
          { name: 'age', type: FieldType.number, values: [] },
        ]);

        const result = (ds as unknown as DashboardDatasourceWithPrivateMethods).applyAdHocFilters(frame, [
          { key: 'name', operator: '=', value: 'John' },
        ]);

        expect(result.fields[0].values).toEqual([]);
        expect(result.fields[1].values).toEqual([]);
        expect(result.length).toBe(0);
      });

      it.skip('should handle remaining operators', () => {
        // Not yet implemented, so we explicitly don't specify any behaviour for this
      });

      it.skip('should handle remaining field types (eg. date)', () => {
        // Not yet implemented, so we explicitly don't specify any behaviour for this
      });

      it('should handle filters on missing fields with = operator', () => {
        const frame = createTestFrame([
          { name: 'name', type: FieldType.string, values: ['John', 'Jane', 'Bob'] },
          { name: 'age', type: FieldType.number, values: [25, 30, 35] },
        ]);

        const result = (ds as unknown as DashboardDatasourceWithPrivateMethods).applyAdHocFilters(frame, [
          { key: 'missing_field', operator: '=', value: 'test' },
        ]);

        // Should return empty result since field doesn't exist
        expect(result.fields[0].values).toEqual([]);
        expect(result.fields[1].values).toEqual([]);
        expect(result.length).toBe(0);
      });

      it('should handle filters on missing fields with != operator', () => {
        const frame = createTestFrame([
          { name: 'name', type: FieldType.string, values: ['John', 'Jane', 'Bob'] },
          { name: 'age', type: FieldType.number, values: [25, 30, 35] },
        ]);

        const result = (ds as unknown as DashboardDatasourceWithPrivateMethods).applyAdHocFilters(frame, [
          { key: 'missing_field', operator: '!=', value: 'test' },
        ]);

        // Should return all rows since field doesn't exist (all rows are "not equal")
        expect(result.fields[0].values).toEqual(['John', 'Jane', 'Bob']);
        expect(result.fields[1].values).toEqual([25, 30, 35]);
        expect(result.length).toBe(3);
      });

      it('should handle complex filtering scenario', () => {
        const frame = createTestFrame([
          { name: 'name', type: FieldType.string, values: ['John', 'Jane', 'Admin', 'Bob'] },
          { name: 'status', type: FieldType.string, values: ['active', 'inactive', 'active', 'active'] },
          { name: 'age', type: FieldType.number, values: [25, 30, 35, 40] },
        ]);

        const result = (ds as unknown as DashboardDatasourceWithPrivateMethods).applyAdHocFilters(frame, [
          { key: 'status', operator: '=', value: 'active' },
          { key: 'name', operator: '!=', value: 'Admin' },
          { key: 'missing_field', operator: '!=', value: 'ignored' }, // Should be ignored
        ]);

        // Should match: status=active AND name!=Admin
        // John: active + !Admin ✓
        // Jane: inactive + !Admin ✗
        // Admin: active + Admin ✗
        // Bob: active + !Admin ✓
        expect(result.fields[0].values).toEqual(['John', 'Bob']);
        expect(result.fields[1].values).toEqual(['active', 'active']);
        expect(result.fields[2].values).toEqual([25, 40]);
        expect(result.length).toBe(2);
      });
    });

    describe('getDrilldownsApplicability', () => {
      const ds = new DashboardDatasource({} as DataSourceInstanceSettings);

      it('should mark supported operators as applicable', async () => {
        const result = await ds.getDrilldownsApplicability({
          filters: [
            { key: 'name', operator: '=', value: 'John' },
            { key: 'age', operator: '!=', value: '25' },
          ],
          queries: [{ refId: 'A', panelId: 1, adHocFiltersEnabled: true }],
        });

        expect(result).toEqual([
          { key: 'name', applicable: true },
          { key: 'age', applicable: true },
        ]);
      });

      it('should return empty array when no query has adHocFiltersEnabled enabled', async () => {
        const result = await ds.getDrilldownsApplicability({
          filters: [
            { key: 'name', operator: '=', value: 'John' },
            { key: 'age', operator: '!=', value: '25' },
          ],
          queries: [{ refId: 'A', panelId: 1, adHocFiltersEnabled: false }],
        });

        expect(result).toEqual([]);
      });

      it('should return empty array when queries is undefined', async () => {
        const result = await ds.getDrilldownsApplicability({
          filters: [
            { key: 'name', operator: '=', value: 'John' },
            { key: 'age', operator: '!=', value: '25' },
          ],
        });

        expect(result).toEqual([]);
      });

      it('should mark unsupported operators as not applicable with reason', async () => {
        const result = await ds.getDrilldownsApplicability({
          filters: [
            { key: 'name', operator: '>', value: 'John' },
            { key: 'age', operator: '<', value: '25' },
            { key: 'score', operator: '=~', value: 'pattern' },
          ],
          queries: [{ refId: 'A', panelId: 1, adHocFiltersEnabled: true }],
        });

        expect(result).toEqual([
          {
            key: 'name',
            applicable: false,
            reason: "Operator '>' is not supported. Only '=' and '!=' operators are supported.",
          },
          {
            key: 'age',
            applicable: false,
            reason: "Operator '<' is not supported. Only '=' and '!=' operators are supported.",
          },
          {
            key: 'score',
            applicable: false,
            reason: "Operator '=~' is not supported. Only '=' and '!=' operators are supported.",
          },
        ]);
      });

      it('should handle mixed applicable and non-applicable filters', async () => {
        const result = await ds.getDrilldownsApplicability({
          filters: [
            { key: 'name', operator: '=', value: 'John' },
            { key: 'age', operator: '>', value: '25' },
            { key: 'status', operator: '!=', value: 'active' },
          ],
          queries: [{ refId: 'A', panelId: 1, adHocFiltersEnabled: true }],
        });

        expect(result).toEqual([
          { key: 'name', applicable: true },
          {
            key: 'age',
            applicable: false,
            reason: "Operator '>' is not supported. Only '=' and '!=' operators are supported.",
          },
          { key: 'status', applicable: true },
        ]);
      });

      it('should handle empty filters array', async () => {
        const result = await ds.getDrilldownsApplicability({ filters: [] });
        expect(result).toEqual([]);
      });

      it('should handle missing options', async () => {
        const result = await ds.getDrilldownsApplicability();
        expect(result).toEqual([]);
      });
    });
  });

  describe('Source panel id', () => {
    it('tags each series frame with its source panel id and keeps the existing meta', async () => {
      const { query } = setupWithSourcePanels([{ panelId: 2 }]);

      const rsp = await lastValueFrom(query({ refId: 'B', panelId: 2 }));

      expect(rsp.data).toHaveLength(1);
      expect(rsp.data[0].meta).toEqual({
        executedQueryString: 'up',
        custom: { x: 'kept', dashboardSourcePanelId: 2 },
      });
    });

    it('keeps refIds, fields and field config as the source panel returns them', async () => {
      const fieldConfig: FieldConfigSource = { defaults: { unit: 'percent', min: 0 }, overrides: [] };
      const { query } = setupWithSourcePanels([{ panelId: 2, fieldConfig }]);

      const rsp = await lastValueFrom(query({ refId: 'B', panelId: 2 }));

      expect(rsp.data[0].refId).toBe('A');
      expect(rsp.data[0].fields.map((field: Field) => field.config)).toEqual([{}, { decimals: 3 }]);
      expect(rsp.data[0].fields[1].values).toEqual([10, 20]);
    });

    it('tags frames from several source panels in a Mixed panel with their own panel id', async () => {
      const { query } = setupWithSourcePanels([{ panelId: 1 }, { panelId: 2 }]);

      const [rspA, rspB] = await Promise.all([
        lastValueFrom(query({ refId: 'A', panelId: 1 }, mixedRequestId(0))),
        lastValueFrom(query({ refId: 'B', panelId: 2 }, mixedRequestId(1))),
      ]);

      expect(rspA.data[0].refId).toBe('A');
      expect(rspA.data[0].meta?.custom?.dashboardSourcePanelId).toBe(1);
      expect(rspB.data[0].refId).toBe('A');
      expect(rspB.data[0].meta?.custom?.dashboardSourcePanelId).toBe(2);
    });

    it('leaves the annotations topic unchanged', async () => {
      const rsp = await lastValueFrom(
        setupWithAnnotations({ refId: 'B', panelId: 1, topic: DataTopic.Annotations }).observable
      );

      expect(rsp.data[0].refId).toBeUndefined();
      expect(rsp.data[0].meta).toEqual({ dataTopic: DataTopic.Series });
    });
  });

  describe('Hidden queries', () => {
    const dashboardQuery = (refId: string, panelId: number, hide = false): DashboardQuery => ({
      refId,
      panelId,
      hide,
      datasource: { uid: SHARED_DASHBOARD_QUERY },
    });

    it.each([
      {
        desc: 'shows only the first source panel when the second query is hidden',
        targets: [dashboardQuery('A', 1), dashboardQuery('B', 2, true)],
        expected: ['cpu'],
      },
      {
        desc: 'shows only the second source panel when the first query is hidden',
        targets: [dashboardQuery('A', 1, true), dashboardQuery('B', 2)],
        expected: ['memory'],
      },
      {
        desc: 'shows every query of a source panel when one of them has the refId of a hidden query',
        targets: [dashboardQuery('A', 3), dashboardQuery('B', 2, true)],
        expected: ['requests', 'errors'],
      },
      {
        desc: 'hides every query of a source panel',
        targets: [dashboardQuery('A', 3, true), dashboardQuery('B', 2)],
        expected: ['memory'],
      },
      {
        desc: 'hides a query of another data source without hiding a source panel query with the same refId',
        targets: [dashboardQuery('A', 3), { refId: 'B', hide: true, datasource: { uid: 'other' } }],
        expected: ['requests', 'errors'],
      },
    ])('$desc in a Mixed panel', async ({ targets, expected }) => {
      const { ds, buildRequest } = setupWithSourcePanels([
        { panelId: 1, series: [{ ...makeSourceFrame(), name: 'cpu' }] },
        { panelId: 2, series: [{ ...makeSourceFrame(), name: 'memory' }] },
        {
          panelId: 3,
          series: [
            { ...makeSourceFrame(), name: 'requests' },
            { ...makeSourceFrame(), name: 'errors', refId: 'B' },
          ],
        },
      ]);
      const other = new MockObservableDataSourceApi('Other', [{ data: [{ name: 'other', refId: 'B' }] }]);
      jest
        .mocked(getDataSourceInstance)
        .mockImplementation(async (ref) => (ref === SHARED_DASHBOARD_QUERY ? ds : other));
      setTemplateSrv(new TemplateSrv());

      const mixed = new MixedDatasource({} as DataSourceInstanceSettings);
      const data = await lastValueFrom(runRequest(mixed, buildRequest(targets)));

      expect(data.state).toBe(LoadingState.Done);
      expect(data.series.map((frame) => frame.name)).toEqual(expected);
    });

    it('does not activate the source panel of a hidden query', () => {
      const { observable, sourceData } = setup({ refId: 'A', panelId: 1, hide: true });

      let rsp: DataQueryResponse | undefined;
      observable.subscribe({ next: (data) => (rsp = data) });

      expect(rsp).toEqual({ data: [] });
      expect(sourceData.isActive).toBe(false);
    });

    it('runs the first visible query', async () => {
      const { ds, buildRequest } = setupWithSourcePanels([{ panelId: 1 }, { panelId: 2 }]);

      const rsp = await lastValueFrom(
        ds.query(buildRequest([dashboardQuery('A', 1, true), dashboardQuery('B', 2), dashboardQuery('C', 1)]))
      );

      expect(rsp.data.map((frame) => frame.meta.custom.dashboardSourcePanelId)).toEqual([2]);
    });

    it('fails filterQuery only when the query is hidden', () => {
      const ds = new DashboardDatasource({} as DataSourceInstanceSettings);

      expect(ds.filterQuery(dashboardQuery('A', 1))).toBe(true);
      expect(ds.filterQuery(dashboardQuery('A', 1, true))).toBe(false);
    });
  });

  describe('Source frame isolation', () => {
    function buildSourceScene(sourceFrame: DataFrame) {
      const scene = new SceneFlexLayout({
        children: [
          new SceneFlexItem({
            body: new VizPanel({
              key: getVizPanelKeyForPanelId(1),
              $data: new SceneDataNode({
                data: {
                  series: [sourceFrame],
                  state: LoadingState.Done,
                  timeRange: getDefaultTimeRange(),
                },
              }),
            }),
          }),
        ],
      });

      const ds = new DashboardDatasource({} as DataSourceInstanceSettings);
      return ds.query({
        timezone: 'utc',
        targets: [{ refId: 'A', panelId: 1 }],
        requestId: '',
        interval: '',
        intervalMs: 0,
        range: getDefaultTimeRange(),
        scopedVars: { __sceneObject: new SafeSerializableSceneObject(scene) },
        app: '',
        startTime: 0,
      });
    }

    it('hands the consuming panel its own value buffers, not the source panel ones', async () => {
      const sourceFrame: DataFrame = {
        refId: 'A',
        fields: [
          { name: 'time', type: FieldType.time, values: [1, 2, 3], nanos: [10, 20, 30], config: {} },
          { name: 'name', type: FieldType.string, values: ['John', 'Jane', 'Bob'], config: {} },
        ],
        length: 3,
      };

      const rsp = await lastValueFrom(buildSourceScene(sourceFrame));

      expect(rsp.data[0].fields[1].values).not.toBe(sourceFrame.fields[1].values);
      expect(rsp.data[0].fields[0].nanos).not.toBe(sourceFrame.fields[0].nanos);

      // Anything downstream may mutate a frame in place - a table transformation, the data
      // inspector, a MutableDataFrame built from it. That must not reach the source panel (#131861).
      rsp.data[0].fields[1].values.length = 0;
      rsp.data[0].fields[0].nanos!.length = 0;
      expect(sourceFrame.fields[1].values).toEqual(['John', 'Jane', 'Bob']);
      expect(sourceFrame.fields[0].nanos).toEqual([10, 20, 30]);
    });
  });

  describe('Annotation Handling', () => {
    it('should NOT include annotations from source panel in regular query response', async () => {
      const { observable } = setupWithAnnotations({ refId: 'A', panelId: 1 });

      let rsp: DataQueryResponse | undefined;
      observable.subscribe({ next: (data) => (rsp = data) });

      // Should only have series data, no annotations
      expect(rsp?.data.length).toBe(1);
      expect(rsp?.data[0].fields[0].values).toEqual([1, 2, 3]);

      // Verify no annotation frames are included
      const annotationFrames = rsp?.data.filter((frame) => frame.meta?.dataTopic === DataTopic.Annotations);
      expect(annotationFrames?.length).toBe(0);
    });

    it('should return annotations as series when query topic is DataTopic.Annotations', async () => {
      const { observable } = setupWithAnnotations({ refId: 'A', panelId: 1, topic: DataTopic.Annotations });

      let rsp: DataQueryResponse | undefined;
      observable.subscribe({ next: (data) => (rsp = data) });

      // Should return annotation data as series (with dataTopic changed to Series)
      expect(rsp?.data.length).toBe(1);
      expect(rsp?.data[0].name).toBe('Test Annotation');
      // The dataTopic should be changed to Series when querying for annotations
      expect(rsp?.data[0].meta?.dataTopic).toBe(DataTopic.Series);
    });

    it('should not leak annotations when source panel has annotations and toggle is off', async () => {
      // This test ensures that when annotations are toggled off at the dashboard level,
      // DashboardDS panels don't continue showing them from the source panel's cached data
      const { observable } = setupWithAnnotations({ refId: 'A', panelId: 1 });

      let rsp: DataQueryResponse | undefined;
      observable.subscribe({ next: (data) => (rsp = data) });

      // Verify that annotations from source panel are NOT included in response
      // This is critical for annotation toggle to work correctly on DashboardDS panels
      const hasAnnotations = rsp?.data.some(
        (frame) => frame.meta?.dataTopic === DataTopic.Annotations || frame.name === 'Test Annotation'
      );
      expect(hasAnnotations).toBe(false);
    });

    it('should only return series data even when source has both series and annotations', async () => {
      const { observable } = setupWithAnnotations({ refId: 'A', panelId: 1 });

      let rsp: DataQueryResponse | undefined;
      observable.subscribe({ next: (data) => (rsp = data) });

      // All returned frames should be series data, not annotations
      rsp?.data.forEach((frame) => {
        expect(frame.meta?.dataTopic).not.toBe(DataTopic.Annotations);
      });

      // Should have the series data from the source panel
      expect(rsp?.data[0].fields[0].values).toEqual([1, 2, 3]);
    });
  });
});

function setupWithAnnotations(query: DashboardQuery, requestId?: string) {
  const annotationFrame: DataFrame = {
    name: 'Test Annotation',
    fields: [
      { name: 'time', type: FieldType.time, values: [1000, 2000], config: {} },
      { name: 'text', type: FieldType.string, values: ['Annotation 1', 'Annotation 2'], config: {} },
    ],
    length: 2,
    meta: {
      dataTopic: DataTopic.Annotations,
    },
  };

  const sourceData = new SceneDataTransformer({
    $data: new SceneDataNode({
      data: {
        series: [arrayToDataFrame([1, 2, 3])],
        annotations: [annotationFrame],
        state: LoadingState.Done,
        timeRange: getDefaultTimeRange(),
      },
    }),
    transformations: [],
  });

  const scene = new SceneFlexLayout({
    children: [
      new SceneFlexItem({
        body: new VizPanel({
          key: getVizPanelKeyForPanelId(1),
          $data: sourceData,
        }),
      }),
    ],
  });

  const ds = new DashboardDatasource({} as DataSourceInstanceSettings);

  const observable = ds.query({
    timezone: 'utc',
    targets: [query],
    requestId: requestId ?? '',
    interval: '',
    intervalMs: 0,
    range: getDefaultTimeRange(),
    scopedVars: {
      __sceneObject: new SafeSerializableSceneObject(scene),
    },
    app: '',
    startTime: 0,
  });

  return { observable, sourceData };
}

function makeSourceFrame(): DataFrame {
  return {
    refId: 'A',
    fields: [
      { name: 'time', type: FieldType.time, values: [1000, 2000], config: {} },
      { name: 'value', type: FieldType.number, values: [10, 20], config: { decimals: 3 } },
    ],
    length: 2,
    meta: { executedQueryString: 'up', custom: { x: 'kept' } },
  };
}

function setupWithSourcePanels(
  sources: Array<{ panelId: number; fieldConfig?: FieldConfigSource; series?: DataFrame[] }>
) {
  const scene = new SceneFlexLayout({
    children: sources.map(
      ({ panelId, fieldConfig, series = [makeSourceFrame()] }) =>
        new SceneFlexItem({
          body: new VizPanel({
            key: getVizPanelKeyForPanelId(panelId),
            ...(fieldConfig && { fieldConfig }),
            $data: new SceneDataNode({
              data: {
                series,
                state: LoadingState.Done,
                timeRange: getDefaultTimeRange(),
              },
            }),
          }),
        })
    ),
  });

  const ds = new DashboardDatasource({} as DataSourceInstanceSettings);

  const buildRequest = (targets: DashboardQuery[], requestId = ''): DataQueryRequest<DashboardQuery> => ({
    timezone: 'utc',
    targets,
    requestId,
    interval: '',
    intervalMs: 0,
    range: getDefaultTimeRange(),
    scopedVars: {
      __sceneObject: new SafeSerializableSceneObject(scene),
    },
    app: '',
    startTime: 0,
  });

  const query = (target: DashboardQuery, requestId = '') => ds.query(buildRequest([target], requestId));

  return { ds, buildRequest, query };
}

function makeRange(fromIso: string, toIso: string) {
  const from = dateTime(fromIso);
  const to = dateTime(toIso);
  return { from, to, raw: { from, to } };
}

function makeResult(
  state: LoadingState,
  frame: DataFrame,
  range: ReturnType<typeof makeRange>
): SceneDataProviderResult {
  const data: PanelData = {
    series: [frame],
    state,
    timeRange: range,
    request: {
      requestId: 'upstream-req',
      interval: '',
      intervalMs: 0,
      range,
      scopedVars: {},
      targets: [],
      timezone: 'utc',
      app: '',
      startTime: 0,
    },
  };
  return { origin: undefined as unknown as SceneDataProviderResult['origin'], data };
}

function waitForDebounce() {
  // datasource.ts uses debounceTime(50) followed by the Mixed-DS operator which adds
  // an internal 400ms debounce on the first Done. Wait long enough for both to drain.
  return new Promise((r) => setTimeout(r, 600));
}

function setupWithControllableUpstream(
  query: DashboardQuery,
  requestId: string,
  range: ReturnType<typeof makeRange>,
  // The source panel's own current range. Defaults to the chain request range
  // (no override). Pass a different value to model a source/chain with a
  // `PanelTimeRange` override, where the source's range differs from the chain.
  sourceRange: ReturnType<typeof makeRange> = range
) {
  // Match production: upstream SceneQueryRunner exposes a ReplaySubject(1) so
  // subscribers attaching after the upstream has already emitted Done get the
  // stale Done replayed synchronously on subscribe.
  const upstreamStream = new ReplaySubject<SceneDataProviderResult>(1);

  const sourceData = new SceneDataNode({
    data: {
      series: [arrayToDataFrame([0])],
      state: LoadingState.Done,
      timeRange: getDefaultTimeRange(),
    },
  });
  jest.spyOn(sourceData, 'getResultsStream').mockReturnValue(upstreamStream);

  const scene = new SceneFlexLayout({
    children: [
      new SceneFlexItem({
        body: new VizPanel({
          key: getVizPanelKeyForPanelId(1),
          // The source panel's effective range — `DashboardDatasource` reads
          // this via `sceneGraph.getTimeRange` to decide whether an upstream
          // terminal emission is fresh or a stale replay.
          $timeRange: new SceneTimeRange({
            from: sourceRange.from.toISOString(),
            to: sourceRange.to.toISOString(),
          }),
          $data: sourceData,
        }),
      }),
    ],
  });

  const ds = new DashboardDatasource({} as DataSourceInstanceSettings);

  const observable = ds.query({
    timezone: 'utc',
    targets: [query],
    requestId,
    interval: '',
    intervalMs: 0,
    range,
    scopedVars: {
      __sceneObject: new SafeSerializableSceneObject(scene),
    },
    app: '',
    startTime: 0,
  });

  return { observable, upstreamStream, sourceData };
}

function setup(query: DashboardQuery, requestId?: string) {
  const sourceData = new SceneDataTransformer({
    $data: new SceneDataNode({
      data: {
        series: [arrayToDataFrame([1, 2, 3])],
        state: LoadingState.Done,
        timeRange: getDefaultTimeRange(),
      },
    }),
    transformations: [{ id: 'reduce', options: {} }],
  });

  const scene = new SceneFlexLayout({
    children: [
      new SceneFlexItem({
        body: new VizPanel({
          key: getVizPanelKeyForPanelId(1),
          $data: sourceData,
        }),
      }),
    ],
  });

  const ds = new DashboardDatasource({} as DataSourceInstanceSettings);

  const observable = ds.query({
    timezone: 'utc',
    targets: [query],
    requestId: requestId ?? '',
    interval: '',
    intervalMs: 0,
    range: getDefaultTimeRange(),
    scopedVars: {
      __sceneObject: new SafeSerializableSceneObject(scene),
    },
    app: '',
    startTime: 0,
  });

  return { observable, sourceData };
}
