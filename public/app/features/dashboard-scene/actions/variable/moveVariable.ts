import { VariableHide } from '@grafana/data';
import { t } from '@grafana/i18n';
import {
  LocalValueVariable,
  type SceneObject,
  type SceneVariable,
  SceneVariableSet,
  sceneUtils,
  isRepeatCloneOrChildOf,
} from '@grafana/scenes';

import { type RowItem } from '../../scene/layout-rows/RowItem';
import { type TabItem } from '../../scene/layout-tabs/TabItem';
import { isRowItem, isTabItem } from '../../scene/types/LayoutItemTypeGuards';
import {
  dropPredefinedVariableNamed,
  isVariableEditable,
  restoreUnshadowedPredefinedVariables,
  restoreVariableSetSnapshots,
  snapshotVariableSetsAlongPath,
} from '../../settings/variables/utils';
import { getRepeatSourceObject } from '../../utils/clone';
import { DashboardInteractions } from '../../utils/interactions';
import { isPredefinedOrigin } from '../../utils/predefinedVariables';
import { getDashboardSceneFor } from '../../utils/utils';
import { moveElement } from '../element/moveElement';
import { edit } from '../utils/edit';

/** The scopes a variable can live in: the dashboard itself, or a row/tab section. */
export type VariableMoveTarget = SceneObject;

export function isSectionOwner(obj: SceneObject): obj is RowItem | TabItem {
  return isRowItem(obj) || isTabItem(obj);
}

/** Edits on repeat clones are discarded, so moves always land on the repeat source. */
export function resolveVariableMoveTarget(target: VariableMoveTarget): VariableMoveTarget {
  return isSectionOwner(target) ? getRepeatSourceObject(target) : target;
}

export function isMovableVariable(variable: SceneVariable): boolean {
  return (
    // Repeat clones are rebuilt from their source on every edit, so changes made through them are lost.
    !isRepeatCloneOrChildOf(variable) &&
    isVariableEditable(variable) &&
    !(variable instanceof LocalValueVariable) &&
    !sceneUtils.isAdHocVariable(variable) &&
    !sceneUtils.isGroupByVariable(variable) &&
    !isPredefinedOrigin(variable.state.origin)
  );
}

/** Where to place a variable relative to another variable of the same set. */
export interface VariableDropPosition {
  anchor: SceneVariable;
  side: 'before' | 'after';
}

/** Inserts `variable` next to the position's anchor, or at the end when there is no usable anchor. */
export function insertVariableAt(
  variables: SceneVariable[],
  variable: SceneVariable,
  position?: VariableDropPosition
): SceneVariable[] {
  const without = variables.filter((v) => v !== variable);
  const anchorIndex = position && position.anchor !== variable ? without.indexOf(position.anchor) : -1;
  if (anchorIndex < 0) {
    return [...without, variable];
  }
  const index = position?.side === 'after' ? anchorIndex + 1 : anchorIndex;
  return [...without.slice(0, index), variable, ...without.slice(index)];
}

/** Reorders a variable within its own set, as one undoable edit. */
export function reorderVariable(variable: SceneVariable, position: VariableDropPosition): boolean {
  const set = variable.parent;
  if (!(set instanceof SceneVariableSet) || position.anchor.parent !== set) {
    return false;
  }

  const before = [...set.state.variables];
  const after = insertVariableAt(before, variable, position);
  if (after.every((v, i) => v === before[i])) {
    return false;
  }

  edit({
    meta: { actionId: 'variable.reorder', scope: 'controls-bar' },
    source: set,
    description: t('dashboard.sidebar.variables.reorder-description', 'Reorder variables list'),
    perform: () => set.setState({ variables: after }),
    undo: () => set.setState({ variables: before }),
  });
  DashboardInteractions.variablesReordered({ source: 'controls_bar' });
  return true;
}

interface MoveVariableProps {
  variable: SceneVariable;
  target: VariableMoveTarget;
  /** Where to insert the variable in the target set. Defaults to the end. */
  position?: VariableDropPosition;
}

/** Moves a variable to the dashboard or to a row/tab, as one undoable edit. */
export function moveVariable({ variable, target: rawTarget, position }: MoveVariableProps): boolean {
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
  // Leaving the source can re-inject shadowed predefined variables into ancestor sets, which undo must take back out.
  const sourcePathSnapshots = snapshotVariableSetsAlongPath(variable);
  const originalTargetSet = target.state.$variables;
  // Reused across redo so the variable keeps a stable parent.
  const targetSet =
    originalTargetSet instanceof SceneVariableSet ? originalTargetSet : new SceneVariableSet({ variables: [] });
  const targetVarsBefore = originalTargetSet === targetSet ? [...targetSet.state.variables] : [];
  const name = variable.state.name;
  const hideBefore = variable.state.hide;
  // Sections have no controls menu, so a variable shown there would disappear.
  const hideAfter =
    isSectionOwner(target) && hideBefore === VariableHide.inControlsMenu ? VariableHide.dontHide : hideBefore;

  moveElement({
    meta: { actionId: 'variable.move' },
    source: dashboard,
    movedObject: variable,
    perform: () => {
      source.setState({ variables: sourceVarsBefore.filter((v) => v !== variable) });
      restoreUnshadowedPredefinedVariables(source);

      variable.clearParent();
      dropPredefinedVariableNamed(targetSet, name);
      // Insert before dropping the shadowed predefined variable, since it may be the drop anchor.
      const targetVars = insertVariableAt(targetVarsBefore, variable, position).filter(
        (v) => !(v.state.name === name && isPredefinedOrigin(v.state.origin))
      );
      targetSet.setState({ variables: targetVars });
      if (hideAfter !== hideBefore) {
        variable.setState({ hide: hideAfter });
      }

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

      if (hideAfter !== hideBefore) {
        variable.setState({ hide: hideBefore });
      }
      variable.clearParent();
      restoreVariableSetSnapshots(sourcePathSnapshots);
    },
  });

  return true;
}
