import { CustomVariable, SceneTimeRange, type SceneVariable, SceneVariableSet } from '@grafana/scenes';
import { defaultCustomVariableSpec, type VariableKind } from '@grafana/schema/apis/dashboard.grafana.app/v2';

import { DashboardScene } from '../../scene/DashboardScene';
import { AutoGridLayoutManager } from '../../scene/layout-auto-grid/AutoGridLayoutManager';
import { dropShadowedPredefinedVariables } from '../../settings/variables/utils';
import { fetchPredefinedVariables, getPredefinedOrigin, toControlSourceRef } from '../../utils/predefinedVariables';
import { activateFullSceneTree } from '../../utils/test-utils';

import { removeVariable } from './removeVariable';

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

function predefinedGlobal(name: string) {
  return new CustomVariable({ name, query: 'dev,prod', origin: toControlSourceRef({ type: 'global' }) });
}

function variableNames(variableSet: SceneVariableSet) {
  return variableSet.state.variables.map((v) => [v.state.name, getPredefinedOrigin(v.state.origin)?.type]);
}

// Compares keys: a failing toEqual on scene objects crashes the jest worker.
function expectVariables(variableSet: SceneVariableSet, expected: SceneVariable[]) {
  expect(variableSet.state.variables.map((v) => v.state.key)).toEqual(expected.map((v) => v.state.key));
}

function buildScene(variableSet: SceneVariableSet) {
  const dashboard = new DashboardScene({
    $timeRange: new SceneTimeRange({ from: 'now-6h', to: 'now' }),
    $variables: variableSet,
    isEditing: true,
    body: AutoGridLayoutManager.createEmpty(),
  });

  activateFullSceneTree(dashboard);

  return dashboard;
}

describe('removeVariable', () => {
  it('keeps a global variable opted in after the remove when the remove is undone and redone', async () => {
    fetchPredefinedVariablesMock.mockResolvedValue([globalVariable('env')]);
    const first = new CustomVariable({ name: 'first', query: 'a,b' });
    const removed = new CustomVariable({ name: 'removed', query: 'c,d' });
    const last = new CustomVariable({ name: 'last', query: 'e,f' });
    const variableSet = new SceneVariableSet({ variables: [first, removed, last] });
    const dashboard = buildScene(variableSet);
    const { sidebar } = dashboard.state;

    removeVariable({ source: variableSet, removedObject: removed });
    await dashboard.setUseCrossDashboardVariables({ global: ['env'], folder: 'none' });

    sidebar.undoAction();
    expect(variableNames(variableSet)).toEqual([
      ['env', 'global'],
      ['first', undefined],
      ['removed', undefined],
      ['last', undefined],
    ]);

    sidebar.redoAction();
    expect(variableNames(variableSet)).toEqual([
      ['env', 'global'],
      ['first', undefined],
      ['last', undefined],
    ]);
  });

  it('hides the global variable that the removed one shadowed when the remove is undone', () => {
    const local = new CustomVariable({ name: 'env', query: 'a,b' });
    const variableSet = new SceneVariableSet({ variables: [predefinedGlobal('env'), local] });
    const dashboard = buildScene(variableSet);
    dropShadowedPredefinedVariables(local, 'env');

    removeVariable({ source: variableSet, removedObject: local });
    expect(variableNames(variableSet)).toEqual([['env', 'global']]);

    dashboard.state.sidebar.undoAction();
    expectVariables(variableSet, [local]);

    dashboard.state.sidebar.redoAction();
    expect(variableNames(variableSet)).toEqual([['env', 'global']]);
  });

  it('hides a global variable opted in to after the remove when the remove is undone', async () => {
    fetchPredefinedVariablesMock.mockResolvedValue([globalVariable('env')]);
    const local = new CustomVariable({ name: 'env', query: 'a,b' });
    const variableSet = new SceneVariableSet({ variables: [local] });
    const dashboard = buildScene(variableSet);

    removeVariable({ source: variableSet, removedObject: local });
    await dashboard.setUseCrossDashboardVariables({ global: ['env'], folder: 'none' });
    expect(variableNames(variableSet)).toEqual([['env', 'global']]);

    dashboard.state.sidebar.undoAction();
    expectVariables(variableSet, [local]);

    dashboard.state.sidebar.redoAction();
    expect(variableNames(variableSet)).toEqual([['env', 'global']]);
  });
});
