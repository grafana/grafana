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
  return owner.state.$variables?.state.variables.map((variable) => variable.state.name);
}

describe('buildLayoutEdit', () => {
  it('moves custom grid items back to the positions they had before and after the change', () => {
    const panels = ['panel-1', 'panel-2', 'panel-3'].map((key) => new VizPanel({ key, pluginId: 'text' }));
    const items = panels.map(
      (body, index) => new DashboardGridItem({ body, x: 0, y: index * 8, width: 12, height: 8 })
    );
    const { dashboard, sidebar } = setup(
      new DefaultGridLayoutManager({ grid: new SceneGridLayout({ children: items }) })
    );

    groupSelectionInto({ source: dashboard, items: [panels[0], panels[2]], target: 'row' });
    items[1].setState({ y: 0 });
    items[2].setState({ y: 8 });
    sidebar.undoAction();

    expect(items.map((item) => item.state.y)).toEqual([0, 8, 16]);

    sidebar.redoAction();

    expect(items.map((item) => item.state.y)).toEqual([0, 0, 8]);
  });

  it('keeps the tab opened after the change when the tabs did not change', () => {
    const tabs = new TabsLayoutManager({ tabs: [new TabItem({ title: 'Tab A' }), new TabItem({ title: 'Tab B' })] });
    const row = new RowItem({ title: 'Row', layout: tabs });
    const { dashboard, sidebar } = setup(new RowsLayoutManager({ rows: [row] }));
    tabs.switchToTab(tabs.state.tabs[0]);

    groupSelectionInto({ source: dashboard, items: [row], target: 'row' });
    tabs.switchToTab(tabs.state.tabs[1]);
    sidebar.undoAction();

    const [liveTabs] = sceneGraph.findDescendents(dashboard, TabsLayoutManager);
    expect(liveTabs.getCurrentTab()?.state.title).toBe('Tab B');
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
    { desc: 'one variable', own: ['job'], after: ['job', 'env'] },
    { desc: 'no variables', own: undefined, after: ['env'] },
  ])('moves section variables between their rows and a dashboard with $desc', ({ own, after }) => {
    const [env, region] = buildVariables('env', 'region');
    const dissolvedRow = buildNestedRow([env]);
    const convertedRow = new RowItem({
      title: 'Converted',
      $variables: new SceneVariableSet({ variables: [region] }),
    });
    const rows = new RowsLayoutManager({ rows: [dissolvedRow, convertedRow] });
    const { dashboard, sidebar } = setup(rows, own && buildVariables(...own));

    rows.ungroupRows();
    sidebar.undoAction();

    expect(variableNames(dashboard)).toEqual(own);
    expect(env.parent === dissolvedRow.state.$variables).toBe(true);
    expect(region.parent?.parent === convertedRow).toBe(true);

    sidebar.redoAction();

    expect(variableNames(dashboard)).toEqual(after);
    expect(env.parent === dashboard.state.$variables).toBe(true);
    expect(region.parent?.parent instanceof TabItem).toBe(true);
  });

  it('keeps variable changes that are not part of the history', () => {
    const [job, env, region, added] = buildVariables('job', 'env', 'region', 'added');
    const row = buildNestedRow([env]);
    const rows = new RowsLayoutManager({ rows: [row] });
    const { dashboard, sidebar } = setup(rows, [job, region]);

    rows.ungroupRows();
    [region, env].forEach((variable) => variable.clearParent());
    dashboard.setState({ $variables: new SceneVariableSet({ variables: [region, env, added] }) });
    sidebar.undoAction();

    expect(variableNames(dashboard)).toEqual(['region', 'added']);
    expect(variableNames(row)).toEqual(['env']);

    sidebar.redoAction();

    expect(variableNames(dashboard)).toEqual(['region', 'env', 'added']);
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

  it('leaves the variables alone when the step did not move any', () => {
    const [job, env] = buildVariables('job', 'env');
    const row = new RowItem({ title: 'Row' });
    const { dashboard, sidebar } = setup(new RowsLayoutManager({ rows: [row] }), [job, env]);

    groupSelectionInto({ source: dashboard, items: [row], target: 'row' });
    dashboard.state.$variables?.setState({ variables: [env, job] });
    sidebar.undoAction();

    expect(variableNames(dashboard)).toEqual(['env', 'job']);
  });

  it('points show/hide rules at their own row again', () => {
    const conditionalRendering = ConditionalRenderingGroup.createEmpty();
    const row = new RowItem({ title: 'Converted', conditionalRendering });
    const rows = new RowsLayoutManager({ rows: [buildNestedRow(), row] });
    const { sidebar } = setup(rows);

    rows.ungroupRows();
    conditionalRendering.setTarget(sceneGraph.getAncestor(conditionalRendering, TabItem));
    sidebar.undoAction();

    expect(conditionalRendering.parent === row).toBe(true);
    expect(conditionalRendering.getTarget()).toBeUndefined();
  });

  it('keeps changes made between undo and redo', () => {
    const row = buildNestedRow(buildVariables('env'));
    const rows = new RowsLayoutManager({ rows: [row] });
    const { dashboard, sidebar } = setup(rows, buildVariables('job'));
    const [tab] = sceneGraph.findDescendents(row, TabItem);
    const conditionalRendering = ConditionalRenderingGroup.createEmpty();

    rows.ungroupRows();
    sidebar.undoAction();
    row.setState({ title: 'Renamed', $variables: undefined });
    sidebar.redoAction();
    tab.setState({ title: 'Inner renamed', conditionalRendering });
    sidebar.undoAction();

    expect(row.state.title).toBe('Renamed');
    expect(variableNames(row)).toBeUndefined();
    expect(variableNames(dashboard)).toEqual(['job']);
    expect(tab.state.conditionalRendering === conditionalRendering).toBe(true);

    sidebar.redoAction();

    expect(tab.state.title).toBe('Inner renamed');
  });
});
