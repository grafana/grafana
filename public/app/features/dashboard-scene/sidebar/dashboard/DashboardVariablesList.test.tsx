import { act, fireEvent, render, waitFor, within } from '@testing-library/react';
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
import { SnapshotVariable } from '../../serialization/custom-variables/SnapshotVariable';
import { partitionVariablesByDisplay } from '../../settings/variables/partitionVariables';
import { DashboardInteractions } from '../../utils/interactions';
import { toControlSourceRef } from '../../utils/predefinedVariables';
import { activateFullSceneTree } from '../../utils/test-utils';

import { DashboardVariablesList, partitionVariablesByEditability } from './DashboardVariablesList';

jest.mock('../../settings/variables/VariableTypeSelectionPane', () => ({
  openAddVariablePane: jest.fn(),
}));

jest.mock('../../utils/interactions', () => ({
  DashboardInteractions: {
    editSessionStarted: jest.fn(),
    editPeriodStarted: jest.fn(),
    editPeriodEnded: jest.fn(),
    editActorFirstChange: jest.fn(),
    addVariableButtonClicked: jest.fn(),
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

function renderVariablesList(
  variables: SceneVariable[] = [],
  options?: { includeAdHoc?: boolean; topPlacementLabel?: string; showPredefinedGroups?: boolean }
) {
  const user = userEvent.setup();

  const variableSet = new SceneVariableSet({ variables });
  const dashboardScene = new DashboardScene({
    $variables: variableSet,
    isEditing: true,
  });
  activateFullSceneTree(dashboardScene);
  jest.spyOn(dashboardScene.state.sidebar, 'selectObject');

  const renderResult = render(
    <DashboardVariablesList
      sourceVariableSet={variableSet}
      topPlacementLabel={options?.topPlacementLabel}
      includeAdHoc={options?.includeAdHoc}
      showPredefinedGroups={options?.showPredefinedGroups}
    />
  );

  return {
    ...renderResult,
    user,
    elements: {
      dashboardScene,
      variableSet,
      aboveListItems: () => within(renderResult.getByTestId('variables-list-visible')).getAllByTestId('variable-name'),
      controlsMenuListItems: () =>
        within(renderResult.getByTestId('variables-list-controls-menu')).getAllByTestId('variable-name'),
      hiddenListItems: () => within(renderResult.getByTestId('variables-list-hidden')).getAllByTestId('variable-name'),
    },
  };
}

function buildTestVariables() {
  return {
    visibleVar1: new ConstantVariable({ name: 'visibleVar1', hide: VariableHide.dontHide }),
    visibleVar2: new ConstantVariable({ name: 'visibleVar2', hide: VariableHide.hideLabel }),
    controlsMenuVar1: new ConstantVariable({ name: 'controlsMenuVar1', hide: VariableHide.inControlsMenu }),
    hiddenVar1: new ConstantVariable({ name: 'ninjaVar1', hide: VariableHide.hideVariable }),
    snapshotVar1: new SnapshotVariable({ name: 'snapshotVar1' }),
    predefinedVar1: new CustomVariable({
      name: 'globalVar',
      query: 'a,b',
      origin: toControlSourceRef({ type: 'global' }),
    }),
    folderVar: new CustomVariable({
      name: 'folderVar',
      query: 'c,d',
      origin: toControlSourceRef({ type: 'folder', folderUid: 'folder-1' }),
    }),
    globalFilter: new AdHocFiltersVariable({
      name: 'globalFilter',
      type: 'adhoc',
      origin: toControlSourceRef({ type: 'global' }),
    }),
    folderGroupBy: new GroupByVariable({
      name: 'folderGroupBy',
      datasource: null,
      origin: toControlSourceRef({ type: 'folder', folderUid: 'folder-1' }),
    }),
  };
}

afterEach(() => {
  jest.restoreAllMocks();
});

describe('<DashboardVariablesList />', () => {
  test('renders 3 sections (one per variable display type)', async () => {
    const { visibleVar1, visibleVar2, controlsMenuVar1, hiddenVar1 } = buildTestVariables();
    const { container, getByRole, elements } = renderVariablesList([
      hiddenVar1,
      controlsMenuVar1,
      visibleVar2,
      visibleVar1,
    ]);

    await waitFor(() => {
      expect(container.querySelectorAll('[data-rfd-drag-handle-draggable-id]')).toHaveLength(4);
    });

    [/above dashboard/i, /controls menu/i, /hidden/i].forEach((name) => {
      expect(getByRole('heading', { name })).toBeInTheDocument();
    });

    const aboveNames = Array.from(elements.aboveListItems()).map((item) => item.textContent);
    expect(aboveNames).toEqual(['visibleVar2', 'visibleVar1']); // order is preserved

    const controlsMenuNames = Array.from(elements.controlsMenuListItems()).map((item) => item.textContent);
    expect(controlsMenuNames).toEqual(['controlsMenuVar1']);

    const hiddenNames = Array.from(elements.hiddenListItems()).map((item) => item.textContent);
    expect(hiddenNames).toEqual(['ninjaVar1']);
  });

  test('uses custom top placement label when provided', async () => {
    const { visibleVar1 } = buildTestVariables();
    const { container, getByRole } = renderVariablesList([visibleVar1], { topPlacementLabel: 'Top of row' });

    await waitFor(() => {
      expect(container.querySelectorAll('[data-rfd-drag-handle-draggable-id]')).toHaveLength(1);
    });

    expect(getByRole('heading', { name: /top of row/i })).toBeInTheDocument();
  });

  test('always renders all 3 section titles even when some are empty', async () => {
    const { hiddenVar1 } = buildTestVariables();
    const { container, getByRole } = renderVariablesList([hiddenVar1]);

    await waitFor(() => {
      expect(container.querySelectorAll('[data-rfd-drag-handle-draggable-id]')).toHaveLength(1);
    });

    [/above dashboard/i, /controls menu/i, /hidden/i].forEach((name) => {
      expect(getByRole('heading', { name })).toBeInTheDocument();
    });
  });

  describe('User interactions', () => {
    describe('variable list interactions', () => {
      test('clicking the edit button selects the variable in the pane', async () => {
        const { visibleVar1 } = buildTestVariables();
        const { user, getByText, getByTestId, elements } = renderVariablesList([visibleVar1]);
        const key = visibleVar1.state.key ?? visibleVar1.state.name;

        await user.hover(getByText(visibleVar1.state.name));
        await user.click(getByTestId(selectors.components.PanelEditor.ElementEditPane.List.ListItem.editButton(key)));

        expect(elements.dashboardScene.state.sidebar.selectObject).toHaveBeenCalledWith(visibleVar1);
      });

      test('clicking the delete button triggers confirmation modal', async () => {
        const publishSpy = jest.spyOn(appEvents, 'publish');
        const { visibleVar1 } = buildTestVariables();
        const { user, getByText, getByTestId } = renderVariablesList([visibleVar1]);
        const key = visibleVar1.state.key ?? visibleVar1.state.name;

        await user.hover(getByText(visibleVar1.state.name));
        await user.click(getByTestId(selectors.components.PanelEditor.ElementEditPane.List.ListItem.deleteButton(key)));

        expect(publishSpy).toHaveBeenCalledWith(expect.any(ShowConfirmModalEvent));
      });

      test('clicking the duplicate button creates a duplicate variable', async () => {
        const { visibleVar1 } = buildTestVariables();
        const { user, getByText, getByTestId, elements } = renderVariablesList([visibleVar1]);
        const key = visibleVar1.state.key ?? visibleVar1.state.name;

        await user.hover(getByText(visibleVar1.state.name));
        await user.click(
          getByTestId(selectors.components.PanelEditor.ElementEditPane.List.ListItem.duplicateButton(key))
        );

        expect(elements.variableSet.state.variables).toHaveLength(2);
        expect(elements.variableSet.state.variables[1].state.name).toBe('visibleVar1_copy1');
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

        // press space to start dragging
        fireEvent.keyDown(handle, { keyCode: 32 });
        await findByText(/you have lifted an item/i); // @hello-pangea/dnd announces each phase via aria-live; awaiting it ensures the library has processed the event

        // press arrow down/up to drag
        const arrowKey = direction === 'down' ? 40 : 38;
        for (let i = 0; i < positions; i++) {
          fireEvent.keyDown(handle, { keyCode: arrowKey });
          await findByText(/you have moved the item/i);
        }

        // press space to drop
        fireEvent.keyDown(handle, { keyCode: 32 });
        await findByText(/you have dropped the item/i);
      }

      test('reorders visible variables when dragged down by one position', async () => {
        const { visibleVar1, visibleVar2, controlsMenuVar1 } = buildTestVariables();
        const { container, findByText, elements } = renderVariablesList([visibleVar1, visibleVar2, controlsMenuVar1]);

        await dragItem(container, findByText, 0, 'down');

        const aboveNames = Array.from(elements.aboveListItems()).map((item) => item.textContent);
        expect(aboveNames).toEqual(['visibleVar2', 'visibleVar1']);
      });

      describe('reorder tracking', () => {
        beforeEach(() => {
          jest.mocked(DashboardInteractions.variablesReordered).mockClear();
        });

        test('reports one edit pane reorder when a variable is dropped in a new position', async () => {
          const { visibleVar1, visibleVar2 } = buildTestVariables();
          const { container, findByText, elements } = renderVariablesList([visibleVar1, visibleVar2]);

          await dragItem(container, findByText, 0, 'down');

          expect(elements.variableSet.state.variables).toEqual([visibleVar2, visibleVar1]);
          expect(DashboardInteractions.variablesReordered).toHaveBeenCalledTimes(1);
          expect(DashboardInteractions.variablesReordered).toHaveBeenCalledWith({ source: 'edit_pane' });
        });

        test('does not report a reorder when the drag is cancelled or dropped where it started', async () => {
          const { visibleVar1, visibleVar2 } = buildTestVariables();
          const { container, findByText, elements } = renderVariablesList([visibleVar1, visibleVar2]);
          await waitFor(() => {
            expect(container.querySelectorAll('[data-rfd-drag-handle-draggable-id]')).toHaveLength(2);
          });
          const handle = container.querySelectorAll<HTMLElement>('[data-rfd-drag-handle-draggable-id]')[0];

          handle.focus();
          fireEvent.keyDown(handle, { keyCode: 32 });
          await findByText(/you have lifted an item/i);
          fireEvent.keyDown(handle, { keyCode: 40 });
          await findByText(/you have moved the item/i);
          fireEvent.keyDown(handle, { keyCode: 27 });
          await findByText(/movement cancelled/i);

          handle.focus();
          fireEvent.keyDown(handle, { keyCode: 32 });
          await findByText(/you have lifted an item/i);
          fireEvent.keyDown(handle, { keyCode: 32 });
          await findByText(/you have dropped the item/i);

          expect(elements.variableSet.state.variables).toEqual([visibleVar1, visibleVar2]);
          expect(DashboardInteractions.variablesReordered).not.toHaveBeenCalled();
        });

        test('does not report the reorder again when it is undone and redone', async () => {
          const { visibleVar1, visibleVar2 } = buildTestVariables();
          const { container, findByText, elements } = renderVariablesList([visibleVar1, visibleVar2]);
          const { sidebar } = elements.dashboardScene.state;

          await dragItem(container, findByText, 0, 'down');
          act(() => sidebar.undoAction());
          expect(elements.variableSet.state.variables).toEqual([visibleVar1, visibleVar2]);
          act(() => sidebar.redoAction());
          expect(elements.variableSet.state.variables).toEqual([visibleVar2, visibleVar1]);

          expect(DashboardInteractions.variablesReordered).toHaveBeenCalledTimes(1);
        });
      });
    });
  });

  test('excludes adhoc variables from the rendered list', () => {
    const { visibleVar1 } = buildTestVariables();
    const adhocFilter = new AdHocFiltersVariable({ name: 'adhocFilter', type: 'adhoc', hide: VariableHide.dontHide });
    const { queryByText, elements } = renderVariablesList([visibleVar1, adhocFilter]);

    const aboveNames = Array.from(elements.aboveListItems()).map((item) => item.textContent);
    expect(aboveNames).toEqual(['visibleVar1']);
    expect(queryByText('adhocFilter')).not.toBeInTheDocument();
  });

  test('includes adhoc variables when includeAdHoc is true', () => {
    const { visibleVar1 } = buildTestVariables();
    const adhocFilter = new AdHocFiltersVariable({ name: 'adhocFilter', type: 'adhoc', hide: VariableHide.dontHide });
    const { elements } = renderVariablesList([visibleVar1, adhocFilter], { includeAdHoc: true });

    const aboveNames = Array.from(elements.aboveListItems()).map((item) => item.textContent);
    expect(aboveNames).toEqual(['visibleVar1', 'adhocFilter']);
  });
});

describe('partitionVariablesByDisplay()', () => {
  test('separates variables into 3 lists: visible, controlsMenu and hidden, while preserving order', () => {
    const { visibleVar1, visibleVar2, controlsMenuVar1, hiddenVar1 } = buildTestVariables();

    const { visible, controlsMenu, hidden } = partitionVariablesByDisplay([
      hiddenVar1,
      controlsMenuVar1,
      visibleVar2,
      visibleVar1,
    ]);

    expect(visible.length).toBe(2);
    expect(visible[0]).toBe(visibleVar2);
    expect(visible[1]).toBe(visibleVar1);

    expect(controlsMenu.length).toBe(1);
    expect(controlsMenu[0]).toBe(controlsMenuVar1);

    expect(hidden.length).toBe(1);
    expect(hidden[0]).toBe(hiddenVar1);
  });

  test('returns empty lists when given no variables', () => {
    const { visible, controlsMenu, hidden } = partitionVariablesByDisplay([]);

    expect(visible).toEqual([]);
    expect(controlsMenu).toEqual([]);
    expect(hidden).toEqual([]);
  });

  test('excludes non-editable variable types', () => {
    const { visibleVar1: editableVar, snapshotVar1: nonEditableVar } = buildTestVariables();

    const { visible, controlsMenu, hidden } = partitionVariablesByDisplay([nonEditableVar, editableVar]);

    expect(visible.length).toBe(1);
    expect(visible[0]).toBe(editableVar);
    expect(controlsMenu).toEqual([]);
    expect(hidden).toEqual([]);
  });
});

describe('partitionVariablesByEditability()', () => {
  test('separates editable from non-editable variables, while preserving order', () => {
    const { visibleVar1, visibleVar2, snapshotVar1 } = buildTestVariables();

    const { editable, nonEditable } = partitionVariablesByEditability([snapshotVar1, visibleVar2, visibleVar1]);

    expect(editable.length).toBe(2);
    expect(editable[0]).toBe(visibleVar2);
    expect(editable[1]).toBe(visibleVar1);

    expect(nonEditable.length).toBe(1);
    expect(nonEditable[0]).toBe(snapshotVar1);
  });

  test('returns empty lists when given no variables', () => {
    const { editable, nonEditable } = partitionVariablesByEditability([]);

    expect(editable).toEqual([]);
    expect(nonEditable).toEqual([]);
  });

  test('returns all variables as editable when none are non-editable', () => {
    const { visibleVar1, controlsMenuVar1 } = buildTestVariables();

    const { editable, nonEditable } = partitionVariablesByEditability([visibleVar1, controlsMenuVar1]);

    expect(editable[0]).toBe(visibleVar1);
    expect(editable[1]).toBe(controlsMenuVar1);
    expect(nonEditable).toEqual([]);
  });

  test('returns all variables as non-editable when none are editable', () => {
    const { snapshotVar1 } = buildTestVariables();

    const { editable, nonEditable } = partitionVariablesByEditability([snapshotVar1]);

    expect(editable).toEqual([]);
    expect(nonEditable[0]).toBe(snapshotVar1);
  });

  test('treats predefined-origin variables as non-editable', () => {
    const { predefinedVar1 } = buildTestVariables();

    const { editable, nonEditable } = partitionVariablesByEditability([predefinedVar1]);

    expect(editable).toEqual([]);
    expect(nonEditable).toEqual([predefinedVar1]);
  });
});

describe('predefined variables in the sidebar list', () => {
  test('does not render opted-in variables unless the dashboard options list asks for them', () => {
    const { visibleVar1, predefinedVar1 } = buildTestVariables();
    const { queryByText } = renderVariablesList([visibleVar1, predefinedVar1]);

    expect(queryByText('globalVar')).not.toBeInTheDocument();
    expect(queryByText('visibleVar1')).toBeInTheDocument();
  });

  test('places global and folder variables in the display bucket their hide setting selects', async () => {
    const { visibleVar1, predefinedVar1, folderVar } = buildTestVariables();
    folderVar.setState({ hide: VariableHide.inControlsMenu });
    const { getByText, queryByRole, user, findByText } = renderVariablesList([visibleVar1, folderVar, predefinedVar1], {
      showPredefinedGroups: true,
    });

    expect(queryByRole('heading', { name: /^global/i })).not.toBeInTheDocument();
    expect(queryByRole('heading', { name: /^folder/i })).not.toBeInTheDocument();

    const aboveNames = within(getByText('globalVar').closest('ul')!)
      .getAllByTestId('variable-name')
      .map((item) => item.textContent);
    expect(aboveNames).toEqual(['globalVar', 'visibleVar1']);
    expect(getByText('folderVar').closest('ul')).toHaveAttribute('data-testid', 'variables-list-controls-menu');
    expect(getByText('globalVar').closest('[data-rfd-drag-handle-draggable-id]')).toBeNull();

    await user.hover(getByText('globalVar'));
    expect(await findByText('This variable is defined on the global level')).toBeInTheDocument();
  });

  test('keeps filter and group-by variables out of the variables list', () => {
    const { visibleVar1, predefinedVar1, globalFilter, folderGroupBy } = buildTestVariables();
    const { getByText, queryByText } = renderVariablesList([visibleVar1, predefinedVar1, globalFilter, folderGroupBy], {
      showPredefinedGroups: true,
    });

    expect(getByText('globalVar')).toBeInTheDocument();
    expect(getByText('visibleVar1')).toBeInTheDocument();
    expect(queryByText('globalFilter')).not.toBeInTheDocument();
    expect(queryByText('folderGroupBy')).not.toBeInTheDocument();
  });

  test('selects a global variable when its row is clicked', async () => {
    const { predefinedVar1 } = buildTestVariables();
    const { getByText, user, elements } = renderVariablesList([predefinedVar1], { showPredefinedGroups: true });

    await user.click(getByText('globalVar'));

    expect(elements.dashboardScene.state.sidebar.selectObject).toHaveBeenCalledWith(predefinedVar1);
  });

  test('remove on a global variable row asks to opt it out', async () => {
    const publishSpy = jest.spyOn(appEvents, 'publish');
    const { predefinedVar1 } = buildTestVariables();
    const { getByText, getByTestId, user } = renderVariablesList([predefinedVar1], { showPredefinedGroups: true });
    const key = predefinedVar1.state.key ?? predefinedVar1.state.name;

    await user.hover(getByText('globalVar'));
    const removeButton = getByTestId(selectors.components.PanelEditor.ElementEditPane.List.ListItem.deleteButton(key));
    expect(removeButton).toHaveAttribute('aria-label', 'Remove');
    await user.click(removeButton);

    expect(publishSpy).toHaveBeenCalledWith(expect.any(ShowConfirmModalEvent));
    const event = publishSpy.mock.calls.find(([published]) => published instanceof ShowConfirmModalEvent)?.[0];
    expect(event).toMatchObject({
      payload: {
        title: 'Remove variable',
        yesText: 'Remove',
        text: 'Are you sure you want to remove: globalVar?',
      },
    });
  });
});
