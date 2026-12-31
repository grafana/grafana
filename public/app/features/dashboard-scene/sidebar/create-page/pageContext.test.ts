import { getPanelPlugin } from '@grafana/data/test';
import { config, setPluginImportUtils } from '@grafana/runtime';
import {
  AdHocFiltersVariable,
  CustomVariable,
  LocalValueVariable,
  SceneGridLayout,
  SceneGridRow,
  SceneQueryRunner,
  SceneRefreshPicker,
  SceneTimeRange,
  SceneVariableSet,
  TextBoxVariable,
  VizPanel,
} from '@grafana/scenes';
import { type LibraryPanel } from '@grafana/schema';
import { getLibraryPanel } from 'app/features/library-panels/state/api';

import { ConditionalRenderingData } from '../../conditional-rendering/conditions/ConditionalRenderingData';
import { ConditionalRenderingVariable } from '../../conditional-rendering/conditions/ConditionalRenderingVariable';
import { ConditionalRenderingGroup } from '../../conditional-rendering/group/ConditionalRenderingGroup';
import { DashboardControls } from '../../scene/DashboardControls';
import { DashboardScene } from '../../scene/DashboardScene';
import { LibraryPanelBehavior } from '../../scene/LibraryPanelBehavior';
import { AutoGridItem } from '../../scene/layout-auto-grid/AutoGridItem';
import { AutoGridLayout } from '../../scene/layout-auto-grid/AutoGridLayout';
import { AutoGridLayoutManager } from '../../scene/layout-auto-grid/AutoGridLayoutManager';
import { DashboardGridItem } from '../../scene/layout-default/DashboardGridItem';
import { DefaultGridLayoutManager } from '../../scene/layout-default/DefaultGridLayoutManager';
import { RowRepeaterBehavior } from '../../scene/layout-default/RowRepeaterBehavior';
import { RowItem } from '../../scene/layout-rows/RowItem';
import { RowsLayoutManager } from '../../scene/layout-rows/RowsLayoutManager';
import { TabItem } from '../../scene/layout-tabs/TabItem';
import { TabsLayoutManager } from '../../scene/layout-tabs/TabsLayoutManager';
import { PanelTimeRange } from '../../scene/panel-timerange/PanelTimeRange';
import { activateFullSceneTree } from '../../utils/test-utils';

import { buildDashboardPageSource, getPagePanels } from './pageContext';

// Not spread from the real module: with it, the code under test got a different instance of this mock than the
// test does.
jest.mock('app/features/library-panels/state/api', () => ({ getLibraryPanel: jest.fn() }));

setPluginImportUtils({
  importPanelPlugin: () => Promise.resolve(getPanelPlugin({})),
  getPanelPluginFromCache: () => undefined,
});

function grid(...panels: VizPanel[]) {
  return new AutoGridLayoutManager({
    layout: new AutoGridLayout({ children: panels.map((panel) => new AutoGridItem({ body: panel })) }),
  });
}

function buildDashboard() {
  const latency = new VizPanel({ key: 'panel-1', title: 'p99 in $env', pluginId: 'timeseries' });
  const errors = new VizPanel({ key: 'panel-2', title: 'Errors', pluginId: 'stat' });
  const logs = new VizPanel({ key: 'panel-3', title: 'Logs', pluginId: 'logs' });
  const repeated = new VizPanel({ key: 'panel-4', title: 'Repeated', pluginId: 'stat' });

  const dashboard = new DashboardScene({
    uid: 'dash-uid',
    title: 'Checkout',
    meta: { folderUid: 'folder-uid', folderTitle: 'Payments' },
    $timeRange: new SceneTimeRange({ from: 'now-6h', to: 'now', timeZone: 'utc' }),
    $variables: new SceneVariableSet({
      variables: [new CustomVariable({ name: 'env', query: 'prod,dev', value: 'prod', text: 'prod' })],
    }),
    body: new TabsLayoutManager({
      tabs: [
        new TabItem({
          key: 'tab-overview',
          title: 'Overview',
          layout: new RowsLayoutManager({
            rows: [
              new RowItem({ key: 'row-latency', title: 'Latency $env', layout: grid(latency, errors) }),
              new RowItem({
                key: 'row-latency-clone-1',
                title: 'Latency dev',
                repeatSourceKey: 'row-latency',
                layout: grid(repeated),
              }),
            ],
          }),
        }),
        new TabItem({ key: 'tab-logs', title: 'Logs', layout: grid(logs) }),
      ],
    }),
  });

  activateFullSceneTree(dashboard);
  return { dashboard, latency };
}

