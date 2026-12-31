import { type SceneObject, type SceneGridItemLike } from '@grafana/scenes';

/** Data attribute used to identify auto grid items as drop targets */
export const AUTO_GRID_ITEM_DROP_TARGET_ATTR = 'data-auto-grid-item-drop-target';

/** Data attribute used to identify dashboard layout elements as drop targets */
export const DASHBOARD_DROP_TARGET_KEY_ATTR = 'data-dashboard-drop-target-key';

/** Marks the whole area of a row, so things other than grid items (e.g. variables) can be dropped on it */
export const SECTION_DROP_TARGET_KEY_ATTR = 'data-section-drop-target-key';

/** Marks the dashboard's controls and canvas, so dropping a variable elsewhere on the page does nothing */
export const DASHBOARD_AREA_ATTR = 'data-dashboard-area';

/** Marks the open controls menu, which floats over rows and tabs a dragged variable must not land on */
export const VARIABLE_MENU_ATTR = 'data-variable-menu';

/** Marks variable controls stacked in the controls menu, so a dragged variable is inserted above or below them */
export const VARIABLE_MENU_CONTROL_ATTR = 'data-variable-menu-control';

export interface DashboardDropTarget extends SceneObject {
  isDashboardDropTarget: Readonly<true>;
  setIsDropTarget?(isDropTarget: boolean): void;
  draggedGridItemOutside?(gridItem: SceneGridItemLike): void;
  draggedGridItemInside?(gridItem: SceneGridItemLike, position?: number): void;
  /** Set the position where a placeholder should be shown for external drops */
  setDropPosition?(position: number | null): void;
}

export function isDashboardDropTarget(scene: SceneObject): scene is DashboardDropTarget {
  return 'isDashboardDropTarget' in scene && scene.isDashboardDropTarget === true;
}
