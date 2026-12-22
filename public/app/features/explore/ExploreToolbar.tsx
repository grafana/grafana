import { css, cx } from '@emotion/css';
import { pick } from 'lodash';
import { type RefObject, useCallback, useLayoutEffect, useMemo, useRef, useState } from 'react';
import { shallowEqual } from 'react-redux';

import { type DataSourceInstanceListItem, type RawTimeRange, type GrafanaTheme2 } from '@grafana/data';
import { selectors } from '@grafana/e2e-selectors';
import { Trans, t } from '@grafana/i18n';
import { reportInteraction } from '@grafana/runtime';
import { useFlagGrafanaVisualDesignRefresh } from '@grafana/runtime/internal';
import {
  defaultIntervals,
  PageToolbar,
  RefreshPicker,
  SetInterval,
  ToolbarButton,
  ButtonGroup,
  useStyles2,
} from '@grafana/ui';
import { contextSrv } from 'app/core/services/context_srv';
import { DataSourcePicker } from 'app/features/datasources/components/picker/DataSourcePicker';
import { CORRELATION_EDITOR_POST_CONFIRM_ACTION } from 'app/types/explore';
import { type StoreState, useDispatch, useSelector } from 'app/types/store';

import { updateFiscalYearStartMonthForSession, updateTimeZoneForSession } from '../profile/state/reducers';
import { getFiscalYearStartMonth, getTimeZone } from '../profile/state/selectors';

import { ExploreTimeControls } from './ExploreTimeControls';
import { LiveTailButton } from './LiveTailButton';
import { ShortLinkButtonMenu } from './ShortLinkButtonMenu';
import { ToolbarExtensionPoint } from './extensions/ToolbarExtensionPoint';
import { changeDatasource } from './state/datasource';
import { changeCorrelationHelperData } from './state/explorePane';
import {
  splitClose,
  splitOpen,
  maximizePaneAction,
  evenPaneResizeAction,
  changeCorrelationEditorDetails,
} from './state/main';
import { cancelQueries, runQueries, selectIsWaitingForData } from './state/query';
import { isLeftPaneSelector, isSplit, selectCorrelationDetails, selectPanesEntries } from './state/selectors';
import { syncTimes, changeRefreshInterval } from './state/time';
import { LiveTailControls } from './useLiveTailControls';

const getStyles = (theme: GrafanaTheme2, splitted: Boolean, visualRefreshEnabled: boolean) => ({
  rotateIcon: css({
    '> div > svg': {
      transform: 'rotate(180deg)',
    },
  }),
  toolbarButton: css({
    display: 'flex',
    justifyContent: 'center',
    marginRight: theme.spacing(0.5),
    width: splitted && theme.spacing(6),
  }),
  pageToolbar: css({
    background: theme.flags.visualDesignRefresh ? theme.colors.background.page : theme.colors.background.canvas,
    borderTopLeftRadius: theme.shape.radius.lg,
    borderTopRightRadius: theme.shape.radius.lg,
    padding: theme.spacing(2, 0),
  }),
});

const MAX_COMPACTION_LEVEL = 3;

function measureToolbarWidths(nav: HTMLElement, rightItemCount: number) {
  const navStyle = getComputedStyle(nav);
  const paddingX = (parseFloat(navStyle.paddingLeft) || 0) + (parseFloat(navStyle.paddingRight) || 0);
  const availableWidth = nav.clientWidth - paddingX;

  const leftWrapper = nav.firstElementChild;
  const rightRow = nav.lastElementChild;
  if (!(leftWrapper instanceof HTMLElement) || !(rightRow instanceof HTMLElement) || leftWrapper === rightRow) {
    return { availableWidth, neededWidth: 0 };
  }

  const navGap = parseFloat(navStyle.columnGap) || 0;
  const leftWidth = Math.max(leftWrapper.scrollWidth, leftWrapper.offsetWidth);

  const rightGap = parseFloat(getComputedStyle(rightRow).columnGap) || 0;
  const count = Math.min(rightItemCount, rightRow.children.length);
  let rightWidth = Math.max(0, count - 1) * rightGap;
  for (let i = 0; i < count; i++) {
    const child = rightRow.children[i];
    if (child instanceof HTMLElement) {
      rightWidth += child.offsetWidth;
    }
  }

  return { availableWidth, neededWidth: leftWidth + navGap + rightWidth };
}

