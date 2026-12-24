import { render, screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';

import { type SceneVariable, SceneObjectBase, type SceneObjectState, SceneVariableSet } from '@grafana/scenes';

import {
  DashboardCustomVariable,
  DashboardDataSourceVariable,
  DashboardQueryVariable,
} from './DashboardMultiValueVariables';

function setup(
  Variable: typeof DashboardCustomVariable | typeof DashboardQueryVariable | typeof DashboardDataSourceVariable,
  saved?: string | string[],
  v2 = false
) {
  const variable = new Variable({
    name: 'region',
    isMulti: true,
    value: ['east'],
    text: ['East'],
    options: [
      { value: 'west', label: 'West' },
      { value: 'north', label: 'North' },
      { value: 'east', label: 'East' },
    ],
  });
  const definition = { name: 'region', type: variable.state.type, current: { value: saved } };
  class TestDashboard extends SceneObjectBase<SceneObjectState & { section?: SceneVariableSet }> {
    isDashboardScene = true;

    getInitialSaveModel() {
      return v2
        ? { elements: {}, variables: [{ kind: 'CustomVariable', spec: definition }] }
        : { templating: { list: [definition] } };
    }
  }

  const dashboard = new TestDashboard({ $variables: new SceneVariableSet({ variables: [variable] }) });
  return { variable, dashboard, definition };
}

describe('Clearing a dashboard multi-value variable', () => {
  it.each([DashboardCustomVariable, DashboardQueryVariable, DashboardDataSourceVariable])(
    'restores a saved scalar and resolves its current label for %p',
    (Variable) => {
      const { variable } = setup(Variable, 'north');
      variable.changeValueTo([], undefined, true);
      expect(variable.state.value).toEqual(['north']);
      expect(variable.state.text).toEqual(['North']);
    }
  );

  it('restores a v2 dashboard selection in saved order', () => {
    const { variable } = setup(DashboardCustomVariable, ['north', 'west'], true);
    variable.changeValueTo([], undefined, true);
    expect(variable.state.value).toEqual(['north', 'west']);
    expect(variable.state.text).toEqual(['North', 'West']);
  });

  it('keeps the normal fallback if a saved option has disappeared', () => {
    const { variable } = setup(DashboardCustomVariable, ['north', 'missing']);
    variable.changeValueTo([], undefined, true);
    expect(variable.state.value).toEqual(['west']);
  });

  it('uses the latest saved value after saving a new default', () => {
    const { variable, definition } = setup(DashboardCustomVariable, 'west');
    definition.current.value = 'north';
    variable.changeValueTo([], undefined, true);
    expect(variable.state.value).toEqual(['north']);
  });

  it('keeps the All fallback when there is no saved selection', () => {
    const { variable } = setup(DashboardCustomVariable);
    variable.setState({ includeAll: true, defaultToAll: true });
    variable.changeValueTo([], undefined, true);
    expect(variable.hasAllValue()).toBe(true);
  });

  it('does not use a dashboard default for a section variable with the same name', () => {
    const { dashboard, variable } = setup(DashboardCustomVariable, 'north');
    const local = variable.clone();
    const section = new SceneVariableSet({ variables: [local] });
    dashboard.setState({ section });
    local.changeValueTo([], undefined, true);
    expect(local.state.value).toEqual(['west']);
  });

  it('does not restore saved values on a programmatic reset', () => {
    const { variable } = setup(DashboardCustomVariable, 'north');
    variable.changeValueTo([]);
    expect(variable.state.value).toEqual(['west']);
  });

  it('restores the dashboard default when clicking Clear value', async () => {
    const user = userEvent.setup();
    const model: SceneVariable = setup(DashboardCustomVariable, 'north').variable;
    render(<model.Component model={model} />);
    await user.click(screen.getByRole('button', { name: 'Clear value' }));
    expect(model.getValue()).toEqual(['north']);
    expect(screen.getByText('North')).toBeInTheDocument();
  });
});
