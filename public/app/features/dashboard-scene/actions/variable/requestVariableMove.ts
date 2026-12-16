import { AppEvents } from '@grafana/data';
import { t } from '@grafana/i18n';
import { type SceneVariable } from '@grafana/scenes';
import { appEvents } from 'app/core/app_events';
import { ShowConfirmModalEvent } from 'app/types/events';

import { isMovableVariable, moveVariable, resolveVariableMoveTarget, type VariableMoveTarget } from './moveVariable';
import { getVariableMoveTargetLabel, validateVariableMove } from './validateVariableMove';

/** Validates a move, asks for confirmation when it changes behaviour, then performs it. */
export function requestVariableMove(variable: SceneVariable, rawTarget: VariableMoveTarget) {
  const target = resolveVariableMoveTarget(rawTarget);
  if (!isMovableVariable(variable) || variable.parent?.parent === target) {
    return;
  }

  const { error, warnings } = validateVariableMove(variable, target);
  if (error) {
    appEvents.emit(AppEvents.alertError, [error]);
    return;
  }

  if (warnings.length === 0) {
    moveVariable({ variable, target });
    return;
  }

  appEvents.publish(
    new ShowConfirmModalEvent({
      title: t('dashboard-scene.move-variable.confirm-title', 'Move variable'),
      text: t('dashboard-scene.move-variable.confirm-text', 'Move ${{name}} to {{target}}?', {
        name: variable.state.name,
        target: getVariableMoveTargetLabel(target),
        interpolation: { escapeValue: false },
      }),
      text2: warnings.join('\n'),
      yesText: t('dashboard-scene.move-variable.confirm-yes', 'Move'),
      yesButtonVariant: 'primary',
      onConfirm: () => moveVariable({ variable, target }),
    })
  );
}
