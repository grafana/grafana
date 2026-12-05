import { css } from '@emotion/css';
import { type RefObject, useCallback, useEffect, useMemo, useRef, useState } from 'react';
import { useToggle } from 'react-use';

import {
  CoreApp,
  type DataFrame,
  type DataLink,
  type DataSourceApi,
  type DataSourceJsonData,
  type Field,
  type GrafanaTheme2,
  type LinkModel,
  mapInternalLinkToExplore,
  type SplitOpen,
  type TimeRange,
  type TraceSearchProps,
  useDataLinksContext,
} from '@grafana/data';
import { Trans, t } from '@grafana/i18n';
import { getTraceToLogsOptions, type TraceToMetricsData, type TraceToProfilesData } from '@grafana/o11y-ds-frontend';
import {
  config,
  getTemplateSrv,
  reportInteraction,
  useAppPluginInstalled,
  useDataSourceInstanceSettings,
} from '@grafana/runtime';
import { type DataQuery } from '@grafana/schema';
import { usePanelContext, useStyles2 } from '@grafana/ui';
import { getTimeZone } from 'app/features/profile/state/selectors';
import { useDispatch, useSelector } from 'app/types/store';

import { changePanelState } from '../state/explorePane';

import memoizedTraceCriticalPath from './components/CriticalPath';
import { AdaptiveTracesRestoredBanner } from './components/TracePageHeader/AdaptiveTracesRestoredBanner';
import { TracePageHeader } from './components/TracePageHeader/TracePageHeader';
import TraceTimelineViewer from './components/TraceTimelineViewer';
import { spanHasAdaptiveTraceRestoredTag } from './components/TraceTimelineViewer/SpanBarRow';
import { type TraceFlameGraphs } from './components/TraceTimelineViewer/SpanDetail';
import { adjustTraceClockSkew, traceHasClockSkewAdjustment } from './components/model/adjust-clock-skew';
import { type SpanBarOptionsData } from './components/settings/SpanBarSettings';
import type TTraceTimeline from './components/types/TTraceTimeline';
import { type SpanLinkFunc } from './components/types/links';
import { type Trace, type TraceSpan } from './components/types/trace';
import { isSummarySpan } from './components/utils/summary-span';
import { createSpanLinkFactory } from './createSpanLink';
import { createTraceLogsLink } from './createTraceLink';
import { useChildrenState } from './useChildrenState';
import { useDetailState } from './useDetailState';
import { useHoverIndentGuide } from './useHoverIndentGuide';
import { useSearch } from './useSearch';
import { useViewRange } from './useViewRange';

const ADAPTIVE_TRACES_APP_PLUGIN_ID = 'grafana-adaptivetraces-app' as const;

const getStyles = (theme: GrafanaTheme2) => ({
  noDataMsg: css({
    height: '100%',
    width: '100%',
    display: 'grid',
    placeItems: 'center',
    fontSize: theme.typography.h4.fontSize,
    color: theme.colors.text.secondary,
  }),
});

type Props = {
  dataFrames: DataFrame[];
  splitOpenFn?: SplitOpen;
  exploreId?: string;
  scrollElement?: Element;
  scrollElementClass?: string;
  traceProp: Trace;
  datasource: DataSourceApi<DataQuery, DataSourceJsonData, {}> | undefined;
  topOfViewRef?: RefObject<HTMLDivElement | null>;
  createSpanLink?: SpanLinkFunc;
  focusedSpanId?: string;
  createFocusSpanLink?: (traceId: string, spanId: string) => LinkModel<Field>;
  spanFilters?: TraceSearchProps;
  timeRange: TimeRange;
  hideHeaderDetails?: boolean;
  clockSkewAdjustmentEnabled?: boolean;
};

