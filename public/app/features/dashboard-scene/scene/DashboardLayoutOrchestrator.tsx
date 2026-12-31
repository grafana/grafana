import { css, cx } from '@emotion/css';
import { type PointerEvent as ReactPointerEvent } from 'react';
import { createPortal } from 'react-dom';

import { type GrafanaTheme2 } from '@grafana/data';
import { logWarning } from '@grafana/runtime';
import {
  getClosest,
  sceneGraph,
  type SceneComponentProps,
  SceneObjectBase,
  type SceneObject,
  type SceneObjectRef,
  type SceneObjectState,
  VizPanel,
  type SceneGridItemLike,
  type SceneVariable,
  SceneVariableSet,
} from '@grafana/scenes';
import { useStyles2 } from '@grafana/ui';
import { getLayoutType } from 'app/features/dashboard/utils/tracking';

import { moveElement } from '../actions/element/moveElement';
import { moveGridItem } from '../actions/layout/moveGridItem';
import { moveRowToTab } from '../actions/layout/moveRowToTab';
import { reorderAutoGridItems } from '../actions/layout/reorderAutoGridItems';
import { isSectionOwner, resolveVariableMoveTarget, type VariableDropPosition } from '../actions/variable/moveVariable';
import { requestVariableMove } from '../actions/variable/requestVariableMove';
import { getVariableMoveTargetLabel } from '../actions/variable/validateVariableMove';
import { isSceneVariable } from '../settings/variables/utils';
import { ObjectsReorderedOnCanvasEvent, DashboardStateChangedEvent } from '../sidebar/events';
import { DashboardInteractions } from '../utils/interactions';
import { getDefaultVizPanel, getLayoutForObject } from '../utils/utils';

import { DashboardScene } from './DashboardScene';
import { AutoGridItem } from './layout-auto-grid/AutoGridItem';
import { AutoGridLayoutManager } from './layout-auto-grid/AutoGridLayoutManager';
import { type DefaultGridLayoutManager } from './layout-default/DefaultGridLayoutManager';
import { type RowItem } from './layout-rows/RowItem';
import { RowsLayoutManager } from './layout-rows/RowsLayoutManager';
import { TabItem } from './layout-tabs/TabItem';
import { TabsLayoutManager } from './layout-tabs/TabsLayoutManager';
import {
  AUTO_GRID_ITEM_DROP_TARGET_ATTR,
  DASHBOARD_AREA_ATTR,
  DASHBOARD_DROP_TARGET_KEY_ATTR,
  SECTION_DROP_TARGET_KEY_ATTR,
  VARIABLE_MENU_ATTR,
  VARIABLE_MENU_CONTROL_ATTR,
  type DashboardDropTarget,
  isDashboardDropTarget,
} from './types/DashboardDropTarget';

const TAB_ACTIVATION_DELAY_MS = 600;

interface DashboardLayoutOrchestratorState extends SceneObjectState {
  /** Grid item currently being dragged */
  draggingGridItem?: SceneObjectRef<SceneGridItemLike>;
  /** Row currently being dragged */
  draggingRow?: SceneObjectRef<RowItem>;
  /** Key of the source tab where drag started */
  sourceTabKey?: string;
  /** Key of the tab currently being hovered during drag */
  hoverTabKey?: string;
  /** Preview state for cross-tab drag */
  dragPreview?: {
    x: number;
    y: number;
    width: number;
    height: number;
    /** Offset from cursor to top-left of preview (preserves click position) */
    offsetX: number;
    offsetY: number;
    label: string;
    type: 'panel' | 'row' | 'variable';
  };
  /** Insertion line shown while dragging a variable over other variable controls */
  variableDropIndicator?: VariableDropIndicator;
}

interface VariableDragState {
  variable: SceneVariable;
  /** Row, tab or dashboard the variable would move to, or null when the drop would do nothing */
  target: SceneObject | null;
  /** Where in the target's variables it would be inserted; the end when unset */
  position?: VariableDropPosition;
  /** The section currently highlighted as the drop target */
  highlighted: SceneObject | null;
}

/** A vertical line between controls in the bar, or a horizontal one between items of the controls menu. */
interface VariableDropIndicator {
  orientation: 'vertical' | 'horizontal';
  left: number;
  top: number;
  /** Length of the line */
  length: number;
}

interface VariableDrop {
  target: SceneObject;
  /** The section under the pointer, which differs from `target` for repeat clones */
  hovered?: SceneObject;
  position?: VariableDropPosition;
  indicator?: VariableDropIndicator;
}

function isSameIndicator(a?: VariableDropIndicator, b?: VariableDropIndicator): boolean {
  return a?.orientation === b?.orientation && a?.left === b?.left && a?.top === b?.top && a?.length === b?.length;
}

/** Dropping on the dragged variable's own control does nothing, even after hovering other controls. */
const OWN_CONTROL = 'own-control';

/** Wider than the gaps between controls, so crossing a gap keeps the insertion point. */
const INDICATOR_KEEP_DISTANCE = 24;

/** True while the pointer is in a gap next to the indicator, rather than elsewhere in the same scope. */
function isAlongIndicator(indicator: VariableDropIndicator, x: number, y: number): boolean {
  const [along, across, start, line] =
    indicator.orientation === 'vertical'
      ? [y, x, indicator.top, indicator.left]
      : [x, y, indicator.left, indicator.top];
  return along >= start && along <= start + indicator.length && Math.abs(across - line) <= INDICATOR_KEEP_DISTANCE;
}

/** Elements at a point, topmost first. Leaves out what is behind the open controls menu. */
function getElementsUnderPoint(x: number, y: number): Element[] {
  const elements = document.elementsFromPoint(x, y);
  const menuIndex = elements.findIndex((el) => el.hasAttribute(VARIABLE_MENU_ATTR));
  return menuIndex === -1 ? elements : elements.slice(0, menuIndex + 1);
}

export type TabDragState = {
  tab: TabItem;
  /** Width of the dragged tab header in pixels (for cross-manager placeholder sizing) */
  width: number;
  /** Height of the dragged tab header in pixels (for cross-manager placeholder sizing) */
  height: number;
  index: number;
};

interface GridItemDragCallbacks {
  onDrag?: (evt: PointerEvent) => void;
  onDragEnd?: () => void;
}

export class DashboardLayoutOrchestrator extends SceneObjectBase<DashboardLayoutOrchestratorState> {
  public static Component = DragPreviewRenderer;

