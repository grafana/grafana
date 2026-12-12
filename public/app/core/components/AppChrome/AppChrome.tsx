import { css, cx } from '@emotion/css';
import { useBooleanFlagValue } from '@openfeature/react-sdk';
import classNames from 'clsx';
import { Resizable } from 're-resizable';
import { lazy, type PropsWithChildren, Suspense, useEffect } from 'react';
import { useWindowSize } from 'react-use';

import { type GrafanaTheme2, store } from '@grafana/data';
import { Trans } from '@grafana/i18n';
import { locationSearchToObject, locationService, useScopes } from '@grafana/runtime';
import {
  useFlagGrafanaAssistantPageCanvas,
  useFlagGrafanaExtensionSidebarFloating,
  useFlagGrafanaExtensionSidebarMultiple,
  useFlagGrafanaExtensionSidebarPlacements,
  useFlagGrafanaMegaMenuPeekAndDock,
  useFlagGrafanaScopesDashboardsMegaMenu,
  useFlagGrafanaVisualDesignRefresh,
  isSignedInOrAnonymous,
} from '@grafana/runtime/internal';
import { ErrorBoundaryAlert, floatingUtils, getDragStyles, LinkButton, useStyles2 } from '@grafana/ui';
import { DRAWER_INSIDE_ATTRIBUTE } from '@grafana/ui/internal';
import { SplashScreenModal } from 'app/core/components/SplashScreenModal/SplashScreenModal';
import { useGrafana } from 'app/core/context/GrafanaContext';
import { useMediaQueryMinWidth } from 'app/core/hooks/useMediaQueryMinWidth';
import { ScopesDashboards } from 'app/features/scopes/dashboards/ScopesDashboards';

import { AppChromeMenu } from './AppChromeMenu';
import { type AppChromeService, DOCKED_LOCAL_STORAGE_KEY } from './AppChromeService';
import { ExtensionSidebar } from './ExtensionSidebar/ExtensionSidebar';
import { type ExtensionSidebarSlot, useExtensionSidebarContext } from './ExtensionSidebar/ExtensionSidebarProvider';
import {
  getMaxExtensionSidebarHeight,
  MAX_EXTENSION_SIDEBAR_WIDTH,
  MIN_EXTENSION_SIDEBAR_HEIGHT,
  MIN_EXTENSION_SIDEBAR_WIDTH,
} from './ExtensionSidebar/constants';
import { type ExtensionSidebarDockSide, fitDockedWidths } from './ExtensionSidebar/extensionSidebarLayout';
import { DOCKED_SIDEBAR_ATTRIBUTE } from './ExtensionSidebar/useFloatingDrag';
import { LazyFeatureControlFloating } from './FeatureControl/LazyFeatureControl';
import { MegaMenu } from './MegaMenu/MegaMenu';
import { MENU_WIDTH, SCOPES_PANEL_WIDTH } from './MegaMenu/menuWidth';
import { useApplyMegaMenuWidth } from './MegaMenu/useApplyMegaMenuWidth';
import { useNavFlagExposures } from './MegaMenu/useNavFlagExposures';
import { useMegaMenuFocusHelper } from './MegaMenu/utils';
import { PageAreaEndsAboveDockContext } from './PageAreaEnd';
import { isPageCovered, PAGE_CANVAS_PANE_ID, PageCanvasFrame } from './PageCanvas/PageCanvasFrame';
import { PageCanvasJoinContext } from './PageCanvas/PageCanvasJoin';
import { usePageCanvas } from './PageCanvas/usePageCanvas';
import { ReturnToPrevious } from './ReturnToPrevious/ReturnToPrevious';
import { SingleTopBar } from './TopBar/SingleTopBar';
import { getChromeHeaderLevelHeight, useChromeHeaderLevels } from './TopBar/useChromeHeaderHeight';
import { AutoOpenMegaMenuForScopedContent } from './useAutoOpenMegaMenuForScopedContent';

export const EXTENSION_SIDEBAR_FLOATING_TESTID = 'extension-sidebar-floating';
const SIDE_PANEL_WIDTH = '240px';

const CommandPalette = lazy(() =>
  import('app/features/commandPalette/CommandPalette').then((module) => ({ default: module.CommandPalette }))
);

export interface Props extends PropsWithChildren<{}> {}

