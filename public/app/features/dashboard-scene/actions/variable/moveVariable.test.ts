import { VariableHide } from '@grafana/data';
import { getPanelPlugin } from '@grafana/data/test';
import { setPluginImportUtils } from '@grafana/runtime';
import {
  AdHocFiltersVariable,
  CustomVariable,
  type MultiValueVariable,
  SceneVariableSet,
  TextBoxVariable,
  VizPanel,
} from '@grafana/scenes';

import { ConditionalRenderingVariable } from '../../conditional-rendering/conditions/ConditionalRenderingVariable';
import { ConditionalRenderingGroup } from '../../conditional-rendering/group/ConditionalRenderingGroup';
import { DashboardScene } from '../../scene/DashboardScene';
import { AutoGridItem } from '../../scene/layout-auto-grid/AutoGridItem';
import { AutoGridLayout } from '../../scene/layout-auto-grid/AutoGridLayout';
import { AutoGridLayoutManager } from '../../scene/layout-auto-grid/AutoGridLayoutManager';
import { RowItem } from '../../scene/layout-rows/RowItem';
import { performRowRepeats } from '../../scene/layout-rows/RowItemRepeater';
import { RowsLayoutManager } from '../../scene/layout-rows/RowsLayoutManager';
import { TabItem } from '../../scene/layout-tabs/TabItem';
import { TabsLayoutManager } from '../../scene/layout-tabs/TabsLayoutManager';
import { dropPredefinedVariableNamed } from '../../settings/variables/utils';
import { toControlSourceRef } from '../../utils/predefinedVariables';
import { activateFullSceneTree } from '../../utils/test-utils';

import { insertVariableAt, isMovableVariable, moveVariable, reorderVariable } from './moveVariable';
import { requestVariableMove } from './requestVariableMove';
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

function repeatRow(variable: CustomVariable, row: RowItem) {
  performRowRepeats(variable as unknown as MultiValueVariable, row, false);
}