  private _sourceDropTarget: DashboardDropTarget | null = null;
  private _lastDropTarget: DashboardDropTarget | null = null;
  private _tabActivationTimer: ReturnType<typeof setTimeout> | null = null;
  private _lastHoveredTabKey: string | null = null;
  /** Keep cross-tab row dragging alive when the source tab unmounts */
  private _crossTabRowDrag = false;
  /** Cached label for the preview */
  private _previewLabel = '';
  /** Cached type for the preview */
  private _previewType: 'panel' | 'row' | 'variable' = 'panel';
  /** Cached dimensions for the preview */
  private _previewWidth = 0;
  private _previewHeight = 0;
  /** Last known cursor position */
  private _lastCursorX = 0;
  private _lastCursorY = 0;
  /** Offset from cursor to item's top-left corner (captured on drag start) */
  private _dragOffsetX = 0;
  private _dragOffsetY = 0;
  /** Source layout manager for row drag */
  private _sourceRowsLayout: RowsLayoutManager | null = null;
  /** Flag to track if row drag offset has been captured */
  private _rowOffsetCaptured = false;
  /** Current drop position for AutoGrid (index where item will be inserted) */
  private _currentDropPosition: number | null = null;
  /** Last hovered AutoGrid item key (to prevent flickering) */
  private _lastHoveredAutoGridItemKey: string | null = null;
  /** Original child index of the dragged item before it was detached from its source layout */
  private _sourceOriginalIndex: number | null = null;
  private _tabDragState: TabDragState | undefined;
  /** Stored pointerup handler for new-panel drag so we can remove it */
  private _dropNewItemPointerUpHandler: ((evt: PointerEvent) => void) | null = null;
  /** Layout-supplied callbacks for the grid item drag currently in progress, if any */
  private _dragCallbacks: GridItemDragCallbacks | null = null;
  private _variableDrag: VariableDragState | null = null;

  public constructor() {
    super({});

    this._onPointerMove = this._onPointerMove.bind(this);
    this._stopDraggingSync = this._stopDraggingSync.bind(this);

    this._onTabDragPointerMove = this._onTabDragPointerMove.bind(this);
    this._onTabDragPointerUp = this._onTabDragPointerUp.bind(this);

    this.addActivationHandler(() => this._activationHandler());
  }

  private _activationHandler() {
    return () => {
      document.body.removeEventListener('pointermove', this._onPointerMove);
      document.body.removeEventListener('pointermove', this._onRowDragPointerMove);
      document.body.removeEventListener('pointermove', this._onTabDragPointerMove);
      document.body.removeEventListener('pointerup', this._stopDraggingSync, true);
      document.body.removeEventListener('pointerup', this._onRowDragPointerUp, true);
      document.body.removeEventListener('pointerup', this._onTabDragPointerUp, true);
      this._finalizeVariableDrag();
      this._clearTabActivationTimer();
      this._clearDragPreview();
      this._cleanupDragState();
      this._dragCallbacks = null;
    };
  }

  public isDragging(): boolean {
    return Boolean(
      this.state.draggingGridItem ||
      this.state.draggingRow ||
      this._tabDragState ||
      this._dropNewItemPointerUpHandler ||
      this._variableDrag
    );
  }

  public startDraggingSync(
    evt: ReactPointerEvent,
    gridItem: SceneGridItemLike,
    callbacks?: GridItemDragCallbacks
  ): void {
    const dropTarget = sceneGraph.findObject(gridItem, isDashboardDropTarget);

    if (!dropTarget || !isDashboardDropTarget(dropTarget)) {
      return;
    }

    this._sourceDropTarget = dropTarget;
    this._lastDropTarget = dropTarget;
    this._sourceOriginalIndex = this._captureSourceGridState(gridItem);
    this._dragCallbacks = callbacks ?? null;

    // Capture the offset from cursor to item's top-left corner
    this._captureDragOffset(evt.clientX, evt.clientY, gridItem);

    document.body.addEventListener('pointermove', this._onPointerMove);
    // Use capture phase to ensure we receive the event even if something calls stopPropagation
    // (e.g., tab headers call stopPropagation on pointerup)
    document.body.addEventListener('pointerup', this._stopDraggingSync, true);

    const sourceTabKey = this._findParentTabKey(gridItem);
    this.setState({ draggingGridItem: gridItem.getRef(), sourceTabKey });
  }

  public startDraggingNewPanel(action: 'newPanel' | 'paste'): void {
    this._dropNewItemPointerUpHandler = (evt: PointerEvent) => this._dropNew(evt, action);
    document.body.addEventListener('pointermove', this._onNewPanelPointerMove, true);
    document.body.addEventListener('pointerup', this._dropNewItemPointerUpHandler, true);
  }

  /**
   * Starts dragging a variable (from its control's label). Dropping on another variable control inserts it next to
   * that control, reordering within the same scope; dropping on a row or tab moves it into that section, and
   * dropping elsewhere on the dashboard moves it to the dashboard level.
   */
  public startDraggingVariable(variable: SceneVariable): void {
    this._finalizeVariableDrag();
    this._variableDrag = { variable, target: null, highlighted: null };
    this._previewType = 'variable';
    this._previewWidth = 0;
    this._previewHeight = 0;
    this._dragOffsetX = -12;
    this._dragOffsetY = -16;
    document.body.addEventListener('pointermove', this._onVariableDragPointerMove, true);
    document.body.addEventListener('pointerup', this._onVariableDragPointerUp, true);
    document.body.addEventListener('pointercancel', this.cancelVariableDrag, true);
    document.addEventListener('keydown', this._onVariableDragKeyDown, true);
  }

  public cancelVariableDrag = (): void => {
    this._finalizeVariableDrag();
  };

  private _onVariableDragKeyDown = (evt: KeyboardEvent): void => {
    if (evt.key === 'Escape') {
      evt.stopPropagation();
      this.cancelVariableDrag();
    }
  };

  private _onVariableDragPointerMove = (evt: PointerEvent): void => {
    const drag = this._variableDrag;
    if (!drag) {
      return;
    }

    this._lastCursorX = evt.clientX;
    this._lastCursorY = evt.clientY;
    this._checkTabHover(evt.clientX, evt.clientY);

    const drop = this._keepIndicatorInGaps(drag, this._getVariableDropUnderMouse(evt.clientX, evt.clientY));
    const isSameScope = drop?.target === drag.variable.parent?.parent;
    // Dropping in its own scope without a new position does nothing, so show nothing.
    const effectiveTarget = drop && (!isSameScope || drop.position) ? drop.target : null;

    const highlighted = effectiveTarget && !isSameScope ? (drop?.hovered ?? effectiveTarget) : null;
    if (highlighted !== drag.highlighted) {
      this._setVariableTargetHighlight(drag.highlighted, false);
      this._setVariableTargetHighlight(highlighted, true);
      drag.highlighted = highlighted;
    }
    drag.target = effectiveTarget;
    drag.position = effectiveTarget ? drop?.position : undefined;

    const indicator = effectiveTarget ? drop?.indicator : undefined;
    if (!isSameIndicator(indicator, this.state.variableDropIndicator)) {
      this.setState({ variableDropIndicator: indicator });
    }

    if (!effectiveTarget) {
      this._clearDragPreview();
      return;
    }

    const name = `$${drag.variable.state.name}`;
    this._previewLabel = isSameScope ? name : `${name} → ${getVariableMoveTargetLabel(effectiveTarget)}`;
    if (this.state.dragPreview) {
      this._updateDragPreview(evt.clientX, evt.clientY);
    } else {
      this._showDragPreview();
    }
  };

