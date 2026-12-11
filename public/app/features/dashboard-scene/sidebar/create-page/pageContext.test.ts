import { getPanelPlugin } from '@grafana/data/test';
import { config, setPluginImportUtils } from '@grafana/runtime';
import {
  AdHocFiltersVariable,
  CustomVariable,
  LocalValueVariable,
  SceneRefreshPicker,
  SceneTimeRange,
  SceneVariableSet,
  VizPanel,
} from '@grafana/scenes';

import { DashboardControls } from '../../scene/DashboardControls';
import { DashboardScene } from '../../scene/DashboardScene';
import { AutoGridItem } from '../../scene/layout-auto-grid/AutoGridItem';
import { AutoGridLayout } from '../../scene/layout-auto-grid/AutoGridLayout';
import { AutoGridLayoutManager } from '../../scene/layout-auto-grid/AutoGridLayoutManager';
import { RowItem } from '../../scene/layout-rows/RowItem';
import { RowsLayoutManager } from '../../scene/layout-rows/RowsLayoutManager';
import { TabItem } from '../../scene/layout-tabs/TabItem';
import { TabsLayoutManager } from '../../scene/layout-tabs/TabsLayoutManager';
import { activateFullSceneTree } from '../../utils/test-utils';

import { buildDashboardPageSource, getPagePanels } from './pageContext';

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
  it('lists panels in layout order with interpolated titles and their sections, leaving out repeat clones', () => {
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

  it('puts panels of a row without a header at the level around the row', () => {
    const top = new VizPanel({ key: 'panel-1', title: 'Request rate', pluginId: 'timeseries' });
    const latency = new VizPanel({ key: 'panel-2', title: 'p99 latency', pluginId: 'timeseries' });
    const dashboard = new DashboardScene({
      body: new RowsLayoutManager({
        rows: [
          new RowItem({ key: 'row-top', title: '', hideHeader: true, layout: grid(top) }),
          new RowItem({ key: 'row-latency', title: 'Latency', layout: grid(latency) }),
        ],
      }),
    });
    activateFullSceneTree(dashboard);

    const sections = getPagePanels(dashboard).map((entry) => entry.sections.map((section) => section.title));

    expect(sections).toEqual([[], ['Latency']]);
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
  });

  it('describes the dashboard, time range and variable values as the user sees them', () => {
    const { dashboard } = buildDashboard();

    const context = buildDashboardPageSource(dashboard);

    expect(context).toMatchObject({
      kind: 'dashboard',
      uid: 'dash-uid',
      title: 'Checkout',
      folderUid: 'folder-uid',
      folderTitle: 'Payments',
      isEditing: false,
      hasUnsavedChanges: false,
    });
    expect(context.url).toBe('https://grafana.example/d/dash-uid?from=now-6h&to=now&timezone=utc&var-env=prod');
    expect(context.timeRange).toMatchObject({ from: 'now-6h', to: 'now', timezone: 'utc' });
    expect(context.timeRange.toMs - context.timeRange.fromMs).toBe(6 * 60 * 60 * 1000);
    expect(context.variables).toEqual({ env: 'prod' });
    expect(context.panels.map(({ id, type, section }) => ({ id, type, section }))).toEqual([
      { id: 1, type: 'timeseries', section: 'Overview / Latency prod' },
      { id: 2, type: 'stat', section: 'Overview / Latency prod' },
      { id: 3, type: 'logs', section: 'Logs' },
    ]);
  });

  it('keeps ad hoc filters on screen, as text and in the link that reopens them', () => {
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

    const context = buildDashboardPageSource(dashboard);

    expect(context.variables).toEqual({ filters: ['region = eu-west', 'status =| 500, 503'] });
    expect(new URL(context.url).searchParams.getAll('var-filters')).toEqual([
      'region|=|eu-west',
      'status|=__gfp__|500|503',
    ]);
  });

  it('gives each panel the variables its rows and tabs define, the closest winning', () => {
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

    const context = buildDashboardPageSource(dashboard);

    expect(context.variables).toEqual({ pod: 'dashboard-pod' });
    expect(context.panels.map(({ title, variables }) => ({ title, variables }))).toEqual([
      { title: 'Pod CPU', variables: { pod: 'api-1', region: 'eu-west' } },
      { title: 'Logs', variables: undefined },
    ]);
  });

  it('leaves out the value a repeated row keeps for itself, since its panels stand for every value', () => {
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

    const context = buildDashboardPageSource(dashboard);

    expect(context.variables).toEqual({ env: ['prod', 'dev'] });
    expect(context.panels[0].variables).toBeUndefined();
  });

  it('keeps the open tab and auto-refresh in the link', () => {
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

    const params = new URL(buildDashboardPageSource(dashboard).url).searchParams;

    expect(params.get('dtab')).toBe('logs');
    expect(params.get('refresh')).toBe('30s');
  });

  it('carries edits that are not saved yet in the panel definition', () => {
    const { dashboard, latency } = buildDashboard();
    latency.setState({ title: 'Edited title', description: 'Not saved yet' });
    dashboard.setState({ isDirty: true });

    const context = buildDashboardPageSource(dashboard);

    expect(context.hasUnsavedChanges).toBe(true);
    expect(context.panels[0].definition).toMatchObject({
      id: 1,
      type: 'timeseries',
      title: 'Edited title',
      description: 'Not saved yet',
    });
  });
});