describe('moveVariable', () => {
  let deactivate: (() => void) | undefined;
  afterEach(() => {
    deactivate?.();
    deactivate = undefined;
  });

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

  it('inserts the moved variable next to the given anchor in the target', () => {
    const a = new CustomVariable({ name: 'a', query: 'a' });
    const b = new CustomVariable({ name: 'b', query: 'b' });
    const env = new CustomVariable({ name: 'env', query: 'x' });
    const { rowA } = setup({ dashboardVars: [env], rowAVars: new SceneVariableSet({ variables: [a, b] }) });

    moveVariable({ variable: env, target: rowA, position: { anchor: b, side: 'before' } });

    expect((rowA.state.$variables as SceneVariableSet).state.variables).toEqual([a, env, b]);
  });

  it('shows a controls menu variable in the controls row when moved into a section, and restores it on undo', () => {
    const env = new CustomVariable({ name: 'env', query: 'x', hide: VariableHide.inControlsMenu });
    const { dashboard, rowA, sidebar } = setup({ dashboardVars: [env] });

    moveVariable({ variable: env, target: rowA });
    expect(env.state.hide).toBe(VariableHide.dontHide);

    sidebar.undoAction();
    expect(env.state.hide).toBe(VariableHide.inControlsMenu);
    expect(env.parent).toBe(dashboard.state.$variables);
  });

  it('does not move variables shown in a repeat clone, because the clone is rebuilt from its source', () => {
    const cloneVar = new CustomVariable({ name: 'env', query: 'a' });
    const clone = new RowItem({
      title: 'Clone',
      repeatSourceKey: 'source-row',
      $variables: new SceneVariableSet({ variables: [cloneVar] }),
      layout: AutoGridLayoutManager.createEmpty(),
    });

    expect(isMovableVariable(cloneVar)).toBe(false);
    expect(clone.state.$variables?.state.variables).toEqual([cloneVar]);
  });

  function predefined(name: string) {
    return new CustomVariable({ name, query: 'global', origin: toControlSourceRef({ type: 'global' }) });
  }

  it('lands next to a same-name predefined variable it was dropped on, and replaces it', () => {
    const a = new CustomVariable({ name: 'a', query: 'a' });
    const globalEnv = predefined('env');
    const env = new CustomVariable({ name: 'env', query: 'x' });
    const { rowA } = setup({ dashboardVars: [env], rowAVars: new SceneVariableSet({ variables: [globalEnv, a] }) });

    moveVariable({ variable: env, target: rowA, position: { anchor: globalEnv, side: 'before' } });

    expect((rowA.state.$variables as SceneVariableSet).state.variables).toEqual([env, a]);
  });

  it('takes predefined variables re-injected into ancestor sets back out on undo', () => {
    const globalEnv = predefined('env');
    const local = new CustomVariable({ name: 'local', query: 'a' });
    const { dashboardSet, rowB, sidebar } = setup({
      dashboardVars: [globalEnv],
      rowAVars: new SceneVariableSet({ variables: [local] }),
    });
    // Stashed as if a dashboard $env had shadowed it and was then removed without re-injecting it.
    dropPredefinedVariableNamed(dashboardSet, 'env');

    moveVariable({ variable: local, target: rowB });
    expect(dashboardSet.state.variables).toEqual([globalEnv]);

    sidebar.undoAction();
    expect(dashboardSet.state.variables).toEqual([]);
  });

  it('drops the clones of a repeated row that is not on screen, so they are rebuilt when it is shown again', () => {
    const server = new CustomVariable({ name: 'server', query: 'a,b', isMulti: true, value: ['a', 'b'] });
    const local = new CustomVariable({ name: 'local', query: 'x' });
    const { rowA, rowB, sidebar } = setup({
      dashboardVars: [server],
      rowAVars: new SceneVariableSet({ variables: [local] }),
    });
    rowA.setState({ repeatByVariable: 'server' });
    repeatRow(server, rowA);
    expect(rowA.state.repeatedRows).toHaveLength(1);

    moveVariable({ variable: local, target: rowB });
    expect(rowA.state.repeatedRows).toBeUndefined();

    repeatRow(server, rowA);
    sidebar.undoAction();
    expect(rowA.state.repeatedRows).toBeUndefined();
  });

  it('takes over the display of the dashboard variable it is dropped next to', () => {
    const inBar = new CustomVariable({ name: 'inBar', query: 'a' });
    const inMenu = new CustomVariable({ name: 'inMenu', query: 'b', hide: VariableHide.inControlsMenu });
    const local = new CustomVariable({ name: 'local', query: 'x' });
    const { dashboard, sidebar } = setup({
      dashboardVars: [inBar, inMenu],
      rowAVars: new SceneVariableSet({ variables: [local] }),
    });

    moveVariable({ variable: local, target: dashboard, position: { anchor: inMenu, side: 'after' } });
    expect(local.state.hide).toBe(VariableHide.inControlsMenu);

    sidebar.undoAction();
    expect(local.state.hide).toBeUndefined();

    moveVariable({ variable: local, target: dashboard, position: { anchor: inBar, side: 'after' } });
    expect(local.state.hide).toBeUndefined();
  });

  describe('reorderVariable', () => {
    it('shows a controls menu variable in the bar when dropped next to one there, even if the order is the same', () => {
      const b = new CustomVariable({ name: 'b', query: 'b', hide: VariableHide.inControlsMenu });
      const a = new CustomVariable({ name: 'a', query: 'a' });
      const { dashboardSet, sidebar } = setup({ dashboardVars: [b, a] });

      expect(reorderVariable(b, { anchor: a, side: 'before' })).toBe(true);
      expect(dashboardSet.state.variables).toEqual([b, a]);
      expect(b.state.hide).toBe(VariableHide.dontHide);

      sidebar.undoAction();
      expect(b.state.hide).toBe(VariableHide.inControlsMenu);
    });

    it('puts a variable from the bar in the controls menu when dropped next to one there', () => {
      const a = new CustomVariable({ name: 'a', query: 'a' });
      const b = new CustomVariable({ name: 'b', query: 'b', hide: VariableHide.inControlsMenu });
      const { dashboardSet } = setup({ dashboardVars: [a, b] });

      expect(reorderVariable(a, { anchor: b, side: 'after' })).toBe(true);
      expect(dashboardSet.state.variables).toEqual([b, a]);
      expect(a.state.hide).toBe(VariableHide.inControlsMenu);
    });

    it('keeps a hidden label when reordering within the bar', () => {
      const a = new CustomVariable({ name: 'a', query: 'a', hide: VariableHide.hideLabel });
      const b = new CustomVariable({ name: 'b', query: 'b' });
      const { dashboardSet } = setup({ dashboardVars: [a, b] });

      reorderVariable(a, { anchor: b, side: 'after' });

      expect(dashboardSet.state.variables).toEqual([b, a]);
      expect(a.state.hide).toBe(VariableHide.hideLabel);
    });

    it('moves a variable within its own set as one undoable edit', () => {
      const a = new CustomVariable({ name: 'a', query: 'a' });
      const b = new CustomVariable({ name: 'b', query: 'b' });
      const c = new CustomVariable({ name: 'c', query: 'c' });
      const { dashboardSet, sidebar } = setup({ dashboardVars: [a, b, c] });

      expect(reorderVariable(c, { anchor: a, side: 'before' })).toBe(true);
      expect(dashboardSet.state.variables).toEqual([c, a, b]);

      sidebar.undoAction();
      expect(dashboardSet.state.variables).toEqual([a, b, c]);
    });

    it('records nothing when the order would not change', () => {
      const a = new CustomVariable({ name: 'a', query: 'a' });
      const b = new CustomVariable({ name: 'b', query: 'b' });
      const { sidebar } = setup({ dashboardVars: [a, b] });

      expect(reorderVariable(a, { anchor: b, side: 'before' })).toBe(false);
      expect(sidebar.state.undoStack).toHaveLength(0);
    });

    it("reorders when dropped in the variable's own scope", () => {
      const a = new CustomVariable({ name: 'a', query: 'a' });
      const b = new CustomVariable({ name: 'b', query: 'b' });
      const { dashboard, dashboardSet } = setup({ dashboardVars: [a, b] });

      requestVariableMove(a, dashboard, { anchor: b, side: 'after' });

      expect(dashboardSet.state.variables).toEqual([b, a]);
    });
  });

  describe('insertVariableAt', () => {
    const a = new CustomVariable({ name: 'a' });
    const b = new CustomVariable({ name: 'b' });
    const c = new CustomVariable({ name: 'c' });

    it.each([
      [{ anchor: a, side: 'before' as const }, [c, a, b]],
      [{ anchor: a, side: 'after' as const }, [a, c, b]],
      [{ anchor: b, side: 'after' as const }, [a, b, c]],
      [undefined, [a, b, c]],
    ])('inserts at %o', (position, expected) => {
      expect(insertVariableAt([a, b], c, position)).toEqual(expected);
    });

    it('moves an existing variable instead of duplicating it', () => {
      expect(insertVariableAt([a, b, c], c, { anchor: a, side: 'before' })).toEqual([c, a, b]);
    });
  });

  describe('validateVariableMove', () => {
    it('blocks a move when the target already has a variable with that name', () => {
      const env = new CustomVariable({ name: 'env', query: 'a' });
      const rowAVars = new SceneVariableSet({ variables: [new CustomVariable({ name: 'env', query: 'b' })] });
      const { rowA } = setup({ dashboardVars: [env], rowAVars });

      expect(validateVariableMove(env, rowA).error).toContain('already exists in Row A');
    });

    it('warns when the move replaces a global variable in the target', () => {
      const local = new CustomVariable({ name: 'env', query: 'a' });
      const { dashboard } = setup({
        dashboardVars: [predefined('env')],
        rowAVars: new SceneVariableSet({ variables: [local] }),
      });

      expect(validateVariableMove(local, dashboard)).toEqual({
        warnings: [
          'A global or folder variable with this name exists and will be overwritten by this dashboard variable.',
        ],
      });
    });

    it('warns when the moved variable overrides a global variable in the target section', () => {
      const local = new CustomVariable({ name: 'env', query: 'a' });
      const { rowB } = setup({
        dashboardVars: [predefined('env')],
        rowAVars: new SceneVariableSet({ variables: [local] }),
      });

      expect(validateVariableMove(local, rowB)).toEqual({
        warnings: ['A variable named env already exists above Row B. The moved variable will override it there.'],
      });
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

    it('blocks moving a variable into the section that repeats by it', () => {
      const server = new CustomVariable({ name: 'server', query: 'a,b' });
      const { rowA } = setup({ dashboardVars: [server] });
      rowA.setState({ repeatByVariable: 'server' });

      expect(validateVariableMove(server, rowA).error).toBe(
        '$server cannot be moved to Row A because these sections repeat by it: "Row A".'
      );
    });

    it('blocks moving a variable out of reach of another section that repeats by it', () => {
      const server = new CustomVariable({ name: 'server', query: 'a,b' });
      const { rowA, rowB } = setup({ dashboardVars: [server] });
      rowA.setState({ repeatByVariable: 'server' });

      expect(validateVariableMove(server, rowB).error).toBe(
        '$server cannot be moved to Row B because these sections repeat by it: "Row A".'
      );
    });

    it('allows moving a variable into a section that contains the row repeating by it', () => {
      const server = new CustomVariable({ name: 'server', query: 'a,b' });
      const repeated = rowWith('Repeated', []);
      repeated.setState({ repeatByVariable: 'server' });
      const tab = new TabItem({ title: 'Tab', layout: new RowsLayoutManager({ rows: [repeated] }) });
      const dashboard = new DashboardScene({
        isEditing: true,
        $variables: new SceneVariableSet({ variables: [server] }),
        body: new TabsLayoutManager({ tabs: [tab] }),
      });
      deactivate = activateFullSceneTree(dashboard);

      expect(validateVariableMove(server, tab)).toEqual({ warnings: [] });

      // Repeating adds a variable of the same name to the row, which isn't one the user defined.
      repeatRow(server, repeated);
      expect(validateVariableMove(server, tab)).toEqual({ warnings: [] });
    });

    it('does not list references that never resolved to the moved variable', () => {
      const local = new CustomVariable({ name: 'local', query: 'a' });
      const { rowB } = setup({
        rowAVars: new SceneVariableSet({ variables: [local] }),
        rowBPanels: [panelUsing('uses $local')],
      });
      const rowC = rowWith('Row C', [panelUsing('also $local')]);
      const layout = rowB.parent as RowsLayoutManager;
      layout.setState({ rows: [...layout.state.rows, rowC] });

      expect(validateVariableMove(local, rowC).warnings).toEqual([]);
    });

    function showWhen(variable: string) {
      return new ConditionalRenderingGroup({
        condition: 'and',
        visibility: 'show',
        renderHidden: false,
        result: true,
        conditions: [new ConditionalRenderingVariable({ variable, operator: '=', value: 'a', result: undefined })],
      });
    }

    it('warns when show/hide rules outside the target use the variable', () => {
      const env = new CustomVariable({ name: 'env', query: 'a,b' });
      const panel = new AutoGridItem({
        body: new VizPanel({ title: 'Panel', pluginId: 'table' }),
        conditionalRendering: showWhen('env'),
      });
      const { rowA, rowB } = setup({ dashboardVars: [env], rowAPanels: [panel] });
      rowA.setState({ conditionalRendering: showWhen('env') });

      expect(validateVariableMove(env, rowB).warnings).toEqual([
        'Moving $env to Row B breaks references outside it in: show/hide rule of "Panel", show/hide rule of "Row A".',
      ]);
      expect(validateVariableMove(env, rowA).warnings).toEqual([]);
    });

    it('names a panel that repeats by the variable', () => {
      const env = new CustomVariable({ name: 'env', query: 'a,b' });
      const repeated = new AutoGridItem({
        variableName: 'env',
        body: new VizPanel({ title: 'Repeated', pluginId: 'table' }),
      });
      const { rowB } = setup({ dashboardVars: [env], rowAPanels: [repeated] });

      expect(validateVariableMove(env, rowB).warnings).toEqual([
        'Moving $env to Row B breaks references outside it in: panel "Repeated".',
      ]);
    });

    it('does not report data source macros as missing dependencies', () => {
      const host = new CustomVariable({ name: 'host', query: '$timeFilter' });
      const { rowA } = setup({ dashboardVars: [host] });

      expect(validateVariableMove(host, rowA).warnings).toEqual([]);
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
