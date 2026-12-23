import { CustomVariable, SceneTimeRange, SceneVariableSet } from '@grafana/scenes';
import { defaultCustomVariableSpec, type VariableKind } from '@grafana/schema/apis/dashboard.grafana.app/v2';
import { AnnoKeyUseCrossDashboardVariables } from 'app/features/apiserver/types';

import { DashboardScene } from '../../scene/DashboardScene';
import { AutoGridLayoutManager } from '../../scene/layout-auto-grid/AutoGridLayoutManager';
import { fetchPredefinedVariables, getPredefinedOrigin, toControlSourceRef } from '../../utils/predefinedVariables';
import { activateFullSceneTree } from '../../utils/test-utils';

import { addVariable } from './addVariable';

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

describe('addVariable', () => {
  it('adds a variable to the set and supports undo/redo', () => {
    const existing = new CustomVariable({ name: 'existing', query: 'a,b' });
    const variableSet = new SceneVariableSet({ variables: [existing] });
    const dashboard = buildScene(variableSet);

    const newVariable = new CustomVariable({ name: 'added', query: 'c,d' });
    addVariable({ source: variableSet, addedObject: newVariable });

    expect(variableSet.state.variables).toHaveLength(2);
    expect(variableSet.state.variables[0]).toBe(existing);
    expect(variableSet.state.variables[1]).toBe(newVariable);
    // Adding an element selects it so the user can edit it straight away
    expect(dashboard.state.sidebar.getSelectedObject()).toBe(newVariable);

    dashboard.state.sidebar.undoAction();

    expect(dashboard.state.sidebar.getSelectedObject()).toBe(undefined);

    expect(variableSet.state.variables).toHaveLength(1);
    expect(variableSet.state.variables[0]).toBe(existing);

    dashboard.state.sidebar.redoAction();

    expect(variableSet.state.variables).toHaveLength(2);
    expect(variableSet.state.variables[0]).toBe(existing);
    expect(variableSet.state.variables[1]).toBe(newVariable);
    expect(dashboard.state.sidebar.getSelectedObject()).toBe(newVariable);
  });

  it('when undone while the sidebar is docked, the dashboard is selected', () => {
    const existing = new CustomVariable({ name: 'existing', query: 'a,b' });
    const variableSet = new SceneVariableSet({ variables: [existing] });
    const dashboard = buildScene(variableSet);
    dashboard.state.sidebar.setState({ isDocked: true });

    const newVariable = new CustomVariable({ name: 'added', query: 'c,d' });
    addVariable({ source: variableSet, addedObject: newVariable });

    dashboard.state.sidebar.undoAction();

    expect(dashboard.state.sidebar.getSelectedObject()).toBe(dashboard);
  });

  it('keeps a global variable opted in after the add when the add is undone and redone', async () => {
    fetchPredefinedVariablesMock.mockResolvedValue([globalVariable('env')]);
    const existing = new CustomVariable({ name: 'existing', query: 'a,b' });
    const variableSet = new SceneVariableSet({ variables: [existing] });
    const dashboard = buildScene(variableSet);
    const { sidebar } = dashboard.state;

    addVariable({ source: variableSet, addedObject: new CustomVariable({ name: 'added', query: 'c,d' }) });
    await dashboard.setUseCrossDashboardVariables({ global: ['env'], folder: 'none' });

    sidebar.undoAction();
    expect(variableNames(variableSet)).toEqual([
      ['env', 'global'],
      ['existing', undefined],
    ]);
    expect(dashboard.state.meta.k8s?.annotations?.[AnnoKeyUseCrossDashboardVariables]).toBe(
      '{"global":["env"],"folder":"none"}'
    );

    sidebar.redoAction();
    expect(variableNames(variableSet)).toEqual([
      ['env', 'global'],
      ['existing', undefined],
      ['added', undefined],
    ]);
  });

  it('brings back the global variable the added one shadowed when the add is undone', () => {
    const variableSet = new SceneVariableSet({ variables: [] });
    const dashboard = buildScene(variableSet);
    dashboard.setPredefinedVariables([globalVariable('env')]);
    const shared = variableSet.state.variables[0];

    addVariable({ source: variableSet, addedObject: new CustomVariable({ name: 'env', query: 'c,d' }) });
    expect(variableNames(variableSet)).toEqual([['env', undefined]]);

    dashboard.state.sidebar.undoAction();
    expect(variableSet.state.variables).toEqual([shared]);
  });

  it('does not bring back a global variable opted out of while the added one hid it', async () => {
    fetchPredefinedVariablesMock.mockResolvedValue([globalVariable('env')]);
    const variableSet = new SceneVariableSet({ variables: [] });
    const dashboard = buildScene(variableSet);
    await dashboard.setUseCrossDashboardVariables({ global: ['env'], folder: 'none' });

    addVariable({ source: variableSet, addedObject: new CustomVariable({ name: 'env', query: 'c,d' }) });
    await dashboard.setUseCrossDashboardVariables({ global: 'none', folder: 'none' });
    dashboard.state.sidebar.undoAction();

    expect(variableNames(variableSet)).toEqual([]);
  });

  it('shows a global variable opted in to while the added one hid it when the add is undone', async () => {
    fetchPredefinedVariablesMock.mockResolvedValue([globalVariable('env')]);
    const variableSet = new SceneVariableSet({ variables: [] });
    const dashboard = buildScene(variableSet);

    addVariable({ source: variableSet, addedObject: new CustomVariable({ name: 'env', query: 'c,d' }) });
    await dashboard.setUseCrossDashboardVariables({ global: ['env'], folder: 'none' });
    expect(variableNames(variableSet)).toEqual([['env', undefined]]);

    dashboard.state.sidebar.undoAction();
    expect(variableNames(variableSet)).toEqual([['env', 'global']]);
  });

  it('keeps the selected value of a hidden global variable across a refresh', async () => {
    fetchPredefinedVariablesMock.mockResolvedValue([globalVariable('env'), globalVariable('region')]);
    const variableSet = new SceneVariableSet({ variables: [] });
    const dashboard = buildScene(variableSet);
    await dashboard.setUseCrossDashboardVariables({ global: ['env'], folder: 'none' });
    const env = variableSet.state.variables[0];
    if (!(env instanceof CustomVariable)) {
      throw new Error('expected env to be a custom variable');
    }
    env.changeValueTo('prod');

    addVariable({ source: variableSet, addedObject: new CustomVariable({ name: 'env', query: 'c,d' }) });
    await dashboard.setUseCrossDashboardVariables({ global: ['env', 'region'], folder: 'none' });
    dashboard.state.sidebar.undoAction();

    const restored = variableSet.state.variables.find((v) => v.state.name === 'env');
    expect(getPredefinedOrigin(restored?.state.origin)?.type).toBe('global');
    expect(restored?.getValue()).toBe('prod');
  });
});
