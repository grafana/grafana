import { difference, pick, some, union } from 'lodash';

import { type SceneObject, SceneObjectBase, type SceneObjectState } from '@grafana/scenes';

interface LayoutState extends SceneObjectState {
  rows?: LayoutObject[];
  children?: LayoutObject[];
  body?: LayoutObject;
  variableName?: string;
}

type LayoutObject = SceneObject<LayoutState>;

export function runReversibly(change: () => void, ...layouts: SceneObject[]) {
  const objects = union(...layouts.map(getLayoutObjects));
  const statesBefore = objects.map(getLayoutState);
  change();
  const statesAfter = objects.map(getLayoutState);

  return () => objects.forEach((object, index) => revertState(object, statesBefore[index], statesAfter[index]));
}

function getLayoutObjects(object: LayoutObject): LayoutObject[] {
  const nestedObjects = getObjects(pick(object.state, ['rows', 'layout', 'grid', 'children']));
  return [...nestedObjects.flatMap(getLayoutObjects), object];
}

function getObjects(state: SceneObjectState): LayoutObject[] {
  return Object.values(state)
    .flat()
    .filter((value) => value instanceof SceneObjectBase);
}

function getLayoutState({ state }: LayoutObject): LayoutState {
  return pick(state, ['rows', 'children', 'body', 'x', 'y', 'width', 'height']);
}

function revertState(object: LayoutObject, before: LayoutState, after: LayoutState) {
  const { rows, children, variableName } = object.state;
  const update: LayoutState = pick(before, variableName ? ['x', 'y', 'width'] : ['x', 'y', 'width', 'height']);

  if (before.rows !== after.rows) {
    update.rows = union(before.rows, difference(rows, after.rows ?? []));
  }
  if (before.children) {
    update.children = union(before.children, difference(children, after.children ?? []));
  }
  if (before.body) {
    update.body = getCurrentBody(before.body);
  }

  const movedObjects = getObjects(update).filter(({ parent }) => parent !== object);
  if (movedObjects.length > 0 || some(update, (value, key) => value !== Reflect.get(object.state, key))) {
    movedObjects.forEach((movedObject) => movedObject.clearParent());
    object.setState(update);
  }
}

function getCurrentBody(body: LayoutObject) {
  const gridItem: LayoutObject | undefined = body.parent;
  return gridItem?.state.body ?? body;
}
