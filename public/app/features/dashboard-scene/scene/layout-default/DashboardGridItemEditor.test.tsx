import { act, renderHook } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { selectOptionInTest } from 'test/helpers/selectOptionInTest';
import { render, screen, within } from 'test/test-utils';

import { getPanelPlugin } from '@grafana/data/test';
import { selectors } from '@grafana/e2e-selectors';
import { setPluginImportUtils } from '@grafana/runtime';
import { CustomVariable, SceneGridRow, SceneVariableSet, VizPanel } from '@grafana/scenes';
import { mockComboboxRect } from '@grafana/test-utils';

import { DashboardInteractions } from '../../utils/interactions';
import { activateFullSceneTree } from '../../utils/test-utils';
import { DashboardScene } from '../DashboardScene';

import { DashboardGridItem, type DashboardGridItemState } from './DashboardGridItem';
import { getDashboardGridItemOptions } from './DashboardGridItemEditor';
import { DefaultGridLayoutManager } from './DefaultGridLayoutManager';

setPluginImportUtils({
  importPanelPlugin: () => Promise.resolve(getPanelPlugin({})),
  getPanelPluginFromCache: () => undefined,
});

function isMaxPerRowShown(gridItem: DashboardGridItem) {
  const { result: categories } = renderHook(() => getDashboardGridItemOptions(gridItem));
  const maxPerRow = categories.current[0].items.find((item) => item.props.id === 'repeat-options-max-per-row')!;
  return renderHook(() => maxPerRow.useShowIf()).result.current;
}

function buildGridItem(repeatDirection?: 'h' | 'v') {
  return new DashboardGridItem({
    body: new VizPanel({ key: 'panel-1', pluginId: 'text' }),
    variableName: 'server',
    repeatDirection,
  });
}

function RepeatDirection({ gridItem }: { gridItem: DashboardGridItem }) {
  const [repeatCategory] = getDashboardGridItemOptions(gridItem);
  const directionItem = repeatCategory.items.find((item) => item.props.id === 'repeat-options-repeat-direction')!;
  return <>{directionItem.props.render(directionItem)}</>;
}

describe('getDashboardGridItemOptions', () => {
  it.each([
    { repeatDirection: undefined, shown: true },
    { repeatDirection: 'h' as const, shown: true },
    { repeatDirection: 'v' as const, shown: false },
  ])('shows max per row for repeat direction $repeatDirection: $shown', ({ repeatDirection, shown }) => {
    expect(isMaxPerRowShown(buildGridItem(repeatDirection))).toBe(shown);
  });
});

describe('getDashboardGridItemOptions tracking', () => {
  let panelSettingChanged: jest.SpyInstance;

  beforeEach(() => {
    panelSettingChanged = jest.spyOn(DashboardInteractions, 'panelSettingChanged').mockImplementation();
  });

  afterEach(() => {
    panelSettingChanged.mockRestore();
  });

  it('reports a repeat direction change with the panel it repeats', async () => {
    const panel = new VizPanel({ key: 'panel-4', title: 'CPU', pluginId: 'stat' });
    const gridItem = new DashboardGridItem({ body: panel, variableName: 'server', repeatDirection: 'h' });
    const layout = DefaultGridLayoutManager.fromGridItems([gridItem]);
    new DashboardScene({ isEditing: true, body: layout });

    render(<RepeatDirection gridItem={gridItem} />);
    await userEvent.click(screen.getByRole('radio', { name: 'Vertical' }));

    expect(panelSettingChanged).toHaveBeenCalledTimes(1);
    expect(panelSettingChanged).toHaveBeenCalledWith({
      item: 'change_panel_repeat_direction',
      source: 'edit_pane',
      panel_type: 'stat',
      panel_id: 4,
    });
  });
});