export function AppChrome({ children }: Props) {
  const { chrome } = useGrafana();
  const visualRefreshEnabled = useFlagGrafanaVisualDesignRefresh();
  const scopesMegaMenuEnabled = useFlagGrafanaScopesDashboardsMegaMenu();
  const megaMenuPeekAndDock = useFlagGrafanaMegaMenuPeekAndDock();
  useApplyMegaMenuWidth();
  // The provider's limit: more than one sidebar may be open only with all three flags on.
  const extensionSidebarFloating = useFlagGrafanaExtensionSidebarFloating();
  const extensionSidebarPlacements = useFlagGrafanaExtensionSidebarPlacements();
  const extensionSidebarMultiple = useFlagGrafanaExtensionSidebarMultiple();
  const multipleExtensionSidebars = extensionSidebarFloating && extensionSidebarPlacements && extensionSidebarMultiple;
  const {
    slots: extensionSidebarSlots,
    hiddenSlots: hiddenExtensionSidebarSlots,
    extensionSidebarWidth,
    setExtensionSidebarWidth,
    extensionSidebarLeftWidth,
    setExtensionSidebarLeftWidth,
    extensionSidebarHeight,
    setExtensionSidebarHeight,
    floatingWidthOf,
  } = useExtensionSidebarContext();
  const isExtensionSidebarOpen = extensionSidebarSlots.length > 0;
  // Each edge holds at most one sidebar; floating ones take no edge.
  const dockedOn = (side: ExtensionSidebarDockSide) =>
    extensionSidebarSlots.some((slot) => slot.presentation === 'docked' && slot.dockSide === side);
  const isExtensionSidebarDockedRight = dockedOn('right');
  const isExtensionSidebarDockedLeft = dockedOn('left');
  const isExtensionSidebarDockedBottom = dockedOn('bottom');
  // Two side docks share main's bound for one. When a sidebar opens or moves onto a side without room it takes the
  // minimum width, written; the other gives up only what is still missing. Nothing grows back.
  const dockedOnBothSides = isExtensionSidebarDockedLeft && isExtensionSidebarDockedRight;
  const newestDockedSide = extensionSidebarSlots
    .filter((slot) => slot.presentation === 'docked' && slot.dockSide !== 'bottom')
    .pop()?.dockSide;
  useEffect(() => {
    if (!dockedOnBothSides) {
      return;
    }
    const left = extensionSidebarLeftWidth;
    const right = extensionSidebarWidth;
    const fitted = fitDockedWidths({
      left,
      right,
      budget: MAX_EXTENSION_SIDEBAR_WIDTH,
      infringing: newestDockedSide === 'left' ? 'left' : 'right',
    });
    if (fitted.left !== left) {
      setExtensionSidebarLeftWidth(fitted.left);
    }
    if (fitted.right !== right) {
      setExtensionSidebarWidth(fitted.right);
    }
  }, [
    dockedOnBothSides,
    newestDockedSide,
    extensionSidebarLeftWidth,
    extensionSidebarWidth,
    setExtensionSidebarLeftWidth,
    setExtensionSidebarWidth,
  ]);
  // Floating, a sidebar sits above drawers, so an open drawer must not hide it from keyboard and screen reader users.
  const floatingSidebarAttributes = (slot: ExtensionSidebarSlot) =>
    slot.presentation === 'floating' ? { [DRAWER_INSIDE_ATTRIBUTE]: '' } : {};
  const state = chrome.useState();
  useNavFlagExposures(!state.chromeless);
  const scopes = useScopes();
  const isSplashScreenEnabled = useBooleanFlagValue('splashScreen', false);
  const pageCanvasEnabled = useFlagGrafanaAssistantPageCanvas();
  // A signed-out user gets no canvas
  const shouldShowCanvas = pageCanvasEnabled && !state.chromeless && isSignedInOrAnonymous();
  const { canvas: pageCanvas, pane: pageCanvasPane } = usePageCanvas(shouldShowCanvas, state);
  // With a canvas, its tab strip stays above the page, so the page scrolls inside the page area as it does beside the
  // docked sidebar.
  const pageAreaContained = !state.chromeless && (isExtensionSidebarOpen || pageCanvas !== null);
  // A pane tab leaves the page inert, so "Skip to main content" lands on the pane covering it.
  const mainContentId = isPageCovered(pageCanvas) ? PAGE_CANVAS_PANE_ID : 'pageContent';

  const menuDockedAndOpen = !state.chromeless && state.megaMenuDocked && state.megaMenuOpen;
  const isScopesDashboardsOpen = Boolean(
    !state.chromeless && !scopesMegaMenuEnabled && scopes?.state.enabled && scopes?.state.drawerOpened
  );

  // How far the page content starts from the window's left edge: past the docked nav and the scopes dashboards,
  // matching `pageContainerMenuDocked*`. A left-docked sidebar sits there.
  const navOffset = [
    '0px',
    menuDockedAndOpen ? MENU_WIDTH : `${SCOPES_PANEL_WIDTH}px`,
    `calc(${MENU_WIDTH} + ${SCOPES_PANEL_WIDTH}px)`,
  ][Number(menuDockedAndOpen) + Number(isScopesDashboardsOpen)];

  const headerLevels = useChromeHeaderLevels();
  const fitsSidePanel = useMediaQueryMinWidth('md');
  const showSidePanel = Boolean(state.sidePanel && fitsSidePanel && !state.chromeless && !isScopesDashboardsOpen);
  const showCompactSidePanel = Boolean(state.sidePanel && !fitsSidePanel && !state.chromeless);
  const styles = useStyles2(getStyles, headerLevels, getChromeHeaderLevelHeight(), visualRefreshEnabled);
  const contentSizeStyles = useStyles2(
    getContentSizeStyles,
    extensionSidebarWidth,
    navOffset,
    extensionSidebarHeight,
    showSidePanel ? SIDE_PANEL_WIDTH : undefined,
    visualRefreshEnabled,
    extensionSidebarLeftWidth,
    isExtensionSidebarDockedLeft,
    isExtensionSidebarDockedRight
  );
  const dragStyles = useStyles2(getDragStyles, 'middle');
  const isSmallScreen = !useMediaQueryMinWidth('sm');
  const { height: windowHeight } = useWindowSize();

  useResponsiveDockedMegaMenu(chrome);
  useMegaMenuFocusHelper(state.megaMenuOpen, state.megaMenuDocked, state.megaMenuPeek);

  const contentClass = cx({
    [styles.content]: true,
    [styles.contentChromeless]: state.chromeless,
    [styles.contentWithSidebar]: pageAreaContained,
  });

  // Where the page area starts and how wide it is, past the docked nav and beside the docked sidebar. With the page
  // canvas these apply to its frame, so the tab strip, the pane and the page share them.
  const pageAreaClass = cx({
    [styles.pageContainerMenuDocked]: menuDockedAndOpen,
    [styles.pageContainerScopesDocked]: isScopesDashboardsOpen && !menuDockedAndOpen,
    [styles.pageContainerMenuDockedScopes]: menuDockedAndOpen && isScopesDashboardsOpen,
    [styles.pageContainerSidePanel]: showSidePanel && !menuDockedAndOpen,
    [styles.pageContainerSidePanelDocked]: showSidePanel && menuDockedAndOpen,
    // Floating takes no width from the page; each docked sidebar takes its own edge's.
    [contentSizeStyles.contentWidth]: !state.chromeless && !isSmallScreen && isExtensionSidebarDockedRight,
    // Docked on the left, the sidebar takes its width from the start of the page, after the nav.
    [contentSizeStyles.contentDockedLeft]: !state.chromeless && !isSmallScreen && isExtensionSidebarDockedLeft,
    // Docked at the bottom, it takes its height from the page's bottom instead, so the page ends above it.
    [contentSizeStyles.contentDockedBottom]: !state.chromeless && !isSmallScreen && isExtensionSidebarDockedBottom,
  });

  // The page learns whether a canvas strip sits on it and whether the sidebar is docked below it, where the page keeps
  // its card's bottom edge in view.
  const pageEndsAboveDock = !state.chromeless && !isSmallScreen && isExtensionSidebarDockedBottom;
  const pageChildren = (
    <PageAreaEndsAboveDockContext.Provider value={pageEndsAboveDock}>
      {pageCanvasEnabled ? (
        <PageCanvasJoinContext.Provider value={pageCanvas !== null}>{children}</PageCanvasJoinContext.Provider>
      ) : (
        children
      )}
    </PageAreaEndsAboveDockContext.Provider>
  );

  const renderPage = (covered: boolean) => (
    <main
      className={cx(styles.pageContainer, !pageCanvasEnabled && pageAreaClass, {
        [styles.pageContainerCompactSidePanel]: showCompactSidePanel,
        [styles.pageContainerWithSidebar]: pageAreaContained,
      })}
      id="pageContent"
      tabIndex={-1}
      // A pane tab covers the page, which stays mounted and laid out underneath, out of reach.
      inert={covered}
      aria-hidden={covered || undefined}
    >
      {showCompactSidePanel && <div className={styles.sidePanelCompact}>{state.sidePanel?.compact}</div>}
      {pageChildren}
    </main>
  );

  const handleMegaMenu = () => {
    chrome.setMegaMenuOpen(!state.megaMenuOpen);
  };

  const { pathname, search } = locationService.getLocation();
  const url = pathname + search;
  const shouldShowReturnToPrevious = state.returnToPrevious && url !== state.returnToPrevious.href;

  // Clear returnToPrevious when the page is manually navigated to
  useEffect(() => {
    if (state.returnToPrevious && url === state.returnToPrevious.href) {
      chrome.clearReturnToPrevious('auto_dismissed');
    }
    // We only want to pay attention when the location changes
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [chrome, url]);

  // Sync updates from kiosk mode query string back into app chrome
  useEffect(() => {
    const queryParams = locationSearchToObject(search);
    chrome.setKioskModeFromUrl(queryParams.kiosk);
  }, [chrome, search]);

  // Chromeless routes are without topNav, mega menu, search & command palette
  // We check chromeless twice here instead of having a separate path so {children}
  // doesn't get re-mounted when chromeless goes from true to false.
  return (
    <div
      id={floatingUtils.BOUNDARY_ELEMENT_ID}
      className={classNames('main-view', {
        'main-view--chrome-hidden': state.chromeless,
      })}
    >
      {!state.chromeless && (
        <>
          <LinkButton
            className={styles.skipLink}
            href={`#${mainContentId}`}
            onClick={(e) => {
              e.preventDefault();
              document.getElementById(mainContentId)?.focus();
            }}
          >
            <Trans i18nKey="app-chrome.skip-content-button">Skip to main content</Trans>
          </LinkButton>
          {menuDockedAndOpen && (
            <MegaMenu className={styles.dockedMegaMenu} onClose={() => chrome.setMegaMenuOpen(false)} />
          )}
          <header className={cx(styles.topNav, menuDockedAndOpen && styles.topNavMenuDocked)}>
            <SingleTopBar
              sectionNav={state.sectionNav.node}
              pageNav={state.pageNav}
              onToggleMegaMenu={handleMegaMenu}
              onToggleKioskMode={chrome.onToggleKioskMode}
              actions={state.actions}
              breadcrumbActions={state.breadcrumbActions}
              scopes={scopes}
              showToolbarLevel={headerLevels === 2}
            />
          </header>
        </>
      )}
      <div className={contentClass}>
        <div className={cx(styles.panes, { [styles.panesWithSidebar]: isExtensionSidebarOpen || pageCanvas !== null })}>
          {!state.chromeless && !scopesMegaMenuEnabled && (
            <div
              className={cx(styles.scopesDashboardsContainer, {
                [styles.scopesDashboardsContainerDocked]: menuDockedAndOpen,
              })}
            >
              <ErrorBoundaryAlert boundaryName="scopes-dashboards">
                <ScopesDashboards />
              </ErrorBoundaryAlert>
            </div>
          )}
          {showSidePanel && (
            <div
              className={cx(styles.sidePanelContainer, {
                [styles.sidePanelContainerDocked]: menuDockedAndOpen,
                // A sidebar docked on the left comes first, so the panel starts after it.
                [contentSizeStyles.sidePanelAfterSidebar]: isExtensionSidebarDockedLeft,
              })}
            >
              {state.sidePanel?.full}
            </div>
          )}
          {pageCanvasEnabled ? (
            <PageCanvasFrame
              canvas={pageCanvas}
              pane={pageCanvasPane}
              className={pageAreaClass}
              renderPage={renderPage}
            />
          ) : (
            renderPage(false)
          )}
          {!state.chromeless &&
            [...extensionSidebarSlots, ...hiddenExtensionSidebarSlots].map((slot, index) => {
              const hidden = slot.floatingHidden || hiddenExtensionSidebarSlots.includes(slot);
              const floating = slot.presentation === 'floating';
              const dockedLeft = !floating && slot.dockSide === 'left';
              const dockedBottom = !floating && slot.dockSide === 'bottom';
              const width = dockedLeft ? extensionSidebarLeftWidth : extensionSidebarWidth;
              // Beside another side dock, a handle stops where that dock leaves no more of the shared bound.
              const maxWidth =
                dockedOnBothSides && !dockedBottom && !floating
                  ? Math.max(
                      MIN_EXTENSION_SIDEBAR_WIDTH,
                      MAX_EXTENSION_SIDEBAR_WIDTH - (dockedLeft ? extensionSidebarWidth : extensionSidebarLeftWidth)
                    )
                  : MAX_EXTENSION_SIDEBAR_WIDTH;
              // Keyed by component, so a sidebar moving to another edge, or floating, never remounts. While only one
              // sidebar may be open, the one container stays mounted as one component replaces another, as it always did.
              const key = multipleExtensionSidebars ? slot.componentId : index;
              return isSmallScreen ? (
                <div
                  key={key}
                  className={cx(
                    styles.sidebarContainerFloating,
                    floating && [
                      styles.sidebarContainerFloatingBar,
                      floatingWidthStyle(floatingWidthOf(slot.pluginId)),
                    ],
                    hidden && styles.sidebarContainerHidden
                  )}
                  data-testid={EXTENSION_SIDEBAR_FLOATING_TESTID}
                  {...floatingSidebarAttributes(slot)}
                >
                  <ExtensionSidebar slot={slot} />
                </div>
              ) : (
                // Docked on any edge and floating share one container per sidebar, so the extension never remounts:
                // it stays after the page in the DOM, so the tab order does not change either. Floating only
                // restyles it and turns off resizing; docking on the left moves it next to the nav, resized from its
                // right edge, and docking at the bottom moves it below the page, between the side docks, resized
                // from its top edge.
                <Resizable
                  key={key}
                  className={cx(styles.sidebarContainer, {
                    [styles.sidebarContainerDockedLeft]: dockedLeft,
                    [styles.sidebarContainerDockedBottom]: dockedBottom,
                    [contentSizeStyles.sidebarAfterNav]: dockedLeft,
                    [contentSizeStyles.sidebarBetweenDocks]: dockedBottom,
                    [styles.sidebarContainerFloatingBar]: floating,
                    [floatingWidthStyle(floatingWidthOf(slot.pluginId))]: floating,
                    [styles.sidebarContainerHidden]: hidden,
                  })}
                  // Docked at the bottom it spans the page; on a side, the page's full height.
                  size={dockedBottom ? { width: 'auto', height: extensionSidebarHeight } : { width, height: 'auto' }}
                  enable={
                    floating ? false : dockedLeft ? { right: true } : dockedBottom ? { top: true } : { left: true }
                  }
                  onResize={(_evt, _direction, ref) => {
                    const { width: newWidth, height } = ref.getBoundingClientRect();
                    if (dockedBottom) {
                      setExtensionSidebarHeight(height);
                    } else if (dockedLeft) {
                      setExtensionSidebarLeftWidth(newWidth);
                    } else {
                      setExtensionSidebarWidth(newWidth);
                    }
                  }}
                  handleClasses={{
                    left: dragStyles.dragHandleVertical,
                    right: dragStyles.dragHandleVertical,
                    top: dragStyles.dragHandleHorizontal,
                  }}
                  handleStyles={{ left: { left: -7 }, right: { right: -7 }, top: { top: -7 } }}
                  // Floating has its own, lower minimum; an inline min-width would override `floatingWidth`. Docked at
                  // the bottom, the width follows the page and only the height is bounded.
                  minWidth={floating || dockedBottom ? undefined : MIN_EXTENSION_SIDEBAR_WIDTH}
                  maxWidth={dockedBottom ? undefined : maxWidth}
                  minHeight={dockedBottom ? MIN_EXTENSION_SIDEBAR_HEIGHT : undefined}
                  maxHeight={dockedBottom ? getMaxExtensionSidebarHeight(windowHeight) : undefined}
                  {...floatingSidebarAttributes(slot)}
                  {...(floating || hidden ? {} : { [DOCKED_SIDEBAR_ATTRIBUTE]: slot.dockSide })}
                >
                  <ExtensionSidebar slot={slot} />
                </Resizable>
              );
            })}
        </div>
      </div>
      {/* A peek opens a closed docked menu over the page. The overlay stays mounted while docked, so the menu opens in it
          as it does from undocked, and its dialog does not take focus on mount. */}
      {!state.chromeless && (megaMenuPeekAndDock || !state.megaMenuDocked) && <AppChromeMenu />}
      {!state.chromeless && (
        <Suspense fallback={null}>
          <CommandPalette />
        </Suspense>
      )}
      {!state.chromeless && isSplashScreenEnabled && <SplashScreenModal />}
      {!state.chromeless && <LazyFeatureControlFloating />}
      {scopesMegaMenuEnabled && <AutoOpenMegaMenuForScopedContent chrome={chrome} />}
      {shouldShowReturnToPrevious && state.returnToPrevious && (
        <ReturnToPrevious
          href={state.returnToPrevious.href}
          title={state.returnToPrevious.title}
          // Docked at the bottom, the Assistant takes the window's bottom edge; the button stays above it.
          bottomInset={pageEndsAboveDock ? extensionSidebarHeight : 0}
        />
      )}
    </div>
  );
}

/**
 * When having docked mega menu we automatically undock it on smaller screens
 */
function useResponsiveDockedMegaMenu(chrome: AppChromeService) {
  const dockedMenuLocalStorageState = store.getBool(DOCKED_LOCAL_STORAGE_KEY, true);
  const isLargeScreen = useMediaQueryMinWidth('xl');

  useEffect(() => {
    // if undocked we do not need to do anything
    if (!dockedMenuLocalStorageState) {
      return;
    }

    const state = chrome.state.getValue();
    if (isLargeScreen && !state.megaMenuDocked) {
      chrome.setMegaMenuDocked(true, false);
      chrome.setMegaMenuOpen(true);
    } else if (!isLargeScreen && state.megaMenuDocked) {
      chrome.setMegaMenuDocked(false, false);
      chrome.setMegaMenuOpen(false);
    }
  }, [isLargeScreen, chrome, dockedMenuLocalStorageState]);
}

const getStyles = (theme: GrafanaTheme2, headerLevels: number, headerHeight: number, visualRefreshEnabled: boolean) => {
  // The chrome draws the right half of the card, so it is there while a lazy page is still loading.
  // The page's own card is flattened to sit inside it.
  const pageCardJoinedToNav = {
    background: 'transparent',
    border: 'none',
    borderRadius: 'unset',
    margin: `0 calc(${theme.spacing(0.5)} + 1px) calc(${theme.spacing(0.5)} + 1px) 0`,
  } as const;

  const pageCardFrame = (left: string) => ({
    isolation: 'isolate' as const,
    position: 'relative' as const,
    '&::before': {
      content: '""',
      position: 'absolute' as const,
      zIndex: -1,
      top: 0,
      bottom: theme.spacing(0.5),
      left,
      right: theme.spacing(0.5),
      background: theme.colors.background.page,
      border: `1px solid ${theme.colors.border.weak}`,
      borderLeft: 'none',
      borderRadius: theme.shape.radius.lg,
      borderBottomLeftRadius: 'unset',
      borderTopLeftRadius: 'unset',
    },
  });

  return {
    content: css({
      label: 'page-content',
      display: 'flex',
      flexDirection: 'column',
      paddingTop: headerLevels * headerHeight,
      flexGrow: 1,
      height: 'auto',
    }),
    contentWithSidebar: css({
      height: '100vh',
      overflow: 'hidden',
    }),
    contentChromeless: css({
      paddingTop: 0,
    }),
    dockedMegaMenu: css({
      background: visualRefreshEnabled ? theme.colors.background.canvas : theme.colors.background.primary,
      borderRight: visualRefreshEnabled ? undefined : `1px solid ${theme.colors.border.weak}`,
      display: 'none',
      height: '100%',
      position: 'fixed',
      top: 0,
      width: MENU_WIDTH,
      zIndex: 2,

      [theme.breakpoints.up('xl')]: {
        display: 'flex',
        flexDirection: 'column',
      },
    }),
    scopesDashboardsContainer: css({
      position: 'fixed',
      height: `calc(100% - ${headerHeight}px)`,
      zIndex: 1,
    }),
    scopesDashboardsContainerDocked: css(
      {
        left: MENU_WIDTH,
      },
      visualRefreshEnabled && {
        left: `calc(${MENU_WIDTH} + ${theme.spacing(0.5)})`,
      }
    ),
    topNav: css({
      display: 'flex',
      position: 'fixed',
      zIndex: theme.zIndex.navbarFixed,
      left: 0,
      right: 0,
      background: visualRefreshEnabled ? theme.colors.background.canvas : theme.colors.background.primary,
      flexDirection: 'column',
    }),
    topNavMenuDocked: css({
      left: MENU_WIDTH,
    }),
    panes: css({
      display: 'flex',
      flexDirection: 'column',
      flexGrow: 1,
      label: 'page-panes',
    }),
    panesWithSidebar: css({
      height: '100%',
      overflow: 'hidden',
      position: 'relative',
    }),
    sidePanelContainer: css(
      {
        position: 'fixed',
        top: headerLevels * headerHeight,
        bottom: 0,
        left: 0,
        width: SIDE_PANEL_WIDTH,
        overflowY: 'auto',
        zIndex: 1,
        borderRight: `1px solid ${theme.colors.border.weak}`,
      },
      // Forms the left edge of the page card, so the card's own left border and corners are dropped (see pageContainerSidePanel)
      visualRefreshEnabled && {
        bottom: theme.spacing(0.5),
        left: theme.spacing(0.5),
        background: theme.colors.background.page,
        border: `1px solid ${theme.colors.border.weak}`,
        borderRadius: theme.shape.radius.lg,
        borderBottomRightRadius: 'unset',
        borderTopRightRadius: 'unset',
      }
    ),
    sidePanelCompact: css({
      padding: visualRefreshEnabled ? theme.spacing(1.5, 1.5, 1) : theme.spacing(1, 2, 1),
    }),
    pageContainerCompactSidePanel: css(
      visualRefreshEnabled && {
        isolation: 'isolate',
        position: 'relative',
        '&::before': {
          content: '""',
          position: 'absolute',
          zIndex: -1,
          top: 0,
          bottom: theme.spacing(0.5),
          left: theme.spacing(0.5),
          right: theme.spacing(0.5),
          background: theme.colors.background.page,
          border: `1px solid ${theme.colors.border.weak}`,
          borderRadius: theme.shape.radius.lg,
        },
        '& [data-page-card]': {
          ...pageCardJoinedToNav,
          margin: `0 calc(${theme.spacing(0.5)} + 1px) calc(${theme.spacing(0.5)} + 1px)`,
        },
      }
    ),
    sidePanelContainerDocked: css(
      {
        left: MENU_WIDTH,
      },
      visualRefreshEnabled && {
        left: `calc(${MENU_WIDTH} + ${theme.spacing(0.5)})`,
      }
    ),
    pageContainerSidePanel: css(
      {
        paddingLeft: SIDE_PANEL_WIDTH,
      },
      visualRefreshEnabled && {
        paddingLeft: `calc(${SIDE_PANEL_WIDTH} + ${theme.spacing(0.5)})`,
        ...pageCardFrame(`calc(${SIDE_PANEL_WIDTH} + ${theme.spacing(0.5)})`),
        '& [data-page-card]': pageCardJoinedToNav,
      }
    ),
    pageContainerSidePanelDocked: css(
      {
        paddingLeft: `calc(${MENU_WIDTH} + ${SIDE_PANEL_WIDTH})`,
      },
      visualRefreshEnabled && {
        paddingLeft: `calc(${MENU_WIDTH} + ${SIDE_PANEL_WIDTH} + ${theme.spacing(0.5)})`,
        ...pageCardFrame(`calc(${MENU_WIDTH} + ${SIDE_PANEL_WIDTH} + ${theme.spacing(0.5)})`),
        '& [data-page-card]': pageCardJoinedToNav,
      }
    ),
    pageContainerMenuDocked: css({
      paddingLeft: MENU_WIDTH,
    }),
    pageContainerScopesDocked: css({
      paddingLeft: `${SCOPES_PANEL_WIDTH}px`,
    }),
    pageContainerMenuDockedScopes: css({
      paddingLeft: `calc(${MENU_WIDTH} + ${SCOPES_PANEL_WIDTH}px)`,
    }),
    pageContainer: css({
      label: 'page-container',
      display: 'flex',
      flexDirection: 'column',
      flexGrow: 1,
    }),
    pageContainerWithSidebar: css({
      overflow: 'auto',
      height: '100%',
      minHeight: 0,
    }),
    skipLink: css({
      position: 'fixed',
      top: -1000,

      ':focus': {
        left: theme.spacing(1),
        top: theme.spacing(1),
        zIndex: theme.zIndex.portal,
      },
    }),
    sidebarContainer: css({
      // the `Resizeable` component overrides the needed `position` and `height`
      // eslint-disable-next-line @typescript-eslint/consistent-type-assertions
      position: 'fixed !important' as 'fixed',
      top: headerHeight,
      bottom: 0,
      zIndex: theme.zIndex.navbarFixed + 1,
      right: 0,
    }),
    // Below the whole header, so the toolbar row keeps its full width; its `left` comes from `getContentSizeStyles`.
    sidebarContainerDockedLeft: css({
      top: headerLevels * headerHeight,
      right: 'auto',
    }),
    // Below the page, up to the window's right edge; its `left` comes from `getContentSizeStyles`, its height inline.
    sidebarContainerDockedBottom: css({
      top: 'auto',
      right: 0,
    }),
    // A panel anchored to the bottom right: content-driven height, no chrome of its own.
    // Its width comes from `getContentSizeStyles`.
    sidebarContainerFloatingBar: css({
      // `Resizable` sets width and height inline.
      // eslint-disable-next-line @typescript-eslint/consistent-type-assertions
      height: 'auto !important' as 'auto',
      top: 'auto',
      left: 'auto',
      // Matches the page's own padding, so the snap points (which reuse this inset) line up with its panes.
      right: theme.spacing(2),
      bottom: theme.spacing(2),
      background: 'transparent',
      // The sidebar inside can be moved off this box; the box itself must not block the page.
      pointerEvents: 'none',
      // Above drawers and their mask (modalBackdrop), so the Assistant stays usable beside, for example, panel
      // inspect; below modal dialogs, and below the portal that tooltips and menus (its own included) render in.
      zIndex: theme.zIndex.modalBackdrop + 1,
    }),
    // A page holds the floating sidebar hidden: it stays mounted, so it takes over the page's prompt at once.
    sidebarContainerHidden: css({
      display: 'none',
    }),
    sidebarContainerFloating: css({
      position: 'fixed',
      top: headerLevels * headerHeight,
      bottom: 0,
      left: 0,
      right: 0,
      zIndex: theme.zIndex.navbarFixed + 1,
    }),
  };
};

/** A floating sidebar's width: its plugin's, within the window. `Resizable` sets width inline. */
const floatingWidthStyle = (width: number) =>
  // eslint-disable-next-line @typescript-eslint/consistent-type-assertions
  css({ width: `min(${width}px, calc(100% - 32px)) !important` as 'auto' });

const getContentSizeStyles = (
  theme: GrafanaTheme2,
  extensionSidebarWidth = 0,
  navOffset = '0px',
  extensionSidebarHeight = 0,
  sidePanelWidth?: string,
  visualRefreshEnabled = false,
  extensionSidebarLeftWidth = 0,
  dockedLeft = false,
  dockedRight = false
) => {
  // Past the nav and the side panel, where the page content starts
  const pageOffset = sidePanelWidth
    ? `calc(${navOffset} + ${sidePanelWidth}${visualRefreshEnabled ? ` + ${theme.spacing(0.5)}` : ''})`
    : navOffset;
  return {
    contentWidth: css({
      maxWidth: `calc(100% - ${extensionSidebarWidth}px) !important`,
    }),
    // Replaces `pageContainerMenuDocked*`'s padding, which only reserves the nav.
    contentDockedLeft: css({
      paddingLeft: `calc(${pageOffset} + ${extensionSidebarLeftWidth}px) !important`,
      // The page card's left edge moves over with the side panel, so it still meets the panel.
      ...(sidePanelWidth &&
        visualRefreshEnabled && {
          '&::before': { left: `calc(${pageOffset} + ${extensionSidebarLeftWidth}px) !important` },
        }),
    }),
    // Docked on the left, the sidebar starts past the nav, ahead of the side panel.
    sidebarAfterNav: css({
      left: navOffset,
    }),
    // Docked at the bottom, the sidebar spans the page: past the nav, a left dock and the side panel, which runs the
    // page's full height, up to a right dock.
    sidebarBetweenDocks: css({
      left: `calc(${pageOffset} + ${dockedLeft ? extensionSidebarLeftWidth : 0}px)`,
      right: `${dockedRight ? extensionSidebarWidth : 0}px`,
    }),
    // The side panel moves over for a sidebar docked on the left.
    sidePanelAfterSidebar: css({
      left: `calc(${navOffset} + ${extensionSidebarLeftWidth}px${sidePanelWidth && visualRefreshEnabled ? ` + ${theme.spacing(0.5)}` : ''})`,
    }),
    // The page keeps its width and ends where the sidebar starts, rather than scrolling under it.
    contentDockedBottom: css({
      maxHeight: `calc(100% - ${extensionSidebarHeight}px) !important`,
    }),
  };
};
