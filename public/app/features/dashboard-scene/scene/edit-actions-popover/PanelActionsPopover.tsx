import { css, cx } from '@emotion/css';
import { type JSX, useCallback, useContext, useEffect, useMemo, useState, useSyncExternalStore } from 'react';
import { useAsync } from 'react-use';

import { type GrafanaTheme2 } from '@grafana/data';
import { selectors } from '@grafana/e2e-selectors';
import { t } from '@grafana/i18n';
import { locationService } from '@grafana/runtime';
import { useFlagGrafanaPanelActionsPopover } from '@grafana/runtime/internal';
import { type VizPanel, type VizPanelMenu } from '@grafana/scenes';
import { Dropdown, ElementSelectionContext, Icon, IconButton, Tooltip, useStyles2, useTheme2 } from '@grafana/ui';
import { getFocusStyles, PanelChromeHeaderControlsContext } from '@grafana/ui/internal';
import { playlistSrv } from 'app/features/playlist/PlaylistSrv';

import { useComposerHoldsBody } from '../../composer/useComposerHoldsBody';
import { useComposerPaused } from '../../composer/useComposerPaused';
import { isRepeatCloneOrChildOf } from '../../utils/clone';
import { DashboardInteractions } from '../../utils/interactions';
import { useIsMobileEditDeprecated } from '../../utils/mobileEditDeprecation';
import { tryGetExploreUrlForPanel } from '../../utils/urlBuilders';
import { getPanelIdForVizPanel } from '../../utils/utils-panels';
import { type DashboardScene } from '../DashboardScene';
import { VizPanelHeaderActions } from '../VizPanelHeaderActions';
import {
  canManuallyEditDashboard,
  dashboardModesEnabled,
  getDashboardMode,
  isViewingDashboard,
} from '../dashboardModes';
import { useSelectionCountFor } from '../layouts-shared/useIsMultiSelection';
import { PanelGroupByPicker } from '../panel-actions/PanelGroupByAction/PanelGroupByAction';
import { canDuplicateOrRemovePanels, isDashboardScene, isFullDashboardEditing } from '../types/dashboard';

import { DeleteActionButton, DuplicateActionButton, getActionStyles } from './EditActions';
import { useEditActionsLayout } from './EditActionsLayoutContext';
import { EditActionsPopover } from './EditActionsPopover';
import {
  PanelActionsOverlayProvider,
  usePanelActionsOverlayOpenChange,
  usePanelActionsOverlays,
} from './PanelActionsOverlayContext';
import { PanelEditActionsBulk, PanelEditActionsWrapper } from './PanelEditActions';
import { PanelActionsWithQuickEdits, useOffersQuickEdits } from './PanelQuickEditActions';

type PanelActionItem = 'view' | 'restore' | 'edit' | 'explore' | 'settings' | 'duplicate' | 'delete' | 'more_actions';

/**
 * Wraps a dashboard panel with its hover actions: the panel actions popover when `grafana.panelActionsPopover`
 * is on, otherwise the edit-mode-only panel edit actions.
 */
export function PanelActionsWrapper({ panel, children }: { panel: VizPanel; children: JSX.Element }) {
  const isActionsPopoverEnabled = useFlagGrafanaPanelActionsPopover();
  const root = getDashboardScene(panel);

  if (!isActionsPopoverEnabled || !root) {
    return <PanelEditActionsWrapper panel={panel}>{children}</PanelEditActionsWrapper>;
  }

  return (
    <PanelActionsPopoverWrapper panel={panel} dashboard={root}>
      {children}
    </PanelActionsPopoverWrapper>
  );
}

/**
 * Whether the panel gets the panel actions popover while `grafana.panelActionsPopover` is on. Public dashboards have
 * no panel menu and embedded dashboards only offer Explore, so they keep the panel header, and no "Restore size".
 */
export function hasPanelActionsPopover(panel: VizPanel): boolean {
  const root = getDashboardScene(panel);
  return Boolean(root && panel.state.menu && !root.state.meta.isEmbedded);
}

