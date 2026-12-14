import { useMemo, type JSX } from 'react';

import { t, Trans } from '@grafana/i18n';
import { locationService } from '@grafana/runtime';
import { useFlagGrafanaDashboardSidebarExplicitOpen } from '@grafana/runtime/internal';
import { type VizPanel } from '@grafana/scenes';
import { Text, useStyles2, useTheme2 } from '@grafana/ui';

import { duplicatePanel } from '../../actions/layout/duplicatePanel';
import { removePanel, removePanels } from '../../actions/layout/removePanels';
import { usePanelQuickEditsRequested } from '../../quick-edits/panelQuickEditsView';
import { getRenderedInstanceCount, isRepeatCloneOrChildOf } from '../../utils/clone';
import { DashboardInteractions } from '../../utils/interactions';
import { getPanelIdForVizPanel } from '../../utils/utils-panels';
import { getDashboardMode } from '../dashboardModes';
import { useGroupSelection } from '../layouts-shared/GroupSelectedActions';
import { useSelectedPanelsFor, useSelectionCountFor } from '../layouts-shared/useIsMultiSelection';
import { type EditActionSource } from '../types/EditableDashboardElement';
import { getDashboardSceneLike } from '../types/dashboard';

import {
  CopyActionButton,
  DeleteActionButton,
  DuplicateActionButton,
  EditActionButton,
  getActionStyles,
  GroupActionButton,
  SettingsActionButton,
} from './EditActions';
import { useEditActionsLayout } from './EditActionsLayoutContext';
import { EditActionsPopover, useHoverPopoverSupported } from './EditActionsPopover';
import { PanelActionsWithQuickEdits, useAnswerQuickEditsShortcut, useOffersQuickEdits } from './PanelQuickEditActions';

export function PanelEditActionsWrapper({ panel, children }: { panel: VizPanel; children: JSX.Element }) {
  const theme = useTheme2();
  // Repeat clones are selected through their source panel, so the selection never holds a clone key.
  const selectionCount = useSelectionCountFor(panel.state.repeatSourceKey ?? panel.state.key);
  const isPopoverSupported = useHoverPopoverSupported();
  const sidebarExplicitOpen = useFlagGrafanaDashboardSidebarExplicitOpen();
  const { getPortalRoot, getSidebarShiftPadding } = useEditActionsLayout();
  const isQuickEditsRequested = usePanelQuickEditsRequested(panel);

  // Branching stays on the selected element count so a lone repeat keeps the single panel actions.
  const editActions = useMemo(
    () => (selectionCount > 1 ? <PanelEditActionsBulk panel={panel} /> : <PanelEditActionsSingle panel={panel} />),
    [panel, selectionCount]
  );

  return (
    <EditActionsPopover
      keyboardAccessible
      content={editActions}
      disabled={!sidebarExplicitOpen && !isPopoverSupported}
      placement="top-end"
      portalRoot={getPortalRoot}
      zIndex={theme.zIndex.dropdown}
      shiftPadding={getSidebarShiftPadding}
      openRequested={isQuickEditsRequested}
    >
      {children}
    </EditActionsPopover>
  );
}

