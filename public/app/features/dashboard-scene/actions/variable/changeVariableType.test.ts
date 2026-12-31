import { ConstantVariable, CustomVariable, SceneTimeRange, SceneVariableSet } from '@grafana/scenes';
import { defaultCustomVariableSpec, type VariableKind } from '@grafana/schema/apis/dashboard.grafana.app/v2';

import { DashboardScene } from '../../scene/DashboardScene';
import { AutoGridLayoutManager } from '../../scene/layout-auto-grid/AutoGridLayoutManager';
import { fetchPredefinedVariables, getPredefinedOrigin, toControlSourceRef } from '../../utils/predefinedVariables';
import { activateFullSceneTree } from '../../utils/test-utils';

import { changeVariableType } from './changeVariableType';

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

function variableTypes(variableSet: SceneVariableSet) {
  return variableSet.state.variables.map((v) => [
    v.state.name,
    v.state.type,
    getPredefinedOrigin(v.state.origin)?.type,
  ]);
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

describe('changeVariableType', () => {
  it('keeps a global variable opted in after the type change when the change is undone and redone', async () => {
    fetchPredefinedVariablesMock.mockResolvedValue([globalVariable('env')]);
    const first = new CustomVariable({ name: 'first', query: 'a,b' });
    const oldVariable = new CustomVariable({ name: 'service', query: 'c,d' });
    const last = new CustomVariable({ name: 'last', query: 'e,f' });
    const variableSet = new SceneVariableSet({ variables: [first, oldVariable, last] });
    const dashboard = buildScene(variableSet);
    const { sidebar } = dashboard.state;

    changeVariableType({
      source: variableSet,
      oldVariable,
      newVariable: new ConstantVariable({ name: 'service', value: 'c' }),
    });
    await dashboard.setUseCrossDashboardVariables({ global: ['env'], folder: 'none' });

    sidebar.undoAction();
    expect(variableTypes(variableSet)).toEqual([
      ['env', 'custom', 'global'],
      ['first', 'custom', undefined],
      ['service', 'custom', undefined],
      ['last', 'custom', undefined],
    ]);

    sidebar.redoAction();
    expect(variableTypes(variableSet)).toEqual([
      ['env', 'custom', 'global'],
      ['first', 'custom', undefined],
      ['service', 'constant', undefined],
      ['last', 'custom', undefined],
    ]);
  });
});