/**
 * The panel's dashboard, checked without importing DashboardScene at runtime: the panel renderers import this file,
 * and DashboardScene imports them, so a runtime import would add an import cycle.
 */
function getDashboardScene(panel: VizPanel): DashboardScene | undefined {
  const root = panel.getRoot();
  return isDashboardScene(root) ? root : undefined;
}

function PanelActionsPopoverWrapper({
  panel,
  dashboard,
  children,
}: {
  panel: VizPanel;
  dashboard: DashboardScene;
  children: JSX.Element;
}) {
  const theme = useTheme2();
  const { getPortalRoot, getSidebarShiftPadding } = useEditActionsLayout();
  const { viewPanel } = dashboard.useState();
  const { menu } = panel.useState();
  const [hoverSlot, setHoverSlot] = useState<HTMLElement | null>(null);
  const [dragHandleSlot, setDragHandleSlot] = useState<HTMLElement | null>(null);
  const { hasOpenOverlay, setOverlayOpen } = usePanelActionsOverlays();
  // Read in the same render as the menu closing, so opening the picker from the menu never lets the popover close.
  const isGroupByPickerOpen = useIsGroupByPickerOpen(panel);
  // In Composer the panel actions work only with the Pointer tool, between turns and captures. Otherwise the overlay
  // takes presses on them, so they are hidden rather than shown unresponsive, which also closes what they opened.
  const isHeldByComposer = useComposerHoldsBody(dashboard);

  const isExpanded = Boolean(viewPanel);
  const headerControls = useMemo(
    () => ({ external: true, hoverSlot, dragHandleSlot, hideDragHandle: isExpanded }),
    [hoverSlot, dragHandleSlot, isExpanded]
  );

  if (!menu || !hasPanelActionsPopover(panel)) {
    return children;
  }

  return (
    <PanelActionsOverlayProvider value={setOverlayOpen}>
      <PanelChromeHeaderControlsContext.Provider value={headerControls}>
        <EditActionsPopover
          content={
            <PanelActions
              panel={panel}
              dashboard={dashboard}
              menu={menu}
              hoverSlot={hoverSlot}
              dragHandleSlot={dragHandleSlot}
              onHoverSlotChange={setHoverSlot}
              onDragHandleSlotChange={setDragHandleSlot}
            />
          }
          disabled={isHeldByComposer}
          showOutsideEditMode
          keyboardAccessible
          openOnTap
          keepOpen={hasOpenOverlay || isGroupByPickerOpen}
          placement="top-end"
          portalRoot={getPortalRoot}
          zIndex={theme.zIndex.dropdown}
          shiftPadding={getSidebarShiftPadding}
          ariaLabel={t('dashboard-scene.panel-actions-popover.aria-label', 'Panel actions')}
        >
          {children}
        </EditActionsPopover>
      </PanelChromeHeaderControlsContext.Provider>
    </PanelActionsOverlayProvider>
  );
}

interface PanelActionsProps {
  panel: VizPanel;
  dashboard: DashboardScene;
  menu: VizPanelMenu;
  hoverSlot: HTMLElement | null;
  dragHandleSlot: HTMLElement | null;
  onHoverSlotChange: (element: HTMLElement | null) => void;
  onDragHandleSlotChange: (element: HTMLElement | null) => void;
}

