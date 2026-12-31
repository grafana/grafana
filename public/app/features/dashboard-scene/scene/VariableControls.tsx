import { css, cx } from '@emotion/css';
import { lazy, Suspense, useCallback, useMemo, useState } from 'react';

import { type GrafanaTheme2, VariableHide } from '@grafana/data';
import { selectors } from '@grafana/e2e-selectors';
import {
  ControlsLabel,
  type ControlsLayout,
  sceneGraph,
  sceneUtils,
  type SceneVariable,
  type SceneVariables,
  SceneVariableSet,
  type SceneVariableState,
  useSceneObjectState,
} from '@grafana/scenes';
import { useElementSelection, useStyles2 } from '@grafana/ui';
import { isFullDashboardEditing } from 'app/features/dashboard-scene/scene/types/dashboard';
import { isDashboardNewLayoutsEnabled } from 'app/features/dashboard/api/utils';

import { duplicateVariable } from '../actions/variable/duplicateVariable';
import { isMovableVariable } from '../actions/variable/moveVariable';
import { removeVariable } from '../actions/variable/removeVariable';
import { isVariableEditable } from '../settings/variables/utils';
import { getPredefinedOrigin } from '../utils/predefinedVariables';
import { getPredefinedDependentNames, removeOptedInPredefinedVariable } from '../utils/removeOptedInPredefinedVariable';
import { filterSectionRepeatLocalVariables } from '../variables/utils';

import { DashboardScene } from './DashboardScene';
import { VariableDescriptionTooltip } from './VariableDescriptionTooltip';
import { EditActionsPopover } from './edit-actions-popover/EditActionsPopover';
import { VariableEditActions } from './edit-actions-popover/VariableEditActions';
import { VARIABLE_MENU_CONTROL_ATTR } from './types/DashboardDropTarget';
import { useVariableDragToMove, VARIABLE_DRAG_HANDLE_CLASS } from './useVariableDragToMove';

// The editor modal only renders after an explicit edit action, so keep the large
// variable editors tree out of the initial dashboard bundle.
const VariableEditorModal = lazy(() =>
  import(/* webpackChunkName: "variable-editor-modal" */ '../settings/variables/editors/VariableEditorModal').then(
    (m) => ({ default: m.VariableEditorModal })
  )
);

export function VariableControls({
  dashboard,
  variablesOverride,
}: {
  dashboard: DashboardScene;
  variablesOverride?: SceneVariable[];
}) {
  const { variables: dashboardVariables } = sceneGraph.getVariables(dashboard)!.useState();
  const dashboardState = dashboard.useState();
  const isEditing = isFullDashboardEditing(dashboardState);
  const dashboardNewLayoutsEnabled = isDashboardNewLayoutsEnabled();
  const isEditingNewLayouts = isEditing && dashboardNewLayoutsEnabled;
  const variables = variablesOverride ?? dashboardVariables;

  const visibleVariables = variables.filter(
    (v: SceneVariable) =>
      v.state.hide !== VariableHide.inControlsMenu &&
      (v.state.hide !== VariableHide.hideVariable || v.UNSAFE_renderAsHidden)
  );

  return (
    <>
      {visibleVariables.length > 0 &&
        visibleVariables.map((variable) => (
          <VariableValueSelectWrapper
            key={variable.state.key}
            variable={variable}
            isEditing={isEditing}
            isEditingNewLayouts={isEditingNewLayouts}
          />
        ))}
    </>
  );
}

interface VariableSelectProps {
  variable: SceneVariable;
  inMenu?: boolean;
  isEditing?: boolean;
  isEditingNewLayouts?: boolean;
}

