import { type SceneVariable, SceneVariableSet } from '@grafana/scenes';

import { DashboardInteractions } from '../../utils/interactions';
import { duplicateElement } from '../element/duplicateElement';

export function duplicateVariable(variable: SceneVariable) {
  const set = variable.parent;
  if (!(set instanceof SceneVariableSet)) {
    return;
  }

  // Both directions work from the current list: opting in to a global or folder variable
  // changes the list without an undo step, so a snapshot from before the duplicate would drop it.
  duplicateElement({
    meta: { actionId: 'variable.duplicate' },
    duplicatedObject: variable,
    source: set,
    cloneState: { name: `${variable.state.name}_copy${set.state.variables.length}` },
    perform: (copy) => set.setState({ variables: [...set.state.variables, copy] }),
    undo: (copy) => set.setState({ variables: set.state.variables.filter((v) => v !== copy) }),
  });

  DashboardInteractions.variableActionButtonClicked('duplicate', { type: variable.state.type });
}
