import { t } from '@grafana/i18n';
import { sceneGraph, type SceneVariable, SceneVariableSet } from '@grafana/scenes';
import { dashboardAPIv2beta1 } from 'app/api/clients/dashboard/v2beta1';
import { createErrorNotification } from 'app/core/copy/appNotification';
import { notifyApp } from 'app/core/reducers/appNotification';
import { isRootFolderUID } from 'app/features/search/constants';
import { invalidateAfterVariableMutation } from 'app/features/variables-management/cache';
import { buildVariableResource } from 'app/features/variables-management/utils';
import { dispatch } from 'app/store/store';

import { edit } from '../../../actions/utils/edit';
import { type DashboardSceneLike, isDashboardSceneLike } from '../../../scene/types/dashboard';
import { sceneVariablesSetToSchemaV2Variables } from '../../../serialization/sceneVariablesSetToSchemaV2Variables';
import { toggleSelectionName, withDependenciesSelected } from '../../../utils/crossDashboardVariablesSelection';
import { DashboardInteractions } from '../../../utils/interactions';
import {
  type CrossDashboardVariablesHost,
  parseUseCrossDashboardVariablesFromHost,
  persistUseCrossDashboardVariables,
} from '../../../utils/persistUseCrossDashboardVariables';
import { fetchPredefinedVariables, getPredefinedOrigin, isPredefinedOrigin } from '../../../utils/predefinedVariables';
import { dropPredefinedVariableNamed, restoreUnshadowedPredefinedVariables } from '../utils';

import { clearVariableCreateScope, setCreatingScopedVariable } from './variableCreateScope';

type SharedScope = 'folder' | 'global';

// A structural type rather than DashboardScene, which this module must not import (circular dependency).
export type ScopedVariableDashboard = DashboardSceneLike &
  CrossDashboardVariablesHost & {
    managedResourceCannotBeEdited: () => boolean;
  };

function isScopedVariableDashboard(obj: unknown): obj is ScopedVariableDashboard {
  return (
    isDashboardSceneLike(obj) &&
    'managedResourceCannotBeEdited' in obj &&
    'refreshPredefinedVariables' in obj &&
    'serializer' in obj
  );
}

/** The dashboard, when the variable is a dashboard-level variable (not a row or tab one). */
export function getScopedVariableDashboard(variable: SceneVariable): ScopedVariableDashboard | undefined {
  const set = variable.parent;
  const owner = set instanceof SceneVariableSet ? set.parent : undefined;
  return isScopedVariableDashboard(owner) ? owner : undefined;
}

/**
 * Turns a dashboard variable that is still being created into a global or folder variable:
 * creates the Variable resource from the variable's current settings, removes the dashboard
 * copy (it would shadow the shared one), and opts this dashboard in to the new variable.
 *
 * The resource is written now. The opt-in is part of the dashboard and is kept on save, so
 * discarding the dashboard brings back the dashboard copy and leaves the shared variable in place.
 */
export async function createScopedVariable(variable: SceneVariable, scope: SharedScope): Promise<boolean> {
  const key = variable.state.key;
  setCreatingScopedVariable(key, true);
  try {
    return await runCreateScopedVariable(variable, scope);
  } finally {
    setCreatingScopedVariable(key, false);
  }
}

