import { t } from '@grafana/i18n';
import { type SceneVariable, SceneVariableSet } from '@grafana/scenes';

import {
  dropPredefinedVariableNamed,
  dropShadowedPredefinedVariables,
  restoreUnshadowedPredefinedVariables,
  snapshotVariableSetsAlongPath,
} from '../../settings/variables/utils';
import { isPredefinedOrigin } from '../../utils/predefinedVariables';
import { edit } from '../utils/edit';

interface ChangeVariableNameActionProps {
  source: SceneVariable;
  oldValue: SceneVariable['state']['name'];
  newValue: SceneVariable['state']['name'];
  scope?: string;
}

export function changeVariableName({ source, oldValue, newValue, scope }: ChangeVariableNameActionProps) {
  let injected: Array<{ set: SceneVariableSet; variable: SceneVariable }> = [];

  // Undo works from the current lists, not a snapshot: opting in to a global or folder variable
  // changes them without an undo step, so restoring a snapshot would drop it.
  edit({
    meta: { actionId: 'variable.changeName', scope },
    description: t('dashboard.edit-actions.variable-name', 'Change variable name'),
    source,
    perform: () => {
      const before = snapshotVariableSetsAlongPath(source);
      source.setState({ name: newValue });
      restoreUnshadowedPredefinedVariables(source);
      dropShadowedPredefinedVariables(source, newValue);
      // Remember the predefined variables the old name freed, so undo hides only those again.
      injected = before.flatMap(({ set, variables }) =>
        set.state.variables
          .filter((variable) => isPredefinedOrigin(variable.state.origin) && !variables.includes(variable))
          .map((variable) => ({ set, variable }))
      );
    },
    undo: () => {
      source.setState({ name: oldValue });
      // Brings back the predefined variables the new name hid. Runs first, because a variable
      // removed below is still stashed and restoring would show it again.
      restoreUnshadowedPredefinedVariables(source);
      for (const { set, variable } of injected) {
        set.setState({ variables: set.state.variables.filter((v) => v !== variable) });
      }
      // The old name hides a predefined variable of that name in its own set, even one opted in after the rename.
      if (source.parent instanceof SceneVariableSet) {
        dropPredefinedVariableNamed(source.parent, oldValue);
      }
    },
  });
}
