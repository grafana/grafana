import {
  CustomVariable,
  SceneGridLayout,
  sceneGraph,
  type SceneObject,
  type SceneVariable,
  SceneVariableSet,
  VizPanel,
} from '@grafana/scenes';

import { groupSelectionInto } from '../../actions/layout/groupSelectionInto';
import { ConditionalRenderingGroup } from '../../conditional-rendering/group/ConditionalRenderingGroup';
import { DashboardScene } from '../DashboardScene';
import { DashboardGridItem } from '../layout-default/DashboardGridItem';
import { DefaultGridLayoutManager } from '../layout-default/DefaultGridLayoutManager';
import { RowItem } from '../layout-rows/RowItem';
import { RowsLayoutManager } from '../layout-rows/RowsLayoutManager';
import { TabItem } from '../layout-tabs/TabItem';
import { TabsLayoutManager } from '../layout-tabs/TabsLayoutManager';
import { type DashboardLayoutManager } from '../types/DashboardLayoutManager';

function setup(body: DashboardLayoutManager, variables?: SceneVariable[]) {
  const dashboard = new DashboardScene({
    isEditing: true,
    body,
    $variables: variables && new SceneVariableSet({ variables }),
  });
  dashboard.activateSidebar();
  return { dashboard, sidebar: dashboard.state.sidebar };
}

function buildNestedRow(variables: SceneVariable[] = []) {
  const layout = new TabsLayoutManager({ tabs: [new TabItem({ title: 'Inner' })] });
  return new RowItem({ title: 'Nested', layout, $variables: new SceneVariableSet({ variables }) });
}

function buildVariables(...names: string[]) {
  return names.map((name) => new CustomVariable({ name, query: 'a,b' }));
}

function variableNames(owner: SceneObject) {
  return owner.state.$variables?.state.variables
    .filter((variable) => variable.parent?.parent === owner)
    .map((variable) => variable.state.name);
}