interface CompactionState {
  contentKey: string;
  level: number;
  requiredWidths: number[];
}

// Progressively compacts toolbar items based on the toolbar's own measured overflow instead of the
// pane's scroll-container width (which excludes ContentOutline) or hardcoded pixel thresholds.
function useToolbarCompaction(
  rightItemCount: number,
  contentKey: string
): { toolbarRef: RefObject<HTMLDivElement | null>; compactionLevel: number } {
  const toolbarRef = useRef<HTMLDivElement | null>(null);
  const [compaction, setCompaction] = useState<CompactionState>({
    contentKey,
    level: 0,
    requiredWidths: [],
  });
  const compactionLevel = compaction.contentKey === contentKey ? compaction.level : 0;

  const evaluate = useCallback(
    (allowExpand: boolean) => {
      const nav = toolbarRef.current?.firstElementChild;
      if (!(nav instanceof HTMLElement)) {
        return;
      }

      const { availableWidth, neededWidth } = measureToolbarWidths(nav, rightItemCount);
      if (availableWidth <= 0) {
        return;
      }

      setCompaction((prev) => {
        const currentLevel = prev.contentKey === contentKey ? prev.level : 0;
        const requiredWidths = prev.contentKey === contentKey ? prev.requiredWidths : [];

        if (neededWidth > availableWidth && currentLevel < MAX_COMPACTION_LEVEL) {
          const nextRequiredWidths = requiredWidths.slice(0, currentLevel);
          nextRequiredWidths[currentLevel] = neededWidth;
          return { contentKey, level: currentLevel + 1, requiredWidths: nextRequiredWidths };
        }

        if (allowExpand && currentLevel > 0) {
          let targetLevel = currentLevel;
          while (targetLevel > 0) {
            const requiredWidth = requiredWidths[targetLevel - 1];
            if (requiredWidth === undefined || availableWidth < requiredWidth) {
              break;
            }
            targetLevel--;
          }
          if (targetLevel !== currentLevel) {
            return {
              contentKey,
              level: targetLevel,
              requiredWidths: requiredWidths.slice(0, targetLevel),
            };
          }
        }

        return prev;
      });
    },
    [contentKey, rightItemCount]
  );

  useLayoutEffect(() => {
    evaluate(false);
  }, [compactionLevel, evaluate]);

  useLayoutEffect(() => {
    const nav = toolbarRef.current?.firstElementChild;
    if (!(nav instanceof HTMLElement) || typeof ResizeObserver === 'undefined') {
      return;
    }

    // Container resize can both collapse and expand; child resize only collapses (e.g. lazy-loaded
    // toolbar extensions) so shrinking items after compaction cannot trigger an expand loop.
    const containerObserver = new ResizeObserver(() => evaluate(true));
    containerObserver.observe(nav);

    const contentObserver = new ResizeObserver(() => evaluate(false));
    const leftWrapper = nav.firstElementChild;
    const rightRow = nav.lastElementChild;
    if (leftWrapper instanceof HTMLElement) {
      contentObserver.observe(leftWrapper);
    }
    if (rightRow instanceof HTMLElement && rightRow !== leftWrapper) {
      contentObserver.observe(rightRow);
      const count = Math.min(rightItemCount, rightRow.children.length);
      for (let i = 0; i < count; i++) {
        contentObserver.observe(rightRow.children[i]);
      }
    }

    return () => {
      containerObserver.disconnect();
      contentObserver.disconnect();
    };
  }, [evaluate, rightItemCount]);

  return { toolbarRef, compactionLevel };
}

