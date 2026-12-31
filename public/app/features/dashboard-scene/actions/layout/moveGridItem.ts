import { sceneGraph, type SceneGridItemLike, type SceneObject, VizPanel } from '@grafana/scenes';

import { AutoGridItem } from '../../scene/layout-auto-grid/AutoGridItem';
import { DashboardGridItem } from '../../scene/layout-default/DashboardGridItem';
import { type RowItem } from '../../scene/layout-rows/RowItem';
import { RowsLayoutManager } from '../../scene/layout-rows/RowsLayoutManager';
import { TabItem } from '../../scene/layout-tabs/TabItem';
import {
  captureLayout,
  type LayoutObject,
  moveLayoutItem,
  removeLayoutItem,
  updateRowCopies,
} from '../../scene/layouts-shared/layoutItems';
import { type DashboardDropTarget } from '../../scene/types/DashboardDropTarget';
import { isRepeatCloneOrChildOf } from '../../utils/clone';
import { getDashboardSceneFor } from '../../utils/utils';
import { moveElement } from '../element/moveElement';

interface MoveGridItemProps {
  source: DashboardDropTarget;
  destination: DashboardDropTarget;
  gridItem: SceneGridItemLike;
  destinationIndex?: number;
  restoreSourceGrid?: () => void;
}

interface LayoutSlot {
  layout: LayoutObject;
  item: LayoutObject;
}

interface PanelPlace {
  gridItem: AutoGridItem | DashboardGridItem;
  slots: LayoutSlot[];
  restoreLayouts: Array<() => void>;
}

/**
 * Moves a grid item from source to destination as a single undoable action.
 */
export function moveGridItem({
  source,
  destination,
  gridItem,
  destinationIndex,
  restoreSourceGrid,
}: MoveGridItemProps): void {
  if (!isPanelGridItem(gridItem)) {
    return;
  }

  const panel = gridItem.state.body;
  const dashboard = getDashboardSceneFor(gridItem);
  let currentTarget = source;
  let previousPlace: PanelPlace | undefined;
  let createdRow: RowItem | undefined;

  const isOnDashboard = (object: SceneObject) =>
    sceneGraph.findObject(dashboard, (candidate) => candidate === object) !== null;

  const findPanel = () => {
    const panels = dashboard.state.body.getVizPanels().filter((candidate) => !isRepeatCloneOrChildOf(candidate));
    return panels.includes(panel) ? panel : (panels.find(({ state }) => state.key === panel.state.key) ?? panel);
  };

  const getSlots = (currentPanel: VizPanel): LayoutSlot[] => {
    const createdRowPanels = createdRow?.getLayout().getVizPanels() ?? [];
    const isAloneInCreatedRow = createdRowPanels.length === 1 && createdRowPanels[0] === currentPanel;
    const items = isAloneInCreatedRow ? [createdRow, currentPanel.parent] : [currentPanel.parent];

    return items.flatMap((item) => (item?.parent ? [{ layout: item.parent, item }] : []));
  };

  const captureLayouts = (slots: LayoutSlot[]) => slots.map(({ layout, item }) => captureLayout(layout, item));

  const moveToDestination = (): PanelPlace => {
    const slots = getSlots(panel);
    const restoreSource = restoreSourceGrid ? [restoreSourceGrid] : captureLayouts(slots);

    source.draggedGridItemOutside?.(gridItem);
    destination.draggedGridItemInside?.(gridItem, destinationIndex);
    createdRow = destination instanceof RowsLayoutManager ? destination.state.rows.at(-1) : undefined;

    return { gridItem, slots, restoreLayouts: [...captureLayouts(getSlots(panel)), ...restoreSource] };
  };

  const moveToPlace = ({ gridItem: previousItem, slots, restoreLayouts }: PanelPlace): PanelPlace | undefined => {
    const currentPanel = findPanel();
    const currentItem = currentPanel.parent;
    if (!isPanelGridItem(currentItem) || !slots.some(({ layout }) => isOnDashboard(layout))) {
      return undefined;
    }

    const currentSlots = getSlots(currentPanel);
    const currentPlace = {
      gridItem: currentItem,
      slots: currentSlots,
      restoreLayouts: captureLayouts([...currentSlots, ...slots]),
    };

    currentSlots.forEach(({ item }) => removeLayoutItem(item));
    currentPanel.clearParent();
    previousItem.setState({ body: currentPanel });
    slots.forEach(({ item, layout }) => moveLayoutItem(item, layout));
    previousItem.handleEditChange();
    restoreLayouts.forEach((restoreLayout) => restoreLayout());

    return currentPlace;
  };

  const moveTo = (target: DashboardDropTarget) => {
    if (target === currentTarget) {
      return;
    }

    const placeBeforeMove = previousPlace ? moveToPlace(previousPlace) : moveToDestination();
    if (!placeBeforeMove) {
      return;
    }

    previousPlace = placeBeforeMove;
    currentTarget = target;
    placeBeforeMove.slots.forEach(({ layout }) => updateRowCopies(layout));

    if (target instanceof TabItem && isOnDashboard(target)) {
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
    perform: () => moveTo(destination),
    undo: () => moveTo(source),
  });
}

function isPanelGridItem(object: SceneObject | undefined): object is AutoGridItem | DashboardGridItem {
  return (
    (object instanceof AutoGridItem || object instanceof DashboardGridItem) && object.state.body instanceof VizPanel
  );
}
