import { lazy, Suspense } from 'react';

import { type PluginExtensionAddedLinkConfig, PluginExtensionPoints } from '@grafana/data';
import { FlagKeys, getFeatureFlagClient } from '@grafana/runtime/internal';
import { Spinner } from '@grafana/ui';
import { contextSrv } from 'app/core/services/context_srv';
import { isMobileEditDeprecated } from 'app/features/dashboard-scene/utils/mobileEditDeprecation';
import { ADD_PANEL_MODAL_WIDTH, addPanelToNotebookTitle } from 'app/features/notebook/addPanel/addPanelModal';
import { canAddPanelToNotebook, canEditNotebooks } from 'app/features/notebook/permissions';
import { dispatch, getState } from 'app/store/store';
import { AccessControlAction } from 'app/types/accessControl';

import { log } from '../../plugins/extensions/logs/log';
import { createAddedLinkConfig } from '../../plugins/extensions/utils';
import { changeCorrelationEditorDetails } from '../state/main';
import { runQueries } from '../state/query';
import { getExploreItemSelector } from '../state/selectors';

import { getAddToDashboardTitle } from './AddToDashboard/getAddToDashboardTitle';
import { type PluginExtensionExploreContext } from './ToolbarExtensionPoint';

const ExploreToDashboardPanel = lazy(() =>
  import('./AddToDashboard/ExploreToDashboardPanel').then((module) => ({ default: module.ExploreToDashboardPanel }))
);

// This module is evaluated at startup, so the notebook picker and the panel builder it pulls in
// (dashboard-scene serialization, PanelModel) are split out behind this boundary rather than at the
// modal body — importing ExploreToNotebookPanel directly would put the builder in the main bundle
// whether or not anyone opens the picker.
const ExploreToNotebookPanel = lazy(() =>
  import('./AddToNotebook/ExploreToNotebookPanel').then((module) => ({ default: module.ExploreToNotebookPanel }))
);

