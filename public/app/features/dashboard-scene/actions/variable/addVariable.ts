import { type SceneVariable, type SceneVariableSet } from '@grafana/scenes';

import { dropPredefinedVariableNamed, restoreUnshadowedPredefinedVariables } from '../../settings/variables/utils';
import { addElement } from '../element/addElement';

interface AddVariableActionHelperProps {
  addedObject: SceneVariable;
  source: SceneVariableSet;
}

export function addVariable({ source, addedObject }: AddVariableActionHelperProps) {
  const name = addedObject.state.name;

  // Both directions work from the current list: opting in to a global or folder variable
  // changes the list without an undo step, so a snapshot from before the add would drop it.
  addElement({
    meta: { actionId: 'variable.add' },
    source,
    addedObject,
    perform() {
      // Stash then drop any predefined of the same name so the local wins live.
      dropPredefinedVariableNamed(source, name);
      source.setState({ variables: [...source.state.variables, addedObject] });
    },
    undo() {
      source.setState({ variables: source.state.variables.filter((v) => v !== addedObject) });
      restoreUnshadowedPredefinedVariables(source);
    },
  });
}
