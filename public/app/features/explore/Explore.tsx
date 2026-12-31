import { css, cx } from '@emotion/css';
import { get, groupBy } from 'lodash';
import { memo, useCallback, useLayoutEffect, useMemo, useRef, useState } from 'react';
import { connect, type ConnectedProps } from 'react-redux';
import AutoSizer, { type HorizontalSize } from 'react-virtualized-auto-sizer';

import {
  type AbsoluteTimeRange,
  type DataFrame,
  type EventBus,
  getNextRefId,
  type GrafanaTheme2,
  hasToggleableQueryFiltersSupport,
  LoadingState,
  type QueryFixAction,
  type RawTimeRange,
  type SplitOpenOptions,
  store,
  SupplementaryQueryType,
} from '@grafana/data';
import { selectors } from '@grafana/e2e-selectors';
import { t } from '@grafana/i18n';
import { reportInteraction, getDataSourceInstance, getDataSourceInstanceSettings } from '@grafana/runtime';
import { type DataQuery } from '@grafana/schema';
import {
  type AdHocFilterItem,
  ErrorBoundaryAlert,
  PanelContainer,
  ScrollContainer,
  type Themeable2,
  withTheme2,
} from '@grafana/ui';
import { FILTER_FOR_OPERATOR, FILTER_OUT_OPERATOR } from '@grafana/ui/internal';
import { MIXED_DATASOURCE_NAME } from 'app/plugins/datasource/mixed/MixedDataSource';
import { type StoreState } from 'app/types/store';

import { getTimeZone } from '../profile/state/selectors';

import { CONTENT_OUTLINE_LOCAL_STORAGE_KEYS, ContentOutline } from './ContentOutline/ContentOutline';
import { ContentOutlineContextProvider } from './ContentOutline/ContentOutlineContext';
import { ContentOutlineItem } from './ContentOutline/ContentOutlineItem';
import { CorrelationHelper } from './CorrelationHelper';
import { CustomContainer } from './CustomContainer';
import { ExploreToolbar } from './ExploreToolbar';
import { FlameGraphExploreContainer } from './FlameGraph/FlameGraphExploreContainer';
import { GraphContainer } from './Graph/GraphContainer';
import LogsContainer from './Logs/LogsContainer';
import { LogsSamplePanel } from './Logs/LogsSamplePanel';
import { NoData } from './NoData';
import { NoDataSourceCallToAction } from './NoDataSourceCallToAction';
import { NodeGraphContainer } from './NodeGraph/NodeGraphContainer';
import { QueryRows } from './QueryRows';
import RawPrometheusContainer from './RawPrometheus/RawPrometheusContainer';
import { ResponseErrorContainer } from './ResponseErrorContainer';
import { SecondaryActions } from './SecondaryActions';
import { createQueryEditorInsertionRegistry } from './SignalExplorer/queryEditorInsertion';
import TableContainer from './Table/TableContainer';
import { TraceViewContainer } from './TraceView/TraceViewContainer';
import { changeDatasource } from './state/datasource';
import { changeSize, changeCompactMode } from './state/explorePane';
import { splitOpen } from './state/main';
import {
  addQueryRow,
  changeQueries,
  modifyQueries,
  scanStart,
  scanStopAction,
  selectIsWaitingForData,
  setQueries,
  setSupplementaryQueryEnabled,
} from './state/query';
import { isSplit, selectExploreDSMaps } from './state/selectors';
import { updateTimeRange } from './state/time';
import { appendToQueryExpr, type ExprTextKind, isPrometheusPane } from './utils/prometheus';

const getStyles = (theme: GrafanaTheme2) => {
  return {
    exploreMain: css({
      label: 'exploreMain',
      // Is needed for some transition animations to work.
      position: 'relative',
      marginTop: theme.spacing(1),
      display: 'flex',
      flexDirection: 'column',
      gap: theme.spacing(1),
    }),
    queryContainer: css({
      label: 'queryContainer',
      padding: theme.spacing(1),
    }),
    exploreContainer: css({
      label: 'exploreContainer',
      display: 'flex',
      flexDirection: 'column',
      marginBottom: theme.spacing(2),
    }),
    wrapper: css({
      position: 'absolute',
      top: 0,
      left: 0,
      right: 0,
      bottom: 0,
      display: 'flex',
    }),
  };
};

