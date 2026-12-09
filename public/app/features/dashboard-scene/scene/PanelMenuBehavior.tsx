import { firstValueFrom } from 'rxjs';

import {
  dateTime,
  getTimeZone,
  type InterpolateFunction,
  type LinkModel,
  locationUtil,
  type PanelMenuItem,
  type PanelPlugin,
  type PluginExtensionPanelContext,
  PluginExtensionPoints,
  urlUtil,
} from '@grafana/data';
import { t } from '@grafana/i18n';
import { config, getObservablePluginLinks, locationService } from '@grafana/runtime';
import { FlagKeys, getFeatureFlagClient } from '@grafana/runtime/internal';
import { LocalValueVariable, sceneGraph, VizPanel, type VizPanelMenu } from '@grafana/scenes';
import { type DataQuery, LegendDisplayMode, type OptionsWithLegend } from '@grafana/schema';
import { shouldShowLegend } from '@grafana/ui/internal';
import { appEvents } from 'app/core/app_events';
import { createErrorNotification } from 'app/core/copy/appNotification';
import { notifyApp } from 'app/core/reducers/appNotification';
import { contextSrv } from 'app/core/services/context_srv';
import { getMessageFromError } from 'app/core/utils/errors';
import { isOnPrem } from 'app/core/utils/isOnPrem';
import { type RuleFormValues } from 'app/features/alerting/unified/types/rule-form';
import { getTrackingSource, shareDashboardType } from 'app/features/dashboard/components/ShareModal/utils';
import { appendExtensionsToPanelMenu } from 'app/features/dashboard/utils/appendExtensionsToPanelMenu';
import { isFullDashboardEditing } from 'app/features/dashboard-scene/scene/types/dashboard';
import { InspectTab } from 'app/features/inspector/types';
import { AddPanelToNotebookScene } from 'app/features/notebook/addPanel/AddPanelToNotebookScene';
import { canAddPanelToNotebook, canEditNotebooks } from 'app/features/notebook/permissions';
import {
  getBlankSidePanelNotebook,
  getOpenSidePanelNotebook,
} from 'app/features/notebook/sidePanel/openSidePanelNotebook';
import {
  getLastUsedNotebook,
  getRecentNotebooks,
  nextNotebookTitle,
} from 'app/features/notebook/sidePanel/recentNotebooks';
import { getScenePanelLinksSupplier } from 'app/features/panel/panellinks/linkSuppliers';
import { dispatch } from 'app/store/store';
import { AccessControlAction } from 'app/types/accessControl';
import { ShowConfirmModalEvent } from 'app/types/events';

import { pastePanelStyles } from '../actions/panel/pastePanelStyles';
import { openPanelInspector } from '../inspect/panelInspectorOpener';
import { openShareDrawer } from '../sharing/ShareDrawer/openShareDrawer';
import { isRepeatCloneOrChildOf } from '../utils/clone';
import { getQueryRunnerFor } from '../utils/getQueryRunnerFor';
import { DashboardInteractions } from '../utils/interactions';
import { isEditEntryBlocked, isMobileEditDeprecated } from '../utils/mobileEditDeprecation';
import { getPanelStyleConfig } from '../utils/panelStyleConfigs';
import { getEditPanelUrl, tryGetExploreUrlForPanel } from '../utils/urlBuilders';
import { getDashboardSceneFor, isLibraryPanel } from '../utils/utils';
import { getPanelIdForVizPanel } from '../utils/utils-panels';

import { DashboardScene } from './DashboardScene';
import { VizPanelLinks, type VizPanelLinksMenu } from './PanelLinks';
import { UnlinkLibraryPanelModal } from './UnlinkLibraryPanelModal';
import { VizPanelHeaderActions } from './VizPanelHeaderActions';
import { canManuallyEditDashboard, dashboardModesEnabled, isViewingDashboard } from './dashboardModes';
import { PanelTimeRangeDrawer } from './panel-timerange/PanelTimeRangeDrawer';

