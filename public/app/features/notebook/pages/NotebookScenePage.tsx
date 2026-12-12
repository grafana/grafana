import { css } from '@emotion/css';
import { Global } from '@emotion/react';
import { type CSSProperties, useEffect, useState } from 'react';
import { useMatch, useParams } from 'react-router-dom-v5-compat';
import { useMedia } from 'react-use';

import { PageLayoutType } from '@grafana/data';
import { locationService, useChromeHeaderHeight } from '@grafana/runtime';
import { useFlagDashboardNotebooks } from '@grafana/runtime/internal';
import { UrlSyncContextProvider } from '@grafana/scenes';
import { Box, useStyles2, useTheme2 } from '@grafana/ui';
import { useExtensionSidebarContext } from 'app/core/components/AppChrome/ExtensionSidebar/ExtensionSidebarProvider';
import { Page } from 'app/core/components/Page/Page';
import PageLoader from 'app/core/components/PageLoader/PageLoader';
import { PageNotFound } from 'app/core/components/PageNotFound/PageNotFound';
import { useGrafana } from 'app/core/context/GrafanaContext';
import { KioskMode } from 'app/types/dashboard';

import { NotebookAnalytics } from '../analytics/main';
import { setRouteNotebook } from '../composer/notebookComposerAccess';
import { useTrackNotebookVisitForFeedback } from '../feedback/useTrackNotebookVisitForFeedback';
import { NotebookPrompt } from '../scene/NotebookPrompt';
import { type NotebookScene } from '../scene/NotebookScene';
import { NotebookSceneControls } from '../scene/NotebookSceneControls';
import { NotebookSidebar } from '../scene/outline/NotebookSidebar';
import {
  NOTEBOOK_NEW_URL,
  newNotebookEntryPoint,
  notebookViewUrl,
  readNotebookLoadSource,
  removeNotebookLoadSourceParam,
  searchWithoutNotebookSource,
} from '../urls';

import { NotebookPageError } from './NotebookPageError';
import { getNotebookPageStateManager } from './NotebookPageStateManager';

// Fetch a notebook, build its composed NotebookScene, and render it. The page owns the chrome
// (breadcrumb, loading/error states); the scene owns time controls, cells and overlays.
export function NotebookScenePage() {
  // The route is registered unconditionally (getAppRoutes is not a React component), so the
  // feature flag is enforced here via the OpenFeature hook. When it is off the notebook page
  // is not a real route, so we render the standard not-found page.
  const notebooksEnabled = useFlagDashboardNotebooks();

  const { uid } = useParams();
  // Both routes render this page, and the blank one has no uid to tell them apart by. Matched against
  // the path rather than read off a route prop, so the page stays driven by the url like its edit mode.
  const isNew = Boolean(useMatch(NOTEBOOK_NEW_URL));
  const stateManager = getNotebookPageStateManager();
  const { scene, isLoading, loadError } = stateManager.useState();

  useEffect(() => {
    if (notebooksEnabled) {
      if (uid) {
        stateManager.loadNotebook(uid, readNotebookLoadSource());
        // Taken off straight away, so a copied address is clean. Reading it again here would find nothing,
        // which is why it is read in this effect and not while rendering: removing it changes the url.
        removeNotebookLoadSourceParam();
      } else if (isNew) {
        const source = newNotebookEntryPoint();
        stateManager.newNotebook(source);
        NotebookAnalytics.newStarted(source);
      }
    }

    return () => {
      stateManager.clearState();
    };
  }, [stateManager, uid, isNew, notebooksEnabled]);

  // Activated here, above UrlSyncContextProvider, rather than inside it. Deactivating the scene removes
  // every listener on it, including the ones url sync registered, and with the activation inside the
  // provider they were not restored: nothing wrote edit mode or the time range to the url again.
  const renderedScene = notebooksEnabled && scene && !(isNew && scene.state.uid) ? scene : undefined;
  useEffect(() => renderedScene?.activate(), [renderedScene]);

  if (!notebooksEnabled) {
    return <PageNotFound />;
  }

  if (!scene || (isNew && scene.state.uid)) {
    return loadError ? (
      <NotebookPageError error={loadError} />
    ) : (
      <Page navId="notebooks" layout={PageLayoutType.Canvas} data-testid="notebook-scene-page">
        <Box paddingY={4} display="flex" direction="column" alignItems="center">
          {isLoading && <PageLoader />}
        </Box>
      </Page>
    );
  }

  // Mounted for every notebook, including one with the time picker hidden: the scene syncs its edit
  // mode through NotebookSceneUrlSync, so skipping this would leave ?edit=true ignored and the
  // toggle unable to write the url. SceneTimeRange (from/to/timezone) and SceneRefreshPicker
  // (refresh) sync their own keys alongside it; the notebook has no dashboard chrome keys
  // (editPanel, editview, shareView) at all.
  return (
    <UrlSyncContextProvider scene={scene} updateUrlOnInit={true} createBrowserHistorySteps={true}>
      <NotebookDocument scene={scene} isNew={isNew} />
    </UrlSyncContextProvider>
  );
}

