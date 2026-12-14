import { css } from '@emotion/css';
import { useState } from 'react';

import { type GrafanaTheme2 } from '@grafana/data';
import { selectors } from '@grafana/e2e-selectors';
import { t } from '@grafana/i18n';
import { FlagKeys, getFeatureFlagClient } from '@grafana/runtime/internal';
import { LocalValueVariable, type SceneVariable, SceneVariableSet } from '@grafana/scenes';
import { Button, Field, FieldValidationMessage, RadioButtonGroup, Stack, Text, useStyles2 } from '@grafana/ui';
import { useGetCombinedFolderQuery } from 'app/api/clients/folder/v1beta1/hooks';
import { contextSrv } from 'app/core/services/context_srv';
import { isRootFolderUID } from 'app/features/search/constants';
import { useVariableNameCollisionCheck } from 'app/features/variables-management/useVariableNameCollisionCheck';
import { canManageGlobalVariables } from 'app/features/variables-management/utils';
import { AccessControlAction } from 'app/types/accessControl';

import { isNewDashboard } from '../../../saving/shared';
import { DashboardScene } from '../../../scene/DashboardScene';
import { getPredefinedOrigin } from '../../../utils/predefinedVariables';

import { createScopedVariable } from './createScopedVariable';
import { type VariableCreateScope, useVariableCreateScope } from './variableCreateScope';

function getVariableDashboard(variable: SceneVariable): DashboardScene | undefined {
  const set = variable.parent;
  return set instanceof SceneVariableSet && set.parent instanceof DashboardScene ? set.parent : undefined;
}

/**
 * Whether a new variable can be created as a global or folder variable from the dashboard.
 * Only dashboard-level variables: row and tab variables cannot be opted in to.
 */
export function canCreateScopedVariable(variable: SceneVariable): boolean {
  if (!getFeatureFlagClient().getBooleanValue(FlagKeys.GrafanaDashboardGlobalVariables, true)) {
    return false;
  }
  if (variable instanceof LocalValueVariable || getPredefinedOrigin(variable.state.origin)) {
    return false;
  }
  const dashboard = getVariableDashboard(variable);
  if (!dashboard) {
    return false;
  }
  const { meta } = dashboard.state;
  // The opt-in is written to the dashboard, so the dashboard has to be savable.
  if (!meta.canSave || dashboard.managedResourceCannotBeEdited()) {
    return false;
  }
  if (!contextSrv.hasPermission(AccessControlAction.VariablesCreate)) {
    return false;
  }
  return canManageGlobalVariables() || Boolean(getFolderScopeUid(dashboard));
}

/**
 * A new dashboard's folder is not final until its first save (Save as picks it), and a
 * dashboard in the root folder has none, so neither offers the folder scope.
 */
function getFolderScopeUid(dashboard: DashboardScene): string | undefined {
  const { meta } = dashboard.state;
  return !isNewDashboard(dashboard.state) && !isRootFolderUID(meta.folderUid) ? meta.folderUid : undefined;
}

function useScopedVariableState(variable: SceneVariable) {
  const dashboard = getVariableDashboard(variable);
  const { name, key } = variable.useState();
  const [chosenScope, setScope] = useVariableCreateScope(key);
  const allowGlobal = canManageGlobalVariables();
  const folderUid = dashboard ? getFolderScopeUid(dashboard) : undefined;
  const { data: folder } = useGetCombinedFolderQuery(folderUid);
  // Trust canEdit only once the response is for this folder.
  const folderMatches = Boolean(folderUid && folder?.uid === folderUid);
  const allowFolder = folderMatches && Boolean(folder?.canEdit);
  const folderTitle = folderMatches ? folder?.title : undefined;

  const scope: VariableCreateScope =
    (chosenScope === 'folder' && !allowFolder) || (chosenScope === 'global' && !allowGlobal)
      ? 'dashboard'
      : chosenScope;

  // '' is the global scope; undefined skips the check.
  const checkedFolderUid = scope === 'global' ? '' : scope === 'folder' ? folderUid : undefined;
  const { isChecking, collisionError } = useVariableNameCollisionCheck(name, checkedFolderUid);
  // A folder variable wins over a global one of the same name, so this dashboard would get
  // the folder's variable instead of the new global one.
  const metaFolderUid = dashboard?.state.meta.folderUid;
  const dashboardFolderUid = isRootFolderUID(metaFolderUid) ? undefined : metaFolderUid;
  const { isChecking: isCheckingFolder, collisionError: folderCollisionError } = useVariableNameCollisionCheck(
    name,
    scope === 'global' ? dashboardFolderUid : undefined
  );

  let nameTakenError: string | undefined;
  if (collisionError) {
    nameTakenError =
      scope === 'global'
        ? t('dashboard.sidebar.variable.scope.name-taken-global', 'A global variable named {{name}} already exists', {
            name,
          })
        : t('dashboard.sidebar.variable.scope.name-taken-folder', '{{folder}} already has a variable named {{name}}', {
            folder: folderTitle,
            name,
          });
  } else if (folderCollisionError) {
    nameTakenError = t(
      'dashboard.sidebar.variable.scope.name-taken-in-dashboard-folder',
      'This folder already has a variable named {{name}}, which this dashboard would use instead of a global one',
      { name }
    );
  }

  return {
    scope,
    setScope,
    allowGlobal,
    allowFolder,
    folderTitle,
    isChecking: isChecking || isCheckingFolder,
    nameTakenError,
    name,
  };
}