/**
 * Behavior is called when VizPanelMenu is activated (ie when it's opened).
 */
export function panelMenuBehavior(menu: VizPanelMenu) {
  const asyncFunc = async () => {
    // hm.. add another generic param to SceneObject to specify parent type?
    // eslint-disable-next-line @typescript-eslint/consistent-type-assertions
    const panel = menu.parent as VizPanel;
    const plugin = panel.getPlugin();

    const items: PanelMenuItem[] = [];
    const moreSubMenu: PanelMenuItem[] = [];
    const dashboard = getDashboardSceneFor(panel);
    const { isEmbedded } = dashboard.state.meta;
    const exploreMenuItem = await getExploreMenuItem(panel);
    const isReadOnlyRepeat = isRepeatCloneOrChildOf(panel);

    // For embedded dashboards we only have explore action for now
    if (isEmbedded) {
      if (exploreMenuItem) {
        menu.setState({ items: [exploreMenuItem] });
      }
      return;
    }

    const isEditingPanel = Boolean(dashboard.state.editPanel);
    // These panels are rendered with the panel actions popover, so actions it offers are left out of the menu.
    const hasActionsPopover =
      getFeatureFlagClient().getBooleanValue(FlagKeys.GrafanaPanelActionsPopover, false) &&
      !isEditingPanel &&
      !dashboard.state.panelSearch &&
      !dashboard.state.panelsPerRow;
    const isEditing = isFullDashboardEditing(dashboard.state);

    if (!isEditingPanel && !hasActionsPopover) {
      items.push({
        text: t('panel.header-menu.view', `View`),
        iconClassName: 'eye',
        shortcut: 'v',
        href: locationUtil.getUrlForPartial(locationService.getLocation(), {
          viewPanel: panel.getPathId(),
          editPanel: undefined,
        }),
        onClick: () => {
          DashboardInteractions.panelActionClicked('view', getPanelIdForVizPanel(panel), 'panel', panel.state.pluginId);
        },
      });
    }

    if (
      (canManuallyEditDashboard(dashboard.state) || isViewingDashboard(dashboard.state)) &&
      dashboard.canEditDashboard() &&
      dashboard.state.editable &&
      !isReadOnlyRepeat &&
      !isEditingPanel &&
      !hasActionsPopover &&
      !isEditEntryBlocked(dashboard)
    ) {
      // We could check isEditing here but I kind of think this should always be in the menu,
      // and going into panel edit should make the dashboard go into edit mode is it's not already
      items.push({
        text: t('panel.header-menu.edit', `Edit`),
        iconClassName: 'pen',
        shortcut: 'e',
        href: getEditPanelUrl(getPanelIdForVizPanel(panel)),
        onClick: () => {
          if (dashboardModesEnabled() && isViewingDashboard(dashboard.state)) {
            dashboard.setDashboardMode('edit', 'panel_menu');
          }
          DashboardInteractions.panelActionClicked('edit', getPanelIdForVizPanel(panel), 'panel', panel.state.pluginId);
        },
      });
    }

    const subMenu: PanelMenuItem[] = [];
    subMenu.push({
      text: t('share-panel.menu.share-link-title', 'Share link'),
      iconClassName: 'link',
      onClick: () => {
        DashboardInteractions.sharingCategoryClicked({
          item: shareDashboardType.link,
          shareResource: getTrackingSource(panel?.getRef()),
        });

        openShareDrawer(dashboard, {
          shareView: shareDashboardType.link,
          panelRef: panel.getRef(),
        });
      },
    });
    subMenu.push({
      text: t('share-panel.menu.share-embed-title', 'Share embed'),
      iconClassName: 'arrow',
      shortcut: 'p e',
      onClick: () => {
        DashboardInteractions.sharingCategoryClicked({
          item: shareDashboardType.embed,
          shareResource: getTrackingSource(panel.getRef()),
        });

        openShareDrawer(dashboard, {
          shareView: shareDashboardType.embed,
          panelRef: panel.getRef(),
        });
      },
    });

    if (
      contextSrv.isSignedIn &&
      config.snapshotEnabled &&
      contextSrv.hasPermission(AccessControlAction.SnapshotsCreate)
    ) {
      subMenu.push({
        text: t('share-panel.menu.share-snapshot-title', 'Share snapshot'),
        iconClassName: 'camera',
        shortcut: 'p s',
        onClick: () => {
          DashboardInteractions.sharingCategoryClicked({
            item: shareDashboardType.snapshot,
            shareResource: getTrackingSource(panel.getRef()),
          });

          openShareDrawer(dashboard, {
            shareView: shareDashboardType.snapshot,
            panelRef: panel.getRef(),
          });
        },
      });
    }

    items.push({
      type: 'submenu',
      text: t('panel.header-menu.share', 'Share'),
      iconClassName: 'share-alt',
      subMenu,
      onClick: (e) => {
        e.preventDefault();
      },
    });

    // With the panel actions popover, group by moves from the panel header into the menu.
    const headerActions = panel.state.headerActions;
    if (hasActionsPopover && headerActions instanceof VizPanelHeaderActions && headerActions.canGroupBy()) {
      items.push({
        text: t('panel.header-menu.group-by', 'Group by…'),
        iconClassName: 'layer-group',
        onClick: () => headerActions.openGroupByPicker(),
      });
    }

    // In edit mode the popover offers Duplicate and Remove, except on repeated panels.
    const popoverHasLayoutActions = hasActionsPopover && isFullDashboardEditing(dashboard.state) && !isReadOnlyRepeat;

    if (isFullDashboardEditing(dashboard.state) && !isReadOnlyRepeat && !isEditingPanel && !popoverHasLayoutActions) {
      moreSubMenu.push({
        text: t('panel.header-menu.duplicate', `Duplicate`),
        iconClassName: 'file-copy-alt',
        onClick: () => {
          DashboardInteractions.panelActionClicked(
            'duplicate',
            getPanelIdForVizPanel(panel),
            'panel',
            panel.state.pluginId
          );
          dashboard.duplicatePanel(panel);
        },
        shortcut: 'p d',
      });
    }

    if (!isEditingPanel && !isMobileEditDeprecated()) {
      moreSubMenu.push({
        // Copying a repeated panel copies its source panel together with the repeat options.
        text:
          hasActionsPopover && isReadOnlyRepeat
            ? t('panel.header-menu.copy-repeated-panel', 'Copy repeated panel')
            : t('panel.header-menu.copy', `Copy`),
        iconClassName: 'copy',
        onClick: () => {
          DashboardInteractions.panelActionClicked('copy', getPanelIdForVizPanel(panel), 'panel', panel.state.pluginId);
          dashboard.copyPanel(panel);
        },
        shortcut: 'p c',
      });
    }

    if (isFullDashboardEditing(dashboard.state) && !isReadOnlyRepeat && !isEditingPanel) {
      if (isLibraryPanel(panel)) {
        moreSubMenu.push({
          text: t('panel.header-menu.unlink-library-panel', `Unlink library panel`),
          iconClassName: 'link-broken',
          onClick: () => {
            DashboardInteractions.panelActionClicked(
              'unlink_library_panel',
              getPanelIdForVizPanel(panel),
              'panel',
              panel.state.pluginId
            );
            dashboard.showModal(
              new UnlinkLibraryPanelModal({
                panelRef: panel.getRef(),
              })
            );
          },
        });

        moreSubMenu.push({
          text: t('panel.header-menu.replace-library-panel', `Replace library panel`),
          iconClassName: 'library-panel',
          onClick: () => {
            DashboardInteractions.panelActionClicked(
              'replace_library_panel',
              getPanelIdForVizPanel(panel),
              'panel',
              panel.state.pluginId
            );
            dashboard.onShowAddLibraryPanelDrawer(panel.getRef());
          },
        });
      } else {
        moreSubMenu.push({
          text: t('share-panel.menu.new-library-panel-title', 'New library panel'),
          iconClassName: 'plus-square',
          onClick: () => {
            DashboardInteractions.panelActionClicked(
              'new_library_panel',
              getPanelIdForVizPanel(panel),
              'panel',
              panel.state.pluginId
            );
            openShareDrawer(dashboard, {
              shareView: shareDashboardType.libraryPanel,
              panelRef: panel.getRef(),
            });
          },
        });
      }
    }

    const isCreateAlertMenuOptionAvailable =
      config.unifiedAlertingEnabled &&
      contextSrv.hasPermission(AccessControlAction.AlertingRuleRead) &&
      contextSrv.hasPermission(AccessControlAction.AlertingRuleUpdate);

    if (isCreateAlertMenuOptionAvailable) {
      moreSubMenu.push({
        text: t('panel.header-menu.new-alert-rule', `New alert rule`),
        iconClassName: 'bell',
        onClick: () => onCreateAlert(panel, dashboard),
      });
    }

    if (hasLegendOptions(panel.state.options) && !isEditingPanel) {
      moreSubMenu.push({
        text: shouldShowLegend(panel.state.options.legend)
          ? t('panel.header-menu.hide-legend', 'Hide legend')
          : t('panel.header-menu.show-legend', 'Show legend'),
        iconClassName: shouldShowLegend(panel.state.options.legend) ? 'legend-hide' : 'legend-show',
        onClick: (e) => {
          e.preventDefault();
          toggleVizPanelLegend(panel);
        },
        shortcut: 'p l',
      });
    }

    if (dashboard.canEditDashboard() && plugin && !plugin.meta.skipDataQuery && !isReadOnlyRepeat) {
      moreSubMenu.push({
        text: t('panel.header-menu.get-help', 'Get help'),
        iconClassName: 'question-circle',
        onClick: (e: React.MouseEvent) => {
          e.preventDefault();
          openPanelInspector(panel, InspectTab.Help);
        },
      });
    }

    if (
      isOnPrem() &&
      contextSrv.isGrafanaAdmin &&
      plugin &&
      !plugin.meta.skipDataQuery &&
      !isReadOnlyRepeat &&
      getFeatureFlagClient().getBooleanValue(FlagKeys.GrafanaOnDemandDiagnostics, false)
    ) {
      moreSubMenu.push({
        text: t('panel.header-menu.download-diagnostics', 'Download diagnostics'),
        iconClassName: 'download-alt',
        onClick: (e: React.MouseEvent) => {
          e.preventDefault();
          openShareDrawer(dashboard, {
            shareView: shareDashboardType.downloadDiagnostics,
            panelRef: panel.getRef(),
          });
        },
      });
    }

    // The popover only offers Explore in view mode.
    if (exploreMenuItem && !(hasActionsPopover && !isEditing)) {
      items.push(exploreMenuItem);
    }

    items.push(getInspectMenuItem(plugin, panel, dashboard));

    items.push({
      text: t('panel.header-menu.time-settings', 'Time settings'),
      iconClassName: 'clock-nine',
      onClick: (e) => {
        e.preventDefault();
        dashboard.showModal(new PanelTimeRangeDrawer({ panelRef: panel.getRef() }));
      },
    });

    const extensions = await firstValueFrom(
      getObservablePluginLinks({
        extensionPointId: PluginExtensionPoints.DashboardPanelMenu,
        context: createExtensionContext(panel, dashboard),
        limitPerPlugin: 3,
      })
    );

    if (extensions.length > 0 && !isFullDashboardEditing(dashboard.state)) {
      const extensionsSubmenuName = t('dashboard-scene.panel-menu-behavior.async-func.text.extensions', 'Extensions');
      const reservedNames = new Set<string>(items.map((m) => m.text));
      reservedNames.add(t('panel.header-menu.styles', `Styles`));
      reservedNames.add(t('panel.header-menu.more', `More...`));
      reservedNames.add(t('panel.header-menu.remove', `Remove`));
      reservedNames.add(extensionsSubmenuName);

      appendExtensionsToPanelMenu({
        extensions,
        extensionsSubmenuName,
        rootMenu: items,
        reservedNames,
      });
    }

    if (getPanelStyleConfig(panel.state.pluginId) && isFullDashboardEditing(dashboard.state)) {
      const stylesSubMenu: PanelMenuItem[] = [];

      stylesSubMenu.push({
        text: t('panel.header-menu.copy-styles', `Copy styles`),
        iconClassName: 'copy',
        onClick: () => {
          DashboardInteractions.panelStylesMenuClicked(
            'copy',
            panel.state.pluginId,
            getPanelIdForVizPanel(panel) ?? -1
          );
          dashboard.copyPanelStyles(panel);
        },
      });

      if (DashboardScene.hasPanelStylesToPaste(panel.state.pluginId)) {
        stylesSubMenu.push({
          text: t('panel.header-menu.paste-styles', `Paste styles`),
          iconClassName: 'clipboard-alt',
          onClick: () => {
            DashboardInteractions.panelStylesMenuClicked(
              'paste',
              panel.state.pluginId,
              getPanelIdForVizPanel(panel) ?? -1
            );
            pastePanelStyles(dashboard, panel);
          },
        });
      }

      items.push({
        type: 'submenu',
        text: t('panel.header-menu.styles', `Styles`),
        iconClassName: 'palette',
        subMenu: stylesSubMenu,
        onClick: (e) => {
          e.preventDefault();
        },
      });
    }

    if (moreSubMenu.length) {
      items.push({
        type: 'submenu',
        text: t('panel.header-menu.more', `More...`),
        iconClassName: 'cube',
        subMenu: moreSubMenu,
        onClick: (e) => {
          e.preventDefault();
        },
      });
    }

    // Not gated on edit mode: putting a panel into a notebook writes to the notebook, not to the
    // dashboard, so it needs no right to edit the dashboard you happen to be reading.
    if (getFeatureFlagClient().getBooleanValue(FlagKeys.DashboardNotebooks, false) && canAddPanelToNotebook()) {
      items.push({
        text: '',
        type: 'divider',
      });

      const openNotebookModal = () => {
        dashboard.showModal(new AddPanelToNotebookScene({ panelRef: panel.getRef() }));
      };

      if (canEditNotebooks()) {
        items.push({
          text: t('panel.header-menu.add-to-notebook', 'Add to notebook'),
          iconClassName: 'gf-notebook',
          type: 'submenu',
          subMenu: buildAddToNotebookSubMenu(panel, openNotebookModal),
          onClick: (e) => {
            e.preventDefault();
          },
        });
      } else {
        items.push({
          text: t('panel.header-menu.add-to-notebook', 'Add to notebook'),
          iconClassName: 'gf-notebook',
          onClick: openNotebookModal,
        });
      }
    }

    if (isFullDashboardEditing(dashboard.state) && !isReadOnlyRepeat && !isEditingPanel && !popoverHasLayoutActions) {
      items.push({
        text: '',
        type: 'divider',
      });

      items.push({
        text: t('panel.header-menu.remove', `Remove`),
        iconClassName: 'trash-alt',
        onClick: () => {
          DashboardInteractions.panelActionClicked(
            'delete',
            getPanelIdForVizPanel(panel),
            'panel',
            panel.state.pluginId
          );
          onRemovePanel(dashboard, panel);
        },
        shortcut: 'p r',
      });
    }

    menu.setState({ items });
  };

  asyncFunc();
}