  private _onVariableDragPointerUp = (evt: PointerEvent): void => {
    const drag = this._variableDrag;
    if (!drag) {
      return;
    }

    // Fall back to the last resolved drop when nothing changed since the last move (e.g. a gap between controls).
    const drop = this._keepIndicatorInGaps(drag, this._getVariableDropUnderMouse(evt.clientX, evt.clientY));
    const { variable } = drag;
    this._finalizeVariableDrag();

    if (drop) {
      // Defer so the drop doesn't re-render the controls while the pointerup is still being dispatched.
      requestAnimationFrame(() => requestVariableMove(variable, drop.target, drop.position));
    }
  };

  /**
   * Gaps between controls resolve to the scope without a position. Keep the previous insertion point while the
   * pointer stays on the same line of controls, so the indicator doesn't flicker and the drop lands where shown.
   */
  private _keepIndicatorInGaps(drag: VariableDragState, drop: VariableDrop | null): VariableDrop | null {
    const indicator = this.state.variableDropIndicator;
    if (
      drop &&
      !drop.position &&
      drag.position &&
      indicator &&
      drop.target === drag.target &&
      isAlongIndicator(indicator, this._lastCursorX, this._lastCursorY)
    ) {
      return { ...drop, position: drag.position, indicator };
    }
    return drop;
  }

  private _finalizeVariableDrag(): void {
    document.body.removeEventListener('pointermove', this._onVariableDragPointerMove, true);
    document.body.removeEventListener('pointerup', this._onVariableDragPointerUp, true);
    document.body.removeEventListener('pointercancel', this.cancelVariableDrag, true);
    document.removeEventListener('keydown', this._onVariableDragKeyDown, true);
    if (!this._variableDrag) {
      return;
    }
    this._setVariableTargetHighlight(this._variableDrag.highlighted, false);
    this._variableDrag = null;
    this._lastHoveredTabKey = null;
    this._lastDropTarget = null;
    this._clearTabActivationTimer();
    this._clearDragPreview();
    this.setState({ hoverTabKey: undefined, variableDropIndicator: undefined });
  }

  private _setVariableTargetHighlight(target: SceneObject | null, highlight: boolean): void {
    if (target && isSectionOwner(target)) {
      target.setIsDropTarget(highlight);
    }
  }

  private _getVariableDropUnderMouse(clientX: number, clientY: number): VariableDrop | null {
    const elementsUnderPoint = getElementsUnderPoint(clientX, clientY);
    if (elementsUnderPoint.some((el) => el.getAttribute('id') === 'sidebar-container')) {
      return null;
    }
    // Releasing outside the dashboard, e.g. on the top navigation or outside the window, cancels the drag.
    if (!elementsUnderPoint.some((el) => el.hasAttribute(DASHBOARD_AREA_ATTR) || el.hasAttribute(VARIABLE_MENU_ATTR))) {
      return null;
    }

    const control = elementsUnderPoint.find(
      (el) =>
        el.getAttribute('data-dashboard-element-type') === 'variable' && el.getAttribute('data-dashboard-element-key')
    );
    const nextToControl = control ? this._getDropNextToControl(control, clientX, clientY) : null;
    if (nextToControl === OWN_CONTROL) {
      return null;
    }
    if (nextToControl) {
      return nextToControl;
    }

    return this._getVariableTargetFromElements(elementsUnderPoint);
  }

  /** Dropping on a variable control inserts before or after it, in that control's scope. */
  private _getDropNextToControl(
    control: Element,
    clientX: number,
    clientY: number
  ): VariableDrop | typeof OWN_CONTROL | null {
    const dashboard = this._getDashboard();
    const key = control.getAttribute('data-dashboard-element-key');
    const anchor = sceneGraph.findObject(dashboard, (o) => o.state.key === key);
    const set = anchor?.parent;
    const owner = set instanceof SceneVariableSet ? set.parent : undefined;
    if (!anchor || !owner || !isSceneVariable(anchor)) {
      return null;
    }

    const target = resolveVariableMoveTarget(owner);
    const dragged = this._variableDrag?.variable;
    // Controls of a repeat clone render clones of the source's variables; position against the source's.
    const targetSet = target.state.$variables;
    const sourceAnchor =
      target === owner
        ? anchor
        : targetSet instanceof SceneVariableSet
          ? targetSet.getByName(anchor.state.name)
          : undefined;

    if (sourceAnchor === dragged) {
      return OWN_CONTROL;
    }
    const hovered = isSectionOwner(owner) ? owner : undefined;
    if (!sourceAnchor) {
      return { target, hovered };
    }

    const rect = control.getBoundingClientRect();
    if (control.hasAttribute(VARIABLE_MENU_CONTROL_ATTR)) {
      const side = clientY > rect.top + rect.height / 2 ? 'after' : 'before';
      return {
        target,
        hovered,
        position: { anchor: sourceAnchor, side },
        indicator: {
          orientation: 'horizontal',
          left: rect.left,
          top: side === 'after' ? rect.bottom : rect.top,
          length: rect.width,
        },
      };
    }

    const side = clientX > rect.left + rect.width / 2 ? 'after' : 'before';
    return {
      target,
      hovered,
      position: { anchor: sourceAnchor, side },
      indicator: {
        orientation: 'vertical',
        left: side === 'after' ? rect.right : rect.left,
        top: rect.top,
        length: rect.height,
      },
    };
  }

  private _getVariableTargetFromElements(elementsUnderPoint: Element[]): VariableDrop {
    const dashboard = this._getDashboard();
    const keyAttrs = [SECTION_DROP_TARGET_KEY_ATTR, DASHBOARD_DROP_TARGET_KEY_ATTR, 'data-tab-activation-key'];

    // Innermost element first, so a row nested in a tab wins over the tab.
    for (const el of elementsUnderPoint) {
      for (const attr of keyAttrs) {
        const key = el.getAttribute(attr);
        if (!key) {
          continue;
        }
        const obj = sceneGraph.findObject(dashboard, (o) => o.state.key === key);
        const owner = obj && getClosest(obj, (o) => (isSectionOwner(o) ? o : undefined));
        if (owner) {
          return { target: resolveVariableMoveTarget(owner), hovered: owner };
        }
      }
    }

    return { target: dashboard };
  }