export function getExploreExtensionConfigs(): PluginExtensionAddedLinkConfig[] {
  try {
    return [
      createAddedLinkConfig<PluginExtensionExploreContext>({
        // This is called at the top level, so will break if we add a translation here 😱
        // eslint-disable-next-line @grafana/i18n/no-untranslated-strings
        title: 'Add to dashboard',
        description: 'Use the query and panel from explore and create/add it to a dashboard',
        targets: [PluginExtensionPoints.ExploreToolbarAction],
        icon: 'apps',
        category: 'Dashboards',
        configure: () => {
          const canAddPanelToDashboard =
            contextSrv.hasPermission(AccessControlAction.DashboardsCreate) ||
            contextSrv.hasPermission(AccessControlAction.DashboardsWrite);

          // hide option if user has insufficient permissions
          if (!canAddPanelToDashboard) {
            return undefined;
          }

          // Adding a panel requires edit mode on the target dashboard, which is unavailable on mobile.
          if (isMobileEditDeprecated()) {
            return undefined;
          }

          return {};
        },
        onClick: (_, { context, openModal }) => {
          openModal({
            title: getAddToDashboardTitle(),
            body: ({ onDismiss }) => (
              <Suspense fallback={<Spinner />}>
                <ExploreToDashboardPanel onClose={onDismiss!} exploreId={context?.exploreId!} />
              </Suspense>
            ),
          });
        },
      }),
      createAddedLinkConfig<PluginExtensionExploreContext>({
        // This is called at the top level, so will break if we add a translation here 😱
        // eslint-disable-next-line @grafana/i18n/no-untranslated-strings
        title: 'Add correlation',
        // eslint-disable-next-line @grafana/i18n/no-untranslated-strings
        description: 'Create a correlation from this query',
        targets: [PluginExtensionPoints.ExploreToolbarAction],
        icon: 'link',
        configure: (context) => {
          return context?.shouldShowAddCorrelation ? {} : undefined;
        },
        onClick: (_, { context }) => {
          dispatch(changeCorrelationEditorDetails({ editorMode: true }));
          dispatch(runQueries({ exploreId: context!.exploreId }));
        },
      }),
      createAddedLinkConfig<PluginExtensionExploreContext>({
        // This is called at the top level, so will break if we add a translation here 😱
        // eslint-disable-next-line @grafana/i18n/no-untranslated-strings
        title: 'Add to notebook',
        // eslint-disable-next-line @grafana/i18n/no-untranslated-strings
        description: 'Add the query and panel from explore to a notebook',
        targets: [PluginExtensionPoints.ExploreToolbarAction],
        icon: 'gf-notebook',
        category: 'Dashboards',
        configure: () => {
          // Returning undefined when notebooks are off matters beyond hiding the item: BasicExtensions
          // renders the bare "Add to dashboard" button only while a single link is configured, and
          // switches to an "Add" dropdown past that. Staying hidden keeps Explore's toolbar exactly as
          // it is for everyone not running notebooks.
          if (!getFeatureFlagClient().getBooleanValue(FlagKeys.DashboardNotebooks, false)) {
            return undefined;
          }

          return canAddPanelToNotebook() ? {} : undefined;
        },
        onClick: (_, { context, openModal }) => {
          openModal({
            title: addPanelToNotebookTitle(),
            width: ADD_PANEL_MODAL_WIDTH,
            body: ({ onDismiss }) => (
              <Suspense fallback={<Spinner />}>
                <ExploreToNotebookPanel onClose={onDismiss!} exploreId={context?.exploreId!} />
              </Suspense>
            ),
          });
        },
      }),
      createAddedLinkConfig<PluginExtensionExploreContext>({
        // This is called at the top level, so will break if we add a translation here 😱
        // eslint-disable-next-line @grafana/i18n/no-untranslated-strings
        title: 'Add to open notebook',
        // eslint-disable-next-line @grafana/i18n/no-untranslated-strings
        description: 'Add the query and panel from explore to the notebook open in the side panel',
        targets: [PluginExtensionPoints.ExploreToolbarAction],
        icon: 'gf-notebook',
        category: 'Dashboards',
        configure: (context) => {
          if (!getFeatureFlagClient().getBooleanValue(FlagKeys.DashboardNotebooks, false)) {
            return undefined;
          }

          // Appending needs write, which is narrower than the create-or-write that shows "Add to notebook".
          if (!canEditNotebooks() || !context?.openNotebook) {
            return undefined;
          }

          // The menu shows the title, so the notebook's name goes there. configure() runs at module level
          // too, outside React, so this is not translated (same as the static titles above).
          // eslint-disable-next-line @grafana/i18n/no-untranslated-strings
          return context.openNotebook.title ? { title: `Add to open: ${context.openNotebook.title}` } : {};
        },
        onClick: async (_, { context }) => {
          const open = context?.openNotebook;
          if (!open || !context) {
            return;
          }
          const exploreItem = getExploreItemSelector(context.exploreId)(getState());
          if (!exploreItem) {
            return;
          }

          // Loaded on click: this module is evaluated at startup.
          const [{ addPanelToOpenNotebook }, { getExploreNotebookSource }, { NOTEBOOK_ENTRY_POINT }, { getTimeZone, getFiscalYearStartMonth }] =
            await Promise.all([
              import('app/features/notebook/addPanel/addToOpenNotebook'),
              import('./AddToNotebook/getExploreNotebookSource'),
              import('app/features/notebook/analytics/types'),
              import('app/features/profile/state/selectors'),
            ]);
          const { buildPanel, capturedTimeRange } = getExploreNotebookSource(
            exploreItem,
            getTimeZone(getState().user),
            getFiscalYearStartMonth(getState().user)
          );

          await addPanelToOpenNotebook({
            buildPanel,
            capturedTimeRange,
            // Explore builds its panel from the pane's queries, so there is no library panel to send.
            isLibraryPanel: false,
            entryPoint: NOTEBOOK_ENTRY_POINT.EXPLORE,
            open,
          });
        },
      }),
    ];
  } catch (error) {
    log.warning(`Could not configure extensions for Explore due to: "${error}"`);
    return [];
  }
}