function NotebookDocument({ scene, isNew }: { scene: NotebookScene; isNew: boolean }) {
  // uid comes off the scene rather than the route param: it is the notebook's identity
  // (metadata.name), and the scene already carries it for the same reason it carries the title.
  const { title, uid } = scene.useState();
  // Varies with the mega menu, and this page is what knows there is an app header at all.
  const headerHeight = useChromeHeaderHeight();
  const [controlsHeight, setControlsHeight] = useState(0);
  const theme = useTheme2();
  // Same breakpoint NotebookSceneControls sticks from: below it the row scrolls away, so it takes no
  // room from the sidebar or from heading jumps.
  const controlsAreSticky = useMedia(`(min-width: ${theme.breakpoints.values.md}px)`);
  const { chrome } = useGrafana();
  const { kioskMode } = chrome.useState();
  const styles = useStyles2(getStyles);
  const { isOpen: sidebarOpen, presentation } = useExtensionSidebarContext();
  const sidebarFloats = sidebarOpen && presentation === 'floating';

  // Composer starts only on the notebook its route draws: see canEnterNotebookComposer.
  useEffect(() => setRouteNotebook(scene), [scene]);
  useTrackNotebookVisitForFeedback();

  // A blank notebook that has just been created by its first save: point the url at it instead of the
  // route that made it. Replace rather than push, or Back lands back on the blank route and reads as a
  // second empty notebook. Keep the scene's time range, but discard the launcher's analytics source.
  useEffect(() => {
    if (isNew && uid) {
      locationService.replace({
        pathname: notebookViewUrl(uid),
        search: searchWithoutNotebookSource(locationService.getLocation().search),
      });
    }
  }, [isNew, uid]);

  // The Notebooks nav section supplies the parent breadcrumb, so pageNav only carries the title.
  const pageNav = { text: title };

  const stickyStyle: CSSProperties & { '--notebook-sticky-top': string } = {
    '--notebook-sticky-top': `${(headerHeight ?? 0) + (controlsAreSticky ? controlsHeight : 0)}px`,
  };

  return (
    <Page
      navId="notebooks"
      pageNav={pageNav}
      layout={PageLayoutType.Custom}
      className={sidebarFloats ? styles.belowFloatingSidebar : undefined}
    >
      {/* The page scrolls on `body`, so undo and redo make the scrollbar come and go and the content
          would shift by its width. Only this surface: the embedded view and the PDF capture do not
          use this page. */}
      <Global styles={{ html: { scrollbarGutter: 'stable' } }} />
      {/* Composed here rather than by the scene: whether a surface shows the controls row is a
          property of the surface. Page's own wrapper is already a flex column, so this and the
          document below sit in it as siblings. The toolbar rides inside the row. */}
      <NotebookSceneControls model={scene} stickyOffset={headerHeight ?? 0} onHeightChange={setControlsHeight} />
      <Box display="flex" grow={1}>
        <Box display="flex" direction="column" flex={1} minWidth={0}>
          <div style={stickyStyle}>
            <scene.Component model={scene} />
          </div>
        </Box>
        {/* A display someone has put a notebook on has nobody navigating it, same as the dashboard. */}
        {kioskMode !== KioskMode.Full && (
          <NotebookSidebar
            scene={scene}
            stickyTop={(headerHeight ?? 0) + (controlsAreSticky ? controlsHeight : 0)}
            scrollingChromeHeight={controlsAreSticky ? 0 : controlsHeight}
          />
        )}
      </Box>
      <NotebookPrompt scene={scene} />
    </Page>
  );
}

export default NotebookScenePage;

const getStyles = () => ({
  // A stacking context, as the dashboard's container makes one (DashboardSidebarSplitter): above the mega
  // menu (z-index 2), so the time picker's inline popover opens over it, and below app chrome. The sticky
  // controls row (z-index sidemenu) and the Composer overlay then rank within the notebook only, under the
  // app header and the floating extension sidebar (navbarFixed + 1).
  belowFloatingSidebar: css({
    position: 'relative',
    zIndex: 3,
  }),
});
