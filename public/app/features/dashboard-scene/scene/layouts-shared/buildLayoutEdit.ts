import { compact, difference, find, omit, pick, some, union } from 'lodash';

import { type SceneObject, SceneObjectBase, type SceneObjectState, type SceneVariable } from '@grafana/scenes';

import { type ConditionalRenderingGroup } from '../../conditional-rendering/group/ConditionalRenderingGroup';
import { type LayoutParent } from '../types/LayoutParent';

type LayoutState = SceneObjectState & {
  conditionalRendering?: ConditionalRenderingGroup;
  repeatByVariable?: string;
  repeatedRows?: SceneObject[];
  repeatedTabs?: SceneObject[];
  title?: string;
  variableName?: string;
};
type LayoutObject = SceneObject<LayoutState>;

const LAYOUT_KEYS = ['rows', 'tabs', 'layout', 'grid', 'children', 'title', 'x', 'y', 'width', 'height'];

export function buildLayoutEdit(parent: SceneObject & LayoutParent, change: () => void) {
  let nextStep: (objects: LayoutObject[]) => void = change;
  let restoredObjects: LayoutObject[] = [];

  const runAndCaptureReverse = () => {
    const layout = parent.getLayout();
    const objects = union(getLayoutObjects(layout), restoredObjects);
    const previousStates = objects.map((object) => object.state);
    const restoreSectionVariables = objects.map(captureVariables);
    const restoreParentVariables = captureVariables(parent);

    nextStep(objects);

    restoredObjects = union(restoredObjects, getLayoutObjects(parent.getLayout()));
    const titlesAfterStep = objects.map((object) => getConvertedObject(object).state.title);

    nextStep = (currentObjects) => {
      const currentVariables = [parent, ...currentObjects].flatMap(getVariables);

      restoreSectionVariables.forEach((restore) => restore(currentVariables));
      objects.forEach((object, index) => restoreObject(object, previousStates[index], titlesAfterStep[index]));

      if (parent.getLayout() !== layout) {
        layout.clearParent();
        parent.switchLayout(layout, true);
      }

      restoreParentVariables(currentVariables);
      restoredObjects = objects;
    };
  };

  return { perform: runAndCaptureReverse, undo: runAndCaptureReverse };
}

function getLayoutObjects(object: LayoutObject): LayoutObject[] {
  return [...getChildren(object.state).flatMap(getLayoutObjects), object];
}

function getChildren(state: LayoutState): LayoutObject[] {
  return Object.values(pick(state, LAYOUT_KEYS))
    .flat()
    .filter((value) => value instanceof SceneObjectBase);
}

function getConvertedObject(object: LayoutObject): LayoutObject {
  return object.state.conditionalRendering?.parent ?? object;
}

function restoreObject(object: LayoutObject, previousState: LayoutState, titleAfterStep?: string) {
  const converted = getConvertedObject(object);
  const { title, conditionalRendering, repeatByVariable } = converted.state;
  const state = {
    ...omit(pick(previousState, LAYOUT_KEYS), object.state.variableName ? 'height' : []),
    ...(title !== titleAfterStep && { title }),
  };
  const movedChildren = getChildren(state).filter((child) => child.parent !== object);

  if (movedChildren.length > 0 || some(state, (value, key) => value !== Reflect.get(object.state, key))) {
    movedChildren.forEach((child) => child.clearParent());
    object.setState({ ...state, ...pick(previousState, 'currentTabSlug') });
  }

  if (converted !== object) {
    conditionalRendering?.clearParent();
    conditionalRendering?.setTarget(undefined);
    object.setState({ conditionalRendering });

    if (repeatByVariable !== object.state.repeatByVariable) {
      object.setState({ repeatByVariable, repeatedRows: undefined, repeatedTabs: undefined });
    }
  }
}

function captureVariables(owner: LayoutObject) {
  const previousSet = owner.state.$variables;
  const previousVariables = getVariables(owner);

  return (currentVariables: SceneVariable[]) => {
    const converted = getConvertedObject(owner);
    const currentSet = converted.state.$variables;
    const variables = getVariables(converted).filter((variable) => variable.parent === currentSet);
    const previousOrder = previousVariables.map(({ state }) =>
      find([...variables, ...currentVariables], ['state.key', state.key])
    );

    for (const variable of difference(compact(previousOrder), variables)) {
      const next = variables.findIndex((other) => previousOrder.indexOf(other) > previousOrder.indexOf(variable));
      variables.splice(next < 0 ? variables.length : next, 0, variable);
    }

    const set = owner.state.$variables ?? currentSet ?? (variables.length > 0 ? previousSet : undefined);
    const movedVariables = variables.filter((variable) => variable.parent !== set);
    const isUnchanged = movedVariables.length === 0 && variables.length === set?.state.variables.length;

    if (!set || (isUnchanged && set.parent === owner)) {
      return;
    }

    movedVariables.forEach((variable) => {
      if (variable.state.loading) {
        variable.onCancel?.();
      }
      variable.clearParent();
    });
    set.clearParent();
    set.setState({ variables });
    owner.setState({ $variables: previousSet || variables.length > 0 ? set : undefined });
  };
}

function getVariables(owner: SceneObject) {
  return owner.state.$variables?.state.variables ?? [];
}