export function TraceView(props: Props) {
  const {
    traceProp,
    datasource,
    topOfViewRef,
    exploreId,
    createSpanLink: createSpanLinkFromProps,
    focusedSpanId: focusedSpanIdFromProps,
    createFocusSpanLink: createFocusSpanLinkFromProps,
    spanFilters,
    hideHeaderDetails = false,
    clockSkewAdjustmentEnabled = false,
  } = props;

  const {
    detailStates,
    toggleDetail,
    openDetail,
    detailLogItemToggle,
    detailLogsToggle,
    detailProcessToggle,
    detailReferencesToggle,
    detailReferenceItemToggle,
    detailTagsToggle,
    detailSummaryAttributesToggle,
    detailWarningsToggle,
    detailStackTracesToggle,
  } = useDetailState(props.dataFrames[0]);

  const { removeHoverIndentGuideId, addHoverIndentGuideId, hoverIndentGuideIds } = useHoverIndentGuide();
  const { viewRange, updateViewRangeTime, updateNextViewRangeTime } = useViewRange();
  const { expandOne, collapseOne, childrenToggle, collapseAll, childrenHiddenIDs, expandAll, revealSpan } =
    useChildrenState();
  const { app = CoreApp.Unknown } = usePanelContext();

  const [clockSkewOverride, setClockSkewOverride] = useState<boolean>();
  const adjustClockSkew = clockSkewOverride ?? clockSkewAdjustmentEnabled;
  const adjustedTrace = useMemo(() => (traceProp ? adjustTraceClockSkew(traceProp) : null), [traceProp]);
  const clockSkewAdjustmentAvailable = useMemo(
    () => Boolean(adjustedTrace && traceHasClockSkewAdjustment(adjustedTrace)),
    [adjustedTrace]
  );
  const displayTrace = adjustClockSkew ? adjustedTrace : traceProp;
  const sourceSpansById = useMemo(
    () => new Map(traceProp?.spans.map((span) => [span.spanID, span]) ?? []),
    [traceProp?.spans]
  );
  const criticalPath = useMemo(() => (displayTrace ? memoizedTraceCriticalPath(displayTrace) : []), [displayTrace]);
  const { value: isAdaptiveTracesAppInstalled } = useAppPluginInstalled(ADAPTIVE_TRACES_APP_PLUGIN_ID);

  const isRestoredByAdaptiveTraces = useMemo(() => {
    if (!isAdaptiveTracesAppInstalled) {
      return false;
    }

    return traceProp?.spans?.some((span) => spanHasAdaptiveTraceRestoredTag(span.tags ?? []));
  }, [isAdaptiveTracesAppInstalled, traceProp]);
  const { search, setSearch, spanFilterMatches } = useSearch(
    exploreId,
    displayTrace?.spans ?? [],
    spanFilters,
    criticalPath
  );

  // Search next/prev re-applies the current match whenever the matches Set is rebuilt
  // (every filter keystroke). Reuse the object when the id is unchanged so the timeline
  // does not jump. Go to span always allocates a new object so a repeat click still scrolls.
  const [focusedSpanForSearch, setFocusedSpanForSearch] = useState<{ spanID: string; source?: 'link' } | undefined>();
  const focusSpanForSearch = useCallback((spanID: string) => {
    setFocusedSpanForSearch((current) =>
      current?.spanID === spanID && current.source !== 'link' ? current : { spanID }
    );
  }, []);
  const refocusSpanForSearch = useCallback((spanID: string, fromLink = false) => {
    setFocusedSpanForSearch({ spanID, source: fromLink ? 'link' : undefined });
  }, []);
  const [showSpanFilters, setShowSpanFilters] = useToggle(false);
  const [headerHeight, setHeaderHeight] = useState(100);
  const [traceFlameGraphs, setTraceFlameGraphs] = useState<TraceFlameGraphs>({});
  const [redrawListView, setRedrawListView] = useState({});

  const styles = useStyles2(getStyles);

  /**
   * Keeps state of resizable name column width
   */
  const [spanNameColumnWidth, setSpanNameColumnWidth] = useState(0.4);

  const [focusedSpanIdExplore, createFocusSpanLinkExplore] = useFocusSpanLink({
    refId: props.dataFrames[0]?.refId,
    exploreId: props.exploreId!,
    datasource,
    splitOpenFn: props.splitOpenFn!,
  });

  const focusedSpanId = focusedSpanIdFromProps ?? focusedSpanIdExplore;
  const focusedSpanForSearchToDisplay =
    focusedSpanForSearch?.source === 'link' && focusedSpanForSearch.spanID !== focusedSpanId
      ? undefined
      : focusedSpanForSearch;
  const createFocusSpanLink = createFocusSpanLinkFromProps ?? createFocusSpanLinkExplore;
  const expandSpan = useSelector((state) => state.explore.panes[exploreId!]?.panelsState.trace?.expandSpan === true);
  const spanIdToExpand = expandSpan ? focusedSpanId : undefined;

  const traceTimeline: TTraceTimeline = useMemo(
    () => ({
      childrenHiddenIDs,
      detailStates,
      hoverIndentGuideIds,
      spanNameColumnWidth,
      traceID: props.traceProp?.traceID,
    }),
    [childrenHiddenIDs, detailStates, hoverIndentGuideIds, spanNameColumnWidth, props.traceProp?.traceID]
  );

  const datasourceRef = datasource?.uid ?? datasource?.name;
  const { settings: loadedInstanceSettings, isLoading } = useDataSourceInstanceSettings(datasourceRef);
  const instanceSettings = datasourceRef && !isLoading ? loadedInstanceSettings : undefined;
  const traceToLogsOptions = getTraceToLogsOptions(instanceSettings?.jsonData);
  const traceToMetrics: TraceToMetricsData | undefined = instanceSettings?.jsonData;
  const traceToMetricsOptions = traceToMetrics?.tracesToMetrics;
  const traceToProfilesData: TraceToProfilesData | undefined = instanceSettings?.jsonData;
  const traceToProfilesOptions = traceToProfilesData?.tracesToProfiles;
  const spanBarOptions: SpanBarOptionsData | undefined = instanceSettings?.jsonData;

  const logsUid = traceToLogsOptions?.datasourceUid;
  const metricsUid = traceToMetricsOptions?.datasourceUid;
  const profilesUid = traceToProfilesOptions?.datasourceUid;
  const { settings: loadedLogsSettings } = useDataSourceInstanceSettings(logsUid);
  const { settings: loadedMetricsSettings } = useDataSourceInstanceSettings(metricsUid);
  const { settings: loadedProfilesSettings } = useDataSourceInstanceSettings(profilesUid);
  const logsDataSourceSettings = logsUid ? loadedLogsSettings : undefined;
  const metricsDataSourceSettings = metricsUid ? loadedMetricsSettings : undefined;
  const profilesDataSourceSettings = profilesUid ? loadedProfilesSettings : undefined;

  const dataLinksContext = useDataLinksContext();

  const createSpanLink = useMemo(() => {
    const sourceCreateSpanLink =
      createSpanLinkFromProps ??
      createSpanLinkFactory({
        splitOpenFn: props.splitOpenFn!,
        traceToLogsOptions,
        traceToMetricsOptions,
        traceToProfilesOptions,
        dataFrame: props.dataFrames[0],
        createFocusSpanLink,
        trace: traceProp,
        dataLinkPostProcessor: dataLinksContext?.dataLinkPostProcessor,
        logsDataSourceSettings,
        metricsDataSourceSettings,
        profilesDataSourceSettings,
      });

    return sourceCreateSpanLink
      ? (span: TraceSpan) => sourceCreateSpanLink(sourceSpansById.get(span.spanID) ?? span)
      : undefined;
  }, [
    props.splitOpenFn,
    traceToLogsOptions,
    traceToMetricsOptions,
    traceToProfilesOptions,
    props.dataFrames,
    createFocusSpanLink,
    traceProp,
    createSpanLinkFromProps,
    dataLinksContext?.dataLinkPostProcessor,
    logsDataSourceSettings,
    metricsDataSourceSettings,
    profilesDataSourceSettings,
    sourceSpansById,
  ]);

  const logsLinkModel = useMemo(
    () =>
      createTraceLogsLink({
        splitOpenFn: props.splitOpenFn,
        traceToLogsOptions,
        trace: traceProp,
        dataFrame: props.dataFrames[0],
        dataLinkPostProcessor: dataLinksContext?.dataLinkPostProcessor,
        logsDataSourceSettings,
        traceDataSourceSettings: instanceSettings,
      }),
    [
      props.splitOpenFn,
      props.dataFrames,
      traceToLogsOptions,
      traceProp,
      dataLinksContext?.dataLinkPostProcessor,
      logsDataSourceSettings,
      instanceSettings,
    ]
  );
  const timeZone = useSelector((state) => getTimeZone(state.user));
  const datasourceType = datasource ? datasource?.type : 'unknown';
  const datasourceName = datasource ? datasource?.name : 'unknown';
  const datasourceUid = datasource ? datasource?.uid : '';
  const scrollElement = props.scrollElement
    ? props.scrollElement
    : document.getElementsByClassName(props.scrollElementClass ?? '')[0];

  // Opening the detail of a pruned summary span is otherwise untracked; report it (only on open,
  // only for summary spans) so summary-span engagement is observable.
  const handleDetailToggle = useCallback(
    (spanID: string) => {
      const isOpening = !detailStates.has(spanID);
      if (isOpening) {
        const span = displayTrace?.spans.find((s) => s.spanID === spanID);
        if (span && isSummarySpan(span)) {
          reportInteraction('grafana_traces_summary_span_detail_opened', {
            datasourceType,
            grafana_version: config.buildInfo.version,
            spanCount: span.aggregation?.spanCount,
          });
        }
      }
      toggleDetail(spanID);
    },
    [detailStates, toggleDetail, displayTrace?.spans, datasourceType]
  );

  // Navigating to a span has to line up three independent pieces of state: its ancestors must be
  // expanded for its row to exist, its detail must be open, and the timeline must scroll to it.
  // A span hidden by the matches-only filter also has to be made visible first.
  const goToSpan = useCallback(
    (spanID: string, fromLink = false) => {
      const span = traceProp?.spans.find((s) => s.spanID === spanID);
      if (!span) {
        return;
      }
      revealSpan(span);
      openDetail(spanID);
      if (search.matchesOnly && spanFilterMatches && !spanFilterMatches.has(spanID)) {
        setSearch({ ...search, matchesOnly: false });
      }
      refocusSpanForSearch(spanID, fromLink);
    },
    [openDetail, refocusSpanForSearch, revealSpan, search, setSearch, spanFilterMatches, traceProp?.spans]
  );

  const lastLinkedSpan = useRef<{ frame: DataFrame | undefined; spanId: string } | undefined>(undefined);
  const frame = props.dataFrames[0];
  useEffect(() => {
    if (!spanIdToExpand) {
      lastLinkedSpan.current = undefined;
      return;
    }

    const linkedSpanId = spanIdToExpand;
    const animationFrame = requestAnimationFrame(() => {
      if (lastLinkedSpan.current?.frame === frame && lastLinkedSpan.current.spanId === linkedSpanId) {
        return;
      }
      lastLinkedSpan.current = { frame, spanId: linkedSpanId };
      goToSpan(linkedSpanId, true);
    });

    return () => cancelAnimationFrame(animationFrame);
  }, [frame, goToSpan, spanIdToExpand]);

  // The Summary attributes accordion renders only on summary spans and is otherwise untracked;
  // report each toggle (with the resulting open state) so summary-attribute engagement is observable.
  const handleSummaryAttributesToggle = useCallback(
    (spanID: string) => {
      reportInteraction('grafana_traces_summary_attributes_toggled', {
        datasourceType,
        grafana_version: config.buildInfo.version,
        isOpen: !detailStates.get(spanID)?.isSummaryAttributesOpen,
      });
      detailSummaryAttributesToggle(spanID);
    },
    [detailStates, detailSummaryAttributesToggle, datasourceType]
  );

  return (
    <>
      {props.dataFrames?.length && traceProp ? (
        <>
          {/* Key by trace ID so the dismissed state resets when navigating directly between restored traces. */}
          {isRestoredByAdaptiveTraces && <AdaptiveTracesRestoredBanner key={traceProp.traceID} />}

          <TracePageHeader
            trace={displayTrace ?? traceProp}
            sourceTrace={traceProp}
            data={props.dataFrames[0]}
            timeZone={timeZone}
            search={search}
            setSearch={setSearch}
            showSpanFilters={showSpanFilters}
            setShowSpanFilters={setShowSpanFilters}
            setFocusedSpanIdForSearch={focusSpanForSearch}
            onGoToSpan={goToSpan}
            spanFilterMatches={spanFilterMatches}
            datasourceType={datasourceType}
            datasourceName={datasourceName}
            datasourceUid={datasourceUid}
            setHeaderHeight={setHeaderHeight}
            app={exploreId ? CoreApp.Explore : app}
            updateNextViewRangeTime={updateNextViewRangeTime}
            updateViewRangeTime={updateViewRangeTime}
            viewRange={viewRange}
            hideHeaderDetails={hideHeaderDetails}
            logsLinkModel={logsLinkModel}
            clockSkewAdjustmentEnabled={adjustClockSkew}
            clockSkewAdjustmentAvailable={clockSkewAdjustmentAvailable}
            onClockSkewAdjustmentChange={setClockSkewOverride}
          />

          <TraceTimelineViewer
            findMatchesIDs={spanFilterMatches}
            trace={displayTrace ?? traceProp}
            traceToProfilesOptions={traceToProfilesOptions}
            datasourceType={datasourceType}
            datasourceUid={datasourceUid}
            spanBarOptions={spanBarOptions?.spanBar}
            traceTimeline={traceTimeline}
            updateNextViewRangeTime={updateNextViewRangeTime}
            updateViewRangeTime={updateViewRangeTime}
            viewRange={viewRange}
            timeZone={timeZone}
            setSpanNameColumnWidth={setSpanNameColumnWidth}
            collapseAll={collapseAll}
            collapseOne={collapseOne}
            expandAll={expandAll}
            expandOne={expandOne}
            childrenToggle={childrenToggle}
            detailLogItemToggle={detailLogItemToggle}
            detailLogsToggle={detailLogsToggle}
            detailWarningsToggle={detailWarningsToggle}
            detailStackTracesToggle={detailStackTracesToggle}
            detailReferencesToggle={detailReferencesToggle}
            detailReferenceItemToggle={detailReferenceItemToggle}
            detailProcessToggle={detailProcessToggle}
            detailTagsToggle={detailTagsToggle}
            detailSummaryAttributesToggle={handleSummaryAttributesToggle}
            detailToggle={handleDetailToggle}
            addHoverIndentGuideId={addHoverIndentGuideId}
            removeHoverIndentGuideId={removeHoverIndentGuideId}
            createSpanLink={createSpanLink}
            scrollElement={scrollElement}
            focusedSpanId={focusedSpanId}
            focusedSpanForSearch={focusedSpanForSearchToDisplay}
            showSpanFilterMatchesOnly={search.matchesOnly}
            createFocusSpanLink={createFocusSpanLink}
            topOfViewRef={topOfViewRef}
            headerHeight={headerHeight}
            criticalPath={criticalPath}
            traceFlameGraphs={traceFlameGraphs}
            setTraceFlameGraphs={setTraceFlameGraphs}
            redrawListView={redrawListView}
            setRedrawListView={setRedrawListView}
            timeRange={props.timeRange}
            app={exploreId ? CoreApp.Explore : app}
          />
        </>
      ) : (
        <div className={styles.noDataMsg}>
          <Trans i18nKey="explore.trace-view.no-data">No data</Trans>
        </div>
      )}
    </>
  );
}

