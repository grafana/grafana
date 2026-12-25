import { CustomVariable, SceneTimeRange, type SceneVariable, SceneVariableSet } from '@grafana/scenes';
import { defaultCustomVariableSpec, type VariableKind } from '@grafana/schema/apis/dashboard.grafana.app/v2';

import { DashboardScene } from '../../scene/DashboardScene';
import { AutoGridLayoutManager } from '../../scene/layout-auto-grid/AutoGridLayoutManager';
import { RowItem } from '../../scene/layout-rows/RowItem';
import { RowsLayoutManager } from '../../scene/layout-rows/RowsLayoutManager';
import { type DashboardLayoutManager } from '../../scene/types/DashboardLayoutManager';
import { dropShadowedPredefinedVariables } from '../../settings/variables/utils';
import { fetchPredefinedVariables, getPredefinedOrigin, toControlSourceRef } from '../../utils/predefinedVariables';
import { activateFullSceneTree } from '../../utils/test-utils';

import { changeVariableName } from './changeVariableName';

jest.mock('../../utils/predefinedVariables', () => ({
  ...jest.requireActual('../../utils/predefinedVariables'),
  fetchPredefinedVariables: jest.fn(),
}));

const fetchPredefinedVariablesMock = jest.mocked(fetchPredefinedVariables);

function globalVariable(name: string): VariableKind {
  return {
    kind: 'CustomVariable',
    spec: { ...defaultCustomVariableSpec(), name, query: 'dev,prod', origin: toControlSourceRef({ type: 'global' }) },
  };
}

function variableNames(variableSet: SceneVariableSet) {
  return variableSet.state.variables.map((v) => [v.state.name, getPredefinedOrigin(v.state.origin)?.type]);
}

// Compares keys: a failing toEqual on scene objects crashes the jest worker.
function expectVariables(variableSet: SceneVariableSet, expected: SceneVariable[]) {
  expect(variableSet.state.variables.map((v) => v.state.key)).toEqual(expected.map((v) => v.state.key));
}

function buildScene(variableSet: SceneVariableSet, body: DashboardLayoutManager = AutoGridLayoutManager.createEmpty()) {
  const dashboard = new DashboardScene({
    $timeRange: new SceneTimeRange({ from: 'now-6h', to: 'now' }),
    $variables: variableSet,
    isEditing: true,
    body,
  });

  activateFullSceneTree(dashboard);

  return dashboard;
}

function buildRowScene(rowVariableName: string) {
  const rowLocal = new CustomVariable({ name: rowVariableName, query: 'a,b' });
  const rowSet = new SceneVariableSet({ variables: [rowLocal] });
  const row = new RowItem({ $variables: rowSet, layout: AutoGridLayoutManager.createEmpty() });
  const dashboardSet = new SceneVariableSet({ variables: [] });
  const dashboard = buildScene(dashboardSet, new RowsLayoutManager({ rows: [row] }));
  dashboard.setPredefinedVariables([globalVariable('env')]);
  return { rowLocal, rowSet, dashboardSet, dashboard };
}

