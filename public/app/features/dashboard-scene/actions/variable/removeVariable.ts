import { type SceneVariable, type SceneVariableSet } from '@grafana/scenes';

import { dropPredefinedVariableNamed, restoreUnshadowedPredefinedVariables } from '../../settings/variables/utils';
import { DashboardInteractions } from '../../utils/interactions';
import { removeElement } from '../element/removeElement';

interface RemoveVariableActionHelperProps {
  removedObject: SceneVariable;
  source: SceneVariableSet;
}

export function removeVariable({ source, removedObject }: RemoveVariableActionHelperProps) {
  let nextVariable: SceneVariable | undefined;

  // Both directions work from the current list: opting in to a global or folder variable
  // changes the list without an undo step, so a snapshot from before the remove would drop it.
  removeElement({
    meta: { actionId: 'variable.remove' },
    source,
    removedObject,
    perform() {
      const variables = source.state.variables;
      nextVariable = variables[variables.indexOf(removedObject) + 1];
      source.setState({ variables: variables.filter((v) => v !== removedObject) });
      // Local no longer shadows — re-inject any stashed predefined of the freed name.
      restoreUnshadowedPredefinedVariables(source);
    },
    undo() {
      const variables = [...source.state.variables];
      const index = nextVariable ? variables.indexOf(nextVariable) : -1;
      variables.splice(index === -1 ? variables.length : index, 0, removedObject);
      source.setState({ variables });
      // The local shadows again: stash and drop a predefined of its name.
      dropPredefinedVariableNamed(source, removedObject.state.name);
    },
  });

  DashboardInteractions.variableActionButtonClicked('delete', { type: removedObject.state.type });
}