interface ExploreProps extends Themeable2 {
  exploreId: string;
  theme: GrafanaTheme2;
  eventBus: EventBus;
  setShowQueryInspector: (value: boolean) => void;
  showQueryInspector: boolean;
}

export type Props = ExploreProps & ConnectedProps<typeof connector>;

/**
 * Explore provides an area for quick query iteration for a given datasource.
 * Once a datasource is selected it populates the query section at the top.
 * When queries are run, their results are being displayed in the main section.
 * The datasource determines what kind of query editor it brings, and what kind
 * of results viewers it supports. The state is managed entirely in Redux.
 *
 * SPLIT VIEW
 *
 * Explore can have two Explore areas side-by-side. This is handled in `Wrapper.tsx`.
 * Since there can be multiple Explores (e.g., left and right) each action needs
 * the `exploreId` as first parameter so that the reducer knows which Explore state
 * is affected.
 *
 * DATASOURCE REQUESTS
 *
 * A click on Run Query creates transactions for all DataQueries for all expanded
 * result viewers. New runs are discarding previous runs. Upon completion a transaction
 * saves the result. The result viewers construct their data from the currently existing
 * transactions.
 *
 * The result viewers determine some of the query options sent to the datasource, e.g.,
 * `format`, to indicate eventual transformations by the datasources' result transformers.
 */

