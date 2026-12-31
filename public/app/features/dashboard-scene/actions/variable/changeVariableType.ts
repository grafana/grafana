import { t } from '@grafana/i18n';
import { type SceneVariable, type SceneVariableSet } from '@grafana/scenes';

import { edit } from '../utils/edit';

interface ChangeVariableTypeActionHelperProps {
  oldVariable: SceneVariable;
  newVariable: SceneVariable;
  source: SceneVariableSet;
}

export function changeVariableType({ source, oldVariable, newVariable }: ChangeVariableTypeActionHelperProps) {
  if (!source.state.variables.includes(oldVariable)) {
    throw new Error('Variable not found in source set');
  }

  // Both directions swap in place in the current list: opting in to a global or folder variable
  // changes the list without an undo step, so a snapshot from before the change would drop it.
  const replace = (from: SceneVariable, to: SceneVariable) =>
    source.setState({ variables: source.state.variables.map((v) => (v === from ? to : v)) });

  edit({
    meta: { actionId: 'variable.changeType' },
    description: t('dashboard.edit-actions.variable-type', 'Change variable type'),
    source,
    addedObject: newVariable,
    removedObject: oldVariable,
    perform() {
      replace(oldVariable, newVariable);
    },
    undo() {
      replace(newVariable, oldVariable);
    },
  });
}