describe('getPagePanels', () => {
  it('lists panels in layout order with interpolated titles and their sections, leaving out repeat clones', async () => {
    const { dashboard } = buildDashboard();

    const panels = getPagePanels(dashboard).map(({ id, title, sections }) => ({
      id,
      title,
      sections: sections.map((section) => `${section.kind}:${section.title}`),
    }));

    expect(panels).toEqual([
      { id: 1, title: 'p99 in prod', sections: ['tab:Overview', 'row:Latency prod'] },
      { id: 2, title: 'Errors', sections: ['tab:Overview', 'row:Latency prod'] },
      { id: 3, title: 'Logs', sections: ['tab:Logs'] },
    ]);
  });

  it('puts panels of a row without a header at the level around the row, unless the row repeats', () => {
    const top = new VizPanel({ key: 'panel-1', title: 'Request rate', pluginId: 'timeseries' });
    const latency = new VizPanel({ key: 'panel-2', title: 'p99 latency', pluginId: 'timeseries' });
    const perPod = new VizPanel({ key: 'panel-3', title: 'Pod CPU', pluginId: 'timeseries' });
    const dashboard = new DashboardScene({
      body: new RowsLayoutManager({
        rows: [
          new RowItem({ key: 'row-top', title: '', hideHeader: true, layout: grid(top) }),
          new RowItem({ key: 'row-latency', title: 'Latency', layout: grid(latency) }),
          new RowItem({ key: 'row-pods', title: '', hideHeader: true, repeatByVariable: 'pod', layout: grid(perPod) }),
        ],
      }),
    });
    activateFullSceneTree(dashboard);

    const sections = getPagePanels(dashboard).map((entry) => entry.sections);

    expect(sections).toEqual([
      [],
      [{ key: 'row-latency', kind: 'row', title: 'Latency' }],
      [{ key: 'row-pods', kind: 'row', title: '', repeat: 'pod' }],
    ]);
  });
});