  private _stopDraggingSync(evt: PointerEvent) {
    const gridItem = this.state.draggingGridItem?.resolve();
    // Capture these before cleanup since setTimeout runs after cleanup
    const sourceDropTarget = this._sourceDropTarget;
    const lastDropTarget = this._lastDropTarget;
    const dropPosition = this._currentDropPosition;
    const sourceOriginalIndex = this._sourceOriginalIndex;

    // Fresh target under the pointer at drop time takes priority over
    // lastDropTarget which may be stale if pointermove events were coalesced.
    const validDropTargetUnderMouse = this._getDropTargetUnderMouse(evt);
    const effectiveDropTarget = validDropTargetUnderMouse ?? lastDropTarget;

    // When effectiveDropTarget differs from lastDropTarget (e.g. due to coalesced
    // pointermove), clear stale visual drop state on the previous target so it
    // doesn't keep showing a placeholder/highlight after the drop.
    if (effectiveDropTarget !== lastDropTarget && lastDropTarget) {
      lastDropTarget.setDropPosition?.(null);
      lastDropTarget.setIsDropTarget?.(false);
      this._currentDropPosition = null;
      this._lastHoveredAutoGridItemKey = null;
    }

    // TabsLayoutManager is not a valid panel drop target — it represents the
    // tab bar area between tab headers. Cancel the drop so the panel either
    // stays in place or returns to its source layout.
    if (effectiveDropTarget instanceof TabsLayoutManager) {
      this._clearDropPosition();
      this._lastDropTarget?.setIsDropTarget?.(false);
      // If the item was re-ordered in place before dropping on the tab bar, keep the last
      // position (no-op for non-AutoGrid sources).
      this._commitSameLayoutReorder(sourceDropTarget, gridItem);
    } else if (gridItem && sourceDropTarget && effectiveDropTarget && sourceDropTarget !== effectiveDropTarget) {
      // Defer is needed so the legacy grid's own native drag-stop handling finishes first.
      setTimeout(() => {
        moveGridItem({
          source: sourceDropTarget,
          destination: effectiveDropTarget,
          gridItem,
          originalIndex: sourceOriginalIndex,
          destinationIndex: dropPosition ?? undefined,
        });
      });
    } else if (!gridItem) {
      const warningMessage = 'No grid item to drag';
      console.warn(warningMessage);
      logWarning(warningMessage);
    } else if (sourceDropTarget) {
      this._clearDropPosition();
      this._lastDropTarget?.setIsDropTarget?.(false);
      this._commitSameLayoutReorder(sourceDropTarget, gridItem);
    }

    // Let the source layout reset its own local drag state now that the drop decision above
    // has been made (and, for a same-layout drop, already committed via `_commitSameLayoutReorder`).
    const dragCallbacks = this._dragCallbacks;
    this._dragCallbacks = null;
    dragCallbacks?.onDragEnd?.();

    document.body.removeEventListener('pointermove', this._onPointerMove);
    document.body.removeEventListener('pointerup', this._stopDraggingSync, true);

    this._clearTabActivationTimer();
    this._clearDragPreview();

    // Clear internal tracking state (but not the visual state on the target for cross-layout drops)
    this._currentDropPosition = null;
    this._lastHoveredAutoGridItemKey = null;
    this._lastDropTarget = null;
    this._sourceDropTarget = null;
    this._crossTabRowDrag = false;
    this._sourceOriginalIndex = null;
    this.setState({ draggingGridItem: undefined, sourceTabKey: undefined, hoverTabKey: undefined });
  }

  /**
   * Commits a single undoable reorder for a drag that ended within the layout it started in,
   * based on where the item started (`children`, which the drag itself never mutates — only the
   * `draggedChildren` preview does) and wherever the drag preview left it. No-op if nothing was
   * actually reordered.
   */
  private _commitSameLayoutReorder(
    sourceDropTarget: DashboardDropTarget | null,
    gridItem: SceneGridItemLike | undefined
  ): void {
    if (!(sourceDropTarget instanceof AutoGridLayoutManager) || !gridItem || !(gridItem instanceof AutoGridItem)) {
      return;
    }

    const layout = sourceDropTarget.state.layout;
    const children = layout.state.children;
    const finalOrder = layout.state.draggedChildren ?? children;
    const fromIndex = children.findIndex((child) => child === gridItem);
    const toIndex = finalOrder.findIndex((child) => child === gridItem);

    if (fromIndex === -1 || toIndex === -1) {
      return;
    }

    reorderAutoGridItems({ layout, movedItem: gridItem, fromIndex, toIndex });
  }

  /**
   * Called when a row drag starts (from RowsLayoutManagerRenderer)
   */
  public startRowDrag(row: RowItem): void {
    const sourceTabKey = this._findParentTabKey(row);

    // Store the source layout until the drop commits the move
    const parent = row.parent;
    if (parent instanceof RowsLayoutManager) {
      this._sourceRowsLayout = parent;
    }

    // Capture row dimensions
    this._captureRowDimensions(row);

    // Offset will be captured on first pointermove
    this._rowOffsetCaptured = false;

    this.setState({
      draggingRow: row.getRef(),
      sourceTabKey,
    });

    // Add pointer move listener for tab hover detection during row drag
    document.body.addEventListener('pointermove', this._onRowDragPointerMove);
    // Add pointerup listener to handle drop after cross-tab switch
    // Use capture phase to ensure we receive the event even if something calls stopPropagation
    document.body.addEventListener('pointerup', this._onRowDragPointerUp, true);
  }

  public startTabDrag(sourceTabsManagerId: string, draggedTabId: string): void {
    this._sourceDropTarget = this._findDropTargetByKey(sourceTabsManagerId);

    const draggedTab = sceneGraph.findByKeyAndType(this._getDashboard(), draggedTabId, TabItem);

    // Calculate dimensions of the dragged tab header and cache for cross-manager placeholder sizing
    const draggedHeaderEl = draggedTab?.containerRef?.current ?? undefined;
    if (draggedHeaderEl) {
      const rect = draggedHeaderEl.getBoundingClientRect();
      this._tabDragState = {
        tab: draggedTab,
        width: rect.width,
        height: rect.height,
        index: 0,
      };
    }

    document.body.addEventListener('pointerup', this._onTabDragPointerUp, true);
    document.body.addEventListener('pointermove', this._onTabDragPointerMove);
  }

  private _onTabDragPointerMove(evt: PointerEvent) {
    // Note this will never be the same as source - _getDropTargetUnderMouse prevents it.
    const dropTarget = this._getDropTargetUnderMouse(evt);

    if (!this._tabDragState) {
      return;
    }

    // Tabs can be dropped only to TabsLayoutManager, and not into one nested inside the dragged tab
    if (dropTarget instanceof TabsLayoutManager && !this._isInsideTab(dropTarget, this._tabDragState.tab)) {
      this._lastDropTarget = dropTarget;
    } else {
      this.cleanUpTabDropTarget();
      return;
    }

    dropTarget.setIsDropTarget(true);
    const tabUnderMouse = this._getTabUnderMouse(evt.clientX, evt.clientY, this._tabDragState.tab.state.key);
    const targetTabIndex = dropTarget?.getTabsIncludingRepeats().findIndex((t) => t.state.key === tabUnderMouse);
    // move placeholder only when hovering over a tab, if not we may be outside of the drop area or over a placeholder
    if (targetTabIndex !== -1) {
      this._tabDragState.index = targetTabIndex === this._tabDragState.index ? targetTabIndex + 1 : targetTabIndex;
      dropTarget.setPlaceholder(this._tabDragState);
    }
  }

