import { t } from '@grafana/i18n';
import { type SceneVariable, SceneVariableSet } from '@grafana/scenes';

import { edit } from '../utils/edit';

interface ChangeVariableHideValueActionProps {
  source: SceneVariable;
  oldValue: SceneVariable['state']['hide'];
  newValue: SceneVariable['state']['hide'];
}

export function changeVariableHideValue({ source, oldValue, newValue }: ChangeVariableHideValueActionProps) {
  const variableSet = source.parent;
  // Components that show or hide variables subscribe to the set, not the variable. Copies the
  // current list: opting in to a global or folder variable changes it without an undo step.
  const notifyVariableSet = () => {
    if (variableSet instanceof SceneVariableSet) {
      variableSet.setState({ variables: [...variableSet.state.variables] });
    }
  };

  edit({
    meta: { actionId: 'variable.changeDisplay' },
    description: t('dashboard.edit-actions.variable-hide', 'Change variable hide option'),
    source,
    perform: () => {
      source.setState({ hide: newValue });
      notifyVariableSet();
    },
    undo: () => {
      source.setState({ hide: oldValue });
      notifyVariableSet();
    },
  });
}