describe('buildDashboardPageSource', () => {
  const originalAppUrl = config.appUrl;

  beforeEach(() => {
    // The link is absolute, resolved against config.appUrl, which jest leaves unset.
    config.appUrl = 'https://grafana.example/';
  });

  afterEach(() => {
    config.appUrl = originalAppUrl;
    jest.useRealTimers();
  });

  it('describes the dashboard, time range and variable values as the user sees them', async () => {
    jest.useFakeTimers({ now: new Date('2026-12-16T12:00:00Z') });
    const { dashboard } = buildDashboard();

    const context = await buildDashboardPageSource(dashboard);

    expect(context).toMatchObject({
      kind: 'dashboard',
      version: 1,
      uid: 'dash-uid',
      title: 'Checkout',
      folderUid: 'folder-uid',
      folderTitle: 'Payments',
      isEditing: false,
      hasUnsavedChanges: false,
    });
    expect(context.url).toBe(
      'https://grafana.example/d/dash-uid?from=1797400800000&to=1797422400000&timezone=utc&var-env=prod'
    );
    expect(context.liveUrl).toBe('https://grafana.example/d/dash-uid?from=now-6h&to=now&timezone=utc&var-env=prod');
    expect(context.timeRange).toEqual({
      from: 'now-6h',
      to: 'now',
      fromMs: 1797400800000,
      toMs: 1797422400000,
      timezone: 'utc',
    });
    expect(context.variables).toEqual({ env: 'prod' });
    expect(context.panels.map(({ id, type, sections }) => ({ id, type, sections }))).toEqual([
      {
        id: 1,
        type: 'timeseries',
        sections: [
          { key: 'tab-overview', kind: 'tab', title: 'Overview' },
          { key: 'row-latency', kind: 'row', title: 'Latency prod' },
        ],
      },
      {
        id: 2,
        type: 'stat',
        sections: [
          { key: 'tab-overview', kind: 'tab', title: 'Overview' },
          { key: 'row-latency', kind: 'row', title: 'Latency prod' },
        ],
      },
      { id: 3, type: 'logs', sections: [{ key: 'tab-logs', kind: 'tab', title: 'Logs' }] },
    ]);
  });

  it('says which panels, rows and tabs repeat, and by which variable, keeping their titles as written', async () => {
    const env = new CustomVariable({ name: 'env', query: 'prod,dev', value: 'prod', text: 'prod' });
    const inRepeatedRow = new VizPanel({ key: 'panel-1', title: 'Requests in $env', pluginId: 'timeseries' });
    const repeatedAutoGrid = new VizPanel({ key: 'panel-2', title: 'Pods in $env', pluginId: 'stat' });
    const dashboard = new DashboardScene({
      uid: 'dash-uid',
      $variables: new SceneVariableSet({ variables: [env] }),
      body: new TabsLayoutManager({
        tabs: [
          new TabItem({
            key: 'tab-env',
            title: 'Env $env',
            repeatByVariable: 'env',
            layout: new RowsLayoutManager({
              rows: [
                new RowItem({
                  key: 'row-region',
                  title: 'Region in $env',
                  repeatByVariable: 'region',
                  layout: grid(inRepeatedRow),
                }),
              ],
            }),
          }),
          new TabItem({
            key: 'tab-pods',
            title: 'Pods',
            layout: new AutoGridLayoutManager({
              layout: new AutoGridLayout({
                children: [new AutoGridItem({ body: repeatedAutoGrid, variableName: 'pod' })],
              }),
            }),
          }),
        ],
      }),
    });
    activateFullSceneTree(dashboard);

    const { panels } = await buildDashboardPageSource(dashboard);

    expect(panels.map(({ title, repeat, sections }) => ({ title, repeat, sections }))).toEqual([
      {
        title: 'Requests in $env',
        repeat: undefined,
        sections: [
          { key: 'tab-env', kind: 'tab', title: 'Env $env', repeat: 'env' },
          { key: 'row-region', kind: 'row', title: 'Region in $env', repeat: 'region' },
        ],
      },
      { title: 'Pods in $env', repeat: 'pod', sections: [{ key: 'tab-pods', kind: 'tab', title: 'Pods' }] },
    ]);
  });

  it('keeps the repeat settings of a panel and a row in a grid layout', async () => {
    const panel = new VizPanel({ key: 'panel-1', title: 'Requests', pluginId: 'timeseries' });
    const dashboard = new DashboardScene({
      uid: 'dash-uid',
      isDirty: true,
      body: new DefaultGridLayoutManager({
        grid: new SceneGridLayout({
          children: [
            new SceneGridRow({
              key: 'row-1',
              title: 'Cluster',
              $behaviors: [new RowRepeaterBehavior({ variableName: 'cluster' })],
              children: [
                new DashboardGridItem({
                  body: panel,
                  variableName: 'pod',
                  maxPerRow: 4,
                  repeatDirection: 'h',
                }),
              ],
            }),
          ],
        }),
      }),
    });

    const [entry] = (await buildDashboardPageSource(dashboard)).panels;

    expect(entry.repeat).toBe('pod');
    expect(entry.sections).toEqual([{ key: 'row-1', kind: 'row', title: 'Cluster', repeat: 'cluster' }]);
    expect(entry.definition).toMatchObject({ repeat: 'pod', maxPerRow: 4, repeatDirection: 'h' });
  });

  it('marks the panels a show/hide rule hides from the viewer', async () => {
    const shown = new VizPanel({ key: 'panel-1', title: 'Shown', pluginId: 'stat' });
    const inHiddenRow = new VizPanel({ key: 'panel-2', title: 'In hidden row', pluginId: 'stat' });
    const hiddenItself = new VizPanel({ key: 'panel-3', title: 'Hidden itself', pluginId: 'stat' });
    const showOnlyForDev = () =>
      new ConditionalRenderingGroup({
        condition: 'and',
        visibility: 'show',
        conditions: [
          new ConditionalRenderingVariable({ variable: 'env', operator: '=', value: 'dev', result: undefined }),
        ],
        result: true,
        renderHidden: false,
      });
    const dashboard = new DashboardScene({
      uid: 'dash-uid',
      $variables: new SceneVariableSet({
        variables: [new CustomVariable({ name: 'env', query: 'prod,dev', value: 'prod', text: 'prod' })],
      }),
      body: new RowsLayoutManager({
        rows: [
          new RowItem({
            key: 'row-shown',
            title: 'Shown',
            layout: new AutoGridLayoutManager({
              layout: new AutoGridLayout({
                children: [
                  new AutoGridItem({ body: shown }),
                  new AutoGridItem({ body: hiddenItself, conditionalRendering: showOnlyForDev() }),
                ],
              }),
            }),
          }),
          new RowItem({
            key: 'row-dev',
            title: 'Dev only',
            conditionalRendering: showOnlyForDev(),
            layout: grid(inHiddenRow),
          }),
        ],
      }),
    });
    activateFullSceneTree(dashboard);

    const { panels } = await buildDashboardPageSource(dashboard);

    expect(panels.map(({ title, hidden }) => ({ title, hidden }))).toEqual([
      { title: 'Shown', hidden: undefined },
      { title: 'Hidden itself', hidden: true },
      { title: 'In hidden row', hidden: true },
    ]);
  });

  it('keeps ad hoc filters on screen, as text and in the link that reopens them', async () => {
    const dashboard = new DashboardScene({
      uid: 'dash-uid',
      title: 'Checkout',
      $timeRange: new SceneTimeRange({ from: 'now-6h', to: 'now', timeZone: 'utc' }),
      $variables: new SceneVariableSet({
        variables: [
          new AdHocFiltersVariable({
            name: 'filters',
            datasource: { uid: 'prom' },
            filters: [
              { key: 'region', operator: '=', value: 'eu-west' },
              { key: 'status', operator: '=|', value: '500', values: ['500', '503'] },
            ],
          }),
        ],
      }),
      body: grid(new VizPanel({ key: 'panel-1', title: 'Errors', pluginId: 'stat' })),
    });
    activateFullSceneTree(dashboard);

    const context = await buildDashboardPageSource(dashboard);

    expect(context.variables).toEqual({ filters: ['region = eu-west', 'status =| 500, 503'] });
    expect(new URL(context.url).searchParams.getAll('var-filters')).toEqual([
      'region|=|eu-west',
      'status|=__gfp__|500|503',
    ]);
  });

  it('gives each panel the variables its rows and tabs define, the closest winning', async () => {
    const custom = (name: string, value: string) => new CustomVariable({ name, query: value, value, text: value });
    const inRow = new VizPanel({ key: 'panel-1', title: 'Pod CPU', pluginId: 'timeseries' });
    const inOtherTab = new VizPanel({ key: 'panel-2', title: 'Logs', pluginId: 'logs' });
    const dashboard = new DashboardScene({
      uid: 'dash-uid',
      $variables: new SceneVariableSet({ variables: [custom('pod', 'dashboard-pod')] }),
      body: new TabsLayoutManager({
        tabs: [
          new TabItem({
            key: 'tab-pods',
            title: 'Pods',
            $variables: new SceneVariableSet({ variables: [custom('region', 'eu-west'), custom('pod', 'tab-pod')] }),
            layout: new RowsLayoutManager({
              rows: [
                new RowItem({
                  key: 'row-api',
                  title: 'API',
                  $variables: new SceneVariableSet({ variables: [custom('pod', 'api-1')] }),
                  layout: grid(inRow),
                }),
              ],
            }),
          }),
          new TabItem({ key: 'tab-logs', title: 'Logs', layout: grid(inOtherTab) }),
        ],
      }),
    });
    activateFullSceneTree(dashboard);

    const context = await buildDashboardPageSource(dashboard);

    expect(context.variables).toEqual({ pod: 'dashboard-pod' });
    expect(context.panels.map(({ title, variables }) => ({ title, variables }))).toEqual([
      { title: 'Pod CPU', variables: { pod: 'api-1', region: 'eu-west' } },
      { title: 'Logs', variables: undefined },
    ]);
  });

  it('leaves out the value a repeated row keeps for itself, since its panels stand for every value', async () => {
    const panel = new VizPanel({ key: 'panel-1', title: 'Requests', pluginId: 'timeseries' });
    const dashboard = new DashboardScene({
      uid: 'dash-uid',
      $variables: new SceneVariableSet({
        variables: [
          new CustomVariable({
            name: 'env',
            query: 'prod,dev',
            value: ['prod', 'dev'],
            text: ['prod', 'dev'],
            isMulti: true,
          }),
        ],
      }),
      body: new RowsLayoutManager({
        rows: [
          new RowItem({
            key: 'row-env',
            title: 'Env $env',
            repeatByVariable: 'env',
            $variables: new SceneVariableSet({
              variables: [new LocalValueVariable({ name: 'env', value: 'prod', text: 'prod' })],
            }),
            layout: grid(panel),
          }),
        ],
      }),
    });
    activateFullSceneTree(dashboard);

    const context = await buildDashboardPageSource(dashboard);

    expect(context.variables).toEqual({ env: ['prod', 'dev'] });
    expect(context.panels[0].variables).toBeUndefined();
  });

  describe('in a tab the viewer has not opened', () => {
    const onlyForDev = () =>
      new ConditionalRenderingVariable({ variable: 'env', operator: '=', value: 'dev', result: undefined });
    const hasData = () => new ConditionalRenderingData({ value: true, result: undefined });

    function buildWithRule(rule: ConditionalRenderingGroup) {
      const panel = new VizPanel({ key: 'panel-1', title: 'Dev only', pluginId: 'stat' });
      return new DashboardScene({
        uid: 'dash-uid',
        $variables: new SceneVariableSet({
          variables: [new CustomVariable({ name: 'env', query: 'prod,dev', value: 'prod', text: 'prod' })],
        }),
        body: new TabsLayoutManager({
          tabs: [
            new TabItem({ key: 'tab-overview', title: 'Overview', layout: grid() }),
            new TabItem({
              key: 'tab-dev',
              title: 'Dev',
              layout: new RowsLayoutManager({
                rows: [
                  new RowItem({ key: 'row-dev', title: 'Dev only', conditionalRendering: rule, layout: grid(panel) }),
                ],
              }),
            }),
          ],
        }),
      });
    }

    const rule = (
      condition: 'and' | 'or',
      visibility: 'show' | 'hide',
      conditions: Array<ConditionalRenderingVariable | ConditionalRenderingData>
    ) => new ConditionalRenderingGroup({ condition, visibility, conditions, result: true, renderHidden: false });

    it.each([
      { name: 'a variable rule that hides it', rule: () => rule('and', 'show', [onlyForDev()]), hidden: true },
      {
        name: 'a rule that hides it whatever its data condition says',
        rule: () => rule('and', 'show', [onlyForDev(), hasData()]),
        hidden: true,
      },
      {
        name: 'a show rule with "or" whose data condition could still show it',
        rule: () => rule('or', 'show', [onlyForDev(), hasData()]),
        hidden: undefined,
      },
    ])('marks the panel hidden only for $name, without changing the rule', async ({ rule: buildRule, hidden }) => {
      const builtRule = buildRule();
      const [entry] = (await buildDashboardPageSource(buildWithRule(builtRule))).panels;

      expect(entry.title).toBe('Dev only');
      expect(entry.hidden).toBe(hidden);
      expect(builtRule.state.result).toBe(true);
      expect(builtRule.state.conditions.map((condition) => condition.state.result)).toEqual(
        builtRule.state.conditions.map(() => undefined)
      );
    });
  });

  it('keeps the open tab in both links and auto-refresh in the live one', async () => {
    const dashboard = new DashboardScene({
      uid: 'dash-uid',
      controls: new DashboardControls({ refreshPicker: new SceneRefreshPicker({ refresh: '30s' }) }),
      body: new TabsLayoutManager({
        currentTabSlug: 'logs',
        tabs: [
          new TabItem({ key: 'tab-overview', title: 'Overview', layout: grid() }),
          new TabItem({ key: 'tab-logs', title: 'Logs', layout: grid() }),
        ],
      }),
    });
    activateFullSceneTree(dashboard);

    const { url, liveUrl } = await buildDashboardPageSource(dashboard);
    const params = new URL(url).searchParams;
    const liveParams = new URL(liveUrl).searchParams;

    expect(params.get('dtab')).toBe('logs');
    expect(params.has('refresh')).toBe(false);
    expect(liveParams.get('dtab')).toBe('logs');
    expect(liveParams.get('refresh')).toBe('30s');
  });

  it('carries edits that are not saved yet in the panel definition', async () => {
    const { dashboard, latency } = buildDashboard();
    latency.setState({ title: 'Edited title', description: 'Not saved yet' });
    dashboard.setState({ isDirty: true });

    const context = await buildDashboardPageSource(dashboard);

    expect(context.hasUnsavedChanges).toBe(true);
    expect(context.panels[0].definition).toMatchObject({
      id: 1,
      type: 'timeseries',
      title: 'Edited title',
      description: 'Not saved yet',
    });
  });

  it('leaves panel definitions to the saved dashboard when nothing is unsaved', async () => {
    const { dashboard } = buildDashboard();

    const { panels } = await buildDashboardPageSource(dashboard);

    expect(panels.map(({ type, definition }) => ({ type, definition }))).toEqual([
      { type: 'timeseries', definition: undefined },
      { type: 'stat', definition: undefined },
      { type: 'logs', definition: undefined },
    ]);
  });

  it('gives a panel with its own time settings the windows Grafana works out for it, before it is on screen', async () => {
    jest.useFakeTimers({ now: new Date('2026-12-16T12:00:00Z') });
    const panel = new VizPanel({
      key: 'panel-1',
      title: 'Yesterday',
      pluginId: 'timeseries',
      $timeRange: new PanelTimeRange({ timeFrom: '$window', timeShift: '1h', compareWith: '1d' }),
    });
    const plain = new VizPanel({ key: 'panel-2', title: 'Plain', pluginId: 'stat' });
    const dashboard = new DashboardScene({
      uid: 'dash-uid',
      $timeRange: new SceneTimeRange({ from: 'now-6h', to: 'now', timeZone: 'utc' }),
      $variables: new SceneVariableSet({ variables: [new TextBoxVariable({ name: 'window', value: '1d' })] }),
      body: grid(panel, plain),
    });

    const { panels } = await buildDashboardPageSource(dashboard);

    expect(panels[0].timeRange).toEqual({
      // now-1d, shifted back an hour
      fromMs: 1797332400000,
      toMs: 1797418800000,
      description: 'Last 1 day + timeshift -1h + compared to day before',
      compare: { offset: '1d', fromMs: 1797246000000, toMs: 1797332400000 },
    });
    expect(panels[1].timeRange).toBeUndefined();
  });

  describe('library panels', () => {
    const libraryPanel = (uid: string, name: string, options: { isLoaded?: boolean } = {}) =>
      new LibraryPanelBehavior({ uid, name, ...options });

    afterEach(() => {
      jest.mocked(getLibraryPanel).mockReset();
    });

    it('sends a loaded library panel as the panel it renders, with its reference, when nothing is unsaved', async () => {
      const panel = new VizPanel({
        key: 'panel-1',
        title: 'Shared latency',
        pluginId: 'timeseries',
        $behaviors: [libraryPanel('lib-1', 'Shared latency', { isLoaded: true })],
        $data: new SceneQueryRunner({ datasource: { uid: 'prom' }, queries: [{ refId: 'A', expr: 'up' }] }),
      });
      const dashboard = new DashboardScene({ uid: 'dash-uid', body: grid(panel) });

      const [entry] = (await buildDashboardPageSource(dashboard)).panels;

      expect(entry.definition).toMatchObject({
        id: 1,
        type: 'timeseries',
        datasource: { uid: 'prom' },
        targets: [{ refId: 'A', expr: 'up' }],
        libraryPanel: { uid: 'lib-1', name: 'Shared latency' },
      });
      expect(getLibraryPanel).not.toHaveBeenCalled();
    });

    it('fetches a library panel that has not loaded yet, once however often it is used', async () => {
      jest.useFakeTimers({ now: new Date('2026-12-16T12:00:00Z') });
      const loaded: LibraryPanel = {
        uid: 'lib-2',
        name: 'Shared errors',
        type: 'stat',
        version: 1,
        folderUid: '',
        model: {
          type: 'stat',
          title: 'Shared errors',
          datasource: { uid: 'loki' },
          targets: [{ refId: 'A', expr: 'count_over_time({app="checkout"}[5m])' }],
          timeFrom: '1h',
        },
      };
      jest.mocked(getLibraryPanel).mockResolvedValue(loaded);
      const unloaded = (key: string) =>
        new VizPanel({
          key,
          title: 'Shared errors',
          pluginId: LibraryPanelBehavior.LOADING_VIZ_PANEL_PLUGIN_ID,
          $behaviors: [libraryPanel('lib-2', 'Shared errors')],
        });
      const dashboard = new DashboardScene({
        uid: 'dash-uid',
        $timeRange: new SceneTimeRange({ from: 'now-6h', to: 'now', timeZone: 'utc' }),
        body: grid(unloaded('panel-1'), unloaded('panel-2')),
      });

      const { panels } = await buildDashboardPageSource(dashboard);

      expect(getLibraryPanel).toHaveBeenCalledTimes(1);
      expect(panels[1].type).toBe('stat');
      expect(panels[1].definition).toMatchObject({
        id: 2,
        datasource: { uid: 'loki' },
        targets: [{ refId: 'A', expr: 'count_over_time({app="checkout"}[5m])' }],
        libraryPanel: { uid: 'lib-2', name: 'Shared errors' },
      });
      expect(panels[1].timeRange).toEqual({
        fromMs: 1797418800000,
        toMs: 1797422400000,
        description: 'Last 1 hour',
      });
    });

    it('keeps the dashboard title and repeat settings of a library panel fetched here', async () => {
      const loaded: LibraryPanel = {
        uid: 'lib-4',
        name: 'Shared latency',
        type: 'timeseries',
        version: 1,
        folderUid: '',
        model: { type: 'timeseries', title: 'Shared latency', targets: [{ refId: 'A' }] },
      };
      jest.mocked(getLibraryPanel).mockResolvedValue(loaded);
      const panel = new VizPanel({
        key: 'panel-1',
        title: 'Latency per pod',
        pluginId: LibraryPanelBehavior.LOADING_VIZ_PANEL_PLUGIN_ID,
        $behaviors: [libraryPanel('lib-4', 'Shared latency')],
      });
      const dashboard = new DashboardScene({
        uid: 'dash-uid',
        body: new DefaultGridLayoutManager({
          grid: new SceneGridLayout({
            children: [new DashboardGridItem({ body: panel, variableName: 'pod', maxPerRow: 3, repeatDirection: 'h' })],
          }),
        }),
      });

      const [entry] = (await buildDashboardPageSource(dashboard)).panels;

      expect(entry.definition).toMatchObject({
        title: 'Latency per pod',
        repeat: 'pod',
        maxPerRow: 3,
        repeatDirection: 'h',
        targets: [{ refId: 'A' }],
      });
    });

    it("drops the library panel's own repeat limit when the dashboard repeats it without one", async () => {
      jest.mocked(getLibraryPanel).mockResolvedValue({
        uid: 'lib-5',
        name: 'Shared latency',
        type: 'timeseries',
        version: 1,
        folderUid: '',
        model: { type: 'timeseries', title: 'Shared latency', repeat: 'region', maxPerRow: 6 },
      });
      const panel = new VizPanel({
        key: 'panel-1',
        title: 'Latency per pod',
        pluginId: LibraryPanelBehavior.LOADING_VIZ_PANEL_PLUGIN_ID,
        $behaviors: [libraryPanel('lib-5', 'Shared latency')],
      });
      const dashboard = new DashboardScene({
        uid: 'dash-uid',
        body: new DefaultGridLayoutManager({
          grid: new SceneGridLayout({ children: [new DashboardGridItem({ body: panel, variableName: 'pod' })] }),
        }),
      });

      const [entry] = (await buildDashboardPageSource(dashboard)).panels;

      expect(entry.definition?.repeat).toBe('pod');
      expect(entry.definition?.maxPerRow).toBeUndefined();
    });

    it('sends only the reference when a library panel cannot be fetched', async () => {
      jest.mocked(getLibraryPanel).mockRejectedValue(new Error('not found'));
      const panel = new VizPanel({
        key: 'panel-1',
        title: 'Gone',
        pluginId: LibraryPanelBehavior.LOADING_VIZ_PANEL_PLUGIN_ID,
        $behaviors: [libraryPanel('lib-3', 'Gone')],
      });
      const dashboard = new DashboardScene({ uid: 'dash-uid', body: grid(panel) });

      const [entry] = (await buildDashboardPageSource(dashboard)).panels;

      expect(entry.type).toBe('library-panel-ref');
      expect(entry.definition).toEqual({
        id: 1,
        title: 'Gone',
        type: 'library-panel-ref',
        libraryPanel: { uid: 'lib-3', name: 'Gone' },
      });
    });
  });
});
