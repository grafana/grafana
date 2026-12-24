import { type SceneGridItemLike, VizPanel } from '@grafana/scenes';

import { AutoGridItem } from '../../scene/layout-auto-grid/AutoGridItem';
import { DashboardGridItem } from '../../scene/layout-default/DashboardGridItem';
import { TabItem } from '../../scene/layout-tabs/TabItem';
import { runReversibly } from '../../scene/layouts-shared/runReversibly';
import { type DashboardDropTarget } from '../../scene/types/DashboardDropTarget';
import { moveElement } from '../element/moveElement';

interface MoveGridItemProps {
  source: DashboardDropTarget;
  destination: DashboardDropTarget;
  gridItem: SceneGridItemLike;
  destinationIndex?: number;
}

/**
 * Moves a grid item from source to destination as a single undoable action.
 */
export function moveGridItem({ source, destination, gridItem, destinationIndex }: MoveGridItemProps): void {
  if (!(gridItem instanceof AutoGridItem || gridItem instanceof DashboardGridItem)) {
    return;
  }
  const panel = gridItem.state.body;
  if (!(panel instanceof VizPanel)) {
    return;
  }

  let nextStep = () => {
    source.draggedGridItemOutside?.(gridItem);
    destination.draggedGridItemInside?.(gridItem, destinationIndex);
  };

  const runNextStep = (target: DashboardDropTarget) => {
    nextStep = runReversibly(nextStep, source, destination);

    if (target instanceof TabItem) {
      target.getParentLayout().switchToTab(target);
    }
  };

  moveElement({
    meta: { actionId: 'panel.move' },
    source,
    movedObject: panel,
    // Dragging panels around shouldn't auto-select them: a user moving several panels in a row
    // would otherwise get the sidebar hijacked to the last one after every drop.
    selectOnMove: false,
    perform: () => runNextStep(destination),
    undo: () => runNextStep(source),
  });
}