async function getExploreMenuItem(panel: VizPanel): Promise<PanelMenuItem | undefined> {
  const exploreUrl = await tryGetExploreUrlForPanel(panel);
  if (!exploreUrl) {
    return undefined;
  }

  return {
    text: t('panel.header-menu.explore', `Explore`),
    iconClassName: 'compass',
    shortcut: 'p x',
    href: exploreUrl,
  };
}

function getInspectMenuItem(
  plugin: PanelPlugin | undefined,
  panel: VizPanel,
  dashboard: DashboardScene
): PanelMenuItem {
  const inspectSubMenu: PanelMenuItem[] = [];

  if (plugin && !plugin.meta.skipDataQuery) {
    inspectSubMenu.push({
      text: t('panel.header-menu.inspect-data', `Data`),
      onClick: (e) => {
        e.preventDefault();
        openPanelInspector(panel, InspectTab.Data);
      },
    });

    if (dashboard instanceof DashboardScene && dashboard.state.meta.canEdit) {
      inspectSubMenu.push({
        text: t('panel.header-menu.query', `Query`),
        onClick: (e) => {
          e.preventDefault();
          openPanelInspector(panel, InspectTab.Query);
        },
      });
    }
  }

  inspectSubMenu.push({
    text: t('panel.header-menu.inspect-json', `Panel JSON`),
    onClick: (e) => {
      e.preventDefault();
      openPanelInspector(panel, InspectTab.JSON);
    },
  });

  return {
    text: t('panel.header-menu.inspect', `Inspect`),
    iconClassName: 'info-circle',
    shortcut: 'i',
    onClick: (e) => {
      if (!e.isDefaultPrevented()) {
        openPanelInspector(panel, InspectTab.Data);
      }
    },
    subMenu: inspectSubMenu.length > 0 ? inspectSubMenu : undefined,
  };
}