async function runCreateScopedVariable(variable: SceneVariable, scope: SharedScope): Promise<boolean> {
  const set = variable.parent;
  const dashboard = getScopedVariableDashboard(variable);
  if (!(set instanceof SceneVariableSet) || !dashboard) {
    return false;
  }

  // The root folder ('' or 'general') has no folder scope.
  const metaFolderUid = dashboard.state.meta.folderUid;
  const folderUid = isRootFolderUID(metaFolderUid) ? undefined : metaFolderUid;
  if (scope === 'folder' && !folderUid) {
    return false;
  }

  const kind = serializeVariable(variable);
  if (!kind?.spec.name) {
    return false;
  }
  const name = kind.spec.name;
  const sentDefinition = getDefinition(kind);

  try {
    // The endpoint reports success and failure itself.
    await dispatch(
      dashboardAPIv2beta1.endpoints.createVariable.initiate({
        variable: buildVariableResource(kind, scope === 'folder' ? folderUid : undefined),
      })
    ).unwrap();
  } catch {
    return false;
  }

  invalidateAfterVariableMutation();
  // The name is taken in this scope now, so creating again would fail.
  clearVariableCreateScope(variable.state.key);

  // Keep the dashboard copy unless the new variable will replace it. The list can fail to load,
  // and a folder variable of the same name hides a new global one.
  const candidates = await fetchPredefinedVariables(folderUid);
  const willBeInjected = candidates?.some(
    (candidate) => candidate.spec.name === name && getPredefinedOrigin(candidate.spec.origin)?.type === scope
  );
  if (!candidates || !willBeInjected) {
    dispatch(
      notifyApp(
        createErrorNotification(
          t(
            'dashboard.sidebar.variable.scope.not-added',
            'Created {{name}}, but it could not be added to this dashboard. The dashboard keeps its own copy.',
            { name }
          )
        )
      )
    );
    return false;
  }

  // The editor stays usable while the request runs. If the variable was edited, deleted or its
  // add was undone in the meantime, removing it now would lose that change. Discarding the
  // dashboard swaps in a new variable set, and the old one still holds the variable.
  const current = serializeVariable(variable);
  const isStillDraft =
    dashboard.state.isEditing &&
    sceneGraph.getVariables(dashboard) === set &&
    set.state.variables.includes(variable) &&
    current !== undefined &&
    getDefinition(current) === sentDefinition;
  if (!isStillDraft) {
    dispatch(
      notifyApp(
        createErrorNotification(
          t(
            'dashboard.sidebar.variable.scope.changed-while-creating',
            'Created {{name}}, but the variable changed while it was being created, so this dashboard was not opted in to it.',
            { name }
          )
        )
      )
    );
    return false;
  }

  removeDashboardCopy(set, variable, scope);

  const localVariableNames = sceneGraph
    .getVariables(dashboard)
    .state.variables.filter((v) => !isPredefinedOrigin(v.state.origin))
    .map((v) => v.state.name);
  // From here to the opt-in write there is no await, so overlapping creates cannot read the
  // same selection and drop each other's names.
  const selection = parseUseCrossDashboardVariablesFromHost(dashboard) ?? { global: 'none', folder: 'none' };
  // allNamesInScope is only read when unchecking. Pinning keeps a shared data source variable
  // that the new one points at selected.
  const next = withDependenciesSelected(
    toggleSelectionName(selection, scope, name, true, []),
    candidates,
    localVariableNames
  );
  await persistUseCrossDashboardVariables(dashboard, next);

  DashboardInteractions.scopedVariableCreated({ scope, type: variable.state.type });

  const injected = sceneGraph
    .getVariables(dashboard)
    .state.variables.find((v) => v.state.name === name && getPredefinedOrigin(v.state.origin)?.type === scope);
  if (injected) {
    dashboard.state.sidebar.selectObject(injected);
  }

  return true;
}

/**
 * Undo brings back the dashboard copy, which wins over the shared variable by name; the
 * shared variable and the opt-in stay. Both directions work from the current variable list,
 * since the shared variable is injected after this action is recorded.
 */
function removeDashboardCopy(set: SceneVariableSet, variable: SceneVariable, scope: SharedScope) {
  const index = set.state.variables.indexOf(variable);
  const name = variable.state.name;

  edit({
    meta: { actionId: 'variable.createScoped', scope },
    description:
      scope === 'folder'
        ? t('dashboard.edit-actions.variable-create-folder', 'Create folder variable')
        : t('dashboard.edit-actions.variable-create-global', 'Create global variable'),
    source: set,
    removedObject: variable,
    perform() {
      set.setState({ variables: set.state.variables.filter((v) => v !== variable) });
      // Re-injects a shared variable of this name that the dashboard copy was hiding.
      restoreUnshadowedPredefinedVariables(set);
    },
    undo() {
      dropPredefinedVariableNamed(set, name);
      const variables = [...set.state.variables];
      variables.splice(Math.min(index, variables.length), 0, variable);
      set.setState({ variables });
    },
  });
}

// A clone keeps the live variable's parent intact.
function serializeVariable(variable: SceneVariable) {
  const [kind] = sceneVariablesSetToSchemaV2Variables(new SceneVariableSet({ variables: [variable.clone()] }), true);
  return kind;
}

/** The variable's definition without its selected value and loaded options, which change as options load. */
function getDefinition(kind: NonNullable<ReturnType<typeof serializeVariable>>): string {
  const definition = Object.fromEntries(
    Object.entries(kind.spec).filter(([field]) => field !== 'current' && field !== 'options')
  );
  return JSON.stringify({ kind: kind.kind, spec: definition });
}
