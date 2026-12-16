import {
  LocalValueVariable,
  type SceneObject,
  type SceneVariable,
  SceneVariableSet,
  sceneUtils,
} from '@grafana/scenes';

import { RowItem } from '../../scene/layout-rows/RowItem';
import { TabItem } from '../../scene/layout-tabs/TabItem';
import {
  dropPredefinedVariableNamed,
  isVariableEditable,
  restoreUnshadowedPredefinedVariables,
} from '../../settings/variables/utils';
import { getRepeatSourceObject } from '../../utils/clone';
import { isPredefinedOrigin } from '../../utils/predefinedVariables';
import { getDashboardSceneFor } from '../../utils/utils';
import { moveElement } from '../element/moveElement';

/** The scopes a variable can live in: the dashboard itself, or a row/tab section. */
export type VariableMoveTarget = SceneObject;

export function isSectionOwner(obj: SceneObject): obj is RowItem | TabItem {
  return obj instanceof RowItem || obj instanceof TabItem;
}

/** Edits on repeat clones are discarded, so moves always land on the repeat source. */
export function resolveVariableMoveTarget(target: VariableMoveTarget): VariableMoveTarget {
  return isSectionOwner(target) ? getRepeatSourceObject(target) : target;
}

export function isMovableVariable(variable: SceneVariable): boolean {
  return (
    isVariableEditable(variable) &&
    !(variable instanceof LocalValueVariable) &&
    !sceneUtils.isAdHocVariable(variable) &&
    !sceneUtils.isGroupByVariable(variable) &&
    !isPredefinedOrigin(variable.state.origin)
  );
}

interface MoveVariableProps {
  variable: SceneVariable;
  target: VariableMoveTarget;
}

/** Moves a variable to the dashboard or to a row/tab, as one undoable edit. */
export function moveVariable({ variable, target: rawTarget }: MoveVariableProps): boolean {
  const source = variable.parent;
  if (!(source instanceof SceneVariableSet) || !isMovableVariable(variable)) {
    return false;
  }

  const target = resolveVariableMoveTarget(rawTarget);
  if (source.parent === target) {
    return false;
  }

  const dashboard = getDashboardSceneFor(source);
  const sourceVarsBefore = [...source.state.variables];
  const originalTargetSet = target.state.$variables;
  // Reused across redo so the variable keeps a stable parent.
  const targetSet =
    originalTargetSet instanceof SceneVariableSet ? originalTargetSet : new SceneVariableSet({ variables: [] });
  const targetVarsBefore = originalTargetSet === targetSet ? [...targetSet.state.variables] : [];
  const name = variable.state.name;

  moveElement({
    meta: { actionId: 'variable.move' },
    source: dashboard,
    movedObject: variable,
    perform: () => {
      source.setState({ variables: sourceVarsBefore.filter((v) => v !== variable) });
      restoreUnshadowedPredefinedVariables(source);

      variable.clearParent();
      dropPredefinedVariableNamed(targetSet, name);
      const targetVars = targetVarsBefore.filter((v) => !(v.state.name === name && isPredefinedOrigin(v.state.origin)));
      targetSet.setState({ variables: [...targetVars, variable] });

      if (target.state.$variables !== targetSet) {
        target.setState({ $variables: targetSet });
      }
    },
    undo: () => {
      targetSet.setState({ variables: targetVarsBefore });
      if (originalTargetSet !== targetSet) {
        targetSet.clearParent();
        target.setState({ $variables: originalTargetSet });
      }

      variable.clearParent();
      source.setState({ variables: sourceVarsBefore });
    },
  });

  return true;
}