/**
 * Behavior is called when VizPanelLinksMenu is activated (when it's opened).
 */
export function panelLinksBehavior(panelLinksMenu: VizPanelLinksMenu) {
  if (!(panelLinksMenu.parent instanceof VizPanelLinks)) {
    throw new Error('parent of VizPanelLinksMenu must be VizPanelLinks');
  }
  const panel = panelLinksMenu.parent.parent;

  if (!(panel instanceof VizPanel)) {
    throw new Error('parent of VizPanelLinks must be VizPanel');
  }

  panelLinksMenu.setState({ links: getPanelLinks(panel) });
}

export function getPanelLinks(panel: VizPanel) {
  const interpolate: InterpolateFunction = (v, scopedVars) => {
    return sceneGraph.interpolate(panel, v, scopedVars);
  };

  const linkSupplier = getScenePanelLinksSupplier(panel, interpolate);

  if (!linkSupplier) {
    return [];
  }

  const panelLinks = linkSupplier.getLinks(interpolate);

  return panelLinks.map((panelLink) => {
    const updatedLink: LinkModel<VizPanel> = {
      ...panelLink,
      onClick: (e, origin) => {
        DashboardInteractions.panelLinkClicked({ has_multiple_links: panelLinks.length > 1 });
        panelLink.onClick?.(e, origin);
      },
    };
    return updatedLink;
  });
}

