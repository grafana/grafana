import { intersection, isMatch, omit, pick, union, without } from 'lodash';

import { SceneGridLayout, type SceneObject, type SceneObjectState } from '@grafana/scenes';

interface LayoutState extends SceneObjectState {
  rows?: LayoutObject[];
  children?: LayoutObject[];
  variableName?: string;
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

export function captureLayout(layout: LayoutObject): () => void {
  return captureItems(layout.parent instanceof SceneGridLayout ? layout.parent : layout);
}

function captureItems(layout: LayoutObject): () => void {
  const items = getItems(layout);
  const restoreItems = new Map(items.map((item) => [item, capturePosition(item)]));

  return () => {
    const currentItems = getItems(layout);
    currentItems.forEach((item) => restoreItems.get(item)?.());
    setItems(layout, union(intersection(items, currentItems), currentItems));
  };
}

function capturePosition(item: LayoutObject): () => void {
  const position = pick(item.state, ['x', 'y', 'width', 'height', 'isCollapsed']);
  const restoreChildren = item.state.children && captureItems(item);

  return () => {
    const update = item.state.variableName ? omit(position, 'height') : position;
    if (!isMatch(item.state, update)) {
      item.setState(update);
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
