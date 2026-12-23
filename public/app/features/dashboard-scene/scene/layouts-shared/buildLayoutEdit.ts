import { difference, intersection, pick, union } from 'lodash';

import {
  type SceneObject,
  SceneObjectBase,
  type SceneObjectState,
  type SceneVariable,
  type SceneVariables,
} from '@grafana/scenes';

import { type ConditionalRenderingGroup } from '../../conditional-rendering/group/ConditionalRenderingGroup';
import { type LayoutParent } from '../types/LayoutParent';

type Restore = () => void;
type LayoutState = SceneObjectState & { conditionalRendering?: ConditionalRenderingGroup };

const LAYOUT_KEYS = ['rows', 'tabs', 'layout', 'grid', 'children', 'title', 'y'];

export function buildLayoutEdit(parent: SceneObject & LayoutParent, change: () => void) {
  let undo: Restore;
  let redo: Restore = change;

  return {
    perform: () => {
      undo = runStep(parent, redo);
    },
    undo: () => {
      redo = runStep(parent, undo);
    },
  };
}

function runStep(parent: SceneObject & LayoutParent, step: () => void): Restore {
  const layout = parent.getLayout();
  const restoreLayout = captureObject(layout);
  const previousSet = parent.state.$variables;
  const previous = getVariables(parent);

  step();

  const added = difference(getVariables(parent), previous);
  const removed = difference(previous, getVariables(parent));

  return () => {
    restoreLayout();

    if (parent.getLayout() !== layout) {
      layout.clearParent();
      parent.switchLayout(layout, true);
    }

    const set = parent.state.$variables ?? previousSet;

    if (set && (added.length > 0 || removed.length > 0)) {
      const kept = difference(set.state.variables, added);
      const variables = union(intersection(previous, [...kept, ...removed]), kept);

      setVariables(set, variables);
      parent.setState({ $variables: previousSet || variables.length > 0 ? set : undefined });
    }
  };
}

function captureObject(object: SceneObject<LayoutState>): Restore {
  const state = pick(object.state, LAYOUT_KEYS, 'currentTabSlug');
  const children = Object.values(state)
    .flat()
    .filter((value) => value instanceof SceneObjectBase);
  const restores = children.map(captureObject);

  return () => {
    restores.forEach((restore) => restore());

    const moved = children.filter((child) => child.parent !== object);
    const changed = LAYOUT_KEYS.some((key) => Reflect.get(object.state, key) !== Reflect.get(state, key));

    if (changed || moved.length > 0) {
      moved.forEach((child) => child.clearParent());
      object.setState(state);
    }

    takeBack(object);
  };
}

function takeBack(owner: SceneObject<LayoutState>) {
  const { $variables, conditionalRendering } = owner.state;

  if ($variables && $variables.state.variables.some((variable) => variable.parent !== $variables)) {
    setVariables($variables, $variables.state.variables);
  }

  if ($variables && $variables.parent !== owner) {
    $variables.clearParent();
    owner.setState({ $variables });
  }

  if (conditionalRendering && conditionalRendering.parent !== owner) {
    conditionalRendering.clearParent();
    conditionalRendering.setTarget(undefined);
    owner.setState({ conditionalRendering });
  }
}

function getVariables(owner: SceneObject) {
  return owner.state.$variables?.state.variables ?? [];
}

function setVariables(set: SceneVariables, variables: SceneVariable[]) {
  const moved = variables.filter((variable) => variable.parent !== set);

  moved.forEach((variable) => {
    if (variable.state.loading) {
      variable.onCancel?.();
    }
    variable.clearParent();
  });
  set.setState({ variables });
}