function createExtensionContext(panel: VizPanel, dashboard: DashboardScene): PluginExtensionPanelContext {
  const timeRange = sceneGraph.getTimeRange(panel);
  let queryRunner = getQueryRunnerFor(panel);
  const targets: DataQuery[] = queryRunner?.state.queries ?? [];
  const id = getPanelIdForVizPanel(panel);

  let scopedVars = {};

  // Handle panel repeats scenario
  if (panel.state.$variables) {
    panel.state.$variables.state.variables.forEach((variable) => {
      if (variable instanceof LocalValueVariable) {
        scopedVars = {
          ...scopedVars,
          [variable.state.name]: { value: variable.getValue(), text: variable.getValueText() },
        };
      }
    });
  }

  return {
    id,
    pluginId: panel.state.pluginId,
    title: panel.state.title,
    timeRange: timeRange.state.value.raw,
    timeZone: getTimeZone({
      timeZone: timeRange.getTimeZone(),
    }),
    dashboard: {
      uid: dashboard.state.uid!,
      title: dashboard.state.title,
      tags: dashboard.state.tags || [],
    },
    targets,
    scopedVars,
    data: queryRunner?.state.data,
    panelPathId: panel.getPathId(),
  };
}

export function onRemovePanel(dashboard: DashboardScene, panel: VizPanel) {
  // Let the menu close and release focus before mounting the confirmation modal.
  // Otherwise its aria-hidden ancestor still contains the focused trigger.
  setTimeout(() => {
    appEvents.publish(
      new ShowConfirmModalEvent({
        title: t('dashboard-scene.on-remove-panel.title.remove-panel', 'Remove panel'),
        text: t('dashboard-scene.on-remove-panel.text.remove-panel', 'Are you sure you want to remove this panel?'),
        yesText: 'Remove',
        onConfirm: () => dashboard.removePanel(panel),
      })
    );
  }, 0);
}

