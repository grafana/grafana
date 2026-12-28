import { css, cx } from '@emotion/css';
import { type CSSProperties, useEffect, useLayoutEffect, useRef } from 'react';

import { type GrafanaTheme2, PageLayoutType } from '@grafana/data';
import { selectors } from '@grafana/e2e-selectors';
import { t, Trans } from '@grafana/i18n';
import { ErrorBoundaryAlert, LoadingPlaceholder, useStyles2, useTheme2 } from '@grafana/ui';
import { SplitPaneWrapper } from 'app/core/components/SplitPaneWrapper/SplitPaneWrapper';
import { useGrafana } from 'app/core/context/GrafanaContext';
import { useNavModel } from 'app/core/hooks/useNavModel';
import { type GrafanaRouteComponentProps } from 'app/core/navigation/types';
import { type ExploreQueryParams } from 'app/types/explore';
import { useSelector } from 'app/types/store';

import { Page } from '../../core/components/Page/Page';

import { CorrelationEditorModeBar } from './CorrelationEditorModeBar';
import { ExploreActions } from './ExploreActions';
import { ExploreDrawer } from './ExploreDrawer';
import { ExplorePaneContainer } from './ExplorePaneContainer';
import { useQueriesDrawerContext } from './QueriesDrawer/QueriesDrawerContext';
import RichHistoryContainer from './RichHistory/RichHistoryContainer';
import { useExplorePageContext } from './hooks/useExplorePageContext';
import { useExplorePageTitle } from './hooks/useExplorePageTitle';
import { useKeyboardShortcuts } from './hooks/useKeyboardShortcuts';
import { useSplitSizeUpdater } from './hooks/useSplitSizeUpdater';
import { useStateSync } from './hooks/useStateSync';
import { useTimeSrvFix } from './hooks/useTimeSrvFix';
import { isSplit, selectCorrelationDetails, selectPanesEntries } from './state/selectors';

const MIN_PANE_WIDTH = 200;

const QUERY_HISTORY_BUTTON_SELECTOR = `[data-testid="${selectors.components.QueryTab.queryHistoryButton}"]`;

// Position of the Query history button that opened the drawer, among all such buttons (split view renders one per
// pane). Kept outside the component so it survives Explore remounting while the drawer, whose state lives above the
// route, stays open.
let lastQueryHistoryButtonIndex: number | undefined;

function getQueryHistoryButtonIndex(element: HTMLElement | null): number | undefined {
  const button = element?.closest(QUERY_HISTORY_BUTTON_SELECTOR);
  if (!button) {
    return undefined;
  }
  const index = Array.from(document.querySelectorAll(QUERY_HISTORY_BUTTON_SELECTOR)).indexOf(button);
  return index >= 0 ? index : undefined;
}

export default function ExplorePage(props: GrafanaRouteComponentProps<{}, ExploreQueryParams>) {
  return <ExplorePageContent {...props} />;
}