function PanelActions({
  panel,
  dashboard,
  menu,
  hoverSlot,
  dragHandleSlot,
  onHoverSlotChange,
  onDragHandleSlotChange,
}: PanelActionsProps) {
  const onMenuOpenChange = usePanelActionsOverlayOpenChange();
  const [moreActionsAnchor, setMoreActionsAnchor] = useState<HTMLElement | null>(null);
  const isGroupByPickerOpen = useIsGroupByPickerOpen(panel);
  const headerActions = getHeaderActions(panel);

  // A picker left open when the popover closes would otherwise reappear the next time it opens.
  useEffect(() => () => headerActions?.closeGroupByPicker(), [headerActions]);
  const styles = useStyles2(getStyles);
  const actionStyles = useStyles2(getActionStyles);
  const dashboardState = dashboard.useState();
  const { viewPanel, editable } = dashboardState;
  const isEditing = isFullDashboardEditing(dashboardState);
  const isComposerBusy = useComposerPaused(dashboard);
  const { hoverHeader, title } = panel.useState();
  const isSelectionEnabled = Boolean(useContext(ElementSelectionContext)?.enabled);
  const hasHoverSlotItems = useHasVisibleItems(hoverSlot);
  const hasDragHandle = useHasVisibleItems(dragHandleSlot);
  // Repeat clones are selected through their source panel, so the selection never holds a clone key.
  const selectionCount = useSelectionCountFor(panel.state.repeatSourceKey ?? panel.state.key);

  const isExpanded = Boolean(viewPanel);
  const isRepeat = isRepeatCloneOrChildOf(panel);
  // Like isEditEntryBlocked, which the panel menu checks: on small screens, editing can't be started from here.
  const isEditEntryBlocked = useIsMobileEditDeprecated() && !isEditing;
  // Like the panel menu: no Edit in composer mode, where hand edits are limited to Duplicate and Remove over Editing.
  const canEdit =
    (canManuallyEditDashboard(dashboardState) || isViewingDashboard(dashboardState)) &&
    dashboard.canEditDashboard() &&
    Boolean(editable) &&
    !isEditEntryBlocked;
  const { isPlaying } = playlistSrv.useState();
  // A playlist hides the toolbar's Edit, so a quick edit shouldn't start an edit session either.
  const offersQuickEdits = useOffersQuickEdits(panel, dashboardState) && (isEditing || (canEdit && !isPlaying));
  // Repeated panels still show Edit and the layout actions, disabled, so their tooltips explain why.
  const showsLayoutActions = canDuplicateOrRemovePanels(dashboardState) && !isComposerBusy;
  const panelId = getPanelIdForVizPanel(panel);
  const titleText = panel.interpolate(title, undefined, 'text');

  const exploreUrl = useAsync(
    async () => (isEditing ? undefined : tryGetExploreUrlForPanel(panel)),
    [panel, isEditing]
  ).value;

  const canExplore = !isEditing && Boolean(exploreUrl);
  const canOpenSettings = Boolean(isEditing) && isSelectionEnabled;
  const showsHoverSlotItems = Boolean(hoverHeader) && hasHoverSlotItems;
  const showsPanelActions = canEdit || canExplore || canOpenSettings;

  const report = useCallback(
    (item: PanelActionItem) =>
      DashboardInteractions.panelActionClicked(
        item,
        panelId,
        'actions_popover',
        panel.state.pluginId,
        getDashboardMode(dashboard.state)
      ),
    [panel, panelId, dashboard]
  );

  const onToggleExpand = () => {
    if (isExpanded) {
      report('restore');
      locationService.partial({ viewPanel: undefined });
    } else {
      report('view');
      locationService.partial({ viewPanel: panel.getPathId(), editPanel: undefined });
    }
  };

  const onEdit = () => {
    // Reported before the switch, so the click carries the mode it was made in.
    report('edit');
    if (dashboardModesEnabled() && isViewingDashboard(dashboard.state)) {
      dashboard.setDashboardMode('edit', 'panel_actions_popover');
    }
    locationService.partial({ editPanel: panelId, viewPanel: undefined });
  };

  const onSettings = () => {
    report('settings');
    dashboard.state.sidebar.openElementSettings(panel);
  };

  const onRemove = () => {
    report('delete');
    // Same element type name the sidebar and the panel edit actions report, so removals stay comparable across them.
    DashboardInteractions.trackDeleteDashboardElement('panel', 'actions_popover');
    if (isExpanded) {
      locationService.partial({ viewPanel: undefined });
    }
    dashboard.removePanel(panel);
  };

  const onMenuVisibleChange = (isVisible: boolean) => {
    onMenuOpenChange(isVisible);
    if (isVisible) {
      report('more_actions');
    }
  };

  // Like the panel edit actions: hovering one of several selected panels offers the actions for the whole selection.
  // The header items and drag handle of an untitled panel still need their slots.
  if (isEditing && isSelectionEnabled && selectionCount > 1) {
    return (
      <>
        {hoverHeader && <div ref={onHoverSlotChange} className={styles.headerSlot} />}
        {showsHoverSlotItems && <ActionsSeparator />}
        <PanelEditActionsBulk panel={panel} source="actions_popover" />
        {hoverHeader && hasDragHandle && <ActionsSeparator className={styles.dragHandleSeparator} />}
        {hoverHeader && <div ref={onDragHandleSlotChange} className={styles.headerSlot} />}
      </>
    );
  }

  const actions = (
    <>
      {hoverHeader && <div ref={onHoverSlotChange} className={styles.headerSlot} />}

      {showsHoverSlotItems && showsPanelActions && <ActionsSeparator />}

      {canEdit && (
        <IconButton
          name="pen"
          size="md"
          className={actionStyles.action}
          tooltip={
            isRepeat
              ? t(
                  'dashboard-scene.panel-actions-popover.edit-tooltip-disabled',
                  "Repeated panels can't be edited individually"
                )
              : t('dashboard-scene.panel-actions-popover.edit', 'Edit visualization (e)')
          }
          tooltipPlacement="top"
          onClick={onEdit}
          disabled={isRepeat}
        />
      )}

      {canExplore && exploreUrl && (
        <ExploreLink
          href={exploreUrl}
          label={t('dashboard-scene.panel-actions-popover.explore', 'Explore (p x)')}
          onClick={() => report('explore')}
        />
      )}

      {canOpenSettings && (
        <IconButton
          name="cog"
          size="md"
          className={actionStyles.action}
          tooltip={t('dashboard-scene.panel-actions-popover.settings', 'Panel settings')}
          tooltipPlacement="top"
          onClick={onSettings}
        />
      )}

      {showsLayoutActions && (
        <>
          {(showsHoverSlotItems || showsPanelActions) && <ActionsSeparator />}
          <DuplicateActionButton
            onClick={() => {
              report('duplicate');
              dashboard.duplicatePanel(panel);
            }}
            disabled={isRepeat}
            disabledTooltip={t(
              'dashboard-scene.control-edit-actions.duplicate-tooltip-disabled',
              "Repeated panels can't be duplicated individually"
            )}
          />
          <DeleteActionButton
            title={t('dashboard-scene.on-remove-panel.title.remove-panel', 'Remove panel')}
            text={t('dashboard-scene.on-remove-panel.text.remove-panel', 'Are you sure you want to remove this panel?')}
            yesText={t('dashboard-scene.panel-actions-popover.remove-confirm', 'Remove')}
            tooltip={isRepeat ? undefined : t('dashboard-scene.panel-actions-popover.remove', 'Remove (p r)')}
            onConfirm={onRemove}
            disabled={isRepeat}
            disabledTooltip={t(
              'dashboard-scene.panel-actions-popover.remove-tooltip-disabled',
              "Repeated panels can't be removed individually"
            )}
          />
        </>
      )}

      {(showsHoverSlotItems || showsPanelActions || showsLayoutActions) && <ActionsSeparator />}

      {hoverHeader && <div ref={onDragHandleSlotChange} className={styles.headerSlot} />}

      <IconButton
        name={isExpanded ? 'compress-alt' : 'expand-alt'}
        size="md"
        className={actionStyles.action}
        tooltip={
          isExpanded
            ? t('dashboard-scene.panel-actions-popover.restore-size', 'Restore size (v)')
            : t('dashboard-scene.panel-actions-popover.expand', 'Expand (v)')
        }
        tooltipPlacement="top"
        onClick={onToggleExpand}
      />

      <span ref={setMoreActionsAnchor} className={styles.moreActions}>
        <Dropdown
          overlay={() => <menu.Component model={menu} />}
          placement="bottom-end"
          onVisibleChange={onMenuVisibleChange}
        >
          <IconButton
            name="ellipsis-v"
            size="md"
            className={actionStyles.action}
            tooltip={t('dashboard-scene.panel-actions-popover.more-actions', 'More actions')}
            tooltipPlacement="top"
            data-testid={selectors.components.Panels.Panel.menu(titleText)}
          />
        </Dropdown>
      </span>

      {isGroupByPickerOpen && headerActions && moreActionsAnchor && (
        <PanelGroupByPicker
          {...headerActions.getGroupByVariables()}
          queries={headerActions.getQueryRunner()?.state.queries ?? []}
          referenceElement={moreActionsAnchor}
          placement="bottom-end"
          onClose={() => headerActions.closeGroupByPicker()}
        />
      )}
    </>
  );

  if (!offersQuickEdits) {
    return actions;
  }
  return (
    <PanelActionsWithQuickEdits panel={panel} spacing="panel-actions">
      {actions}
    </PanelActionsWithQuickEdits>
  );
}

