import { getPanelPlugin } from '@grafana/data/test';
import { setPluginImportUtils } from '@grafana/runtime';
import { AdHocFiltersVariable, CustomVariable, SceneVariableSet, TextBoxVariable, VizPanel } from '@grafana/scenes';

import { DashboardScene } from '../../scene/DashboardScene';
import { AutoGridItem } from '../../scene/layout-auto-grid/AutoGridItem';
import { AutoGridLayout } from '../../scene/layout-auto-grid/AutoGridLayout';
import { AutoGridLayoutManager } from '../../scene/layout-auto-grid/AutoGridLayoutManager';
import { RowItem } from '../../scene/layout-rows/RowItem';
import { RowsLayoutManager } from '../../scene/layout-rows/RowsLayoutManager';
import { TabItem } from '../../scene/layout-tabs/TabItem';
import { TabsLayoutManager } from '../../scene/layout-tabs/TabsLayoutManager';
import { activateFullSceneTree } from '../../utils/test-utils';

import { moveVariable } from './moveVariable';
import { validateVariableMove } from './validateVariableMove';

setPluginImportUtils({
  importPanelPlugin: () => Promise.resolve(getPanelPlugin({})),
  getPanelPluginFromCache: () => undefined,
});

// The title is part of a panel's variable dependencies, so it stands in for a query using the variable.
function panelUsing(title: string) {
  return new AutoGridItem({ body: new VizPanel({ title, pluginId: 'table' }) });
}

function rowWith(title: string, panels: AutoGridItem[], $variables?: SceneVariableSet) {
  return new RowItem({
    title,
    $variables,
    layout: new AutoGridLayoutManager({ layout: new AutoGridLayout({ children: panels }) }),
  });
}