export function VariableValueSelectWrapper({ variable, inMenu, isEditing, isEditingNewLayouts }: VariableSelectProps) {
  const styles = useStyles2(getStyles);
  const state = useSceneObjectState<SceneVariableState>(variable, { shouldActivateOrKeepAlive: true });
  const { isSelected, isSelectable } = useElementSelection(variable.state.key);
  const isHidden = state.hide === VariableHide.hideVariable;
  const predefinedOrigin = getPredefinedOrigin(state.origin);
  // Snapshot and system variables stay dimmed. Opted-in global and folder variables stay full strength so the value can still be changed.
  const isReadOnlyControl = Boolean(isEditingNewLayouts) && !isVariableEditable(variable) && !predefinedOrigin;
  const onDragPointerDown = useVariableDragToMove(variable);
  const isDraggableLabel = isSelectable && isMovableVariable(variable);

  const onClickEditVariable = useCallback(() => {
    const dashboard = sceneGraph.getAncestor(variable, DashboardScene);
    dashboard.state.sidebar.openElementSettings(variable);
  }, [variable]);

  const [isEditorOpen, setIsEditorOpen] = useState(false);

  const onClickEditVariableQuery = useCallback(() => {
    setIsEditorOpen(true);
  }, []);

  const onClickDeleteVariable = useCallback(() => {
    const set = variable.parent;
    if (set instanceof SceneVariableSet) {
      removeVariable({ source: set, removedObject: variable });
    }
  }, [variable]);

  const onClickDuplicateVariable = useCallback(() => {
    duplicateVariable(variable);
  }, [variable]);

  const onClickRemovePredefined = useCallback(() => {
    void removeOptedInPredefinedVariable(variable);
  }, [variable]);

  const { variables: siblingVariables } = sceneGraph.getVariables(variable).useState();
  const requiredBy = useMemo(
    () => (predefinedOrigin ? getPredefinedDependentNames(variable) : []),
    // siblingVariables: dependents change when the injected set does.
    // eslint-disable-next-line react-hooks/exhaustive-deps
    [variable, predefinedOrigin, siblingVariables]
  );

  const editActions = useMemo(
    () => (
      <VariableEditActions
        variable={variable}
        removeOnly={Boolean(predefinedOrigin)}
        requiredBy={requiredBy}
        onClickEdit={onClickEditVariable}
        onClickEditQuery={onClickEditVariableQuery}
        onClickDuplicate={onClickDuplicateVariable}
        onClickDelete={predefinedOrigin ? onClickRemovePredefined : onClickDeleteVariable}
      />
    ),
    [
      variable,
      predefinedOrigin,
      requiredBy,
      onClickDeleteVariable,
      onClickDuplicateVariable,
      onClickEditVariableQuery,
      onClickEditVariable,
      onClickRemovePredefined,
    ]
  );

  const editorModal = isEditorOpen ? (
    <Suspense fallback={null}>
      <VariableEditorModal variable={variable} onClose={() => setIsEditorOpen(false)} />
    </Suspense>
  ) : null;

  // UNSAFE_renderAsHidden variables (like ScopesVariable) should always render invisibly
  if (isHidden && variable.UNSAFE_renderAsHidden) {
    return <variable.Component model={variable} />;
  }

  if (isHidden && !isEditingNewLayouts) {
    return null;
  }

  // For switch variables in menu, we want to show the switch on the left and the label on the right
  if (inMenu && sceneUtils.isSwitchVariable(variable)) {
    return (
      <>
        {editorModal}
        <EditActionsPopover
          keyboardAccessible
          disabled={!isVariableEditable(variable) && !predefinedOrigin}
          content={editActions}
        >
          <div
            className={cx(
              styles.switchMenuContainer,
              isSelected && 'dashboard-selected-element',
              isSelectable && !isSelected && 'dashboard-selectable-element',
              isReadOnlyControl && styles.readOnlyControl
            )}
            data-testid={selectors.pages.Dashboard.SubMenu.submenuItem}
            data-dashboard-element-key={variable.state.key}
            data-dashboard-element-type="variable"
            {...{ [VARIABLE_MENU_CONTROL_ATTR]: true }}
            onPointerDown={onDragPointerDown}
          >
            <div className={styles.switchControl}>
              <variable.Component model={variable} />
            </div>
            <VariableLabel
              variable={variable}
              layout={'vertical'}
              className={cx(
                isSelectable && styles.labelSelectable,
                isDraggableLabel && cx(styles.labelDraggable, VARIABLE_DRAG_HANDLE_CLASS),
                styles.switchLabel
              )}
            />
          </div>
        </EditActionsPopover>
      </>
    );
  }

  if (inMenu) {
    return (
      <>
        {editorModal}
        <EditActionsPopover
          keyboardAccessible
          disabled={!isVariableEditable(variable) && !predefinedOrigin}
          content={editActions}
        >
          <div
            className={cx(
              styles.verticalContainer,
              isSelected && 'dashboard-selected-element',
              isSelectable && !isSelected && 'dashboard-selectable-element',
              isReadOnlyControl && styles.readOnlyControl
            )}
            data-testid={selectors.pages.Dashboard.SubMenu.submenuItem}
            data-dashboard-element-key={variable.state.key}
            data-dashboard-element-type="variable"
            {...{ [VARIABLE_MENU_CONTROL_ATTR]: true }}
            onPointerDown={onDragPointerDown}
          >
            <VariableLabel
              variable={variable}
              layout={'vertical'}
              className={cx(
                isSelectable && styles.labelSelectable,
                isDraggableLabel && cx(styles.labelDraggable, VARIABLE_DRAG_HANDLE_CLASS)
              )}
            />
            <variable.Component model={variable} />
          </div>
        </EditActionsPopover>
      </>
    );
  }

  return (
    <>
      {editorModal}
      <EditActionsPopover
        keyboardAccessible
        disabled={!isVariableEditable(variable) && !predefinedOrigin}
        content={editActions}
      >
        <div
          className={cx(
            styles.container,
            isSelected && 'dashboard-selected-element',
            isSelectable && !isSelected && 'dashboard-selectable-element',
            isReadOnlyControl && styles.readOnlyControl
          )}
          data-testid={selectors.pages.Dashboard.SubMenu.submenuItem}
          data-dashboard-element-key={variable.state.key}
          data-dashboard-element-type="variable"
          onPointerDown={onDragPointerDown}
        >
          <VariableLabel
            variable={variable}
            className={cx(
              isSelectable && styles.labelSelectable,
              isDraggableLabel && cx(styles.labelDraggable, VARIABLE_DRAG_HANDLE_CLASS),
              styles.label
            )}
          />
          <variable.Component model={variable} />
        </div>
      </EditActionsPopover>
    </>
  );
}

