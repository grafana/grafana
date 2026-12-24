import { type SceneGridItemLike, type SceneObject, VizPanel } from '@grafana/scenes';

import { AutoGridItem } from '../../scene/layout-auto-grid/AutoGridItem';
import { DashboardGridItem } from '../../scene/layout-default/DashboardGridItem';
import { RowItem } from '../../scene/layout-rows/RowItem';
import { TabItem } from '../../scene/layout-tabs/TabItem';
import { type DashboardDropTarget } from '../../scene/types/DashboardDropTarget';
import { DashboardStateChangedEvent } from '../../sidebar/events';
import { moveElement } from '../element/moveElement';

interface MoveGridItemProps {
  source: DashboardDropTarget;
  destination: DashboardDropTarget;
  gridItem: SceneGridItemLike;
  originalIndex: number | null;
  destinationIndex?: number;
}

/**
 * Moves a grid item from source to destination as a single undoable action.
 */
export function moveGridItem({
  source,
  destination,
  gridItem,
  originalIndex,
  destinationIndex,
}: MoveGridItemProps): void {
  if (!(gridItem instanceof AutoGridItem || gridItem instanceof DashboardGridItem)) {
    return;
  }
  const panel = gridItem.state.body;
  if (!(panel instanceof VizPanel)) {
    return;
  }

  moveElement({
    meta: { actionId: 'panel.move' },
    source,
    movedObject: panel,
    // Dragging panels around shouldn't auto-select them: a user moving several panels in a row
    // would otherwise get the sidebar hijacked to the last one after every drop.
    selectOnMove: false,
    perform: () => {
      const currentWrapper = panel.parent;
      if (!(currentWrapper instanceof AutoGridItem || currentWrapper instanceof DashboardGridItem)) {
        return;
      }
      source.draggedGridItemOutside?.(currentWrapper);
      destination.draggedGridItemInside?.(currentWrapper, destinationIndex);
      refreshRepeaters(source, panel.parent?.parent ?? destination);
    },
    undo: () => {
      const currentWrapper = panel.parent;
      if (!(currentWrapper instanceof AutoGridItem || currentWrapper instanceof DashboardGridItem)) {
        return;
      }
      const receivingLayout = currentWrapper.parent ?? destination;
      destination.draggedGridItemOutside?.(currentWrapper);
      source.draggedGridItemInside?.(currentWrapper, originalIndex ?? undefined);
      refreshRepeaters(source, receivingLayout);
    },
  });
}

function refreshRepeaters(source: SceneObject, destination: SceneObject) {
  // An inactive tab has no repeater subscription. Clear cached copies so the next mount rebuilds them.
  // The sidebar already bubbles an edit from the source, including on undo.
  const sourcePath = new Set<SceneObject>();
  for (let item: SceneObject | undefined = source; item; item = item.parent) {
    sourcePath.add(item);
    invalidateCopies(item);
  }

  for (let item: SceneObject | undefined = destination; item && !sourcePath.has(item); item = item.parent) {
    if ((item instanceof RowItem || item instanceof TabItem) && item.state.repeatByVariable) {
      invalidateCopies(item);
      item.publishEvent(new DashboardStateChangedEvent({ source: destination }), false);
    }
  }
}

function invalidateCopies(item: SceneObject) {
  if (item instanceof RowItem && item.state.repeatedRows) {
    item.setState({ repeatedRows: undefined });
  } else if (item instanceof TabItem && item.state.repeatedTabs) {
    item.setState({ repeatedTabs: undefined });
  }
}