export const Explore = memo(function Explore(props: Props) {
  const {
    datasourceInstance,
    exploreId,
    graphResult,
    queryResponse,
    isLive,
    theme,
    showMetrics,
    showTable,
    showRawPrometheus,
    showLogs,
    showTrace,
    showCustom,
    showNodeGraph,
    showFlameGraph,
    showLogsSample,
    correlationEditorDetails,
    correlationEditorHelperData,
    showQueryInspector,
    setShowQueryInspector,
    compact,
    editSavedQueryRef,
    addingSavedQuery,
    queries,
    queryKeys,
    range,
    timeZone,
    eventBus,
    syncedTimes,
    logsSample,
    queriesChangedIndexAtRun,
    updateTimeRange,
    setQueries,
    changeCompactMode,
    changeDatasource,
    modifyQueries,
    addQueryRow,
    changeSize,
    scanStart,
    scanStopAction,
    setSupplementaryQueryEnabled,
  } = props;

  const [contentOutlineVisible, setContentOutlineVisible] = useState(() =>
    store.getBool(CONTENT_OUTLINE_LOCAL_STORAGE_KEYS.visible, true)
  );
  const [scrollElement, setScrollElement] = useState<HTMLDivElement | undefined>(undefined);
  // Created once per pane, like the class instance fields they replace.
  const [graphEventBus] = useState(() => eventBus.newScopedBus('graph', { onlyLocal: false }));
  const [logsEventBus] = useState(() => eventBus.newScopedBus('logs', { onlyLocal: false }));
  const [queryEditorInsertion] = useState(() => createQueryEditorInsertionRegistry());

  // Callbacks handed to memoized children (logs, content outline) must keep a stable identity
  // while still reading the latest queries and datasource, or every query edit re-renders them.
  const latestPropsRef = useRef(props);
  useLayoutEffect(() => {
    latestPropsRef.current = props;
  });

  const scrollContainerRef = useCallback((element: HTMLDivElement | null) => {
    setScrollElement(element ?? undefined);
  }, []);

  const onChangeTime = useCallback(
    (rawRange: RawTimeRange) => {
      updateTimeRange({ exploreId, rawRange });
    },
    [updateTimeRange, exploreId]
  );

  const onAddToQuery = useCallback(
    (refId: string, text: string, kind: ExprTextKind) => {
      if (queryEditorInsertion.insert(refId, text, kind)) {
        return;
      }
      const { changeQueries, exploreId, queries } = latestPropsRef.current;
      changeQueries({ exploreId, queries: appendToQueryExpr(queries, refId, text, kind) });
    },
    [queryEditorInsertion]
  );

  const onContentOutlineToogle = useCallback(() => {
    store.set(CONTENT_OUTLINE_LOCAL_STORAGE_KEYS.visible, !contentOutlineVisible);
    const newContentOutlineVisible = compact ? true : !contentOutlineVisible;
    reportInteraction('explore_toolbar_contentoutline_clicked', {
      item: 'outline',
      type: newContentOutlineVisible ? 'open' : 'close',
    });
    setContentOutlineVisible(newContentOutlineVisible);
    changeCompactMode(exploreId, false);
  }, [contentOutlineVisible, compact, changeCompactMode, exploreId]);

  /**
   * Used by Logs details.
   * Returns true if the query identified by `refId` has a filter with the provided key and value.
   * @alpha
   */
  const isFilterLabelActive = useCallback(async (key: string, value: string | number, refId?: string) => {
    const query = latestPropsRef.current.queries.find((q) => q.refId === refId);
    if (!query) {
      return false;
    }
    const ds = await getDataSourceInstance(query.datasource);
    if (hasToggleableQueryFiltersSupport(ds) && ds.queryHasFilter(query, { key, value: value.toString() })) {
      return true;
    }
    return false;
  }, []);

  /**
   * Used by Logs details.
   */
  const onModifyQueries = useCallback(
    (action: QueryFixAction, refId?: string) => {
      const modifier = async (query: DataQuery, modification: QueryFixAction) => {
        // This gives Logs Details support to modify the query that produced the log line.
        // If not present, all queries are modified.
        if (refId && refId !== query.refId) {
          return query;
        }
        const { datasource } = query;
        if (datasource == null) {
          return query;
        }
        const ds = await getDataSourceInstance(datasource);
        const toggleableFilters = ['ADD_FILTER', 'ADD_FILTER_OUT'];
        if (hasToggleableQueryFiltersSupport(ds) && toggleableFilters.includes(modification.type)) {
          return ds.toggleQueryFilter(query, {
            type: modification.type === 'ADD_FILTER' ? 'FILTER_FOR' : 'FILTER_OUT',
            options: modification.options ?? {},
            frame: modification.frame,
          });
        }
        if (ds.modifyQuery) {
          return ds.modifyQuery(query, modification);
        } else {
          return query;
        }
      };
      modifyQueries(exploreId, action, modifier);
    },
    [modifyQueries, exploreId]
  );

  /**
   * Used by Logs details.
   */
  const onClickFilterLabel = useCallback(
    (key: string, value: string | number, frame?: DataFrame) => {
      onModifyQueries(
        {
          type: 'ADD_FILTER',
          options: { key, value: value.toString() },
          frame,
        },
        frame?.refId
      );
    },
    [onModifyQueries]
  );

  /**
   * Used by Logs details.
   */
  const onClickFilterOutLabel = useCallback(
    (key: string, value: string | number, frame?: DataFrame) => {
      onModifyQueries(
        {
          type: 'ADD_FILTER_OUT',
          options: { key, value: value.toString() },
          frame,
        },
        frame?.refId
      );
    },
    [onModifyQueries]
  );

  /**
   * Used by Logs Popover Menu.
   */
  const onClickFilterString = useCallback(
    (value: string | number, refId?: string) => {
      onModifyQueries({ type: 'ADD_STRING_FILTER', options: { value: value.toString() } }, refId);
    },
    [onModifyQueries]
  );

  /**
   * Used by Logs Popover Menu.
   */
  const onClickFilterOutString = useCallback(
    (value: string | number, refId?: string) => {
      onModifyQueries({ type: 'ADD_STRING_FILTER_OUT', options: { value: value.toString() } }, refId);
    },
    [onModifyQueries]
  );

  const onCellFilterAdded = useCallback(
    (filter: AdHocFilterItem) => {
      const { value, key, operator } = filter;
      if (operator === FILTER_FOR_OPERATOR) {
        onClickFilterLabel(key, value);
      }

      if (operator === FILTER_OUT_OPERATOR) {
        onClickFilterOutLabel(key, value);
      }
    },
    [onClickFilterLabel, onClickFilterOutLabel]
  );

  const onClickAddQueryRowButton = useCallback(() => {
    addQueryRow(exploreId, queryKeys.length);
  }, [addQueryRow, exploreId, queryKeys.length]);

  const onResize = useCallback(
    (size: HorizontalSize) => {
      changeSize(exploreId, size);
    },
    [changeSize, exploreId]
  );

  const onStartScanning = useCallback(() => {
    // Scanner will trigger a query
    scanStart(exploreId);
  }, [scanStart, exploreId]);

  const onStopScanning = useCallback(() => {
    scanStopAction({ exploreId });
  }, [scanStopAction, exploreId]);

  const onUpdateTimeRange = useCallback(
    (absoluteRange: AbsoluteTimeRange) => {
      updateTimeRange({ exploreId, absoluteRange });
    },
    [updateTimeRange, exploreId]
  );

  /**
   * Used for interaction from the visualizations. Will open split view in compact mode.
   */
  const onSplitOpen = useCallback((panelType: string) => {
    return async (options?: SplitOpenOptions) => {
      let compact = false;

      /**
       * Temporary fix grafana-clickhouse-datasource as it requires the query editor to be fully rendered to update the query
       * Proposed fixes:
       * - https://github.com/grafana/clickhouse-datasource/issues/1363 - handle query update in data source
       * - https://github.com/grafana/grafana/issues/110868 - allow data links to provide meta info if the link can be handled in compact mode (default to false)
       * Update:
       * More data source may struggle with this setting: https://github.com/grafana/grafana/issues/112075
       * We're making it enabled for tempo only and will try to make it optional for other data sources in the future.
       */
      const dsType = (await getDataSourceInstanceSettings({ uid: options?.datasourceUid }))?.type;
      if (dsType === 'tempo' || options?.queries?.every((q) => q.datasource?.type === 'tempo')) {
        compact = true;
      }

      const { splitOpen, datasourceInstance, queries, exploreId } = latestPropsRef.current;
      splitOpen(options ? { ...options, compact } : options);
      if (options && datasourceInstance) {
        const target = (await getDataSourceInstanceSettings(options.datasourceUid))?.type;
        const source =
          datasourceInstance.uid === MIXED_DATASOURCE_NAME
            ? get(queries, '0.datasource.type')
            : datasourceInstance.type;
        const tracking = {
          origin: 'panel',
          panelType,
          source,
          target,
          exploreId,
        };
        reportInteraction('grafana_explore_split_view_opened', tracking);
      }
    };
  }, []);

  const splitOpenFnLogs = useMemo(() => onSplitOpen('logs'), [onSplitOpen]);

  const onPinLineCallback = useCallback(() => {
    setContentOutlineVisible(true);
  }, []);

  const renderEmptyState = (exploreContainerStyles: string) => {
    return (
      <div className={cx(exploreContainerStyles)}>
        <NoDataSourceCallToAction />
      </div>
    );
  };

  const renderNoData = () => {
    return <NoData />;
  };

  const renderCustom = (width: number) => {
    const groupedByPlugin = groupBy(queryResponse?.customFrames, 'meta.preferredVisualisationPluginId');

    return Object.entries(groupedByPlugin).map(([pluginId, frames], index) => {
      return (
        <ContentOutlineItem panelId={pluginId} title={pluginId} icon="plug" key={index}>
          <CustomContainer
            key={index}
            timeZone={timeZone}
            pluginId={pluginId}
            frames={frames}
            state={queryResponse.state}
            timeRange={queryResponse.timeRange}
            height={400}
            width={width}
            splitOpenFn={onSplitOpen(pluginId)}
            eventBus={eventBus}
          />
        </ContentOutlineItem>
      );
    });
  };

  const renderGraphPanel = (width: number) => {
    return (
      <ContentOutlineItem panelId="Graph" title={t('explore.explore.title-graph', 'Graph')} icon="graph-bar">
        <GraphContainer
          data={graphResult!}
          height={showFlameGraph ? 180 : 400}
          width={width}
          timeRange={queryResponse.timeRange}
          timeZone={timeZone}
          onChangeTime={onUpdateTimeRange}
          annotations={queryResponse.annotations}
          splitOpenFn={onSplitOpen('graph')}
          loadingState={queryResponse.state}
          eventBus={graphEventBus}
          queriesChangedIndexAtRun={queriesChangedIndexAtRun}
        />
      </ContentOutlineItem>
    );
  };

  const renderTablePanel = (width: number) => {
    return (
      <ContentOutlineItem panelId="Table" title={t('explore.explore.title-table', 'Table')} icon="table">
        <TableContainer
          ariaLabel={selectors.pages.Explore.General.table}
          width={width}
          exploreId={exploreId}
          onCellFilterAdded={onCellFilterAdded}
          timeZone={timeZone}
          splitOpenFn={onSplitOpen('table')}
          eventBus={eventBus}
        />
      </ContentOutlineItem>
    );
  };

  const renderRawPrometheus = (width: number) => {
    return (
      <ContentOutlineItem
        panelId="Raw Prometheus"
        title={t('explore.explore.title-raw-prometheus', 'Raw Prometheus')}
        icon="gf-prometheus"
      >
        <RawPrometheusContainer
          showRawPrometheus={true}
          ariaLabel={selectors.pages.Explore.General.table}
          width={width}
          exploreId={exploreId}
          onCellFilterAdded={datasourceInstance?.modifyQuery ? onCellFilterAdded : undefined}
          timeZone={timeZone}
          splitOpenFn={onSplitOpen('table')}
        />
      </ContentOutlineItem>
    );
  };

  const renderLogsPanel = (width: number) => {
    const spacing = parseInt(theme.spacing(2).slice(0, -2), 10);
    // Need to make ContentOutlineItem a flex container so the gap works
    const logsContentOutlineWrapper = css({
      display: 'flex',
      flexDirection: 'column',
      gap: theme.spacing(1),
    });
    return (
      <ContentOutlineItem
        panelId="Logs"
        title={t('explore.explore.title-logs', 'Logs')}
        icon="gf-logs"
        className={logsContentOutlineWrapper}
      >
        <LogsContainer
          exploreId={exploreId}
          loadingState={queryResponse.state}
          syncedTimes={syncedTimes}
          width={width - spacing}
          onClickFilterLabel={onClickFilterLabel}
          onClickFilterOutLabel={onClickFilterOutLabel}
          onStartScanning={onStartScanning}
          onStopScanning={onStopScanning}
          eventBus={logsEventBus}
          splitOpenFn={splitOpenFnLogs}
          isFilterLabelActive={isFilterLabelActive}
          onClickFilterString={onClickFilterString}
          onClickFilterOutString={onClickFilterOutString}
          onPinLineCallback={onPinLineCallback}
        />
      </ContentOutlineItem>
    );
  };

  const renderLogsSamplePanel = () => {
    return (
      <ContentOutlineItem
        panelId="Logs Sample"
        title={t('explore.explore.title-logs-sample', 'Logs sample')}
        icon="gf-logs"
      >
        <LogsSamplePanel
          queryResponse={logsSample.data}
          timeZone={timeZone}
          enabled={logsSample.enabled}
          queries={queries}
          datasourceInstance={datasourceInstance}
          splitOpen={onSplitOpen('logsSample')}
          setLogsSampleEnabled={(enabled: boolean) =>
            setSupplementaryQueryEnabled(exploreId, enabled, SupplementaryQueryType.LogsSample)
          }
          timeRange={queryResponse.timeRange}
        />
      </ContentOutlineItem>
    );
  };

  const renderNodeGraphPanel = () => {
    const datasourceType = datasourceInstance ? datasourceInstance?.type : 'unknown';

    return (
      <ContentOutlineItem
        panelId="Node Graph"
        title={t('explore.explore.title-node-graph', 'Node graph')}
        icon="code-branch"
      >
        <NodeGraphContainer
          dataFrames={queryResponse.nodeGraphFrames}
          exploreId={exploreId}
          withTraceView={showTrace}
          datasourceType={datasourceType}
          splitOpenFn={onSplitOpen('nodeGraph')}
        />
      </ContentOutlineItem>
    );
  };

  const renderFlameGraphPanel = () => {
    return (
      <ContentOutlineItem
        panelId="Flame Graph"
        title={t('explore.explore.title-flame-graph', 'Flame graph')}
        icon="fire"
      >
        <FlameGraphExploreContainer dataFrames={queryResponse.flameGraphFrames} />
      </ContentOutlineItem>
    );
  };

  const renderTraceViewPanel = () => {
    const dataFrames = queryResponse.series.filter((series) => series.meta?.preferredVisualisationType === 'trace');

    return (
      // If there is no data (like 404) we show a separate error so no need to show anything here
      dataFrames.length && (
        <ContentOutlineItem panelId="Traces" title={t('explore.explore.title-traces', 'Traces')} icon="file-alt">
          <TraceViewContainer
            exploreId={exploreId}
            dataFrames={dataFrames}
            splitOpenFn={onSplitOpen('traceView')}
            scrollElement={scrollElement}
            timeRange={queryResponse.timeRange}
          />
        </ContentOutlineItem>
      )
    );
  };

  const styles = getStyles(theme);
  // Prometheus is the only datasource with an explorer to offer, so the whole sidebar
  // waits for one instead of showing cards that cannot be opened. Mixed panes count if
  // any query uses it.
  const isPrometheusSelected = isPrometheusPane(datasourceInstance, queries);
  const showPanels = queryResponse && queryResponse.state !== LoadingState.NotStarted;
  const showNoData =
    queryResponse.state === LoadingState.Done &&
    [
      queryResponse.logsFrames,
      queryResponse.graphFrames,
      queryResponse.nodeGraphFrames,
      queryResponse.flameGraphFrames,
      queryResponse.tableFrames,
      queryResponse.rawPrometheusFrames,
      queryResponse.traceFrames,
      queryResponse.customFrames,
    ].every((e) => e.length === 0);

  let correlationsBox = undefined;
  const isCorrelationsEditorMode = correlationEditorDetails?.editorMode;
  const showCorrelationHelper = Boolean(isCorrelationsEditorMode || correlationEditorDetails?.correlationDirty);
  if (showCorrelationHelper && correlationEditorHelperData !== undefined) {
    correlationsBox = <CorrelationHelper exploreId={exploreId} correlations={correlationEditorHelperData} />;
  }

  const selectQueriesFromLibrary = async (selectedQueries: DataQuery[]) => {
    if (selectedQueries.length === 0) {
      return;
    }
    // Append each selected query with a fresh refId, computed against the
    // growing array so queries added in the same batch don't collide.
    const newQueries = [...queries];
    for (const selectedQuery of selectedQueries) {
      newQueries.push({
        ...selectedQuery,
        refId: getNextRefId(newQueries),
      });
    }
    setQueries(exploreId, newQueries);
    const selectedDatasourceUid = selectedQueries.find((q) => q.datasource?.uid)?.datasource?.uid;
    if (selectedDatasourceUid) {
      const uniqueDatasources = new Set(newQueries.map((q) => q.datasource?.uid));
      const isMixed = uniqueDatasources.size > 1;
      const newDatasourceRef = {
        uid: isMixed ? MIXED_DATASOURCE_NAME : selectedDatasourceUid,
      };
      const shouldChangeDatasource = datasourceInstance?.uid !== newDatasourceRef.uid;
      if (shouldChangeDatasource) {
        await changeDatasource({ exploreId, datasource: newDatasourceRef });
      }
    }
  };

  // Replace the current queries with the selected ones, matching Query history's behavior:
  // switch to the entry's datasource (Mixed when the queries span several) and run that set.
  const replaceQueriesFromLibrary = async (selectedQueries: DataQuery[]) => {
    if (selectedQueries.length === 0) {
      return;
    }
    const uniqueDatasources = new Set(
      selectedQueries.map((q) => q.datasource?.uid).filter((uid): uid is string => !!uid)
    );
    const targetDatasourceUid =
      uniqueDatasources.size > 1
        ? MIXED_DATASOURCE_NAME
        : selectedQueries.find((q) => q.datasource?.uid)?.datasource?.uid;
    if (targetDatasourceUid && datasourceInstance?.uid !== targetDatasourceUid) {
      await changeDatasource({ exploreId, datasource: { uid: targetDatasourceUid } });
    }
    setQueries(exploreId, selectedQueries);
  };

  return (
    <ContentOutlineContextProvider refreshDependencies={queries}>
      <ExploreToolbar
        exploreId={exploreId}
        onChangeTime={onChangeTime}
        onContentOutlineToogle={onContentOutlineToogle}
        isContentOutlineOpen={contentOutlineVisible}
      />
      <div
        style={{
          position: 'relative',
          height: '100%',
        }}
      >
        <div className={styles.wrapper}>
          {contentOutlineVisible && !compact && (
            <ContentOutline
              scroller={scrollElement}
              exploreId={exploreId}
              panelId={`content-outline-container-${exploreId}`}
              showSignalExplorer={isPrometheusSelected}
              queries={queries}
              paneDatasource={datasourceInstance}
              timeRange={range}
              onAddToQuery={onAddToQuery}
            />
          )}
          <ScrollContainer data-testid={selectors.pages.Explore.General.scrollView} ref={scrollContainerRef}>
            <div className={styles.exploreContainer}>
              {datasourceInstance ? (
                <>
                  <ContentOutlineItem
                    panelId="Queries"
                    title={t('explore.explore.title-queries', 'Queries')}
                    icon="arrow"
                    mergeSingleChild={true}
                  >
                    <PanelContainer className={styles.queryContainer}>
                      {correlationsBox}
                      <QueryRows
                        exploreId={exploreId}
                        // Don't simply pass isOpen here to avoid opening the row when content outline is openend and
                        // triggers exiting from compact mode. If it's confusing we can change the behavior to exit
                        // compact mode explicitly with a button in the UI instead of exiting when row is opened or
                        // content outline is opened.
                        isOpen={compact ? false : undefined}
                        changeCompactMode={(compact: boolean) => changeCompactMode(exploreId, false)}
                        getQueryEditorInsertion={queryEditorInsertion.registrarFor}
                      />
                      <SecondaryActions
                        // do not allow people to add queries with potentially different datasources in correlations editor mode
                        addQueryRowButtonDisabled={
                          isLive ||
                          (isCorrelationsEditorMode && datasourceInstance.meta.mixed) ||
                          !!editSavedQueryRef ||
                          !!addingSavedQuery
                        }
                        // We cannot show multiple traces at the same time right now so we do not show add query button.
                        //TODO:unification
                        addQueryRowButtonHidden={false}
                        queryInspectorButtonActive={showQueryInspector}
                        onClickAddQueryRowButton={onClickAddQueryRowButton}
                        onClickQueryInspectorButton={() => setShowQueryInspector(!showQueryInspector)}
                        onSelectQueryFromLibrary={(query) => selectQueriesFromLibrary([query])}
                        onSelectQueriesFromLibrary={selectQueriesFromLibrary}
                        onReplaceQueriesFromLibrary={replaceQueriesFromLibrary}
                      />
                      <ResponseErrorContainer exploreId={exploreId} />
                    </PanelContainer>
                  </ContentOutlineItem>
                  <AutoSizer onResize={onResize} disableHeight>
                    {({ width }) => {
                      if (width === 0) {
                        return null;
                      }

                      return (
                        <main className={cx(styles.exploreMain)} style={{ width }}>
                          <ErrorBoundaryAlert boundaryName="explore-main">
                            {showPanels && (
                              <>
                                {showMetrics && graphResult && (
                                  <ErrorBoundaryAlert boundaryName="explore-graph-panel">
                                    {renderGraphPanel(width)}
                                  </ErrorBoundaryAlert>
                                )}
                                {showRawPrometheus && (
                                  <ErrorBoundaryAlert boundaryName="explore-raw-prometheus">
                                    {renderRawPrometheus(width)}
                                  </ErrorBoundaryAlert>
                                )}
                                {showTable && (
                                  <ErrorBoundaryAlert boundaryName="explore-table-panel">
                                    {renderTablePanel(width)}
                                  </ErrorBoundaryAlert>
                                )}
                                {showLogs && (
                                  <ErrorBoundaryAlert boundaryName="explore-logs-panel">
                                    {renderLogsPanel(width)}
                                  </ErrorBoundaryAlert>
                                )}
                                {showNodeGraph && (
                                  <ErrorBoundaryAlert boundaryName="explore-node-graph-panel">
                                    {renderNodeGraphPanel()}
                                  </ErrorBoundaryAlert>
                                )}
                                {showFlameGraph && (
                                  <ErrorBoundaryAlert boundaryName="explore-flame-graph-panel">
                                    {renderFlameGraphPanel()}
                                  </ErrorBoundaryAlert>
                                )}
                                {showTrace && (
                                  <ErrorBoundaryAlert boundaryName="explore-trace-view-panel">
                                    {renderTraceViewPanel()}
                                  </ErrorBoundaryAlert>
                                )}
                                {showLogsSample && (
                                  <ErrorBoundaryAlert boundaryName="explore-logs-sample-panel">
                                    {renderLogsSamplePanel()}
                                  </ErrorBoundaryAlert>
                                )}
                                {showCustom && (
                                  <ErrorBoundaryAlert boundaryName="explore-custom-panel">
                                    {renderCustom(width)}
                                  </ErrorBoundaryAlert>
                                )}
                                {showNoData && (
                                  <ErrorBoundaryAlert boundaryName="explore-no-data">
                                    {renderNoData()}
                                  </ErrorBoundaryAlert>
                                )}
                              </>
                            )}
                          </ErrorBoundaryAlert>
                        </main>
                      );
                    }}
                  </AutoSizer>
                </>
              ) : (
                renderEmptyState(styles.exploreContainer)
              )}
            </div>
          </ScrollContainer>
        </div>
      </div>
    </ContentOutlineContextProvider>
  );
});