/**
 * A link rather than a button, like the panel menu's Explore item, so it can be opened in a new tab with a middle click
 * or from the browser's link menu. Grafana's app-wide link handling turns plain clicks into in-app navigation.
 */
function ExploreLink({ href, label, onClick }: { href: string; label: string; onClick: () => void }) {
  const styles = useStyles2(getStyles);
  const actionStyles = useStyles2(getActionStyles);

  return (
    <Tooltip content={label} placement="top">
      <a href={href} aria-label={label} className={cx(actionStyles.action, styles.link)} onClick={onClick}>
        <Icon name="compass" size="md" />
      </a>
    </Tooltip>
  );
}

function ActionsSeparator({ className }: { className?: string }) {
  const actionStyles = useStyles2(getActionStyles);
  return <div role="separator" aria-orientation="vertical" className={cx(actionStyles.actionsDivider, className)} />;
}

/**
 * Whether an element shows any text or icon. Header items such as panel links keep their wrappers in the hover slot
 * while rendering nothing, so a slot with children can still look empty.
 */
function useHasVisibleItems(element: HTMLElement | null): boolean {
  const subscribe = useCallback(
    (onChange: () => void) => {
      if (!element) {
        return () => {};
      }
      const observer = new MutationObserver(onChange);
      observer.observe(element, { childList: true, subtree: true, characterData: true });
      return () => observer.disconnect();
    },
    [element]
  );

  return useSyncExternalStore(
    subscribe,
    () => element !== null && (Boolean(element.textContent?.trim()) || element.querySelector('svg, img') !== null)
  );
}

