import { of } from 'rxjs';
import { makeDataSourceSettings } from 'test/helpers/makeDataSourceSettings';
import { seedDataSources } from 'test/helpers/seedDataSources';
import { MockDataSourceApi } from 'test/mocks/datasource_srv';

import {
  type DataQueryRequest,
  type DataSourceApi,
  getDefaultTimeRange,
  LoadingState,
  type PanelData,
} from '@grafana/data';
import { getPanelPlugin } from '@grafana/data/test';
import { setPluginImportUtils, setTemplateSrv } from '@grafana/runtime';
import { FlagKeys } from '@grafana/runtime/internal';
import { CustomVariable, SceneQueryRunner, SceneVariableSet, VizPanel } from '@grafana/scenes';
import { type PanelQueryKind } from '@grafana/schema/apis/dashboard.grafana.app/v2';
import { setTestFlags } from '@grafana/test-utils/unstable';
import { updateQueries } from 'app/features/query/state/updateQueries';
import { TemplateSrv } from 'app/features/templating/template_srv';
import { MIXED_DATASOURCE_NAME } from 'app/plugins/datasource/mixed/MixedDataSource';

import { DashboardScene } from '../scene/DashboardScene';
import { DefaultGridLayoutManager } from '../scene/layout-default/DefaultGridLayoutManager';
import { vizPanelToPanel } from '../serialization/transformSceneToSaveModel';
import { getVizPanelQueries } from '../serialization/transformSceneToSaveModelSchemaV2';
import { activateFullSceneTree } from '../utils/test-utils';

import { getQueryConditionalRendering, QueryConditionalRenderingBehaviour } from './QueryConditionalRenderingBehaviour';
import { ConditionalRenderingData } from './conditions/ConditionalRenderingData';

beforeEach(() => {
  const grafanaSettings = makeDataSourceSettings('grafana', 'Grafana', 'grafana');
  seedDataSources([{ settings: grafanaSettings, api: new MockDataSourceApi(grafanaSettings) }], { legacySrv: 'mock' });
});

setPluginImportUtils({
  importPanelPlugin: () => Promise.resolve(getPanelPlugin({})),
  getPanelPluginFromCache: () => undefined,
});

jest.mock('@grafana/runtime', () => ({
  ...jest.requireActual('@grafana/runtime'),
  getRunRequest: () => (_ds: DataSourceApi, request: DataQueryRequest) =>
    of<PanelData>({ state: LoadingState.Done, series: [], timeRange: getDefaultTimeRange(), request }),
}));

function panelQuery(refId: string, hidden: boolean, showWhenSelected?: string): PanelQueryKind {
  return {
    kind: 'PanelQuery',
    spec: {
      refId,
      hidden,
      query: { kind: 'DataQuery', group: 'grafana', version: 'v0', spec: {} },
      ...(showWhenSelected
        ? {
            conditionalRendering: {
              kind: 'ConditionalRenderingGroup',
              spec: {
                visibility: 'show',
                condition: 'and',
                items: [
                  {
                    kind: 'ConditionalRenderingVariable',
                    spec: { variable: 'hist_val', operator: 'equals', value: showWhenSelected },
                  },
                ],
              },
            },
          }
        : {}),
    },
  };
}

interface TestScene {
  variable: CustomVariable;
  queryRunner: SceneQueryRunner;
  panel: VizPanel;
  behaviour: QueryConditionalRenderingBehaviour;
}

function buildScene(queries: PanelQueryKind[], selected: string[]): TestScene {
  const variable = new CustomVariable({
    name: 'hist_val',
    query: 'P50,P90,Mean',
    isMulti: true,
    value: selected,
    text: selected,
  });

  const queryRunner = new SceneQueryRunner({
    datasource: { uid: 'grafana', type: 'grafana' },
    queries: queries.map((query) => ({ refId: query.spec.refId, hide: query.spec.hidden })),
    $behaviors: [QueryConditionalRenderingBehaviour.fromPanelQueries(queries)!],
  });

  const panel = new VizPanel({ title: 'Latency', pluginId: 'timeseries', key: 'panel-1', $data: queryRunner });

  const scene = new DashboardScene({
    title: 'hello',
    uid: 'dash-1',
    $variables: new SceneVariableSet({ variables: [variable] }),
    body: DefaultGridLayoutManager.fromVizPanels([panel]),
  });

  activateFullSceneTree(scene);

  return { variable, queryRunner, panel, behaviour: getQueryConditionalRendering(queryRunner)! };
}