describe('changeVariableName', () => {
  it('keeps a global variable opted in after the rename when the rename is undone and redone', async () => {
    fetchPredefinedVariablesMock.mockResolvedValue([globalVariable('env')]);
    const local = new CustomVariable({ name: 'local', query: 'a,b' });
    const variableSet = new SceneVariableSet({ variables: [local] });
    const dashboard = buildScene(variableSet);
    const { sidebar } = dashboard.state;

    changeVariableName({ source: local, oldValue: 'local', newValue: 'renamed' });
    await dashboard.setUseCrossDashboardVariables({ global: ['env'], folder: 'none' });

    sidebar.undoAction();
    expect(variableNames(variableSet)).toEqual([
      ['env', 'global'],
      ['local', undefined],
    ]);

    sidebar.redoAction();
    expect(variableNames(variableSet)).toEqual([
      ['env', 'global'],
      ['renamed', undefined],
    ]);
  });

  it('hides a global variable opted in to after the rename when the old name comes back', async () => {
    fetchPredefinedVariablesMock.mockResolvedValue([globalVariable('env')]);
    const local = new CustomVariable({ name: 'env', query: 'a,b' });
    const variableSet = new SceneVariableSet({ variables: [local] });
    const dashboard = buildScene(variableSet);
    const { sidebar } = dashboard.state;

    changeVariableName({ source: local, oldValue: 'env', newValue: 'other' });
    await dashboard.setUseCrossDashboardVariables({ global: ['env'], folder: 'none' });
    expect(variableNames(variableSet)).toEqual([
      ['env', 'global'],
      ['other', undefined],
    ]);

    sidebar.undoAction();
    expectVariables(variableSet, [local]);
    expect(local.state.name).toBe('env');

    sidebar.redoAction();
    expect(variableNames(variableSet)).toEqual([
      ['env', 'global'],
      ['other', undefined],
    ]);
  });

  it('keeps a global variable opted in after renaming a row variable when the rename is undone', async () => {
    fetchPredefinedVariablesMock.mockResolvedValue([globalVariable('env'), globalVariable('region')]);
    const { rowLocal, dashboardSet, dashboard } = buildRowScene('local');
    await dashboard.setUseCrossDashboardVariables({ global: ['env'], folder: 'none' });

    changeVariableName({ source: rowLocal, oldValue: 'local', newValue: 'renamed' });
    await dashboard.setUseCrossDashboardVariables({ global: ['env', 'region'], folder: 'none' });
    dashboard.state.sidebar.undoAction();

    expect(rowLocal.state.name).toBe('local');
    expect(variableNames(dashboardSet)).toEqual([
      ['env', 'global'],
      ['region', 'global'],
    ]);
  });

  it('brings back the dashboard global variable when a row variable renamed onto it is renamed back', () => {
    const { rowLocal, dashboardSet, dashboard } = buildRowScene('other');
    const [shared] = dashboardSet.state.variables;

    changeVariableName({ source: rowLocal, oldValue: 'other', newValue: 'env' });
    expectVariables(dashboardSet, []);

    dashboard.state.sidebar.undoAction();
    expectVariables(dashboardSet, [shared]);

    dashboard.state.sidebar.redoAction();
    expectVariables(dashboardSet, []);
  });

  it('hides the dashboard global variable again when renaming away the row variable that hid it is undone', () => {
    const { rowLocal, dashboardSet, dashboard } = buildRowScene('env');
    const [shared] = dashboardSet.state.variables;
    dropShadowedPredefinedVariables(rowLocal, 'env');

    changeVariableName({ source: rowLocal, oldValue: 'env', newValue: 'other' });
    expectVariables(dashboardSet, [shared]);

    dashboard.state.sidebar.undoAction();
    expectVariables(dashboardSet, []);

    dashboard.state.sidebar.redoAction();
    expectVariables(dashboardSet, [shared]);
  });

  it('hides the dashboard global variable again after an opt-in change recreates it', async () => {
    fetchPredefinedVariablesMock.mockResolvedValue([globalVariable('env'), globalVariable('region')]);
    const { rowLocal, dashboardSet, dashboard } = buildRowScene('env');
    await dashboard.setUseCrossDashboardVariables({ global: ['env'], folder: 'none' });
    dropShadowedPredefinedVariables(rowLocal, 'env');

    changeVariableName({ source: rowLocal, oldValue: 'env', newValue: 'other' });
    await dashboard.setUseCrossDashboardVariables({ global: ['env', 'region'], folder: 'none' });
    dashboard.state.sidebar.undoAction();

    expect(rowLocal.state.name).toBe('env');
    expect(variableNames(dashboardSet)).toEqual([['region', 'global']]);

    dashboard.state.sidebar.redoAction();
    expect(variableNames(dashboardSet)).toEqual([
      ['env', 'global'],
      ['region', 'global'],
    ]);
  });

  it('keeps a dashboard global variable the row variable never hid when the rename is undone', () => {
    const { rowLocal, dashboardSet, dashboard } = buildRowScene('env');
    const [shared] = dashboardSet.state.variables;

    changeVariableName({ source: rowLocal, oldValue: 'env', newValue: 'other' });
    dashboard.state.sidebar.undoAction();

    expect(rowLocal.state.name).toBe('env');
    expectVariables(dashboardSet, [shared]);
  });
});
