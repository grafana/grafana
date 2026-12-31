import { AppEvents } from '@grafana/data';
import { type SceneVariable } from '@grafana/scenes';
import { appEvents } from 'app/core/app_events';
import { ShowModalReactEvent } from 'app/types/events';

import { MoveVariableConfirmModal } from './MoveVariableConfirmModal';
import {
  isMovableVariable,
  moveVariable,
  reorderVariable,
  resolveVariableMoveTarget,
  type VariableDropPosition,
  type VariableMoveTarget,
} from './moveVariable';
import { getVariableMoveTargetLabel, validateVariableMove } from './validateVariableMove';

/**
 * Reorders the variable when the target is its own scope. Otherwise validates the move, asks for confirmation
 * when it changes behaviour, then performs it.
 */
export function requestVariableMove(
  variable: SceneVariable,
  rawTarget: VariableMoveTarget,
  position?: VariableDropPosition
) {
  const target = resolveVariableMoveTarget(rawTarget);
  if (!isMovableVariable(variable)) {
    return;
  }

  if (variable.parent?.parent === target) {
    if (position) {
      reorderVariable(variable, position);
    }
    return;
  }

  const { error, warnings } = validateVariableMove(variable, target);
  if (error) {
    appEvents.emit(AppEvents.alertError, [error]);
    return;
  }

  if (warnings.length === 0) {
    moveVariable({ variable, target, position });
    return;
  }

  appEvents.publish(
    new ShowModalReactEvent({
      component: MoveVariableConfirmModal,
      props: {
        name: variable.state.name,
        target: getVariableMoveTargetLabel(target),
        warnings,
        onConfirm: () => moveVariable({ variable, target, position }),
      },
    })
  );
}