function hiddenRefIds(queryRunner: SceneQueryRunner): string[] {
  return queryRunner.state.queries.filter((query) => query.hide).map((query) => query.refId);
}

const testDataDs = {
  uid: 'testdata',
  type: 'testdata',
  meta: { id: 'testdata' },
  getRef: () => ({ uid: 'testdata', type: 'testdata' }),
} as DataSourceApi;

/**
 * Changes the panel data source from mixed to TestData as the query editor does: the TestData queries are kept and
 * renumbered in place, the others are dropped.
 */
async function changeMixedDataSourceToTestData(queryRunner: SceneQueryRunner): Promise<void> {
  const mixedDs = {
    uid: MIXED_DATASOURCE_NAME,
    meta: { id: MIXED_DATASOURCE_NAME, mixed: true },
    getRef: () => ({ uid: MIXED_DATASOURCE_NAME }),
  } as DataSourceApi;

  setTemplateSrv(new TemplateSrv());
  queryRunner.setState({
    queries: await updateQueries(testDataDs, testDataDs.uid, queryRunner.state.queries, mixedDs),
  });
}

describe('QueryConditionalRenderingBehaviour', () => {
  it('gates only the conditional queries and is not created for panels without any', () => {
    const behaviour = QueryConditionalRenderingBehaviour.fromPanelQueries([
      panelQuery('A', false),
      panelQuery('B', false, 'P90'),
    ]);

    expect(behaviour?.state.refIds).toEqual(['B']);
    expect(QueryConditionalRenderingBehaviour.fromPanelQueries([panelQuery('A', false)])).toBeUndefined();
  });

  it('leaves data conditions out of the saved query groups', () => {
    const behaviour = QueryConditionalRenderingBehaviour.fromPanelQueries([panelQuery('B', false, 'P90')])!;

    behaviour.getGroup('B')!.addCondition(ConditionalRenderingData.createEmpty());

    expect(behaviour.serializeGroup('B')).toEqual(panelQuery('B', false, 'P90').spec.conditionalRendering);
    expect(behaviour.serializeGroup('A')).toBeUndefined();
  });

  describe('with the feature flag enabled', () => {
    beforeAll(() => {
      setTestFlags({ [FlagKeys.GrafanaDashboardsQueryConditionalRendering]: true });
    });

    afterAll(() => {
      setTestFlags({});
    });

    it('hides the queries whose condition is not met on activation', () => {
      const { queryRunner } = buildScene(
        [panelQuery('P50', false, 'P50'), panelQuery('P90', false, 'P90'), panelQuery('Mean', false)],
        ['P50']
      );

      expect(hiddenRefIds(queryRunner)).toEqual(['P90']);
    });

    it('unhides a query and re-runs the panel when its condition becomes met', () => {
      const { variable, queryRunner } = buildScene(
        [panelQuery('P50', false, 'P50'), panelQuery('P90', false, 'P90')],
        ['P50']
      );
      const runQueries = jest.spyOn(queryRunner, 'runQueries');

      variable.changeValueTo(['P50', 'P90']);

      expect(hiddenRefIds(queryRunner)).toEqual([]);
      expect(runQueries).toHaveBeenCalledTimes(1);
    });

    it('does not re-run the panel when no query visibility changes', () => {
      const { variable, queryRunner } = buildScene(
        [panelQuery('P50', false, 'P50'), panelQuery('P90', false, 'P90')],
        ['P50']
      );
      const runQueries = jest.spyOn(queryRunner, 'runQueries');

      variable.changeValueTo(['P50', 'Mean']);

      expect(hiddenRefIds(queryRunner)).toEqual(['P90']);
      expect(runQueries).not.toHaveBeenCalled();
    });

    it('keeps queries hidden by the author hidden whatever their condition', () => {
      const { variable, queryRunner, behaviour } = buildScene([panelQuery('P90', true, 'P90')], ['P50']);

      variable.changeValueTo(['P90']);

      expect(hiddenRefIds(queryRunner)).toEqual(['P90']);
      expect(behaviour.getAuthoredHide(queryRunner.state.queries[0])).toBe(true);
    });

    it('gives a removed query its condition back when it is added back unchanged, e.g. by undo', () => {
      const { variable, queryRunner, behaviour } = buildScene([panelQuery('P90', false, 'P90')], ['P50']);
      const removedQueries = queryRunner.state.queries;

      queryRunner.setState({ queries: [] });
      queryRunner.setState({ queries: removedQueries });

      expect(behaviour.getAuthoredHide(queryRunner.state.queries[0])).toBe(false);

      variable.changeValueTo(['P90']);

      expect(hiddenRefIds(queryRunner)).toEqual([]);
    });

    it('drops the condition of a removed query, so a new query reusing its refId starts without one', () => {
      const { queryRunner, panel } = buildScene([panelQuery('A', false), panelQuery('B', false, 'P90')], ['P50']);
      const [a] = queryRunner.state.queries;

      queryRunner.setState({ queries: [a] });
      queryRunner.setState({ queries: [a, { refId: 'B' }] });

      expect(hiddenRefIds(queryRunner)).toEqual([]);
      expect(getVizPanelQueries(panel)[1].spec).toMatchObject({ refId: 'B', hidden: false });
      expect(getVizPanelQueries(panel)[1].spec.conditionalRendering).toBeUndefined();
    });

    it('copies the condition of a duplicated query to the copy', () => {
      const { variable, queryRunner, panel } = buildScene([panelQuery('P90', false, 'P90')], ['P50']);
      const [p90] = queryRunner.state.queries;

      queryRunner.setState({ queries: [p90, { ...p90, refId: 'Copy' }] });

      expect(getVizPanelQueries(panel)[1].spec).toMatchObject({
        refId: 'Copy',
        hidden: false,
        conditionalRendering: panelQuery('P90', false, 'P90').spec.conditionalRendering,
      });

      variable.changeValueTo(['P90']);

      expect(hiddenRefIds(queryRunner)).toEqual([]);
    });

    it('copies the condition of a duplicated query to a copy that does not keep its hide', () => {
      const { queryRunner, panel } = buildScene([panelQuery('P90', false, 'P90')], ['P50']);
      const [p90] = queryRunner.state.queries;

      queryRunner.setState({ queries: [p90, { ...p90, refId: 'Copy', hide: false }] });

      expect(hiddenRefIds(queryRunner)).toEqual(['P90', 'Copy']);
      expect(getVizPanelQueries(panel)[1].spec).toMatchObject({
        refId: 'Copy',
        hidden: false,
        conditionalRendering: panelQuery('P90', false, 'P90').spec.conditionalRendering,
      });
    });

    it('gives no condition to a copy of queries with the same content but different conditions, and unhides it', () => {
      const { queryRunner, panel } = buildScene(
        [panelQuery('P50', false, 'P50'), panelQuery('P90', false, 'P90')],
        ['P50']
      );
      const [p50, p90] = queryRunner.state.queries;

      queryRunner.setState({ queries: [p50, p90, { ...p90, refId: 'Copy' }] });

      expect(hiddenRefIds(queryRunner)).toEqual(['P90']);
      expect(getVizPanelQueries(panel)[2].spec).toMatchObject({ refId: 'Copy', hidden: false });
      expect(getVizPanelQueries(panel)[2].spec.conditionalRendering).toBeUndefined();
    });

    it('keeps a query hidden while its condition is not met when it is unhidden from outside', () => {
      const { queryRunner, behaviour } = buildScene([panelQuery('P90', false, 'P90')], ['P50']);

      queryRunner.setState({ queries: [{ refId: 'P90', hide: false }] });

      expect(hiddenRefIds(queryRunner)).toEqual(['P90']);
      expect(behaviour.getAuthoredHide(queryRunner.state.queries[0])).toBe(false);
    });

    it('moves the condition of a query renamed while its condition hides it to the new refId', () => {
      const { variable, queryRunner, panel } = buildScene(
        [panelQuery('P50', false, 'P50'), panelQuery('P90', false, 'P90')],
        ['P50']
      );
      const [p50, p90] = queryRunner.state.queries;

      queryRunner.setState({ queries: [p50, { ...p90, refId: 'Tail' }] });

      expect(getVizPanelQueries(panel)[1].spec).toMatchObject({
        refId: 'Tail',
        hidden: false,
        conditionalRendering: panelQuery('P90', false, 'P90').spec.conditionalRendering,
      });

      variable.changeValueTo(['P50', 'P90']);

      expect(hiddenRefIds(queryRunner)).toEqual([]);
    });

    it('keeps the conditions of queries renumbered in place by a change of the panel data source', async () => {
      const { variable, queryRunner, panel } = buildScene(
        [panelQuery('P50', false, 'P50'), panelQuery('P90', false, 'P90')],
        ['P50']
      );
      queryRunner.setState({
        queries: queryRunner.state.queries.map((query) => ({ ...query, datasource: testDataDs.getRef() })),
      });

      await changeMixedDataSourceToTestData(queryRunner);

      expect(getVizPanelQueries(panel).map((query) => query.spec)).toMatchObject([
        { refId: 'A', hidden: false, conditionalRendering: panelQuery('P50', false, 'P50').spec.conditionalRendering },
        { refId: 'B', hidden: false, conditionalRendering: panelQuery('P90', false, 'P90').spec.conditionalRendering },
      ]);

      variable.changeValueTo(['P90']);

      expect(hiddenRefIds(queryRunner)).toEqual(['A']);
    });

    it('keeps its own condition on a query renumbered to the refId of a query dropped by a data source change', async () => {
      const { variable, queryRunner, panel } = buildScene(
        [panelQuery('A', false, 'P50'), panelQuery('B', false, 'P90')],
        ['P50']
      );
      const [a, b] = queryRunner.state.queries;
      queryRunner.setState({
        queries: [
          { ...a, datasource: { uid: 'prometheus', type: 'prometheus' } },
          { ...b, datasource: testDataDs.getRef() },
        ],
      });

      await changeMixedDataSourceToTestData(queryRunner);

      expect(hiddenRefIds(queryRunner)).toEqual(['A']);
      expect(getVizPanelQueries(panel).map((query) => query.spec)).toMatchObject([
        { refId: 'A', hidden: false, conditionalRendering: panelQuery('P90', false, 'P90').spec.conditionalRendering },
      ]);

      variable.changeValueTo(['P90']);

      expect(hiddenRefIds(queryRunner)).toEqual([]);
    });

    it('keeps the conditions of reordered queries on their own refIds', () => {
      const { variable, queryRunner } = buildScene(
        [panelQuery('P50', false, 'P50'), panelQuery('P90', false, 'P90')],
        ['P50']
      );
      const [p50, p90] = queryRunner.state.queries;

      queryRunner.setState({ queries: [p90, p50] });
      variable.changeValueTo(['P90']);

      expect(hiddenRefIds(queryRunner)).toEqual(['P50']);
    });

    it('saves the authored hidden state and the conditions', () => {
      const { panel } = buildScene([panelQuery('P50', false, 'P50'), panelQuery('P90', false, 'P90')], ['P50']);

      const v2Queries = getVizPanelQueries(panel);
      expect(v2Queries.map((query) => query.spec.hidden)).toEqual([false, false]);
      expect(v2Queries.map((query) => query.spec.conditionalRendering)).toEqual([
        panelQuery('P50', false, 'P50').spec.conditionalRendering,
        panelQuery('P90', false, 'P90').spec.conditionalRendering,
      ]);

      const v1Targets = vizPanelToPanel(panel).targets ?? [];
      expect(v1Targets.map((target) => target.hide)).toEqual([undefined, undefined]);
    });
  });

  it('does not hide queries whose condition is not met when the feature flag is disabled', () => {
    const { variable, queryRunner, behaviour } = buildScene([panelQuery('P90', false, 'P90')], ['P50']);

    variable.changeValueTo(['Mean']);

    expect(behaviour.getGroup('P90')?.state.result).toBe(false);
    expect(hiddenRefIds(queryRunner)).toEqual([]);
  });
});