  private _onTabDragPointerUp() {
    document.body.removeEventListener('pointermove', this._onTabDragPointerMove);
    document.body.removeEventListener('pointerup', this._onTabDragPointerUp, true);
    // Note: do not handle dropping yet as pangea is still waiting for events to be fired from the dragged tab.
    // Finishing dropping in here would remove elements from dom causing pangea to think the element is still being
    // dragged and won't fire onDragEnd until container is re-rendered or removed (e.g. when row is collapsed).
  }

  /**
   * Single entry point for handling tab drag end. If the tab was dropped from a different manager we use values
   * calculated by layout orchestrator.
   */
  public stopTabDrag(targetIndex: number | undefined): void {
    if (this._sourceDropTarget === null || !(this._sourceDropTarget instanceof TabsLayoutManager)) {
      return;
    }

    if (!this._tabDragState?.tab) {
      return;
    }

    const sourceManager = this._sourceDropTarget;
    const sourceIndex = sourceManager.getTabsIncludingRepeats().findIndex((t) => t === this._tabDragState?.tab);

    // targetIndex !== undefined => dropped in the same manager, target index provided by hello-pangea
    if (targetIndex !== undefined) {
      if (sourceIndex !== targetIndex) {
        sourceManager.moveTab(sourceIndex, targetIndex);
      }
      this.cleanUpTabDrag();
      return;
    }

    // dropped in a different manager => handled by the orchestrator
    if (this._lastDropTarget instanceof TabsLayoutManager) {
      const destinationManager = this._lastDropTarget;
      targetIndex = this._tabDragState.index ?? destinationManager.getTabsIncludingRepeats().length;

      const realDestinationIndex = destinationManager.mapTabInsertIndex(targetIndex);
      // When moving a tab into a new tab group, make it the active tab.
      this._moveTabBetweenManagers(this._tabDragState.tab, sourceManager, destinationManager, realDestinationIndex);
      this.cleanUpTabDrag();
    }
  }

  private cleanUpTabDropTarget() {
    if (this._lastDropTarget && this._lastDropTarget instanceof TabsLayoutManager) {
      this._lastDropTarget.setIsDropTarget?.(false);
    }
    this._lastDropTarget = null;
  }

  private cleanUpTabDrag() {
    this.cleanUpTabDropTarget();
    this._tabDragState = undefined;
  }

  private _moveTabBetweenManagers(
    tab: TabItem,
    source: TabsLayoutManager,
    destination: TabsLayoutManager,
    destinationIndex: number
  ) {
    const prevSourceTabs = [...source.state.tabs];
    const prevSourceSlug = source.state.currentTabSlug;
    const prevDestinationTabs = [...destination.state.tabs];
    const prevDestinationSlug = destination.state.currentTabSlug;

    moveElement({
      meta: { actionId: 'tab.move' },
      source,
      movedObject: tab,
      perform: () => {
        const sourceTabs = [...prevSourceTabs];
        const destTabs = [...prevDestinationTabs];

        const fromIndex = sourceTabs.findIndex((t) => t === tab);
        if (fromIndex < 0) {
          return;
        }

        sourceTabs.splice(fromIndex, 1);

        const clampedDestinationIndex = Math.max(0, Math.min(destinationIndex, destTabs.length));
        destTabs.splice(clampedDestinationIndex, 0, tab);

        // If the moved tab was active in source, pick a sensible new active tab.
        let nextSourceSlug = prevSourceSlug;
        if (prevSourceSlug === tab.getSlug()) {
          const newIndex = fromIndex > 0 ? fromIndex - 1 : 0;
          nextSourceSlug = sourceTabs[newIndex]?.getSlug();
        }

        // Important: avoid briefly parenting the same SceneObject in two places.
        // Remove from source first, then clear parent, then add to destination.
        source.setState({ tabs: sourceTabs, currentTabSlug: nextSourceSlug });
        tab.clearParent();
        destination.setState({
          tabs: destTabs,
          currentTabSlug: tab.getSlug(),
        });

        // Make sure outline is refreshed in DashboardSidebar
        source.publishEvent(new ObjectsReorderedOnCanvasEvent(source), true);
        destination.publishEvent(new ObjectsReorderedOnCanvasEvent(destination), true);

        // Make sure repeated rows are refreshed - triggers performRowRepeats in RowItemRepeater
        source.publishEvent(new DashboardStateChangedEvent({ source }), true);
        destination.publishEvent(new DashboardStateChangedEvent({ source: destination }), true);
      },
      undo: () => {
        // Reverse order for the same parenting reason as in perform().
        destination.setState({ tabs: prevDestinationTabs, currentTabSlug: prevDestinationSlug });
        tab.clearParent();
        source.setState({ tabs: prevSourceTabs, currentTabSlug: prevSourceSlug });

        // Make sure outline is refreshed in DashboardSidebar
        source.publishEvent(new ObjectsReorderedOnCanvasEvent(source), true);
        destination.publishEvent(new ObjectsReorderedOnCanvasEvent(destination), true);

        // Make sure repeated rows are refreshed - triggers performRowRepeats in RowItemRepeater
        source.publishEvent(new DashboardStateChangedEvent({ source }), true);
        destination.publishEvent(new DashboardStateChangedEvent({ source: destination }), true);
      },
    });
  }

  private _onRowDragPointerMove = (evt: PointerEvent): void => {
    // Capture row offset on first move (we don't have cursor position at drag start)
    if (!this._rowOffsetCaptured) {
      const row = this.state.draggingRow?.resolve();
      if (row) {
        this._captureRowDragOffset(evt.clientX, evt.clientY, row);
        this._rowOffsetCaptured = true;
      }
    }

    // Store cursor position early so it's available for immediate preview on tab switch
    this._lastCursorX = evt.clientX;
    this._lastCursorY = evt.clientY;

    this._checkTabHover(evt.clientX, evt.clientY);
    this._updateDragPreview(evt.clientX, evt.clientY);
  };

  private _onRowDragPointerUp = (_evt: PointerEvent): void => {
    // Always clear the tab activation timer on pointerup to prevent
    // the tab from switching after the user has released the mouse
    this._clearTabActivationTimer();

    // Handle drop after cross-tab row drag
    if (this._crossTabRowDrag) {
      const row = this.state.draggingRow?.resolve();
      if (row) {
        // Find the drop target under cursor and add row to it
        const dropTarget = this._lastDropTarget ?? this._getDropTargetUnderMouse(_evt);
        if (dropTarget instanceof TabItem && this._sourceRowsLayout) {
          moveRowToTab({ row, source: this._sourceRowsLayout, destination: dropTarget });
        }
      }
      this._finalizeRowDrag();
    }
    // Same-layout drags are finalized by hello-pangea/dnd.
  };