interface Props {
  exploreId: string;
  onChangeTime: (range: RawTimeRange, changedByScanner?: boolean) => void;
  onContentOutlineToogle: () => void;
  isContentOutlineOpen: boolean;
}

export function ExploreToolbar({ exploreId, onChangeTime, onContentOutlineToogle, isContentOutlineOpen }: Props) {
  const visualRefreshEnabled = useFlagGrafanaVisualDesignRefresh();
  const dispatch = useDispatch();
  const splitted = useSelector(isSplit);
  const styles = useStyles2(getStyles, splitted, visualRefreshEnabled);

  const timeZone = useSelector((state: StoreState) => getTimeZone(state.user));
  const fiscalYearStartMonth = useSelector((state: StoreState) => getFiscalYearStartMonth(state.user));
  const { refreshInterval, datasourceInstance, range, isLive, isPaused, syncedTimes } = useSelector(
    (state: StoreState) => ({
      ...pick(state.explore.panes[exploreId]!, 'refreshInterval', 'datasourceInstance', 'range', 'isLive', 'isPaused'),
      syncedTimes: state.explore.syncedTimes,
    }),
    shallowEqual
  );
  const loading = useSelector(selectIsWaitingForData(exploreId));
  const isLargerPane = useSelector((state: StoreState) => state.explore.largerExploreId === exploreId);

  const panes = useSelector(selectPanesEntries);
  const correlationDetails = useSelector(selectCorrelationDetails);
  const isCorrelationsEditorMode = correlationDetails?.editorMode || false;
  const isLeftPane = useSelector(isLeftPaneSelector(exploreId));

  const showTimeControls = !isLive;
  const showShareButton = !splitted || !isLeftPane;
  const showLiveTailButton = Boolean(datasourceInstance?.meta.streaming);
  const rightItemCount = 3 + Number(showTimeControls) + Number(showShareButton) + Number(showLiveTailButton);

  const timeRangeKey = `${typeof range.raw.from === 'string' ? range.raw.from : range.from.valueOf()}:${typeof range.raw.to === 'string' ? range.raw.to : range.to.valueOf()}:${timeZone}`;
  const contentKey = `${splitted}:${isLeftPane}:${isLive}:${showLiveTailButton}:${refreshInterval ?? ''}:${datasourceInstance?.uid ?? ''}:${timeRangeKey}`;

  const { toolbarRef, compactionLevel } = useToolbarCompaction(rightItemCount, contentKey);
  const compactActions = compactionLevel >= 1;
  const showSmallTimePicker = compactionLevel >= 2;
  const showSmallDataSourcePicker = compactionLevel >= 3;

  const shouldRotateSplitIcon = useMemo(
    () => (isLeftPane && isLargerPane) || (!isLeftPane && !isLargerPane),
    [isLeftPane, isLargerPane]
  );

  const refreshPickerLabel = t('explore.toolbar.refresh-picker-run', 'Run query');
  const refreshPickerCancelLabel = t('explore.toolbar.refresh-picker-cancel', 'Cancel');
  const tooltipLabel = loading ? refreshPickerCancelLabel : refreshPickerLabel;

  const onChangeDatasource = async (dsSettings: DataSourceInstanceListItem) => {
    if (!isCorrelationsEditorMode) {
      dispatch(changeDatasource({ exploreId, datasource: dsSettings.uid, options: { importQueries: true } }));
    } else {
      if (correlationDetails?.correlationDirty || correlationDetails?.queryEditorDirty) {
        // prompt will handle datasource change if needed
        dispatch(
          changeCorrelationEditorDetails({
            isExiting: true,
            postConfirmAction: {
              exploreId: exploreId,
              action: CORRELATION_EDITOR_POST_CONFIRM_ACTION.CHANGE_DATASOURCE,
              changeDatasourceUid: dsSettings.uid,
              isActionLeft: isLeftPane,
            },
          })
        );
      } else {
        // if the left pane is changing, clear helper data for right pane
        if (isLeftPane) {
          panes.forEach((pane) => {
            dispatch(
              changeCorrelationHelperData({
                exploreId: pane[0],
                correlationEditorHelperData: undefined,
              })
            );
          });
        }

        dispatch(changeDatasource({ exploreId, datasource: dsSettings.uid, options: { importQueries: true } }));
      }
    }
  };

  const onRunQuery = (loading = false) => {
    if (loading) {
      return dispatch(cancelQueries(exploreId));
    } else {
      return dispatch(runQueries({ exploreId }));
    }
  };

  const onChangeTimeZone = (timezone: string) => dispatch(updateTimeZoneForSession(timezone));

  const onOpenSplitView = () => {
    dispatch(splitOpen());
    reportInteraction('grafana_explore_split_view_opened', { origin: 'menu' });
  };

  const onCloseSplitView = () => {
    if (isCorrelationsEditorMode) {
      if (correlationDetails?.correlationDirty || correlationDetails?.queryEditorDirty) {
        // if dirty, prompt
        dispatch(
          changeCorrelationEditorDetails({
            isExiting: true,
            postConfirmAction: {
              exploreId: exploreId,
              action: CORRELATION_EDITOR_POST_CONFIRM_ACTION.CLOSE_PANE,
              isActionLeft: isLeftPane,
            },
          })
        );
      } else {
        // otherwise, clear helper data and close
        panes.forEach((pane) => {
          dispatch(
            changeCorrelationHelperData({
              exploreId: pane[0],
              correlationEditorHelperData: undefined,
            })
          );
        });
        dispatch(splitClose(exploreId));
        reportInteraction('grafana_explore_split_view_closed');
      }
    } else {
      dispatch(splitClose(exploreId));
      reportInteraction('grafana_explore_split_view_closed');
    }
  };

  const onClickResize = () => {
    if (isLargerPane) {
      dispatch(evenPaneResizeAction());
    } else {
      dispatch(maximizePaneAction({ exploreId }));
    }
  };

  const onChangeTimeSync = () => {
    dispatch(syncTimes(exploreId));
  };

  const onChangeFiscalYearStartMonth = (fiscalyearStartMonth: number) =>
    dispatch(updateFiscalYearStartMonthForSession(fiscalyearStartMonth));

  const onChangeRefreshInterval = (refreshInterval: string) => {
    dispatch(changeRefreshInterval({ exploreId, refreshInterval }));
  };

  return (
    <div ref={toolbarRef}>
      {refreshInterval && <SetInterval func={onRunQuery} interval={refreshInterval} loading={loading} />}
      <PageToolbar
        aria-label={t('explore.toolbar.aria-label', 'Explore toolbar')}
        data-testid={selectors.pages.Explore.toolbar.bar}
        leftItems={[
          <ToolbarButton
            key="content-outline"
            variant="canvas"
            tooltip={t('explore.explore-toolbar.tooltip-content-outline', 'Content outline')}
            data-testid={selectors.pages.Explore.toolbar.contentOutline}
            icon="list-ui-alt"
            iconOnly={splitted || compactActions}
            onClick={onContentOutlineToogle}
            aria-expanded={isContentOutlineOpen}
            aria-controls={isContentOutlineOpen ? `content-outline-container-${exploreId}` : undefined}
            className={styles.toolbarButton}
          >
            <Trans i18nKey="explore.explore-toolbar.outline">Outline</Trans>
          </ToolbarButton>,
          <DataSourcePicker
            key={`${exploreId}-ds-picker`}
            mixed={!isCorrelationsEditorMode}
            onChange={onChangeDatasource}
            current={datasourceInstance?.getRef()}
            hideTextValue={showSmallDataSourcePicker}
            width={showSmallDataSourcePicker ? 8 : undefined}
          />,
          <ToolbarExtensionPoint
            key="toolbar-extension-point"
            exploreId={exploreId}
            timeZone={timeZone}
            extensionsToShow="queryless"
          />,
        ].filter(Boolean)}
        forceShowLeftItems
        className={styles.pageToolbar}
      >
        {[
          !splitted ? (
            <ToolbarButton
              variant="canvas"
              key="split"
              data-testid={selectors.pages.Explore.toolbar.split}
              tooltip={t('explore.toolbar.split-tooltip', 'Split the pane')}
              onClick={onOpenSplitView}
              icon="columns"
              iconOnly={compactActions}
              disabled={isLive}
            >
              <Trans i18nKey="explore.toolbar.split-title">Split</Trans>
            </ToolbarButton>
          ) : (
            <ButtonGroup key="split-controls">
              <ToolbarButton
                variant="canvas"
                tooltip={
                  isLargerPane
                    ? t('explore.toolbar.split-narrow', 'Narrow pane')
                    : t('explore.toolbar.split-widen', 'Widen pane')
                }
                onClick={onClickResize}
                icon={isLargerPane ? 'gf-movepane-left' : 'gf-movepane-right'}
                iconOnly={true}
                className={cx(shouldRotateSplitIcon && styles.rotateIcon)}
              />
              <ToolbarButton
                data-testid={selectors.pages.Explore.toolbar.closeSplit}
                tooltip={t('explore.toolbar.split-close-tooltip', 'Close split pane')}
                onClick={onCloseSplitView}
                icon="times"
                iconOnly={compactActions}
                variant="canvas"
              >
                <Trans i18nKey="explore.toolbar.split-close"> Close </Trans>
              </ToolbarButton>
            </ButtonGroup>
          ),
          <ToolbarExtensionPoint
            key="toolbar-extension-point"
            exploreId={exploreId}
            timeZone={timeZone}
            extensionsToShow="basic"
          />,
          showTimeControls && (
            <ExploreTimeControls
              key="timeControls"
              exploreId={exploreId}
              range={range}
              timeZone={timeZone}
              fiscalYearStartMonth={fiscalYearStartMonth}
              onChangeTime={onChangeTime}
              splitted={splitted}
              syncedTimes={syncedTimes}
              onChangeTimeSync={onChangeTimeSync}
              hideText={showSmallTimePicker}
              onChangeTimeZone={onChangeTimeZone}
              onChangeFiscalYearStartMonth={onChangeFiscalYearStartMonth}
            />
          ),
          <RefreshPicker
            key="refreshPicker"
            onIntervalChanged={onChangeRefreshInterval}
            value={refreshInterval}
            isLoading={loading}
            text={compactActions ? undefined : refreshPickerLabel}
            loadingText={compactActions ? undefined : refreshPickerCancelLabel}
            tooltip={compactActions ? tooltipLabel : undefined}
            intervals={contextSrv.getValidIntervals(defaultIntervals)}
            isLive={isLive}
            onRefresh={() => onRunQuery(loading)}
            noIntervalPicker={isLive}
            primary={true}
            width={compactActions ? '35px' : undefined}
            data-testid={selectors.pages.Explore.toolbar.refreshPicker}
          />,
          showShareButton && <ShortLinkButtonMenu key="share" hideText={compactActions} />,
          showLiveTailButton && (
            <LiveTailControls key="liveControls" exploreId={exploreId}>
              {(c) => {
                const controls = {
                  ...c,
                  start: () => {
                    reportInteraction('grafana_explore_logs_live_tailing_clicked', {
                      datasourceType: datasourceInstance?.type,
                    });
                    c.start();
                  },
                };
                return (
                  <LiveTailButton
                    splitted={splitted || compactActions}
                    isLive={isLive}
                    isPaused={isPaused}
                    start={controls.start}
                    pause={controls.pause}
                    resume={controls.resume}
                    stop={controls.stop}
                  />
                );
              }}
            </LiveTailControls>
          ),
        ].filter(Boolean)}
      </PageToolbar>
    </div>
  );
}
