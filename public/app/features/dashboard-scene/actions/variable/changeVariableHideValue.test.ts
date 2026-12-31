import { VariableHide } from '@grafana/data';
import { CustomVariable, SceneTimeRange, SceneVariableSet } from '@grafana/scenes';
import { defaultCustomVariableSpec, type VariableKind } from '@grafana/schema/apis/dashboard.grafana.app/v2';

import { DashboardScene } from '../../scene/DashboardScene';
import { AutoGridLayoutManager } from '../../scene/layout-auto-grid/AutoGridLayoutManager';
import { fetchPredefinedVariables, getPredefinedOrigin, toControlSourceRef } from '../../utils/predefinedVariables';
import { activateFullSceneTree } from '../../utils/test-utils';

import { changeVariableHideValue } from './changeVariableHideValue';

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

function variableHides(variableSet: SceneVariableSet) {
  return variableSet.state.variables.map((v) => [
    v.state.name,
    v.state.hide,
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

describe('changeVariableHideValue', () => {
  it('keeps a global variable opted in after the hide change when the change is undone and redone', async () => {
    fetchPredefinedVariablesMock.mockResolvedValue([globalVariable('env')]);
    const variable = new CustomVariable({ name: 'service', query: 'a,b', hide: VariableHide.dontHide });
    const variableSet = new SceneVariableSet({ variables: [variable] });
    const dashboard = buildScene(variableSet);
    const { sidebar } = dashboard.state;

    changeVariableHideValue({ source: variable, oldValue: VariableHide.dontHide, newValue: VariableHide.hideVariable });
    await dashboard.setUseCrossDashboardVariables({ global: ['env'], folder: 'none' });

    sidebar.undoAction();
    expect(variableHides(variableSet)).toEqual([
      ['env', VariableHide.dontHide, 'global'],
      ['service', VariableHide.dontHide, undefined],
    ]);

    sidebar.redoAction();
    expect(variableHides(variableSet)).toEqual([
      ['env', VariableHide.dontHide, 'global'],
      ['service', VariableHide.hideVariable, undefined],
    ]);
  });
});
