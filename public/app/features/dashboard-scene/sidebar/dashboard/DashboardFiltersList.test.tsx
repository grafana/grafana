import { fireEvent, render, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';

import { VariableHide } from '@grafana/data';
import { selectors } from '@grafana/e2e-selectors';
import {
  AdHocFiltersVariable,
  ConstantVariable,
  CustomVariable,
  GroupByVariable,
  SceneVariableSet,
  type SceneVariable,
} from '@grafana/scenes';
import { appEvents } from 'app/core/app_events';
import { ShowConfirmModalEvent } from 'app/types/events';

import { DashboardScene } from '../../scene/DashboardScene';
import { DashboardInteractions } from '../../utils/interactions';
import { toControlSourceRef } from '../../utils/predefinedVariables';
import { activateFullSceneTree } from '../../utils/test-utils';

import { DashboardFiltersList } from './DashboardFiltersList';

jest.mock('../add-new/AddFilters', () => ({
  openAddFilterPane: jest.fn(),
}));

jest.mock('../../utils/interactions', () => ({
  DashboardInteractions: {
    editSessionStarted: jest.fn(),
    editPeriodStarted: jest.fn(),
    editPeriodEnded: jest.fn(),
    editActorFirstChange: jest.fn(),
    addFilterButtonClicked: jest.fn(),
    variableActionButtonClicked: jest.fn(),
    variablesReordered: jest.fn(),
  },
}));

jest.mock('app/core/hooks/useQueryParams', () => ({
  useQueryParams: () => [{}, () => {}],
}));
jest.mock('react-use', () => ({
  useLocalStorage: () => [{}, () => {}],
}));

function renderFiltersList(variables: SceneVariable[] = [], options?: { includePredefined?: boolean }) {
  const user = userEvent.setup();

  const variableSet = new SceneVariableSet({ variables });
  const dashboardScene = new DashboardScene({
    $variables: variableSet,
    isEditing: true,
  });
  activateFullSceneTree(dashboardScene);
  jest.spyOn(dashboardScene.state.sidebar, 'selectObject');

  const renderResult = render(
    <DashboardFiltersList variableSet={variableSet} includePredefined={options?.includePredefined} />
  );

  return {
    ...renderResult,
    user,
    elements: {
      dashboardScene,
      variableSet,
      aboveListItems: () => within(renderResult.getByTestId('filters-list-visible')).getAllByTestId('filter-name'),
      controlsMenuListItems: () =>
        within(renderResult.getByTestId('filters-list-controls-menu')).getAllByTestId('filter-name'),
      hiddenListItems: () => within(renderResult.getByTestId('filters-list-hidden')).getAllByTestId('filter-name'),
    },
  };
}

function buildTestFilters() {
  return {
    visibleFilter1: new AdHocFiltersVariable({ name: 'visibleFilter1', type: 'adhoc', hide: VariableHide.dontHide }),
    visibleFilter2: new AdHocFiltersVariable({ name: 'visibleFilter2', type: 'adhoc', hide: VariableHide.hideLabel }),
    controlsMenuFilter1: new AdHocFiltersVariable({
      name: 'controlsMenuFilter1',
      type: 'adhoc',
      hide: VariableHide.inControlsMenu,
    }),
    hiddenFilter1: new AdHocFiltersVariable({
      name: 'hiddenFilter1',
      type: 'adhoc',
      hide: VariableHide.hideVariable,
    }),
  };
}

afterEach(() => {
  jest.restoreAllMocks();
});

describe('<DashboardFiltersList />', () => {
  test('renders 3 sections (one per filter display type)', async () => {
    const { visibleFilter1, visibleFilter2, controlsMenuFilter1, hiddenFilter1 } = buildTestFilters();
    const { container, getByRole, elements } = renderFiltersList([
      hiddenFilter1,
      controlsMenuFilter1,
      visibleFilter2,
      visibleFilter1,
    ]);

    await waitFor(() => {
      expect(container.querySelectorAll('[data-rfd-drag-handle-draggable-id]')).toHaveLength(4);
    });

    [/above dashboard/i, /controls menu/i, /hidden/i].forEach((name) => {
      expect(getByRole('heading', { name })).toBeInTheDocument();
    });

    const aboveNames = Array.from(elements.aboveListItems()).map((item) => item.textContent);
    expect(aboveNames).toEqual(['visibleFilter2', 'visibleFilter1']);

    const controlsMenuNames = Array.from(elements.controlsMenuListItems()).map((item) => item.textContent);
    expect(controlsMenuNames).toEqual(['controlsMenuFilter1']);

    const hiddenNames = Array.from(elements.hiddenListItems()).map((item) => item.textContent);
    expect(hiddenNames).toEqual(['hiddenFilter1']);
  });

  describe('User interactions', () => {
    describe('filter list interactions', () => {
      test('clicking the edit button selects the filter in the pane', async () => {
        const { visibleFilter1 } = buildTestFilters();
        const { user, getByText, getByTestId, elements } = renderFiltersList([visibleFilter1]);
        const key = visibleFilter1.state.key ?? visibleFilter1.state.name;

        await user.hover(getByText(visibleFilter1.state.name));
        await user.click(getByTestId(selectors.components.PanelEditor.ElementEditPane.List.ListItem.editButton(key)));

        expect(elements.dashboardScene.state.sidebar.selectObject).toHaveBeenCalledWith(visibleFilter1);
      });

      test('clicking the delete button triggers confirmation modal', async () => {
        const publishSpy = jest.spyOn(appEvents, 'publish');
        const { visibleFilter1 } = buildTestFilters();
        const { user, getByText, getByTestId } = renderFiltersList([visibleFilter1]);
        const key = visibleFilter1.state.key ?? visibleFilter1.state.name;

        await user.hover(getByText(visibleFilter1.state.name));
        await user.click(getByTestId(selectors.components.PanelEditor.ElementEditPane.List.ListItem.deleteButton(key)));

        expect(publishSpy).toHaveBeenCalledWith(expect.any(ShowConfirmModalEvent));
      });

      test('clicking the duplicate button creates a duplicate filter', async () => {
        const { visibleFilter1 } = buildTestFilters();
        const { user, getByText, getByTestId, elements } = renderFiltersList([visibleFilter1]);
        const key = visibleFilter1.state.key ?? visibleFilter1.state.name;

        await user.hover(getByText(visibleFilter1.state.name));
        await user.click(
          getByTestId(selectors.components.PanelEditor.ElementEditPane.List.ListItem.duplicateButton(key))
        );

        expect(elements.variableSet.state.variables).toHaveLength(2);
        expect(elements.variableSet.state.variables[1].state.name).toBe('visibleFilter1_copy1');
      });
    });

    describe('drag and drop', () => {
      async function dragItem(
        container: HTMLElement,
        findByText: (text: RegExp) => Promise<HTMLElement>,
        itemIndex: number,
        direction: 'up' | 'down',
        positions = 1
      ) {
        await waitFor(() => {
          expect(container.querySelectorAll('[data-rfd-drag-handle-draggable-id]').length).toBeGreaterThan(itemIndex);
        });
        const dragHandles = container.querySelectorAll('[data-rfd-drag-handle-draggable-id]');
        const handle = dragHandles[itemIndex] as HTMLElement;
        handle.focus();
        expect(handle).toHaveFocus();

        fireEvent.keyDown(handle, { keyCode: 32 });
        await findByText(/you have lifted an item/i);

        const arrowKey = direction === 'down' ? 40 : 38;
        for (let i = 0; i < positions; i++) {
          fireEvent.keyDown(handle, { keyCode: arrowKey });
          await findByText(/you have moved the item/i);
        }

        fireEvent.keyDown(handle, { keyCode: 32 });
        await findByText(/you have dropped the item/i);
      }

      test('reorders visible filters when dragged down by one position', async () => {
        const { visibleFilter1, visibleFilter2, controlsMenuFilter1 } = buildTestFilters();
        const { container, findByText, elements } = renderFiltersList([
          visibleFilter1,
          visibleFilter2,
          controlsMenuFilter1,
        ]);

        await dragItem(container, findByText, 0, 'down');

        const aboveNames = Array.from(elements.aboveListItems()).map((item) => item.textContent);
        expect(aboveNames).toEqual(['visibleFilter2', 'visibleFilter1']);
      });

      test('reports a filter reorder as an edit pane variables reorder', async () => {
        jest.mocked(DashboardInteractions.variablesReordered).mockClear();
        const { visibleFilter1, visibleFilter2 } = buildTestFilters();
        const { container, findByText, elements } = renderFiltersList([visibleFilter1, visibleFilter2]);

        await dragItem(container, findByText, 0, 'down');

        expect(elements.variableSet.state.variables).toEqual([visibleFilter2, visibleFilter1]);
        expect(DashboardInteractions.variablesReordered).toHaveBeenCalledTimes(1);
        expect(DashboardInteractions.variablesReordered).toHaveBeenCalledWith({ source: 'edit_pane' });
      });

      test('drag-reorder does not move non-filter variables from their original positions', async () => {
        const { visibleFilter1, visibleFilter2 } = buildTestFilters();
        const nonFilterVar = new ConstantVariable({ name: 'queryVar', hide: VariableHide.dontHide });
        const variableSet = new SceneVariableSet({
          variables: [visibleFilter1, nonFilterVar, visibleFilter2],
        });
        const dashboardScene = new DashboardScene({ $variables: variableSet, isEditing: true });
        activateFullSceneTree(dashboardScene);

        const { container, findByText } = render(<DashboardFiltersList variableSet={variableSet} />);

        await waitFor(() => {
          expect(container.querySelectorAll('[data-rfd-drag-handle-draggable-id]').length).toBeGreaterThan(0);
        });
        const dragHandles = container.querySelectorAll('[data-rfd-drag-handle-draggable-id]');
        const handle = dragHandles[0] as HTMLElement;
        handle.focus();
        fireEvent.keyDown(handle, { keyCode: 32 });
        await findByText(/you have lifted an item/i);
        fireEvent.keyDown(handle, { keyCode: 40 });
        await findByText(/you have moved the item/i);
        fireEvent.keyDown(handle, { keyCode: 32 });
        await findByText(/you have dropped the item/i);

        const names = variableSet.state.variables.map((v) => v.state.name);
        expect(names).toEqual(['visibleFilter2', 'queryVar', 'visibleFilter1']);
      });
    });
  });
});

describe('predefined filters in the sidebar list', () => {
  test('places filter and group-by variables in the display bucket their hide setting selects', async () => {
    const localFilter = new AdHocFiltersVariable({ name: 'localFilter', type: 'adhoc', hide: VariableHide.dontHide });
    const localGroupBy = new GroupByVariable({ name: 'localGroupBy', datasource: null, hide: VariableHide.dontHide });
    const globalFilter = new AdHocFiltersVariable({
      name: 'globalFilter',
      type: 'adhoc',
      origin: toControlSourceRef({ type: 'global' }),
    });
    const folderGroupBy = new GroupByVariable({
      name: 'folderGroupBy',
      datasource: null,
      hide: VariableHide.inControlsMenu,
      origin: toControlSourceRef({ type: 'folder', folderUid: 'folder-1' }),
    });
    const globalCustom = new CustomVariable({
      name: 'globalCustom',
      query: 'a,b',
      origin: toControlSourceRef({ type: 'global' }),
    });

    const { getByText, queryByText, queryByRole, findByText, user } = renderFiltersList(
      [localFilter, localGroupBy, folderGroupBy, globalCustom, globalFilter],
      { includePredefined: true }
    );

    expect(queryByRole('heading', { name: /^global/i })).not.toBeInTheDocument();
    expect(queryByRole('heading', { name: /^folder/i })).not.toBeInTheDocument();
    expect(getByText('globalFilter').closest('ul')).toHaveAttribute('data-testid', 'filters-list-visible');
    expect(getByText('folderGroupBy').closest('ul')).toHaveAttribute('data-testid', 'filters-list-controls-menu');
    expect(getByText('localFilter')).toBeInTheDocument();
    expect(getByText('localGroupBy')).toBeInTheDocument();
    expect(queryByText('globalCustom')).not.toBeInTheDocument();
    expect(getByText('globalFilter').closest('[data-rfd-drag-handle-draggable-id]')).toBeNull();

    await user.hover(getByText('folderGroupBy'));
    expect(await findByText('This variable is defined on the folder level')).toBeInTheDocument();
  });
});
