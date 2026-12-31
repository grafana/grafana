import { css } from '@emotion/css';
import { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import { useLocation, useParams } from 'react-router-dom-v5-compat';

import { type GrafanaTheme2, PageLayoutType } from '@grafana/data';
import { t } from '@grafana/i18n';
import {
  useFlagGrafanaPreserveDashboardLoginTabTitle,
  useFlagGrafanaPreserveLoginTabTitle,
} from '@grafana/runtime/internal';
import { type SceneComponentProps } from '@grafana/scenes';
import { Box, useStyles2 } from '@grafana/ui';
import { Page } from 'app/core/components/Page/Page';
import PageLoader from 'app/core/components/PageLoader/PageLoader';
import { useGrafana } from 'app/core/context/GrafanaContext';
import { getNavModel } from 'app/core/selectors/navModel';
import { rememberLoginDashboardTitle } from 'app/core/services/loginSectionTitle';
import { isFullDashboardEditing } from 'app/features/dashboard-scene/scene/types/dashboard';
import { isDashboardNewLayoutsEnabled } from 'app/features/dashboard/api/utils';
import { useScopesServices } from 'app/features/scopes/ScopesContextProvider';
import { useScopeActions } from 'app/features/scopes/selector/useScopeActions';
import { KioskMode } from 'app/types/dashboard';
import { useSelector } from 'app/types/store';

import { ComposerOverlay } from '../composer/ComposerOverlay';
import { ComposerOverAssistantEdit } from '../lifecycle/useComposerOverAssistantEdit';
import { DashboardSidebarSplitter } from '../sidebar/DashboardSidebarSplitter';
import { SoloPanelContextProvider, useDefineSoloPanelContext } from '../solo/SoloPanelContext';

import { DashboardOverlay } from './DashboardOverlay';
import { type DashboardScene } from './DashboardScene';
import { PanelSearchLayout } from './PanelSearchLayout';
import { PlanBuildingOverlay } from './PlanBuildingOverlay';
import { dashboardComposerEnabled } from './dashboardModes';
import { PlanningControls } from './new-toolbar/PlanningControls';
import { SandboxConsentBanner } from './sandbox-consent/SandboxConsentBanner';

export function DashboardSceneRenderer({ model }: SceneComponentProps<DashboardScene>) {
  const {
    controls,
    editview,
    body,
    editPanel,
    loadingView,
    viewPanel,
    panelSearch,
    panelsPerRow,
    isEditing,
    layoutOrchestrator,
    planning,
    uid,
    title,
  } = model.useState();
  // A session with no tool selected stays open in any mode. Its pins and tools bar show over the dashboard and an
  // expanded panel, where its tools work, and never in the panel editor or settings.
  const composerSession = model.getComposerSession();
  const styles = useStyles2(getStyles);
  const { chrome } = useGrafana();
  const { kioskMode } = chrome.useState();

  const scopesServices = useScopesServices();
  const { setRedirectEnabled } = useScopeActions();

  // Disable scope redirects while in edit mode so users aren't navigated away mid-edit.
  // Also close the scopes dashboards drawer while editing and restore it on exit.
  useEffect(() => {
    setRedirectEnabled(!isEditing);

    const drawerWasOpen = Boolean(isEditing && scopesServices?.scopesDashboardsService.state.drawerOpened);
    if (drawerWasOpen) {
      scopesServices?.scopesDashboardsService.toggleDrawer();
    }

    return () => {
      setRedirectEnabled(true);
      if (drawerWasOpen && !scopesServices?.scopesDashboardsService.state.drawerOpened) {
        scopesServices?.scopesDashboardsService.toggleDrawer();
      }
    };
  }, [scopesServices, setRedirectEnabled, isEditing]);

  const { type } = useParams();
  const location = useLocation();
  const navIndex = useSelector((state) => state.navIndex);
  const preserveLoginTitle = useFlagGrafanaPreserveLoginTabTitle();
  const preserveDashboardTitle = useFlagGrafanaPreserveDashboardLoginTabTitle();
  useEffect(() => {
    if (
      preserveLoginTitle &&
      preserveDashboardTitle &&
      uid &&
      (location.pathname === `/d/${uid}` || location.pathname.startsWith(`/d/${uid}/`))
    ) {
      rememberLoginDashboardTitle(title, location.pathname);
    }
  }, [preserveLoginTitle, preserveDashboardTitle, uid, title, location.pathname, model]);

  const pageNav = model.getPageNav(location, navIndex);
  const navModel =
    type === 'snapshot'
      ? getNavModel(
          navIndex,
          'dashboards/snapshots',
          // fallback navModel to prevent showing `Page not found` in snapshots
          getNavModel(navIndex, 'home')
        )
      : getNavModel(navIndex, 'dashboards/browse');
  const isSettingsOpen = editview !== undefined;
  const [viewedPanelTitle, setViewedPanelTitle] = useState<{ pathId: string; title: string }>();
  const onViewPanelTitleChange = useCallback(
    (panelTitle?: string) =>
      setViewedPanelTitle(viewPanel && panelTitle ? { pathId: viewPanel, title: panelTitle } : undefined),
    [viewPanel]
  );
  const soloPanelContext = useDefineSoloPanelContext(viewPanel, onViewPanelTitleChange);
  const browserTitle =
    viewedPanelTitle && viewedPanelTitle.pathId === viewPanel
      ? t('dashboard-scene.dashboard-scene.text.view-panel-with-title', 'View panel {{title}}', {
          title: viewedPanelTitle.title,
          interpolation: { escapeValue: false },
        })
      : undefined;
  const isPanelEditorLoading = loadingView === 'editPanel';
  const subViewOpen = useRef(false);

  // Remember scroll pos when going into view panel, edit panel or settings
  useMemo(() => {
    const isOpen = Boolean(viewPanel || isSettingsOpen || editPanel || isPanelEditorLoading);
    if (isOpen && !subViewOpen.current) {
      model.rememberScrollPos();
    }
    subViewOpen.current = isOpen;
  }, [isSettingsOpen, editPanel, viewPanel, isPanelEditorLoading, model]);

  // Restore scroll pos when coming back
  useEffect(() => {
    if (!viewPanel && !isSettingsOpen && !editPanel && !isPanelEditorLoading) {
      model.restoreScrollPos();
    }
  }, [isSettingsOpen, editPanel, viewPanel, isPanelEditorLoading, model]);

  if (isPanelEditorLoading) {
    return (
      <Page navModel={navModel} layout={PageLayoutType.Canvas}>
        <Box paddingY={4} display="flex" direction="column" alignItems="center">
          <PageLoader />
        </Box>
      </Page>
    );
  }

  if (editview) {
    return (
      <>
        <editview.Component model={editview} />
        <DashboardOverlay dashboard={model} />
      </>
    );
  }

  function renderBody() {
    // The body is empty until the builder's first write, so the loading screen takes its place.
    if (planning?.phase === 'building') {
      return <PlanBuildingOverlay />;
    }

    if (!viewPanel && (panelSearch || panelsPerRow)) {
      return <PanelSearchLayout panelSearch={panelSearch} panelsPerRow={panelsPerRow} dashboard={model} />;
    }

    if (soloPanelContext) {
      return (
        <SoloPanelContextProvider value={soloPanelContext} singleMatch={true} dashboard={model}>
          <body.Component model={body} />
        </SoloPanelContextProvider>
      );
    }

    return <body.Component model={body} />;
  }

  /**
   * PlanningControls exposes the plan actions and variables without save/settings/share
   * or a time picker, since placeholders have no queries. The legacy toolbar supplies
   * plan actions through NavToolbarActions in app chrome.
   */
  function renderControls() {
    if (planning) {
      return isDashboardNewLayoutsEnabled() && planning.phase === 'preview' ? (
        <PlanningControls dashboard={model} planning={planning} />
      ) : null;
    }

    return controls && <controls.Component model={controls} />;
  }

  return (
    <>
      {layoutOrchestrator && <layoutOrchestrator.Component model={layoutOrchestrator} />}
      <Page navModel={navModel} pageNav={pageNav} browserTitle={browserTitle} layout={PageLayoutType.Custom}>
        {/* Custom layout skips PageHeader, where the page h1 normally lives. Render the
            dashboard title as the page h1 so heading navigation works for screen readers.
            Kiosk shows only panels, so there it stays for screen readers but is hidden visually. */}
        {!editPanel && <h1 className={kioskMode === KioskMode.Full ? 'sr-only' : styles.pageHeading}>{title}</h1>}
        {editPanel && <editPanel.Component model={editPanel} />}
        {!editPanel && <SandboxConsentBanner dashboardUid={uid} />}
        {!editPanel && (
          <DashboardSidebarSplitter
            dashboard={model}
            isEditing={isFullDashboardEditing(model.state)}
            // Only the preview gets the planning canvas; the building screen sits on a plain one.
            isPlanning={planning?.phase === 'preview'}
            controls={renderControls()}
            body={renderBody()}
            overlay={composerSession && <ComposerOverlay session={composerSession} />}
          />
        )}
        <DashboardOverlay dashboard={model} />
        {dashboardComposerEnabled() && (
          <ComposerOverAssistantEdit uid={uid} isEditing={Boolean(isEditing)} sessionOpen={Boolean(composerSession)} />
        )}
      </Page>
    </>
  );
}

function getStyles(theme: GrafanaTheme2) {
  return {
    pageHeading: css({
      fontSize: theme.typography.h4.fontSize,
      fontWeight: theme.typography.h4.fontWeight,
      lineHeight: theme.typography.h4.lineHeight,
      letterSpacing: theme.typography.h4.letterSpacing,
      margin: 0,
      padding: theme.spacing(1, 2, 0),
    }),
  };
}