  private _cleanupDragState() {
    document.body.removeEventListener('pointermove', this._onNewPanelPointerMove, true);
    if (this._dropNewItemPointerUpHandler) {
      document.body.removeEventListener('pointerup', this._dropNewItemPointerUpHandler, true);
      this._dropNewItemPointerUpHandler = null;
    }
    this._lastDropTarget = null;
  }

  private _dropNew = (evt: PointerEvent, action: 'newPanel' | 'paste'): void => {
    const lastDropTarget = this._lastDropTarget;
    const elementsUnderPoint = document.elementsFromPoint(evt.clientX, evt.clientY);

    // if the cursor is in the sidebar, don't add panel
    const isInSidebar = elementsUnderPoint.some((el) => el.getAttribute('id') === 'sidebar-container');

    if (isInSidebar) {
      this._cleanupDragState();
      return;
    }
    // defer so the droppable doesn't rerender during dnd drag-end, resulting in a console warning
    requestAnimationFrame(() => {
      if (action === 'paste') {
        this._pastePanelToLayout(lastDropTarget);
      } else {
        this._addNewPanelToLayout(lastDropTarget);
      }
      this._cleanupDragState();
    });
    return;
  };

  private _getLayoutForDropTarget = (
    dropTarget: DashboardDropTarget | null
  ): DashboardScene | AutoGridLayoutManager | DefaultGridLayoutManager => {
    const dashboard = this._getDashboard();
    return getLayoutForObject(dropTarget ?? dashboard) ?? dashboard;
  };

  private _addNewPanelToLayout = async (dropTarget: DashboardDropTarget | null) => {
    const panel = await getDefaultVizPanel();
    this._getLayoutForDropTarget(dropTarget).addPanel(panel);
    DashboardInteractions.trackAddPanelClick('sidebar', dropTarget ? getLayoutType(dropTarget) : 'dashboard', 'drop');
  };

  private _pastePanelToLayout = (dropTarget: DashboardDropTarget | null) => {
    const layout = this._getLayoutForDropTarget(dropTarget);
    // shouldn't be undefined
    layout.pastePanel();
    DashboardInteractions.trackPastePanelClick('sidebar', dropTarget ? getLayoutType(dropTarget) : 'dashboard', 'drop');
  };

  /**
   * Called when a row drag ends (from RowsLayoutManagerRenderer)
   * This is called by hello-pangea/dnd when drag ends normally (within same layout)
   * For cross-tab drags, _onRowDragPointerUp commits the move.
   */
  public stopRowDrag(): void {
    // Switching tabs unmounts the source drag context; pointerup still owns the drop.
    if (this._crossTabRowDrag) {
      return;
    }

    this._finalizeRowDrag();
  }

  private _finalizeRowDrag(): void {
    document.body.removeEventListener('pointermove', this._onRowDragPointerMove);
    document.body.removeEventListener('pointerup', this._onRowDragPointerUp, true);
    this._clearTabActivationTimer();
    this._clearDragPreview();
    this._lastDropTarget?.setIsDropTarget?.(false);
    this._lastDropTarget = null;
    this._sourceDropTarget = null;
    this._crossTabRowDrag = false;
    this._sourceRowsLayout = null;
    this._rowOffsetCaptured = false;
    this.setState({
      draggingRow: undefined,
      sourceTabKey: undefined,
      hoverTabKey: undefined,
    });
  }

  private _clearTabActivationTimer(): void {
    if (this._tabActivationTimer) {
      clearTimeout(this._tabActivationTimer);
      this._tabActivationTimer = null;
    }
  }

  private _updateDragPreview(x: number, y: number): void {
    // Store cursor position for immediate preview on tab switch
    this._lastCursorX = x;
    this._lastCursorY = y;

    if (this.state.dragPreview) {
      this.setState({
        dragPreview: {
          x,
          y,
          width: this._previewWidth,
          height: this._previewHeight,
          offsetX: this._dragOffsetX,
          offsetY: this._dragOffsetY,
          label: this._previewLabel,
          type: this._previewType,
        },
      });
    }
  }

  private _showDragPreview(): void {
    // Prevent text selection and set move cursor during cross-tab drag
    document.body.classList.add('dashboard-draggable-transparent-selection');
    document.body.classList.add('dragging-active');

    this.setState({
      dragPreview: {
        x: this._lastCursorX,
        y: this._lastCursorY,
        width: this._previewWidth,
        height: this._previewHeight,
        offsetX: this._dragOffsetX,
        offsetY: this._dragOffsetY,
        label: this._previewLabel,
        type: this._previewType,
      },
    });
  }

  private _captureDragOffset(cursorX: number, cursorY: number, gridItem: SceneGridItemLike): void {
    // Both DashboardGridItem and AutoGridItem have containerRef
    if ('containerRef' in gridItem) {
      const containerRef = gridItem.containerRef;
      if (
        containerRef &&
        typeof containerRef === 'object' &&
        'current' in containerRef &&
        containerRef.current instanceof HTMLElement
      ) {
        const rect = containerRef.current.getBoundingClientRect();
        // Offset is cursor position minus item's top-left
        this._dragOffsetX = cursorX - rect.left;
        this._dragOffsetY = cursorY - rect.top;
        return;
      }
    }

    // Fallback: center the preview on cursor
    this._dragOffsetX = 0;
    this._dragOffsetY = 0;
  }

  private _captureItemDimensions(gridItem: SceneGridItemLike): void {
    // Both DashboardGridItem and AutoGridItem have containerRef
    if ('containerRef' in gridItem) {
      const containerRef = gridItem.containerRef;
      if (
        containerRef &&
        typeof containerRef === 'object' &&
        'current' in containerRef &&
        containerRef.current instanceof HTMLElement
      ) {
        const rect = containerRef.current.getBoundingClientRect();
        this._previewWidth = rect.width;
        this._previewHeight = rect.height;
        return;
      }
    }

    // Fallback to reasonable default
    this._previewWidth = 400;
    this._previewHeight = 300;
  }

  private _captureRowDimensions(row: RowItem): void {
    // Try to find the DOM element for the row using DASHBOARD_DROP_TARGET_KEY_ATTR
    const element = document.querySelector(`[${DASHBOARD_DROP_TARGET_KEY_ATTR}="${row.state.key}"]`);
    if (element) {
      const rect = element.getBoundingClientRect();
      this._previewWidth = rect.width;
      this._previewHeight = rect.height;
      return;
    }

    // Fallback to reasonable default for rows
    this._previewWidth = 800;
    this._previewHeight = 48;
  }

  private _captureRowDragOffset(cursorX: number, cursorY: number, row: RowItem): void {
    // Try to find the DOM element for the row
    const element = document.querySelector(`[${DASHBOARD_DROP_TARGET_KEY_ATTR}="${row.state.key}"]`);
    if (element) {
      const rect = element.getBoundingClientRect();
      this._dragOffsetX = cursorX - rect.left;
      this._dragOffsetY = cursorY - rect.top;
      return;
    }

    // Fallback: use small offset
    this._dragOffsetX = 20;
    this._dragOffsetY = 20;
  }

