import { difference, intersection, isMatch, omit, pick, union, without } from 'lodash';

import { SceneGridLayout, type SceneObject, type SceneObjectState } from '@grafana/scenes';

import { RowRepeaterBehavior } from '../layout-default/RowRepeaterBehavior';

interface LayoutState extends SceneObjectState {
  rows?: LayoutObject[];
  children?: LayoutObject[];
  variableName?: string;
  repeatSourceKey?: string;
}

export type LayoutObject = SceneObject<LayoutState>;

export function moveLayoutItem(item: LayoutObject, layout: LayoutObject) {
  removeLayoutItem(item);
  item.clearParent();
  setItems(layout, [...getItems(layout), item]);
}

export function removeLayoutItem(item: LayoutObject) {
  const layout: LayoutObject | undefined = item.parent;
  if (layout && getItems(layout).includes(item)) {
    setItems(layout, without(getItems(layout), item));
  }
}

export function updateRowCopies({ state }: LayoutObject) {
  state.$behaviors?.find((behavior) => behavior instanceof RowRepeaterBehavior)?.performRepeat(true);
}

export function captureLayout(layout: LayoutObject, changedItem: SceneObject): () => void {
  const grid = layout.parent instanceof SceneGridLayout ? layout.parent : layout;
  const items = getItems(grid);
  const restoreItems = captureItems(grid, changedItem);

  return () => {
    restoreItems();

    const newItems = difference(getItems(grid), items);
    getItems(grid)
      .filter(({ state }) => newItems.some((item) => item.state.repeatSourceKey === state.key))
      .forEach(updateRowCopies);
  };
}

function captureItems(layout: LayoutObject, changedItem: SceneObject): () => void {
  const items = getItems(layout);
  const restoreItems = new Map(items.map((item) => [item, capturePosition(item, changedItem)]));

  return () => {
    const currentItems = getItems(layout);
    currentItems.forEach((item) => restoreItems.get(item)?.());
    setItems(layout, union(intersection(items, currentItems), currentItems));
  };
}

function capturePosition(item: LayoutObject, changedItem: SceneObject): () => void {
  const capturedPosition = pick(item.state, ['x', 'y', 'width', 'height', 'isCollapsed']);
  const restoreChildren = item.state.children && captureItems(item, changedItem);

  return () => {
    const position = item.state.variableName ? omit(capturedPosition, 'height') : capturedPosition;
    const hasOnlyShifted = isMatch(item.state, omit(position, ['y', 'isCollapsed']));
    if ((item === changedItem || hasOnlyShifted) && !isMatch(item.state, position)) {
      item.setState(position);
    }
    restoreChildren?.();
  };
}

function getItems({ state }: LayoutObject): LayoutObject[] {
  return state.rows ?? state.children ?? [];
}

function setItems(layout: LayoutObject, items: LayoutObject[]) {
  layout.setState(layout.state.rows ? { rows: items } : { children: items });
}