export function VariableScopeField({ variable }: { variable: SceneVariable }) {
  const { scope, setScope, allowGlobal, allowFolder, folderTitle, nameTakenError } = useScopedVariableState(variable);

  if (!allowGlobal && !allowFolder) {
    return null;
  }

  const options: Array<{ label: string; value: VariableCreateScope; description: string }> = [
    {
      label: t('dashboard.sidebar.variable.scope.dashboard', 'Dashboard'),
      value: 'dashboard',
      description: t('dashboard.sidebar.variable.scope.dashboard-description', 'Only this dashboard uses it'),
    },
  ];
  if (allowFolder) {
    options.push({
      label: t('dashboard.sidebar.variable.scope.folder', 'Folder'),
      value: 'folder',
      description: t('dashboard.sidebar.variable.scope.folder-description', 'Dashboards in {{folder}} can use it', {
        folder: folderTitle,
      }),
    });
  }
  if (allowGlobal) {
    options.push({
      label: t('dashboard.sidebar.variable.scope.global', 'Global'),
      value: 'global',
      description: t('dashboard.sidebar.variable.scope.global-description', 'Any dashboard can use it'),
    });
  }

  return (
    <Field label={t('dashboard.sidebar.variable.scope.label', 'Scope')} noMargin={false}>
      <Stack direction="column" gap={1}>
        {/* A block wrapper keeps the inline-flex group from stretching to the Stack's width. */}
        <div>
          <RadioButtonGroup
            size="sm"
            options={options}
            value={scope}
            onChange={setScope}
            data-testid={selectors.components.PanelEditor.ElementEditPane.variableScope}
          />
        </div>
        {scope === 'folder' && (
          <Text variant="bodySmall" color="secondary">
            {t('dashboard.sidebar.variable.scope.folder-note', 'Saved to {{folder}}.', { folder: folderTitle })}
          </Text>
        )}
        {scope === 'global' && (
          <Text variant="bodySmall" color="secondary">
            {t('dashboard.sidebar.variable.scope.global-note', 'Saved for the whole organization.')}
          </Text>
        )}
        {nameTakenError && <FieldValidationMessage>{nameTakenError}</FieldValidationMessage>}
      </Stack>
    </Field>
  );
}

export function CreateScopedVariableFooter({ variable }: { variable: SceneVariable }) {
  const styles = useStyles2(getStyles);
  const { scope, setScope, isChecking, nameTakenError, name } = useScopedVariableState(variable);
  const [isCreating, setIsCreating] = useState(false);

  if (scope === 'dashboard') {
    return null;
  }

  const onCreate = async () => {
    setIsCreating(true);
    let created = false;
    try {
      created = await createScopedVariable(variable, scope);
    } catch (error) {
      console.error('Failed to create the shared variable', error);
    } finally {
      // On success the variable is gone and this footer has unmounted.
      if (!created) {
        setIsCreating(false);
      }
    }
  };

  return (
    <div className={styles.footer}>
      <Stack direction="column" gap={1}>
        <Stack gap={1} wrap="wrap">
          <Button
            onClick={onCreate}
            disabled={isCreating || isChecking || Boolean(nameTakenError) || !name}
            data-testid={selectors.components.PanelEditor.ElementEditPane.createScopedVariableButton}
          >
            {isCreating
              ? t('dashboard.sidebar.variable.scope.creating', 'Creating...')
              : scope === 'folder'
                ? t('dashboard.sidebar.variable.scope.create-folder', 'Create folder variable')
                : t('dashboard.sidebar.variable.scope.create-global', 'Create global variable')}
          </Button>
          <Button variant="secondary" fill="outline" disabled={isCreating} onClick={() => setScope('dashboard')}>
            {t('dashboard.sidebar.variable.scope.keep-on-dashboard', 'Keep on this dashboard')}
          </Button>
        </Stack>
        <Text variant="bodySmall" color="secondary">
          {t(
            'dashboard.sidebar.variable.scope.create-description',
            'Creates the variable now. Save the dashboard to keep it opted in here.'
          )}
        </Text>
      </Stack>
    </div>
  );
}

function getStyles(theme: GrafanaTheme2) {
  return {
    footer: css({
      padding: theme.spacing(2),
      borderTop: `1px solid ${theme.colors.border.weak}`,
      background: theme.colors.background.primary,
    }),
  };
}