  private _clearDragPreview(): void {
    // Re-enable text selection and reset cursor
    document.body.classList.remove('dashboard-draggable-transparent-selection');
    document.body.classList.remove('dragging-active');
    window.getSelection()?.removeAllRanges();

    if (this.state.dragPreview) {
      this.setState({ dragPreview: undefined });
    }
  }

  private _checkTabHover(clientX: number, clientY: number): void {
    const tabKey = this._getTabUnderMouse(clientX, clientY);

    if (tabKey !== this._lastHoveredTabKey) {
      // Cursor moved to a different tab or left all tabs
      this._clearTabActivationTimer();
      this._lastHoveredTabKey = tabKey;

      if (tabKey) {
        // Check if this tab is already active - no need to switch
        if (this._isTabAlreadyActive(tabKey)) {
          this.setState({ hoverTabKey: undefined });
          return;
        }

        // Start new timer for the new tab
        this._tabActivationTimer = setTimeout(() => {
          this._activateTab(tabKey);
        }, TAB_ACTIVATION_DELAY_MS);

        this.setState({ hoverTabKey: tabKey });
      } else {
        this.setState({ hoverTabKey: undefined });
      }
    }
  }

  private _isTabAlreadyActive(tabKey: string): boolean {
    const dashboard = this._getDashboard();
    const tabItem = sceneGraph.findByKey(dashboard, tabKey);

    if (tabItem instanceof TabItem) {
      const tabsManager = tabItem.getParentLayout();
      if (tabsManager instanceof TabsLayoutManager) {
        const currentTab = tabsManager.getCurrentTab();
        return currentTab === tabItem;
      }
    }
    return false;
  }

  private _activateTab(tabKey: string): void {
    const dashboard = this._getDashboard();
    const tabItem = sceneGraph.findByKey(dashboard, tabKey);

    if (tabItem instanceof TabItem) {
      const tabsManager = tabItem.getParentLayout();
      if (tabsManager instanceof TabsLayoutManager) {
        const gridItem = this.state.draggingGridItem?.resolve();
        if (gridItem) {
          this._previewLabel = this._getItemLabel(gridItem);
          this._previewType = 'panel';
          this._captureItemDimensions(gridItem);
        }

        // Keep the row in its source until drop, while the preview follows the pointer.
        const row = this.state.draggingRow?.resolve();
        if (row && !this._crossTabRowDrag && this._sourceRowsLayout) {
          // Get label for preview (dimensions already captured in startRowDrag)
          this._previewLabel = row.state.title || 'Row';
          this._previewType = 'row';

          this._crossTabRowDrag = true;

          // Show preview immediately
          this._showDragPreview();
        }

        tabsManager.switchToTab(tabItem);

        // Update last drop target to the new tab
        // This ensures drop works even if user releases immediately after tab switch
        if (isDashboardDropTarget(tabItem)) {
          this._lastDropTarget = tabItem;
        }

        // Show the generic preview while the grid item's own tab is hidden (its real floating
        // panel isn't mounted); hide it again once switched back to its own tab.
        if (gridItem) {
          const sourceTabKey = this._findParentTabKey(gridItem);
          if (sourceTabKey && !this._isTabAlreadyActive(sourceTabKey)) {
            this._showDragPreview();
          } else {
            this._clearDragPreview();
          }
        }
      }
    }
  }

  /**
   * Captures the dragged item's index within its source AutoGridLayout's children, so a
   * cross-layout move can reinsert it at the same spot on undo. No-op for non-AutoGrid sources.
   */
  private _captureSourceGridState(gridItem: SceneGridItemLike): number | null {
    if (this._sourceDropTarget instanceof AutoGridLayoutManager) {
      const children = this._sourceDropTarget.state.layout.state.children;
      const idx = children.findIndex((child) => child === gridItem);
      return idx >= 0 ? idx : null;
    }
    return null;
  }

  private _getItemLabel(gridItem: SceneGridItemLike): string {
    if ('state' in gridItem && 'body' in gridItem.state && gridItem.state.body instanceof VizPanel) {
      return gridItem.state.body.state.title || 'Panel';
    }
    return 'Panel';
  }

  private _getTabUnderMouse(clientX: number, clientY: number, excludeKey?: string): string | null {
    const elementsUnderPoint = getElementsUnderPoint(clientX, clientY);

    const tabKey = elementsUnderPoint
      ?.find(
        (element) =>
          element.getAttribute('data-tab-activation-key') &&
          (!excludeKey || element.getAttribute('data-tab-activation-key') !== excludeKey)
      )
      ?.getAttribute('data-tab-activation-key');

    return tabKey || null;
  }

  private _isInsideTab(obj: SceneObject, tab: TabItem): boolean {
    let parent = obj.parent;
    while (parent) {
      if (parent === tab) {
        return true;
      }
      parent = parent.parent;
    }
    return false;
  }

  private _findParentTabKey(item: RowItem | SceneGridItemLike): string | undefined {
    let parent = item.parent;
    while (parent) {
      if (parent instanceof TabItem) {
        return parent.state.key;
      }
      parent = parent.parent;
    }
    return undefined;
  }

  private _onNewPanelPointerMove = (evt: PointerEvent): void => {
    const dropTarget = this._getDropTargetUnderMouse(evt) ?? this._sourceDropTarget;

    if (!dropTarget) {
      return;
    }

    if (dropTarget !== this._lastDropTarget) {
      this._lastDropTarget?.setIsDropTarget?.(false);
      this._lastDropTarget = dropTarget;

      if (dropTarget !== this._sourceDropTarget) {
        dropTarget.setIsDropTarget?.(true);
      }
    }
  };

  private _onPointerMove(evt: PointerEvent) {
    // Let the source layout react to the raw pointer position first (e.g. AutoGridLayout moves
    // its own drag preview and updates same-grid reorder hover state).
    this._dragCallbacks?.onDrag?.(evt);

    // Store cursor position early so it's available for immediate preview on tab switch
    this._lastCursorX = evt.clientX;
    this._lastCursorY = evt.clientY;

    // Check for tab hover to enable tab switching during drag
    this._checkTabHover(evt.clientX, evt.clientY);

    // Update drag preview position if item is detached
    this._updateDragPreview(evt.clientX, evt.clientY);

    const dropTarget = this._getDropTargetUnderMouse(evt) ?? this._sourceDropTarget;

    if (!dropTarget) {
      this._clearDropPosition();
      return;
    }

    if (dropTarget !== this._lastDropTarget) {
      // Clear drop position from previous target
      this._clearDropPosition();
      this._lastDropTarget?.setIsDropTarget?.(false);
      this._lastDropTarget = dropTarget;

      if (dropTarget !== this._sourceDropTarget) {
        dropTarget.setIsDropTarget?.(true);
      }
    }

    // Update drop position for AutoGrid targets
    this._updateDropPosition(evt.clientX, evt.clientY, dropTarget);
  }