/**
 * Handles focusing a span. Returns the span id to focus to based on what is in current explore state and also a
 * function to change the focused span id.
 * @param options
 */
function useFocusSpanLink(options: {
  exploreId: string;
  splitOpenFn: SplitOpen;
  refId?: string;
  datasource?: DataSourceApi;
}): [string | undefined, (traceId: string, spanId: string) => LinkModel<Field>] {
  const panelState = useSelector((state) => state.explore.panes[options.exploreId]?.panelsState.trace);
  const focusedSpanId = panelState?.spanId;

  const dispatch = useDispatch();
  const setFocusedSpanId = (spanId?: string) =>
    dispatch(
      changePanelState(options.exploreId, 'trace', {
        ...panelState,
        spanId,
        expandSpan: undefined,
      })
    );

  const query = useSelector((state) =>
    state.explore.panes[options.exploreId]?.queries.find((query) => query.refId === options.refId)
  );

  const createFocusSpanLink = (traceId: string, spanId: string) => {
    const link: DataLink = {
      title: t(
        'explore.use-focus-span-link.create-focus-span-link.link.title.deep-link-to-this-span',
        'Deep link to this span'
      ),
      url: '',
      internal: {
        datasourceUid: options.datasource?.uid!,
        datasourceName: options.datasource?.name!,
        query: {
          ...query,
          query: traceId,
        },
        panelsState: {
          trace: {
            spanId,
          },
        },
      },
    };

    // Check if the link is to a different trace or not.
    // If it's the same trace, only update panel state with setFocusedSpanId (no navigation).
    // If it's a different trace, use splitOpenFn to open a new explore panel
    // eslint-disable-next-line @typescript-eslint/consistent-type-assertions
    const sameTrace = query?.queryType === 'traceql' && (query as { query?: string }).query === traceId;

    return mapInternalLinkToExplore({
      link,
      internalLink: link.internal!,
      scopedVars: {},
      // eslint-disable-next-line @typescript-eslint/consistent-type-assertions
      field: {} as Field,
      onClickFn: sameTrace
        ? () => setFocusedSpanId(focusedSpanId === spanId ? undefined : spanId)
        : options.splitOpenFn
          ? () =>
              options.splitOpenFn({
                datasourceUid: options.datasource?.uid!,
                queries: [
                  {
                    ...query!,
                    query: traceId,
                  },
                ],
                panelsState: {
                  trace: {
                    spanId,
                  },
                },
              })
          : undefined,
      replaceVariables: getTemplateSrv().replace.bind(getTemplateSrv()),
    });
  };

  return [focusedSpanId, createFocusSpanLink];
}