describe('buildLayoutEdit', () => {
  it('moves custom grid items back to the places they had, except for the height of repeated panels', () => {
    const panels = ['panel-1', 'panel-2', 'panel-3'].map((key) => new VizPanel({ key, pluginId: 'text' }));
    const items = panels.map((body, i) => new DashboardGridItem({ body, x: 0, y: i * 8, width: 12, height: 8 }));
    const grid = new SceneGridLayout({ children: items });
    const { dashboard, sidebar } = setup(new DefaultGridLayoutManager({ grid }));
    const getPlaces = () => items.map(({ state }) => [state.x, state.y, state.width, state.height]);
    items[0].setState({ variableName: 'env' });

    groupSelectionInto({ source: dashboard, items: [panels[0], panels[2]], target: 'row' });
    items[0].setState({ height: 16 });
    items[1].setState({ y: 0, height: 24, variableName: 'env' });
    items[2].setState({ x: 12, y: 16, width: 6, height: 4 });
    sidebar.undoAction();

    expect(getPlaces()).toEqual([
      [0, 0, 12, 16],
      [0, 8, 12, 24],
      [0, 16, 12, 8],
    ]);

    sidebar.redoAction();

    expect(getPlaces()).toEqual([
      [0, 0, 12, 16],
      [0, 0, 12, 24],
      [12, 16, 6, 4],
    ]);
  });

  it('leaves the open tab and the variables alone when the change did not touch them', () => {
    const tabs = new TabsLayoutManager({ tabs: [new TabItem({ title: 'Tab A' }), new TabItem({ title: 'Tab B' })] });
    const row = new RowItem({ title: 'Row', layout: tabs });
    const { dashboard, sidebar } = setup(new RowsLayoutManager({ rows: [row] }), buildVariables('job'));
    const variables = dashboard.state.$variables?.state.variables;
    tabs.switchToTab(tabs.state.tabs[0]);

    groupSelectionInto({ source: dashboard, items: [row], target: 'row' });
    tabs.switchToTab(tabs.state.tabs[1]);
    sidebar.undoAction();

    const [liveTabs] = sceneGraph.findDescendents(dashboard, TabsLayoutManager);
    expect(liveTabs.getCurrentTab()?.state.title).toBe('Tab B');
    expect(dashboard.state.$variables?.state.variables === variables).toBe(true);
  });

  it('reopens the tab that was open before nested tabs were ungrouped', () => {
    const nested = new TabsLayoutManager({ tabs: [new TabItem({ title: 'Inner' })] });
    const tabs = new TabsLayoutManager({
      tabs: [new TabItem({ title: 'Nested', layout: nested }), new TabItem({ title: 'Details' })],
    });
    const { sidebar } = setup(tabs);
    tabs.switchToTab(tabs.state.tabs[1]);

    tabs.ungroupTabs();
    sidebar.undoAction();

    expect(tabs.getCurrentTab()?.state.title).toBe('Details');
  });

  it.each([
    {
      desc: 'no other variables',
      change: (variables: SceneVariable[]) => variables,
      undone: { dashboard: undefined, row: ['env'] },
      redone: ['env'],
    },
    {
      desc: 'others reordered and added in between',
      own: buildVariables('job', 'region'),
      change: ([job, region, env]: SceneVariable[]) => [...buildVariables('added'), region, env, job],
      undone: { dashboard: ['added', 'region', 'job'], row: ['env'] },
      redone: ['added', 'region', 'env', 'job'],
    },
    {
      desc: 'replaced in between',
      own: buildVariables('job'),
      change: ([job, env]: SceneVariable[]) => [job, env.clone({ name: 'updated' })],
      undone: { dashboard: ['job'], row: ['updated'] },
      redone: ['job', 'updated'],
    },
    {
      desc: 'all removed in between',
      own: buildVariables('job'),
      change: () => undefined,
      undone: { dashboard: undefined, row: [] },
      redone: undefined,
    },
  ])('moves a section variable back and forth ($desc)', ({ own, change, undone, redone }) => {
    const row = buildNestedRow(buildVariables('env'));
    const inner = new RowsLayoutManager({ rows: [row] });
    const outer = new RowsLayoutManager({ rows: [new RowItem({ title: 'Outer', layout: inner })] });
    const { dashboard, sidebar } = setup(outer, own);

    inner.ungroupRows();
    outer.ungroupRows();
    const variables = change(dashboard.state.$variables?.state.variables ?? []);
    variables?.forEach((variable) => variable.clearParent());
    dashboard.setState({ $variables: variables && new SceneVariableSet({ variables }) });
    sidebar.undoAction();
    sidebar.undoAction();

    expect({ dashboard: variableNames(dashboard), row: variableNames(row) }).toEqual(undone);

    sidebar.redoAction();
    sidebar.redoAction();

    expect(variableNames(dashboard)).toEqual(redone);
  });

  it('stops loading a section variable that moves back while its query is running', () => {
    const [job, env] = buildVariables('job', 'env');
    const rows = new RowsLayoutManager({ rows: [buildNestedRow([env])] });
    const { sidebar } = setup(rows, [job]);

    rows.ungroupRows();
    [job, env].forEach((variable) => variable.setState({ loading: true }));
    sidebar.undoAction();

    expect(env.state.loading).toBe(false);
    expect(job.state.loading).toBe(true);
  });

  it.each([
    { desc: 'shown', rowVariables: new SceneVariableSet({ variables: buildVariables('region') }), tabCount: 2 },
    { desc: 'removed', rowVariables: undefined, tabCount: 1 },
  ])('gives a row what the $desc tab it was turned into has now, and back', ({ rowVariables, tabCount }) => {
    const row = new RowItem({ title: 'Row', repeatByVariable: 'env', repeatedRows: [], $variables: rowVariables });
    const rows = new RowsLayoutManager({ rows: [buildNestedRow(), row] });
    const { dashboard, sidebar } = setup(rows);
    const tabVariables = new SceneVariableSet({ variables: buildVariables('added') });
    const conditionalRendering = ConditionalRenderingGroup.createEmpty();

    rows.ungroupRows();
    const [tabs] = sceneGraph.findDescendents(dashboard, TabsLayoutManager);
    const [, tab] = tabs.state.tabs;
    tabs.setState({ tabs: tabs.state.tabs.slice(0, tabCount) });
    conditionalRendering.setTarget(tab);
    tab.setState({ title: 'Tab', repeatByVariable: undefined, conditionalRendering, $variables: tabVariables });
    sidebar.undoAction();

    expect(row.state).toMatchObject({ title: 'Tab', repeatByVariable: undefined, repeatedRows: undefined });
    expect(row.state.$variables === (rowVariables ?? tabVariables)).toBe(true);
    expect(variableNames(row)).toEqual(['added']);
    expect(conditionalRendering.parent === row).toBe(true);
    expect(conditionalRendering.getTarget()).toBeUndefined();

    row.setState({ title: 'Renamed', repeatByVariable: 'region', repeatedRows: [] });
    tab.setState({ repeatedTabs: [] });
    sidebar.redoAction();

    expect(tab.state).toMatchObject({ title: 'Renamed', repeatByVariable: 'region', repeatedTabs: undefined });
    expect(variableNames(tab)).toEqual(['added']);

    sidebar.undoAction();

    expect(row.state.repeatedRows).toEqual([]);
  });

  it('keeps changes made between undo and redo', () => {
    const [env, added] = buildVariables('env', 'added');
    const row = buildNestedRow([env]);
    const rows = new RowsLayoutManager({ rows: [row] });
    const { dashboard, sidebar } = setup(rows, buildVariables('job'));

    rows.ungroupRows();
    const [tabs] = sceneGraph.findDescendents(dashboard, TabsLayoutManager);
    sidebar.undoAction();
    row.state.$variables?.setState({ variables: [env, added] });
    rows.setState({ rows: [new RowItem({ title: 'Added' })] });
    sidebar.redoAction();
    tabs.setState({ tabs: [...tabs.state.tabs, new TabItem({ title: 'Added' })] });
    sidebar.undoAction();

    expect(rows.state.rows.map((row) => row.state.title)).toEqual(['Added']);
    expect(variableNames(dashboard)).toEqual(['job']);
    expect(variableNames(row)).toEqual(['env', 'added']);

    sidebar.redoAction();

    expect(tabs.state.tabs.map((tab) => tab.state.title)).toEqual(['Inner', 'Added']);
    expect(variableNames(dashboard)).toEqual(['job', 'env']);
  });
});