  private _updateDropPosition(clientX: number, clientY: number, dropTarget: DashboardDropTarget): void {
    // Only update position for AutoGridLayoutManager targets
    if (!(dropTarget instanceof AutoGridLayoutManager)) {
      return;
    }

    // Don't show external placeholder when dragging within the same grid
    // (AutoGrid has its own internal drag placeholder)
    if (dropTarget === this._sourceDropTarget) {
      return;
    }

    // Find which AutoGridItem we're hovering over
    const draggedKey = this.state.draggingGridItem?.resolve()?.state.key;
    const elementsUnderPoint = document.elementsFromPoint(clientX, clientY);
    const targetElement = elementsUnderPoint?.find((el) => {
      const key = el.getAttribute(AUTO_GRID_ITEM_DROP_TARGET_ATTR);
      return !!key && key !== draggedKey;
    });
    const targetKey = targetElement?.getAttribute(AUTO_GRID_ITEM_DROP_TARGET_ATTR);

    const children = dropTarget.state.layout.state.children;

    // If not hovering over any item
    if (!targetKey || !targetElement) {
      // Only set initial position when first entering the grid
      if (this._currentDropPosition === null) {
        this._currentDropPosition = children.length;
        dropTarget.setDropPosition?.(children.length);
      }
      // Otherwise keep the current position (prevents flickering when over placeholder)
      return;
    }

    // Determine if we should insert before or after the hovered item
    // by checking if cursor is in left half or right half
    const rect = targetElement.getBoundingClientRect();
    const isRightHalf = clientX > rect.left + rect.width / 2;

    // Create a composite key that includes both item key and side
    const compositeKey = `${targetKey}-${isRightHalf ? 'after' : 'before'}`;

    // Only update if we're hovering over a different position than before
    // This prevents flickering when the placeholder shifts items around
    if (compositeKey === this._lastHoveredAutoGridItemKey) {
      return;
    }

    this._lastHoveredAutoGridItemKey = compositeKey;

    // Find the index of the hovered item
    const hoveredIndex = children.findIndex((child) => child.state.key === targetKey);
    if (hoveredIndex < 0) {
      return;
    }

    // Insert after if in right half, before if in left half
    const newPosition = isRightHalf ? hoveredIndex + 1 : hoveredIndex;

    this._currentDropPosition = newPosition;
    dropTarget.setDropPosition?.(newPosition);
  }

  private _clearDropPosition(): void {
    if (this._currentDropPosition !== null && this._lastDropTarget) {
      this._lastDropTarget.setDropPosition?.(null);
      this._currentDropPosition = null;
    }
    this._lastHoveredAutoGridItemKey = null;
  }

  private _getDashboard(): DashboardScene {
    if (!(this.parent instanceof DashboardScene)) {
      throw new Error('Parent is not a DashboardScene');
    }

    return this.parent;
  }

  private _getDropTargetUnderMouse(evt: MouseEvent): DashboardDropTarget | null {
    const elementsUnderPoint = document.elementsFromPoint(evt.clientX, evt.clientY);
    const cursorIsInSourceTarget = elementsUnderPoint.some(
      (el) => el.getAttribute(DASHBOARD_DROP_TARGET_KEY_ATTR) === this._sourceDropTarget?.state.key
    );

    if (cursorIsInSourceTarget) {
      return null;
    }

    const key = elementsUnderPoint
      ?.find((element) => element.getAttribute(DASHBOARD_DROP_TARGET_KEY_ATTR))
      ?.getAttribute(DASHBOARD_DROP_TARGET_KEY_ATTR);

    if (!key) {
      return null;
    }

    return this._findDropTargetByKey(key);
  }

  private _findDropTargetByKey(key: string): DashboardDropTarget | null {
    const sceneObject = sceneGraph.findByKey(this._getDashboard(), key);

    if (!sceneObject || !isDashboardDropTarget(sceneObject)) {
      return null;
    }

    return sceneObject;
  }
}

/**
 * Renders a floating drag preview when an item is detached during cross-tab drag
 */
function DragPreviewRenderer({ model }: SceneComponentProps<DashboardLayoutOrchestrator>) {
  const { dragPreview, variableDropIndicator } = model.useState();
  const styles = useStyles2(getPreviewStyles);

  const indicator = variableDropIndicator
    ? createPortal(
        <div
          className={styles.variableDropIndicator}
          style={
            variableDropIndicator.orientation === 'vertical'
              ? {
                  left: variableDropIndicator.left - 1,
                  top: variableDropIndicator.top,
                  width: 2,
                  height: variableDropIndicator.length,
                }
              : {
                  left: variableDropIndicator.left,
                  top: variableDropIndicator.top - 1,
                  width: variableDropIndicator.length,
                  height: 2,
                }
          }
        />,
        document.body
      )
    : null;

  if (!dragPreview) {
    return indicator;
  }

  // Position preview so cursor maintains same relative position as when drag started
  const previewLeft = dragPreview.x - dragPreview.offsetX;
  const previewTop = dragPreview.y - dragPreview.offsetY;

  const isVariable = dragPreview.type === 'variable';
  const preview = (
    <div
      className={cx(styles.preview, isVariable && styles.variablePreview)}
      style={{
        left: previewLeft,
        top: previewTop,
        width: isVariable ? undefined : dragPreview.width,
        height: isVariable ? undefined : dragPreview.height,
      }}
    >
      <span className={styles.label}>{dragPreview.label}</span>
    </div>
  );

  return (
    <>
      {indicator}
      {createPortal(preview, document.body)}
    </>
  );
}

const getPreviewStyles = (theme: GrafanaTheme2) => ({
  preview: css({
    position: 'fixed',
    background: theme.colors.background.primary,
    border: `1px dashed ${theme.colors.primary.main}`,
    borderRadius: theme.shape.radius.default,
    boxShadow: theme.flags.visualDesignRefresh ? theme.shadows.z2 : theme.shadows.z3,
    pointerEvents: 'none',
    zIndex: theme.zIndex.tooltip,
    overflow: 'hidden',
    opacity: 0.9,
  }),
  variableDropIndicator: css({
    position: 'fixed',
    background: theme.colors.primary.main,
    borderRadius: theme.shape.radius.default,
    pointerEvents: 'none',
    zIndex: theme.zIndex.tooltip,
  }),
  variablePreview: css({
    borderStyle: 'solid',
    padding: theme.spacing(0, 0.5),
    maxWidth: 360,
  }),
  label: css({
    // Match panel header styling
    display: 'flex',
    alignItems: 'center',
    height: theme.spacing(theme.components.panel.headerHeight),
    padding: theme.spacing(0.5, 1, 0, 1.5),
    color: theme.colors.text.primary,
    overflow: 'hidden',
    textOverflow: 'ellipsis',
    whiteSpace: 'nowrap',
    ...theme.typography.h6,
  }),
});