function ExplorePageContent(props: GrafanaRouteComponentProps<{}, ExploreQueryParams>) {
  const styles = useStyles2(getStyles);
  const theme = useTheme2();
  useTimeSrvFix();
  useStateSync(props.queryParams);
  // We want  to set the title according to the URL and not to the state because the URL itself may lag
  // (due to how useStateSync above works) by a few milliseconds.
  // When a URL is pushed to the history, the browser also saves the title of the page and
  // if we were to update the URL on state change, the title would not match the URL.
  // Ultimately the URL is the single source of truth from which state is derived, the page title is not different
  useExplorePageTitle(props.queryParams);
  const { chrome } = useGrafana();
  const navModel = useNavModel('explore');
  const { updateSplitSize, widthCalc } = useSplitSizeUpdater(MIN_PANE_WIDTH);

  const panes = useSelector(selectPanesEntries);
  const hasSplit = useSelector(isSplit);
  const correlationDetails = useSelector(selectCorrelationDetails);
  const { drawerOpened, setDrawerOpened } = useQueriesDrawerContext();
  const previousDrawerFocusRef = useRef<HTMLElement | null>(null);
  const wasDrawerOpenedRef = useRef(drawerOpened);

  useLayoutEffect(() => {
    if (!wasDrawerOpenedRef.current && drawerOpened) {
      const active = document.activeElement instanceof HTMLElement ? document.activeElement : null;
      previousDrawerFocusRef.current = active;
      lastQueryHistoryButtonIndex = getQueryHistoryButtonIndex(active);
    }
    wasDrawerOpenedRef.current = drawerOpened;
  }, [drawerOpened]);
  const showCorrelationEditorBar = correlationDetails?.editorMode || false;

  useEffect(() => {
    //This is needed for breadcrumbs and topnav.
    //We should probably abstract this out at some point
    chrome.update({
      sectionNav: navModel,
    });
  }, [chrome, navModel]);

  useKeyboardShortcuts();
  useExplorePageContext(panes);

  // button = 4, padding = 1 x 2
  const parentStyle: CSSProperties = {
    height: showCorrelationEditorBar ? `calc(100% - ${theme.spacing(6)})` : '100%', // button = 4, padding = 1 x 2
  };

  const paneStyle: CSSProperties = {
    overflow: 'auto',
    display: 'flex',
    flexDirection: 'column',
    paddingLeft: theme.spacing(2),
    paddingRight: hasSplit ? theme.spacing(1) : theme.spacing(2),
  };

  const secondaryPaneStyle: CSSProperties = {
    overflow: 'auto',
    display: 'flex',
    flexDirection: 'column',
    paddingLeft: hasSplit ? theme.spacing(1) : 0,
    paddingRight: hasSplit ? theme.spacing(2) : 0,
  };

  return (
    <Page layout={PageLayoutType.Custom}>
      <div
        className={cx(styles.pageScrollbarWrapper, {
          [styles.correlationsEditorIndicator]: showCorrelationEditorBar,
        })}
      >
        <h1 className="sr-only">
          <Trans i18nKey="nav.explore.title">Explore</Trans>
        </h1>
        <ExploreActions />
        {showCorrelationEditorBar && <CorrelationEditorModeBar panes={panes} />}
        <SplitPaneWrapper
          splitOrientation="vertical"
          paneSize={widthCalc}
          minSize={MIN_PANE_WIDTH}
          maxSize={MIN_PANE_WIDTH * -1}
          primary="second"
          splitVisible={hasSplit}
          parentStyle={parentStyle}
          paneStyle={paneStyle}
          secondaryPaneStyle={secondaryPaneStyle}
          onDragFinished={(size) => size && updateSplitSize(size)}
        >
          {panes.map(([exploreId, pane]) => {
            return (
              <ErrorBoundaryAlert boundaryName="explore-pane" key={exploreId} style="page">
                {pane.initialized ? (
                  <ExplorePaneContainer exploreId={exploreId} />
                ) : (
                  <LoadingPlaceholder text={t('explore.pane.loading-placeholder', 'Loading...')} />
                )}
              </ErrorBoundaryAlert>
            );
          })}
        </SplitPaneWrapper>
        {drawerOpened && (
          <ExploreDrawer>
            <RichHistoryContainer
              onClose={() => {
                setDrawerOpened(false);
                const trigger = previousDrawerFocusRef.current;
                previousDrawerFocusRef.current = null;
                requestAnimationFrame(() => {
                  const buttons = document.querySelectorAll<HTMLElement>(QUERY_HISTORY_BUTTON_SELECTOR);
                  // The stored trigger is missing when Explore remounts with the drawer already open, and
                  // disconnected when its pane was replaced. Fall back to the Query history button in the same
                  // position, or to the only one, rather than guessing between panes.
                  let target: HTMLElement | null | undefined = trigger?.isConnected ? trigger : undefined;
                  if (!target) {
                    if (lastQueryHistoryButtonIndex !== undefined) {
                      // Undefined when the pane that opened the drawer has since been closed.
                      target = buttons[lastQueryHistoryButtonIndex];
                    }
                    if (!target && buttons.length === 1) {
                      target = buttons[0];
                    }
                  }
                  if (target?.isConnected && (!document.activeElement || document.activeElement === document.body)) {
                    target.focus();
                  }
                });
              }}
            />
          </ExploreDrawer>
        )}
      </div>
    </Page>
  );
}

const getStyles = (theme: GrafanaTheme2) => {
  return {
    pageScrollbarWrapper: css({
      width: '100%',
      flexGrow: 1,
      minHeight: 0,
      height: '100%',
      position: 'relative',
      overflow: 'hidden',
    }),
    correlationsEditorIndicator: css({
      borderLeft: `4px solid ${theme.colors.primary.main}`,
      borderRight: `4px solid ${theme.colors.primary.main}`,
      borderBottom: `4px solid ${theme.colors.primary.main}`,
      overflow: 'scroll',
    }),
  };
};