describe('moveVariable', () => {
  let deactivate: () => void;
  afterEach(() => deactivate?.());

  function setup({
    dashboardVars = [],
    rowAVars,
    rowAPanels = [],
    rowBPanels = [],
  }: {
    dashboardVars?: Array<CustomVariable | TextBoxVariable | AdHocFiltersVariable>;
    rowAVars?: SceneVariableSet;
    rowAPanels?: AutoGridItem[];
    rowBPanels?: AutoGridItem[];
  } = {}) {
    const rowA = rowWith('Row A', rowAPanels, rowAVars);
    const rowB = rowWith('Row B', rowBPanels);
    const dashboard = new DashboardScene({
      isEditing: true,
      $variables: new SceneVariableSet({ variables: dashboardVars }),
      body: new RowsLayoutManager({ rows: [rowA, rowB] }),
    });
    deactivate = activateFullSceneTree(dashboard);
    const dashboardSet = dashboard.state.$variables as SceneVariableSet;
    return { dashboard, dashboardSet, rowA, rowB, sidebar: dashboard.state.sidebar };
  }

  it('moves a dashboard variable into a row without variables, and undo/redo restore both scopes', () => {
    const env = new CustomVariable({ name: 'env', query: 'a,b' });
    const other = new CustomVariable({ name: 'other', query: 'x' });
    const { dashboardSet, rowA, sidebar } = setup({ dashboardVars: [env, other] });

    expect(moveVariable({ variable: env, target: rowA })).toBe(true);

    const rowSet = rowA.state.$variables as SceneVariableSet;
    expect(rowSet).toBeInstanceOf(SceneVariableSet);
    expect(rowSet.state.variables).toEqual([env]);
    expect(env.parent).toBe(rowSet);
    expect(dashboardSet.state.variables).toEqual([other]);

    sidebar.undoAction();
    expect(rowA.state.$variables).toBeUndefined();
    expect(dashboardSet.state.variables).toEqual([env, other]);
    expect(env.parent).toBe(dashboardSet);

    sidebar.redoAction();
    expect(rowA.state.$variables).toBe(rowSet);
    expect(rowSet.state.variables).toEqual([env]);
    expect(env.parent).toBe(rowSet);
  });

  it('moves a section variable up to the dashboard', () => {
    const local = new CustomVariable({ name: 'local', query: 'a' });
    const rowAVars = new SceneVariableSet({ variables: [local] });
    const { dashboard, dashboardSet, rowA } = setup({ rowAVars });

    moveVariable({ variable: local, target: dashboard });

    expect(dashboardSet.state.variables).toEqual([local]);
    expect((rowA.state.$variables as SceneVariableSet).state.variables).toEqual([]);
  });

  it('moves a section variable to another section, appending to its existing set', () => {
    const local = new CustomVariable({ name: 'local', query: 'a' });
    const { rowA, rowB } = setup({ rowAVars: new SceneVariableSet({ variables: [local] }) });

    moveVariable({ variable: local, target: rowB });

    expect((rowB.state.$variables as SceneVariableSet).state.variables).toEqual([local]);
    expect((rowA.state.$variables as SceneVariableSet).state.variables).toEqual([]);
  });

  it('does nothing when moving to the current scope or moving an ad hoc filter', () => {
    const env = new CustomVariable({ name: 'env', query: 'a' });
    const filters = new AdHocFiltersVariable({ name: 'filters', applyMode: 'manual' });
    const { dashboard, dashboardSet, rowA, sidebar } = setup({ dashboardVars: [env, filters] });

    expect(moveVariable({ variable: env, target: dashboard })).toBe(false);
    expect(moveVariable({ variable: filters, target: rowA })).toBe(false);
    expect(dashboardSet.state.variables).toEqual([env, filters]);
    expect(sidebar.state.undoStack).toHaveLength(0);
  });

  describe('validateVariableMove', () => {
    it('blocks a move when the target already has a variable with that name', () => {
      const env = new CustomVariable({ name: 'env', query: 'a' });
      const rowAVars = new SceneVariableSet({ variables: [new CustomVariable({ name: 'env', query: 'b' })] });
      const { rowA } = setup({ dashboardVars: [env], rowAVars });

      expect(validateVariableMove(env, rowA).error).toContain('already exists in Row A');
    });

    it('warns when panels outside the target use the variable', () => {
      const env = new CustomVariable({ name: 'env', query: 'a' });
      const { rowA } = setup({
        dashboardVars: [env],
        rowAPanels: [panelUsing('inside $env')],
        rowBPanels: [panelUsing('outside $env'), panelUsing('unrelated')],
      });

      const { error, warnings } = validateVariableMove(env, rowA);
      expect(error).toBeUndefined();
      expect(warnings).toHaveLength(1);
      expect(warnings[0]).toBe('Moving $env to Row A breaks references outside it in: panel "outside $env".');
    });

    it('names a tab whose own title uses a variable moved into one of its rows', () => {
      const title = new TextBoxVariable({ name: 'title', value: 'Hello' });
      const row = rowWith('New row', [panelUsing('New panel ${title}')]);
      const tab = new TabItem({
        title: 'Tab - referencing title variable: ${title}',
        $variables: new SceneVariableSet({ variables: [title] }),
        layout: new RowsLayoutManager({ rows: [row] }),
      });
      const dashboard = new DashboardScene({ isEditing: true, body: new TabsLayoutManager({ tabs: [tab] }) });
      deactivate = activateFullSceneTree(dashboard);

      expect(validateVariableMove(title, row).warnings).toEqual([
        'Moving $title to New row breaks references outside it in: tab title "Tab - referencing title variable: ${tit…".',
      ]);
    });

    it('lists at most five affected items', () => {
      const env = new CustomVariable({ name: 'env', query: 'a' });
      const outside = Array.from({ length: 7 }, (_, i) => panelUsing(`p${i} $env`));
      const { rowA } = setup({ dashboardVars: [env], rowBPanels: outside });

      expect(validateVariableMove(env, rowA).warnings[0]).toBe(
        'Moving $env to Row A breaks references outside it in: panel "p0 $env", panel "p1 $env", panel "p2 $env", panel "p3 $env", panel "p4 $env" and 2 more.'
      );
    });

    it('has no warnings when only panels inside the target use the variable', () => {
      const env = new CustomVariable({ name: 'env', query: 'a' });
      const { rowA } = setup({ dashboardVars: [env], rowAPanels: [panelUsing('inside $env')] });

      expect(validateVariableMove(env, rowA)).toEqual({ warnings: [] });
    });

    it('warns when the moved variable depends on a variable not available in the target', () => {
      const base = new CustomVariable({ name: 'base', query: 'a' });
      const dependent = new CustomVariable({ name: 'dependent', query: '$base' });
      const { dashboard, rowB } = setup({ rowAVars: new SceneVariableSet({ variables: [base, dependent] }) });

      expect(validateVariableMove(dependent, dashboard).warnings.join()).toContain('depends on $base');
      expect(validateVariableMove(dependent, rowB).warnings.join()).toContain('depends on $base');
    });
  });
});