export function PanelEditActionsSingle({ panel }: { panel: VizPanel }) {
  const styles = useStyles2(getActionStyles);
  const isRepeated = isRepeatCloneOrChildOf(panel);
  const offersQuickEdits = useOffersQuickEdits(panel);
  useAnswerQuickEditsShortcut(panel, offersQuickEdits);

  const onClickEdit = () => {
    DashboardInteractions.panelActionClicked(
      'settings',
      getPanelIdForVizPanel(panel),
      'edit_popover',
      panel.state.pluginId
    );
    getDashboardSceneLike(panel).state.sidebar.openElementSettings(panel);
  };

  const onClickEditVisualization = () => {
    const panelId = getPanelIdForVizPanel(panel);
    DashboardInteractions.panelActionClicked('configure', panelId, 'edit_popover', panel.state.pluginId);
    locationService.partial({ editPanel: panelId });
  };

  const onClickCopy = () => {
    const panelId = getPanelIdForVizPanel(panel);
    DashboardInteractions.panelActionClicked('copy', panelId, 'edit_popover', panel.state.pluginId);
    getDashboardSceneLike(panel).copyPanel(panel);
  };

  const onClickDuplicate = () => {
    const panelId = getPanelIdForVizPanel(panel);
    DashboardInteractions.panelActionClicked('duplicate', panelId, 'edit_popover', panel.state.pluginId);
    duplicatePanel(panel);
  };

  const onClickDelete = () => {
    removePanel(panel, 'edit_popover');
    // Same element type name the sidebar reports, so removals stay comparable across both surfaces.
    DashboardInteractions.trackDeleteDashboardElement('panel', 'edit_popover');
  };

  const actions = (
    <>
      <EditActionButton
        onClick={onClickEditVisualization}
        tooltip={t('dashboard-scene.panel-edit-actions.tooltip-edit-panel-visualization', 'Edit visualization')}
      />
      <SettingsActionButton
        onClick={onClickEdit}
        tooltip={t('dashboard-scene.panel-edit-actions.tooltip-panel-settings', 'Panel settings')}
      />
      <div className={styles.actionsDivider} />
      <CopyActionButton
        onClick={onClickCopy}
        disabled={isRepeated}
        disabledTooltip={t(
          'dashboard-scene.control-edit-actions.copied-tooltip-disabled',
          "Repeated panels can't be copied individually"
        )}
      />
      <DuplicateActionButton
        onClick={onClickDuplicate}
        disabled={isRepeated}
        disabledTooltip={t(
          'dashboard-scene.control-edit-actions.duplicate-tooltip-disabled',
          "Repeated panels can't be duplicated individually"
        )}
      />
      <DeleteActionButton
        title={t('dashboard.sidebar.viz-panel.delete-panel-title', 'Delete panel?')}
        text={t(
          'dashboard.sidebar.viz-panel.delete-panel-text',
          'Deleting this panel will also remove all queries. Are you sure you want to continue?'
        )}
        yesText={t('dashboard.sidebar.viz-panel.delete-panel-yes', 'Delete')}
        onConfirm={onClickDelete}
        disabled={isRepeated}
        disabledTooltip={t(
          'dashboard-scene.control-edit-actions.delete-tooltip-disabled',
          "Repeated panels can't be deleted individually"
        )}
      />
    </>
  );

  if (!offersQuickEdits) {
    return actions;
  }
  return <PanelActionsWithQuickEdits panel={panel}>{actions}</PanelActionsWithQuickEdits>;
}

export function PanelEditActionsBulk({
  panel,
  source = 'edit_popover',
}: {
  panel: VizPanel;
  source?: EditActionSource;
}) {
  const styles = useStyles2(getActionStyles);

  const panels = useSelectedPanelsFor(panel);
  const panelCount = panels.reduce((total, panel) => total + getRenderedInstanceCount(panel), 0);
  const { rowGrouping, tabGrouping, group } = useGroupSelection(panels, source);
  useAnswerQuickEditsShortcut(panel, false);

  const onClickDelete = () => {
    const dashboard = getDashboardSceneLike(panel);
    // The panel actions popover shows in every dashboard mode, so its clicks report the mode they were made in.
    removePanels(
      dashboard,
      panels,
      source,
      source === 'actions_popover' ? getDashboardMode(dashboard.state) : undefined
    );
  };

  return (
    <>
      <Text element="p" variant="bodySmall" color="secondary">
        <Trans
          i18nKey="dashboard-scene.panel-edit-actions.panels-selected"
          count={panelCount}
          tOptions={{
            defaultValue_one: '{{count}} panel selected',
            defaultValue_other: '{{count}} panels selected',
          }}
        >
          {'{{count}}'} panels selected
        </Trans>
      </Text>
      <div className={styles.actionsDivider} />
      <GroupActionButton
        icon="list-ul"
        label={t('dashboard.sidebar.group.into-row', 'Group into row')}
        disabled={!rowGrouping.enabled}
        tooltip={!rowGrouping.enabled ? rowGrouping.reason : undefined}
        onClick={() => group('row')}
      />
      <GroupActionButton
        icon="layers"
        label={t('dashboard.sidebar.group.into-tab', 'Group into tab')}
        disabled={!tabGrouping.enabled}
        tooltip={!tabGrouping.enabled ? tabGrouping.reason : undefined}
        onClick={() => group('tab')}
      />
      <div className={styles.actionsDivider} />
      <DeleteActionButton
        title={t('dashboard.sidebar.elements.multiple-panels', 'Multiple panels')}
        text={t(
          'dashboard.sidebar.elements.multiple-panels-delete-text',
          'Are you sure you want to delete these panels? All queries will be removed.'
        )}
        yesText={t('dashboard.sidebar.viz-panel.delete-panel-yes', 'Delete')}
        onConfirm={onClickDelete}
      />
    </>
  );
}
