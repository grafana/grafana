import { lazy, Suspense } from 'react';

import { type PluginExtensionAddedLinkConfig, PluginExtensionPoints } from '@grafana/data';
import { FlagKeys, getFeatureFlagClient } from '@grafana/runtime/internal';
import { Spinner } from '@grafana/ui';
import { contextSrv } from 'app/core/services/context_srv';
import { isMobileEditDeprecated } from 'app/features/dashboard-scene/utils/mobileEditDeprecation';
import {
  ADD_PANEL_MODAL_WIDTH,
  addPanelToLastNotebookMenuLabel,
  addPanelToNotebookMenuLabel,
  addPanelToNotebookTitle,
} from 'app/features/notebook/addPanel/addPanelModal';
import { canAddPanelToNotebook, canEditNotebooks } from 'app/features/notebook/permissions';
import { dispatch } from 'app/store/store';
import { AccessControlAction } from 'app/types/accessControl';

import { log } from '../../plugins/extensions/logs/log';
import { createAddedLinkConfig, generateExtensionId } from '../../plugins/extensions/utils';
import { changeCorrelationEditorDetails } from '../state/main';
import { runQueries } from '../state/query';

import { getAddToDashboardTitle } from './AddToDashboard/getAddToDashboardTitle';
import { type PluginExtensionExploreContext } from './ToolbarExtensionPoint';

// eslint-disable-next-line @grafana/i18n/no-untranslated-strings
const NOTEBOOK_PICKER_EXTENSION_TITLE = 'Add to notebook…';
export const NOTEBOOK_PICKER_EXTENSION_ID = generateExtensionId(
  'grafana',
  PluginExtensionPoints.ExploreToolbarAction,
  NOTEBOOK_PICKER_EXTENSION_TITLE
);
// eslint-disable-next-line @grafana/i18n/no-untranslated-strings
const RECENT_NOTEBOOK_EXTENSION_TITLE = 'Add to recent notebook';
export const RECENT_NOTEBOOK_EXTENSION_ID = generateExtensionId(
  'grafana',
  PluginExtensionPoints.ExploreToolbarAction,
  RECENT_NOTEBOOK_EXTENSION_TITLE
);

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
        title: NOTEBOOK_PICKER_EXTENSION_TITLE,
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

          return canAddPanelToNotebook() ? { title: addPanelToNotebookMenuLabel() } : undefined;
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
        title: RECENT_NOTEBOOK_EXTENSION_TITLE,
        // eslint-disable-next-line @grafana/i18n/no-untranslated-strings
        description: 'Add the query and panel from explore to the last notebook you added to',
        targets: [PluginExtensionPoints.ExploreToolbarAction],
        icon: 'gf-notebook',
        category: 'Dashboards',
        configure: (context) => {
          if (!getFeatureFlagClient().getBooleanValue(FlagKeys.DashboardNotebooks, false) || !canEditNotebooks()) {
            return undefined;
          }
          const recent = context?.recentNotebook;
          return recent ? { title: addPanelToLastNotebookMenuLabel(recent.title) } : undefined;
        },
        onClick: async (_, { context, openModal }) => {
          const openPicker = () =>
            openModal({
              title: addPanelToNotebookTitle(),
              width: ADD_PANEL_MODAL_WIDTH,
              body: ({ onDismiss }) => (
                <Suspense fallback={<Spinner />}>
                  <ExploreToNotebookPanel onClose={onDismiss!} exploreId={context?.exploreId!} />
                </Suspense>
              ),
            });
          const { quickAddFromExplore } = await import('./AddToNotebook/quickAddFromExplore');
          await quickAddFromExplore(context?.exploreId!, openPicker, context?.recentNotebook);
        },
      }),
    ];
  } catch (error) {
    log.warning(`Could not configure extensions for Explore due to: "${error}"`);
    return [];
  }
}
