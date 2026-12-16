import { CustomVariable, SceneTimeRange, SceneVariableSet } from '@grafana/scenes';
import { defaultCustomVariableSpec, type VariableKind } from '@grafana/schema/apis/dashboard.grafana.app/v2';

import { DashboardScene } from '../../scene/DashboardScene';
import { AutoGridLayoutManager } from '../../scene/layout-auto-grid/AutoGridLayoutManager';
import { fetchPredefinedVariables, getPredefinedOrigin, toControlSourceRef } from '../../utils/predefinedVariables';
import { activateFullSceneTree } from '../../utils/test-utils';

import { duplicateVariable } from './duplicateVariable';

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

describe('duplicateVariable', () => {
  it('keeps a global variable opted in after the duplicate when the duplicate is undone and redone', async () => {
    fetchPredefinedVariablesMock.mockResolvedValue([globalVariable('env')]);
    const original = new CustomVariable({ name: 'original', query: 'a,b' });
    const variableSet = new SceneVariableSet({ variables: [original] });
    const dashboard = buildScene(variableSet);
    const { sidebar } = dashboard.state;

    duplicateVariable(original);
    await dashboard.setUseCrossDashboardVariables({ global: ['env'], folder: 'none' });

    sidebar.undoAction();
    expect(variableNames(variableSet)).toEqual([
      ['env', 'global'],
      ['original', undefined],
    ]);

    sidebar.redoAction();
    expect(variableNames(variableSet)).toEqual([
      ['env', 'global'],
      ['original', undefined],
      ['original_copy1', undefined],
    ]);
  });
});