const onCreateAlert = async (panel: VizPanel, dashboard: DashboardScene) => {
  let formValues: Partial<RuleFormValues> | undefined;
  try {
    const { scenesPanelToRuleFormValues } = await import(
      /* webpackChunkName: "DashboardAlertingCreate" */ 'app/features/alerting/unified/utils/rule-form'
    );
    formValues = await scenesPanelToRuleFormValues(panel);
  } catch (err) {
    const message = `Error getting rule values from the panel: ${getMessageFromError(err)}`;
    dispatch(notifyApp(createErrorNotification(message)));
    return;
  }

  // When the drawer flow is disabled, fall back to the legacy full-page rule editor.
  // This preserves the historical behaviour of navigating with whatever defaults are available
  // (including undefined, which simply lands the user in a blank form).
  if (!config.featureToggles.createAlertRuleFromPanel) {
    const ruleFormUrl = urlUtil.renderUrl('/alerting/new', {
      defaults: JSON.stringify(formValues),
      returnTo: window.location.pathname + window.location.search,
    });
    locationService.push(ruleFormUrl);
    return;
  }

  // The drawer is intentionally narrower than the full rule editor and has no datasource picker,
  // so a blank drawer would leave the user with no way to recover. Surface the same info as the
  // edit-panel button's inline Alert and skip opening the drawer.
  if (!formValues) {
    dispatch(
      notifyApp(
        createErrorNotification(
          t(
            'alerting.new-rule-from-panel-button.title-no-alerting-capable-query-found',
            'No alerting capable query found'
          ),
          t(
            'alerting.new-rule-from-panel-button.body-no-alerting-capable-query-found',
            'Cannot create alerts from this panel because no query to an alerting capable datasource is found.'
          )
        )
      )
    );
    return;
  }

  const [{ LogMessages, logInfo, trackCreateRuleFromPanelDrawerOpened }, { NewAlertRuleDrawer }] = await Promise.all([
    import(/* webpackChunkName: "DashboardAlertingCreate" */ 'app/features/alerting/unified/Analytics'),
    import(/* webpackChunkName: "DashboardAlertingCreate" */ './NewAlertRuleDrawer'),
  ]);

  logInfo(LogMessages.alertRuleFromPanel);
  trackCreateRuleFromPanelDrawerOpened();

  dashboard.showModal(new NewAlertRuleDrawer({ prefill: formValues }));
};

