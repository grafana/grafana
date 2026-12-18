import { AdHocFiltersVariable, SceneVariableSet } from '@grafana/scenes';

import { addVariable } from '../../actions/variable/addVariable';
import { DashboardScene } from '../../scene/DashboardScene';
import { AutoGridLayoutManager } from '../../scene/layout-auto-grid/AutoGridLayoutManager';
import { RowItem } from '../../scene/layout-rows/RowItem';
import { RowsLayoutManager } from '../../scene/layout-rows/RowsLayoutManager';

import { openAddFilterForm } from './AddFilters';

jest.mock('../../actions/variable/addVariable', () => ({
  addVariable: jest.fn(),
}));

const addVariableMock = jest.mocked(addVariable);

describe('openAddFilterForm', () => {
  let deactivate: (() => void) | undefined;

  afterEach(() => deactivate?.());

  beforeEach(() => {
    addVariableMock.mockClear();
  });

  it('adds an adhoc filter to the dashboard variable set', async () => {
    const variableSet = new SceneVariableSet({ variables: [] });
    const dashboard = new DashboardScene({ $variables: variableSet, isEditing: true });
    deactivate = dashboard.state.sidebar.activate();
    jest.spyOn(dashboard.state.sidebar, 'openElementSettings');

    await openAddFilterForm(dashboard, dashboard);

    expect(addVariableMock).toHaveBeenCalledTimes(1);
    const { source, addedObject } = addVariableMock.mock.calls[0][0];
    expect(source).toBe(variableSet);
    expect(addedObject).toBeInstanceOf(AdHocFiltersVariable);
    expect(dashboard.state.sidebar.openElementSettings).toHaveBeenCalledWith(addedObject);
  });

  it('adds an adhoc filter to a section variable set', async () => {
    const sectionVarSet = new SceneVariableSet({ variables: [] });
    const row = new RowItem({
      $variables: sectionVarSet,
      layout: AutoGridLayoutManager.createEmpty(),
    });
    const dashboard = new DashboardScene({
      body: new RowsLayoutManager({ rows: [row] }),
      isEditing: true,
    });
    deactivate = dashboard.state.sidebar.activate();
    jest.spyOn(dashboard.state.sidebar, 'openElementSettings');

    await openAddFilterForm(dashboard, row);

    expect(addVariableMock).toHaveBeenCalledTimes(1);
    const { source, addedObject } = addVariableMock.mock.calls[0][0];
    expect(source).toBe(sectionVarSet);
    expect(addedObject).toBeInstanceOf(AdHocFiltersVariable);
    expect(dashboard.state.sidebar.openElementSettings).toHaveBeenCalledWith(addedObject);
  });

  it('creates a variable set on the section if none exists', async () => {
    const row = new RowItem({ layout: AutoGridLayoutManager.createEmpty() });
    const dashboard = new DashboardScene({
      body: new RowsLayoutManager({ rows: [row] }),
      isEditing: true,
    });
    deactivate = dashboard.state.sidebar.activate();
    jest.spyOn(dashboard.state.sidebar, 'selectObject');

    expect(row.state.$variables).toBeUndefined();

    await openAddFilterForm(dashboard, row);

    expect(row.state.$variables).toBeInstanceOf(SceneVariableSet);
    expect(addVariableMock).toHaveBeenCalledTimes(1);
    const { source, addedObject } = addVariableMock.mock.calls[0][0];
    expect(source).toBe(row.state.$variables);
    expect(addedObject).toBeInstanceOf(AdHocFiltersVariable);
  });

  it('generates a unique name when filters already exist', async () => {
    const existingFilter = new AdHocFiltersVariable({ name: 'filter0', type: 'adhoc' });
    const sectionVarSet = new SceneVariableSet({ variables: [existingFilter] });
    const row = new RowItem({
      $variables: sectionVarSet,
      layout: AutoGridLayoutManager.createEmpty(),
    });
    const dashboard = new DashboardScene({
      body: new RowsLayoutManager({ rows: [row] }),
      isEditing: true,
    });
    deactivate = dashboard.state.sidebar.activate();
    jest.spyOn(dashboard.state.sidebar, 'selectObject');

    await openAddFilterForm(dashboard, row);

    const { addedObject } = addVariableMock.mock.calls[0][0];
    expect(addedObject.state.name).not.toBe('filter0');
  });

  it('does not add a filter or variable set after a newer selection during variable creation', async () => {
    const row = new RowItem({ layout: AutoGridLayoutManager.createEmpty() });
    const dashboard = new DashboardScene({
      body: new RowsLayoutManager({ rows: [row] }),
      isEditing: true,
    });
    const sidebar = dashboard.state.sidebar;
    deactivate = sidebar.activate();
    sidebar.openElementSettings(row);

    const pending = openAddFilterForm(dashboard, row);
    sidebar.selectObject(dashboard);
    await pending;

    expect(sidebar.getSelectedObject()).toBe(dashboard);
    expect(sidebar.state.openPane?.getId()).toBe('element');
    expect(row.state.$variables).toBeUndefined();
    expect(addVariableMock).not.toHaveBeenCalled();
  });
});