function getHeaderActions(panel: VizPanel): VizPanelHeaderActions | undefined {
  const { headerActions } = panel.state;
  return headerActions instanceof VizPanelHeaderActions ? headerActions : undefined;
}

function useIsGroupByPickerOpen(panel: VizPanel): boolean {
  const headerActions = getHeaderActions(panel);
  const subscribe = useCallback(
    (onChange: () => void) => {
      const sub = headerActions?.subscribeToState(onChange);
      return () => sub?.unsubscribe();
    },
    [headerActions]
  );

  return useSyncExternalStore(subscribe, () => Boolean(headerActions?.state.isGroupByPickerOpen));
}

const getStyles = (theme: GrafanaTheme2) => ({
  moreActions: css({
    display: 'inline-flex',
  }),
  // Matches the icon buttons next to it.
  link: css({
    display: 'inline-flex',
    alignItems: 'center',
    justifyContent: 'center',
    borderRadius: theme.shape.radius.default,
    '&:focus-visible': getFocusStyles(theme),
  }),
  // The drag handle is hidden on small screens, where panels can't be dragged, so its separator is hidden with it.
  dragHandleSeparator: css({
    [theme.breakpoints.down('md')]: {
      display: 'none',
    },
  }),
  headerSlot: css({
    // Header items join the toolbar's flex layout and 8px gap; items that render nothing leave no gap.
    display: 'contents',
  }),
});
