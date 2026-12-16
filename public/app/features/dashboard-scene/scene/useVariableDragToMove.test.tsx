import { fireEvent, render } from '@testing-library/react';

import { AdHocFiltersVariable, CustomVariable, SceneVariableSet, type SceneVariable } from '@grafana/scenes';

import { activateFullSceneTree } from '../utils/test-utils';

import { DashboardScene } from './DashboardScene';
import { AutoGridLayoutManager } from './layout-auto-grid/AutoGridLayoutManager';
import { useVariableDragToMove, VARIABLE_DRAG_HANDLE_CLASS } from './useVariableDragToMove';

function Control({ variable }: { variable: SceneVariable }) {
  const onPointerDown = useVariableDragToMove(variable);
  return (
    <div onPointerDown={onPointerDown}>
      <label className={VARIABLE_DRAG_HANDLE_CLASS}>{variable.state.name}</label>
      <input aria-label="picker" />
      {/* Picker internals such as multi-select options and switches render their own labels. */}
      <label>option</label>
    </div>
  );
}

function setup({ isEditing = true, variable = new CustomVariable({ name: 'env', query: 'a' }) as SceneVariable } = {}) {
  const dashboard = new DashboardScene({
    isEditing,
    $variables: new SceneVariableSet({ variables: [variable] }),
    body: AutoGridLayoutManager.createEmpty(),
  });
  const deactivate = activateFullSceneTree(dashboard);
  const startDraggingVariable = jest.spyOn(dashboard.state.layoutOrchestrator!, 'startDraggingVariable');
  const view = render(<Control variable={variable} />);
  return { variable, startDraggingVariable, deactivate, ...view };
}

// jsdom has no PointerEvent, so a MouseEvent carries the coordinates React reads.
function pointerDown(el: Element) {
  fireEvent(el, new MouseEvent('pointerdown', { bubbles: true, button: 0, clientX: 10, clientY: 10 }));
}

function moveTo(x: number) {
  document.body.dispatchEvent(new MouseEvent('pointermove', { clientX: x, clientY: 10 }));
}

describe('useVariableDragToMove', () => {
  it('starts a variable drag once the label is dragged past the threshold', () => {
    const { variable, startDraggingVariable, getByText, deactivate } = setup();

    pointerDown(getByText('env'));
    moveTo(12);
    expect(startDraggingVariable).not.toHaveBeenCalled();
    moveTo(30);
    expect(startDraggingVariable).toHaveBeenCalledWith(variable);
    deactivate();
  });

  it('keeps a click on the label a click', () => {
    const { startDraggingVariable, getByText, deactivate } = setup();

    pointerDown(getByText('env'));
    document.body.dispatchEvent(new MouseEvent('pointerup'));
    moveTo(30);
    expect(startDraggingVariable).not.toHaveBeenCalled();
    deactivate();
  });

  it('ignores drags that start on a label inside the picker', () => {
    const { startDraggingVariable, getByText, deactivate } = setup();

    pointerDown(getByText('option'));
    moveTo(30);
    expect(startDraggingVariable).not.toHaveBeenCalled();
    deactivate();
  });

  it('stops tracking the press when the browser cancels it', () => {
    const { startDraggingVariable, getByText, deactivate } = setup();

    pointerDown(getByText('env'));
    document.body.dispatchEvent(new MouseEvent('pointercancel'));
    moveTo(30);
    expect(startDraggingVariable).not.toHaveBeenCalled();
    deactivate();
  });

  it('ignores drags that start on the picker, outside edit mode, or on filters', () => {
    const picker = setup();
    pointerDown(picker.getByLabelText('picker'));
    moveTo(30);
    expect(picker.startDraggingVariable).not.toHaveBeenCalled();
    picker.deactivate();
    picker.unmount();

    const viewing = setup({ isEditing: false });
    pointerDown(viewing.getByText('env'));
    moveTo(30);
    expect(viewing.startDraggingVariable).not.toHaveBeenCalled();
    viewing.deactivate();
    viewing.unmount();

    const filters = setup({ variable: new AdHocFiltersVariable({ name: 'filters', applyMode: 'manual' }) });
    pointerDown(filters.getByText('filters'));
    moveTo(30);
    expect(filters.startDraggingVariable).not.toHaveBeenCalled();
    filters.deactivate();
  });
});