export function toggleVizPanelLegend(vizPanel: VizPanel): void {
  const options = vizPanel.state.options;
  if (hasLegendOptions(options) && typeof options.legend.showLegend === 'boolean') {
    if (shouldShowLegend(options.legend)) {
      vizPanel.onOptionsChange({ legend: { showLegend: false } });
      return;
    }

    // The deprecated hidden mode renders no legend at all, so showing it also needs a real display mode.
    vizPanel.onOptionsChange({
      legend: {
        showLegend: true,
        ...(options.legend.displayMode === LegendDisplayMode.Hidden && { displayMode: LegendDisplayMode.List }),
      },
    });
  }
}

function hasLegendOptions(optionsWithLegend: unknown): optionsWithLegend is OptionsWithLegend {
  return optionsWithLegend != null && typeof optionsWithLegend === 'object' && 'legend' in optionsWithLegend;
}

/**
 * Add to notebook's submenu: the notebook you last added to first, marked "Last used", then up to five
 * other recent notebooks, then New notebook (starts one with this panel in it) and Search all
 * notebooks (the full picker). Whatever you pick becomes the default for the next add.
 *
 * The menu is rebuilt each time it opens, so this reflects the sidebar and recent adds as they are now.
 */
function buildAddToNotebookSubMenu(panel: VizPanel, openNotebookModal: () => void): PanelMenuItem[] {
  const addTo = async (open: { uid: string; title: string } | { newTitle: string } | { blank: true }) => {
    // Loaded on click: the panel menu ships with every dashboard.
    const [{ addPanelToOpenNotebook }, { NOTEBOOK_ENTRY_POINT }] = await Promise.all([
      import('app/features/notebook/addPanel/addToOpenNotebook'),
      import('app/features/notebook/analytics/types'),
    ]);
    const source = new AddPanelToNotebookScene({ panelRef: panel.getRef() });
    await addPanelToOpenNotebook({
      buildPanel: source.buildPanel,
      capturedTimeRange: source.getCapturedTimeRange(),
      isLibraryPanel: source.isLibraryPanel(),
      entryPoint: NOTEBOOK_ENTRY_POINT.DASHBOARD_PANEL,
      open,
    });
  };

  // The notebook open in the sidebar wins: it is what you are looking at. A blank one counts too, and
  // this add is what creates it.
  const blank = getBlankSidePanelNotebook();
  const lastUsed = blank ? undefined : (getOpenSidePanelNotebook() ?? getLastUsedNotebook());
  // With a blank notebook first, the last used one is just another recent notebook.
  const previous = blank ? getLastUsedNotebook() : undefined;
  const recent = [...(previous ? [previous] : []), ...getRecentNotebooks()].filter(
    (notebook) => notebook.uid !== lastUsed?.uid
  );
  const items: PanelMenuItem[] = [];

  if (blank) {
    items.push({
      text: blank.title || t('panel.header-menu.untitled-notebook', 'Untitled notebook'),
      shortcut: t('panel.header-menu.in-sidebar-notebook', 'In sidebar'),
      onClick: () => addTo({ blank: true }),
    });
  }
  if (lastUsed) {
    items.push({
      text: lastUsed.title || t('panel.header-menu.untitled-notebook', 'Untitled notebook'),
      shortcut: t('panel.header-menu.last-used-notebook', 'Last used'),
      onClick: () => addTo({ uid: lastUsed.uid, title: lastUsed.title }),
    });
  }
  for (const notebook of recent) {
    items.push({
      text: notebook.title || t('panel.header-menu.untitled-notebook', 'Untitled notebook'),
      onClick: () => addTo({ uid: notebook.uid, title: notebook.title }),
    });
  }
  if (items.length) {
    items.push({ type: 'divider', text: '' });
  }
  items.push(
    {
      text: t('panel.header-menu.new-notebook', 'New notebook'),
      iconClassName: 'plus',
      onClick: () =>
        addTo({
          newTitle: nextNotebookTitle(
            [blank, lastUsed, ...recent].flatMap((n) => (n ? [n.title] : [])),
            dateTime().format('YYYY-MM-DD')
          ),
        }),
    },
    {
      text: t('panel.header-menu.search-all-notebooks', 'Search all notebooks…'),
      iconClassName: 'search',
      onClick: openNotebookModal,
    }
  );

  return items;
}