describe('getDashboardGridItemOptions undo and redo', () => {
  let deactivate: () => void;

  beforeAll(() => {
    mockComboboxRect();
  });

  afterEach(() => {
    deactivate();
  });

  it.each([
    {
      name: 'repeating by a variable',
      state: { width: 12, height: 6 },
      change: () => pickRepeatVariable('server'),
      before: { width: 12, height: 6 },
      after: { variableName: 'server', repeatDirection: 'h', width: 24, height: 16 },
    },
    {
      name: 'disabling repeating',
      state: { width: 12, height: 40, variableName: 'server', repeatDirection: 'v' as const },
      change: () => pickRepeatVariable('Disable repeating'),
      before: { variableName: 'server', repeatDirection: 'v', width: 12, height: 40 },
      after: { variableName: '', repeatDirection: 'v', width: 24, height: 40 },
    },
    {
      name: 'changing the repeat direction',
      state: { width: 12, height: 40, variableName: 'server', repeatDirection: 'v' as const },
      change: () => userEvent.click(screen.getByRole('radio', { name: 'Horizontal' })),
      before: { variableName: 'server', repeatDirection: 'v', width: 12, height: 40 },
      after: { variableName: 'server', repeatDirection: 'h', width: 24, height: 16 },
    },
    {
      name: 'changing max per row',
      state: { width: 24, height: 16, variableName: 'server', repeatDirection: 'h' as const },
      change: () => selectOptionInTest(getSelect('Max per row'), '2'),
      before: { variableName: 'server', repeatDirection: 'h', width: 24, height: 16 },
      after: { variableName: 'server', repeatDirection: 'h', maxPerRow: 2, width: 24, height: 24 },
    },
    {
      name: 'disabling repeating of a panel that is not full width',
      state: { width: 12, height: 16, variableName: 'server', repeatDirection: 'h' as const },
      change: () => pickRepeatVariable('Disable repeating'),
      before: { variableName: 'server', repeatDirection: 'h', width: 12, height: 16 },
      after: { variableName: '', repeatDirection: 'h', width: 24, height: 16 },
    },
    {
      name: 'changing the direction of a panel that is not full width',
      state: { width: 12, height: 16, variableName: 'server', repeatDirection: 'h' as const },
      change: () => userEvent.click(screen.getByRole('radio', { name: 'Vertical' })),
      before: { variableName: 'server', repeatDirection: 'h', width: 12, height: 16 },
      after: { variableName: 'server', repeatDirection: 'v', width: 12, height: 40 },
    },
    {
      name: 'changing max per row of a panel that is not full width',
      state: { width: 12, height: 16, variableName: 'server', repeatDirection: 'h' as const },
      change: () => selectOptionInTest(getSelect('Max per row'), '2'),
      before: { variableName: 'server', repeatDirection: 'h', width: 12, height: 16 },
      after: { variableName: 'server', repeatDirection: 'h', maxPerRow: 2, width: 24, height: 24 },
    },
  ])('restore the panel and its neighbour after $name', async ({ state, change, before, after }) => {
    const { sidebar, getOptions, neighbour } = setup(state);

    await change();
    expect(getOptions()).toEqual(after);
    neighbour.setState({ y: 24 });

    act(() => sidebar.undoAction());
    expect(getOptions()).toEqual(before);
    expect(neighbour.state.y).toBe(0);

    act(() => sidebar.redoAction());
    expect(getOptions()).toEqual(after);
    expect(neighbour.state.y).toBe(24);
  });

  it('restore the panels of a legacy row', async () => {
    const { sidebar, getOptions, neighbour } = setup({ width: 12, height: 6 }, { inLegacyRow: true });

    await pickRepeatVariable('server');
    neighbour.setState({ y: 24 });

    act(() => sidebar.undoAction());
    expect(getOptions()).toEqual({ width: 12, height: 6 });
    expect(neighbour.state.y).toBe(0);
  });

  it('redraw the grid with the restored size', async () => {
    const { sidebar, grid, getOptions } = setup({ width: 12, height: 6 });
    await pickRepeatVariable('server');
    const redraw = jest.fn(() => getOptions());
    grid.subscribeToState(redraw);

    act(() => sidebar.undoAction());
    expect(redraw).toHaveBeenCalledTimes(1);
    expect(redraw).toHaveReturnedWith({ width: 12, height: 6 });
  });

  async function pickRepeatVariable(name: string) {
    await userEvent.click(getSelect('Repeat by variable'));
    await userEvent.click(await screen.findByRole('option', { name }));
  }

  function getSelect(label: string) {
    const field = selectors.components.PanelEditor.OptionsPane.fieldLabel(`repeat-options ${label}`);
    return within(screen.getByTestId(field)).getByRole('combobox');
  }

  function setup(state: Partial<DashboardGridItemState>, { inLegacyRow = false } = {}) {
    const gridItem = new DashboardGridItem({
      body: new VizPanel({ key: 'panel-1', pluginId: 'text' }),
      x: 0,
      y: 0,
      itemHeight: 8,
      ...state,
    });
    const neighbour = new DashboardGridItem({
      body: new VizPanel({ key: 'panel-2', pluginId: 'text' }),
      x: 12,
      y: 0,
      width: 12,
      height: 8,
    });
    const children = [gridItem, neighbour];
    const layout = DefaultGridLayoutManager.fromGridItems(
      inLegacyRow ? [new SceneGridRow({ title: 'Row', children })] : children
    );
    const values = ['a', 'b', 'c', 'd', 'e'];
    const variable = new CustomVariable({
      name: 'server',
      query: values.join(),
      isMulti: true,
      value: values,
      text: values,
    });
    const dashboard = new DashboardScene({
      isEditing: true,
      $variables: new SceneVariableSet({ variables: [variable] }),
      body: layout,
    });
    deactivate = activateFullSceneTree(dashboard);

    render(<>{getDashboardGridItemOptions(gridItem)[0].items.map((item) => item.renderElement())}</>);

    const getOptions = () => {
      const { variableName, repeatDirection, maxPerRow, width, height } = gridItem.state;
      return { variableName, repeatDirection, maxPerRow, width, height };
    };

    return { sidebar: dashboard.state.sidebar, grid: layout.state.grid, getOptions, neighbour };
  }
});