function mapStateToProps(state: StoreState, { exploreId }: ExploreProps) {
  const explore = state.explore;
  const { syncedTimes } = explore;
  const item = explore.panes[exploreId]!;

  const timeZone = getTimeZone(state.user);
  const {
    datasourceInstance,
    queryKeys,
    queries,
    isLive,
    graphResult,
    tableResult,
    logsResult,
    showLogs,
    showMetrics,
    showTable,
    showTrace,
    showCustom,
    queryResponse,
    showNodeGraph,
    showFlameGraph,
    showRawPrometheus,
    supplementaryQueries,
    correlationEditorHelperData,
    compact,
    editSavedQueryRef,
    addingSavedQuery,
    queriesChangedIndexAtRun,
    range,
  } = item;

  const loading = selectIsWaitingForData(exploreId)(state);
  const logsSample = supplementaryQueries[SupplementaryQueryType.LogsSample];
  // We want to show logs sample only if there are no log results and if there is already graph or table result
  const showLogsSample = !!(logsSample.dataProvider !== undefined && !logsResult && (graphResult || tableResult));

  return {
    datasourceInstance,
    queryKeys,
    queries,
    isLive,
    graphResult,
    logsResult: logsResult ?? undefined,
    queryResponse,
    syncedTimes,
    timeZone,
    showLogs,
    showMetrics,
    showTable,
    showTrace,
    showCustom,
    showNodeGraph,
    showRawPrometheus,
    showFlameGraph,
    splitted: isSplit(state),
    compact,
    loading,
    logsSample,
    showLogsSample,
    correlationEditorHelperData,
    correlationEditorDetails: explore.correlationEditorDetails,
    exploreActiveDS: selectExploreDSMaps(state),
    editSavedQueryRef,
    addingSavedQuery,
    queriesChangedIndexAtRun,
    // The pane's raw range, not `queryResponse.timeRange`: the latter is the absolute snapshot of
    // the last run, so a relative range would mint a new metric-cache key on every query.
    range,
  };
}

const mapDispatchToProps = {
  changeDatasource,
  changeQueries,
  changeSize,
  modifyQueries,
  scanStart,
  scanStopAction,
  setQueries,
  updateTimeRange,
  addQueryRow,
  splitOpen,
  setSupplementaryQueryEnabled,
  changeCompactMode,
};

const connector = connect(mapStateToProps, mapDispatchToProps);

export default withTheme2(connector(Explore));