function VariableLabel({
  variable,
  className,
  layout,
}: {
  variable: SceneVariable;
  className?: string;
  layout?: ControlsLayout;
}) {
  const { state } = variable;
  const elementId = sceneUtils.getVariableControlId(state.type, state.key);

  if (variable.state.hide === VariableHide.hideLabel) {
    return null;
  }

  const labelOrName = state.label || state.name;
  const controlsLayout = layout ?? 'horizontal';
  const placement = controlsLayout === 'vertical' ? 'top' : 'bottom';
  const hasDescription = state.description != null && state.description !== '';
  const suffix = hasDescription ? (
    <VariableDescriptionTooltip description={state.description!} placement={placement} />
  ) : undefined;

  return (
    <ControlsLabel
      htmlFor={elementId}
      isLoading={state.loading}
      onCancel={() => variable.onCancel?.()}
      label={labelOrName}
      error={state.error}
      layout={controlsLayout}
      description={undefined}
      suffix={suffix}
      className={className}
    />
  );
}

export function SectionVariableControls({ variableSet }: { variableSet: SceneVariables }) {
  const { variables } = variableSet.useState();
  const styles = useStyles2(getSectionVariableStyles);

  const visibleVariables = filterSectionRepeatLocalVariables(variables, variableSet).filter(
    (v) => v.state.hide !== VariableHide.hideVariable
  );

  if (visibleVariables.length === 0) {
    return null;
  }

  return (
    <div className={styles.sectionVariables}>
      {visibleVariables.map((variable) => (
        <VariableValueSelectWrapper key={variable.state.key} variable={variable} />
      ))}
    </div>
  );
}

const getSectionVariableStyles = (_theme: GrafanaTheme2) => ({
  // Join the section controls row so variables and annotations share one wrapping line.
  sectionVariables: css({
    display: 'contents',
  }),
});

const getStyles = (theme: GrafanaTheme2) => ({
  container: css({
    display: 'inline-flex',
    alignItems: 'center',
    verticalAlign: 'middle',
    // No border for second element (inputs) as label and input border is shared
    '> :nth-child(2)': css({
      borderTopLeftRadius: 'unset',
      borderBottomLeftRadius: 'unset',
    }),
    marginBottom: theme.spacing(1),
    marginRight: theme.spacing(1),
  }),
  verticalContainer: css({
    display: 'flex',
    flexDirection: 'column',
    padding: theme.spacing(1),
  }),
  switchMenuContainer: css({
    display: 'flex',
    alignItems: 'center',
    gap: theme.spacing(1),
    padding: theme.spacing(1),
  }),
  switchControl: css({
    '& > div': {
      border: 'none',
      background: 'transparent',
      paddingRight: theme.spacing(0.5),
      height: theme.spacing(2),
    },
  }),
  switchLabel: css({
    marginTop: 0,
    marginBottom: 0,
  }),
  labelSelectable: css({
    cursor: 'pointer',
  }),
  labelDraggable: css({
    cursor: 'grab',
  }),
  label: css({
    display: 'flex',
    alignItems: 'center',
  }),
  readOnlyControl: css({
    opacity: 0.65,
    cursor: 'default',
    '&:hover': {
      color: 'inherit',
    },
  }),
});
