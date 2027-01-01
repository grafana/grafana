import { css } from '@emotion/css';
import { useBooleanFlagValue } from '@openfeature/react-sdk';
import { debounce } from 'lodash';
import { type Grammar } from 'prismjs';
import { useCallback, useEffect, useLayoutEffect, useMemo, useRef, useState, type MouseEvent } from 'react';
import { type Align, VariableSizeList } from 'react-window';

import {
  CoreApp,
  type DataFrame,
  type EventBus,
  EventBusSrv,
  type GrafanaTheme2,
  type LoadingState,
  type LogLevel,
  type LogRowModel,
  LogsDedupStrategy,
  type LogsMetaItem,
  type LogsSortOrder,
  store,
  type TimeRange,
} from '@grafana/data';
import { Trans, t } from '@grafana/i18n';
import { useFlagAdaptivelogsEnableTimeMachine } from '@grafana/runtime/internal';
import { Button, ConfirmModal, Icon, type PopoverContent, useStyles2, useTheme2 } from '@grafana/ui';
import { PopoverMenu } from 'app/features/explore/Logs/PopoverMenu';
import { type GetFieldLinksFn } from 'app/plugins/panel/logs/types';

import { targetIsElement } from '../../utils';
import { LogListFieldSelector } from '../fieldSelector/LogListFieldSelector';

import { type InfiniteScrollMode, InfiniteScroll, type LoadMoreLogsType } from './InfiniteScroll';
import { LogDetailsContextProvider, useLogDetailsContext } from './LogDetailsContext';
import { getGridTemplateColumns, type LogLineTimestampResolution } from './LogLine';
import { LogLineDetails, type LogLineDetailsMode } from './LogLineDetails';
import { type GetRowContextQueryFn, type LogLineMenuCustomItem } from './LogLineMenu';
import {
  LogListContextProvider,
  type LogListState,
  type OnRenderedLogsChanged,
  useLogListContext,
} from './LogListContext';
import { LogListControls } from './LogListControls';
import { LOG_LIST_SEARCH_HEIGHT, LogListSearch } from './LogListSearch';
import { LogListSearchContextProvider, useLogListSearchContext } from './LogListSearchContext';
import { preProcessLogs, type LogListModel, getLevelsFromLogs } from './processing';
import { useKeyBindings } from './useKeyBindings';
import { useOTelRegistryPrefetch } from './useOTelRegistryPrefetch';
import { usePopoverMenu } from './usePopoverMenu';
import { LogLineVirtualization, getLogLineSize, type LogFieldDimension, ScrollToLogsEvent } from './virtualization';

export interface Props {
  allowDownload?: boolean;
  app: CoreApp;
  containerElement: HTMLDivElement;
  dedupStrategy: LogsDedupStrategy;
  dataFrames?: DataFrame[];
  detailsMode?: LogLineDetailsMode;
  displayedFields: string[];
  enableLogDetails: boolean;
  eventBus?: EventBus;
  filterLevels?: LogLevel[];
  /** The `logs` change merged rows into the current list instead of replacing it: keep the scroll position. */
  keepScrollOnLogsChange?: boolean;
  fontSize?: LogListFontSize;
  getFieldLinks?: GetFieldLinksFn;
  getRowContextQuery?: GetRowContextQueryFn;
  grammar?: Grammar;
  infiniteScrollMode?: InfiniteScrollMode;
  /** Allows loading more logs when scrolling to the top of the list. Always enabled when infiniteScrollMode is "unlimited". */
  infiniteScrollTop?: boolean;
  initialScrollPosition?: 'top' | 'bottom';
  isLabelFilterActive?: (key: string, value: string, refId?: string) => Promise<boolean>;
  loadingState?: LoadingState;
  loadMore?: LoadMoreLogsType;
  logLineMenuCustomItems?: LogLineMenuCustomItem[];
  logOptionsStorageKey?: string;
  logs: LogRowModel[];
  logsMeta?: LogsMetaItem[];
  logSupportsContext?: (row: LogRowModel) => boolean;
  noInteractions?: boolean;
  onClickFilterLabel?: (key: string, value: string, frame?: DataFrame) => void;
  onClickFilterOutLabel?: (key: string, value: string, frame?: DataFrame) => void;
  onClickFilterString?: (value: string, refId?: string) => void;
  onClickFilterOutString?: (value: string, refId?: string) => void;
  onClickShowField?: (key: string) => void;
  onClickHideField?: (key: string) => void;
  onLogOptionsChange?: (option: LogListOptions, value: string | boolean | string[]) => void;
  onLogLineHover?: (row?: LogRowModel) => void;
  onRenderedLogsChanged?: OnRenderedLogsChanged;
  onPermalinkClick?: (row: LogRowModel) => Promise<void>;
  onPinLine?: (row: LogRowModel) => void;
  onOpenContext?: (row: LogRowModel, onClose: () => void) => void;
  onUnpinLine?: (row: LogRowModel) => void;
  permalinkedLogId?: string;
  pinLineButtonTooltipTitle?: PopoverContent;
  pinnedLogs?: string[];
  prettifyJSON?: boolean;
  setDisplayedFields?: (displayedFields: string[]) => void;
  showControls: boolean;
  showFieldSelector?: boolean;
  showLevel?: boolean;
  /**
   * Experimental. When OTel logs are displayed, add an extra displayed field with relevant key-value pairs from labels and metadata
   * @alpha
   */
  showLogAttributes?: boolean;
  showTime: boolean;
  showUniqueLabels?: boolean;
  sortOrder: LogsSortOrder;
  stream?: { key: string; onPauseChange: (paused: boolean) => void };
  timeRange: TimeRange;
  timestampResolution?: LogLineTimestampResolution;
  timeZone: string;
  syntaxHighlighting?: boolean;
  unwrappedColumns?: boolean;
  wrapLogMessage: boolean;
}

export type LogListFontSize = 'default' | 'small';

export type LogListOptions = keyof LogListState | 'wrapLogMessage' | 'prettifyLogMessage' | 'defaultDisplayedFields';

type LogListComponentProps = Omit<
  Props,
  | 'app'
  | 'dedupStrategy'
  | 'displayedFields'
  | 'enableLogDetails'
  | 'logOptionsStorageKey'
  | 'permalinkedLogId'
  | 'showLevel'
  | 'showTime'
  | 'sortOrder'
  | 'syntaxHighlighting'
  | 'unwrappedColumns'
  | 'wrapLogMessage'
>;

export const LogList = ({
  app,
  allowDownload,
  displayedFields,
  dataFrames,
  containerElement,
  logOptionsStorageKey,
  detailsMode,
  dedupStrategy,
  enableLogDetails,
  eventBus,
  filterLevels,
  keepScrollOnLogsChange,
  fontSize = logOptionsStorageKey ? (store.get(`${logOptionsStorageKey}.fontSize`) ?? 'default') : 'default',
  getFieldLinks,
  getRowContextQuery,
  grammar,
  infiniteScrollMode,
  infiniteScrollTop,
  initialScrollPosition = 'top',
  isLabelFilterActive,
  loadingState,
  loadMore,
  logLineMenuCustomItems,
  logs,
  logsMeta,
  logSupportsContext,
  noInteractions,
  onClickFilterLabel,
  onClickFilterOutLabel,
  onClickFilterString,
  onClickFilterOutString,
  onClickShowField,
  onClickHideField,
  onLogOptionsChange,
  onLogLineHover,
  onPermalinkClick,
  onRenderedLogsChanged,
  onPinLine,
  onOpenContext,
  onUnpinLine,
  permalinkedLogId,
  pinLineButtonTooltipTitle,
  pinnedLogs,
  prettifyJSON = logOptionsStorageKey ? store.getBool(`${logOptionsStorageKey}.prettifyLogMessage`, true) : true,
  setDisplayedFields,
  showControls,
  showFieldSelector,
  showLevel,
  showLogAttributes,
  showTime,
  showUniqueLabels,
  sortOrder,
  stream,
  syntaxHighlighting = logOptionsStorageKey ? store.getBool(`${logOptionsStorageKey}.syntaxHighlighting`, true) : true,
  timeRange,
  timestampResolution,
  timeZone,
  unwrappedColumns = logOptionsStorageKey ? store.getBool(`${logOptionsStorageKey}.unwrappedColumns`, true) : true,
  wrapLogMessage,
}: Props) => {
  return (
    <LogListContextProvider
      allowDownload={allowDownload}
      app={app}
      containerElement={containerElement}
      dedupStrategy={dedupStrategy}
      displayedFields={displayedFields}
      filterLevels={filterLevels}
      fontSize={fontSize}
      getRowContextQuery={getRowContextQuery}
      isCustomGrammar={grammar !== undefined}
      isLabelFilterActive={isLabelFilterActive}
      logs={logs}
      logsMeta={logsMeta}
      logLineMenuCustomItems={logLineMenuCustomItems}
      logOptionsStorageKey={logOptionsStorageKey}
      logSupportsContext={logSupportsContext}
      noInteractions={noInteractions}
      onClickFilterLabel={onClickFilterLabel}
      onClickFilterOutLabel={onClickFilterOutLabel}
      onClickFilterString={onClickFilterString}
      onClickFilterOutString={onClickFilterOutString}
      onClickShowField={onClickShowField}
      onClickHideField={onClickHideField}
      onLogOptionsChange={onLogOptionsChange}
      onLogLineHover={onLogLineHover}
      onPermalinkClick={onPermalinkClick}
      onRenderedLogsChanged={onRenderedLogsChanged}
      onPinLine={onPinLine}
      onOpenContext={onOpenContext}
      onUnpinLine={onUnpinLine}
      permalinkedLogId={permalinkedLogId}
      pinLineButtonTooltipTitle={pinLineButtonTooltipTitle}
      pinnedLogs={pinnedLogs}
      prettifyJSON={prettifyJSON}
      setDisplayedFields={setDisplayedFields}
      showControls={showControls}
      showLogAttributes={showLogAttributes}
      showLevel={showLevel}
      showTime={showTime}
      showUniqueLabels={showUniqueLabels}
      sortOrder={sortOrder}
      syntaxHighlighting={syntaxHighlighting}
      timestampResolution={timestampResolution}
      unwrappedColumns={unwrappedColumns}
      wrapLogMessage={wrapLogMessage}
    >
      <LogDetailsContextProvider
        containerElement={containerElement}
        detailsMode={detailsMode}
        enableLogDetails={enableLogDetails}
        logs={logs}
        logOptionsStorageKey={logOptionsStorageKey}
        showControls={showControls}
        showFieldSelector={showFieldSelector}
      >
        <LogListSearchContextProvider>
          <LogListComponent
            containerElement={containerElement}
            dataFrames={dataFrames}
            eventBus={eventBus}
            getFieldLinks={getFieldLinks}
            grammar={grammar}
            initialScrollPosition={initialScrollPosition}
            infiniteScrollMode={infiniteScrollMode}
            infiniteScrollTop={infiniteScrollTop}
            loadingState={loadingState}
            keepScrollOnLogsChange={keepScrollOnLogsChange}
            loadMore={loadMore}
            logs={logs}
            stream={stream}
            showControls={showControls}
            showFieldSelector={showFieldSelector}
            timeRange={timeRange}
            timeZone={timeZone}
          />
        </LogListSearchContextProvider>
      </LogDetailsContextProvider>
    </LogListContextProvider>
  );
};

// Process live rows before paint so the row a user presses matches the snapshot held by the panel.
function useLogProcessing(processRows: () => void, sync: boolean, list: React.RefObject<VariableSizeList | null>) {
  useLayoutEffect(() => {
    if (sync) {
      processRows();
      list.current?.resetAfterIndex(0);
    }
  }, [processRows, sync, list]);

  useEffect(() => {
    if (!sync) {
      processRows();
      list.current?.resetAfterIndex(0);
    }
  }, [processRows, sync, list]);
}

function useStreamPause(stream: Props['stream'], containerElement: HTMLDivElement) {
  const { closeDetails, enableLogDetails, showDetails } = useLogDetailsContext();
  const [press, setPress] = useState<{ id: number; key: string | null }>();
  const pointerId = press?.id;
  const streamKey = enableLogDetails ? stream?.key : undefined;
  const previousStream = useRef(streamKey);
  const onPauseChange = stream?.onPauseChange;
  const streamPaused = Boolean(streamKey) && showDetails.length > 0;
  // Invalidate until release even if the same row or stream key is reused before pointerup.
  const stalePress = press !== undefined && press.key !== streamKey;
  if (stalePress && press.key !== null) {
    setPress({ id: press.id, key: null });
  }
  const holdRows = streamPaused || (press !== undefined && !stalePress);

  // Clear the previous request's selection without remounting list search and filters.
  useLayoutEffect(() => {
    if (previousStream.current !== streamKey && showDetails.length) {
      closeDetails();
    }
    previousStream.current = streamKey;
  }, [streamKey, closeDetails, showDetails.length]);

  useLayoutEffect(() => {
    if (holdRows && onPauseChange) {
      onPauseChange(true);
      return () => onPauseChange(false);
    }
    return;
  }, [holdRows, onPauseChange]);

  // A new frame between pointerdown and click can replace the pressed DOM node.
  // Release after click has had a chance to open details, even if the pointer left the row.
  useLayoutEffect(() => {
    if (pointerId === undefined) {
      return;
    }
    const view = containerElement.ownerDocument.defaultView ?? window;
    let timeout: number | undefined;
    const release = () => setPress(undefined);
    const handleUp = (event: PointerEvent) => {
      if (event.pointerId === pointerId) {
        timeout = view.setTimeout(release, 0);
      }
    };
    view.addEventListener('pointerup', handleUp, true);
    view.addEventListener('pointercancel', handleUp, true);
    view.addEventListener('blur', release);
    return () => {
      view.clearTimeout(timeout);
      view.removeEventListener('pointerup', handleUp, true);
      view.removeEventListener('pointercancel', handleUp, true);
      view.removeEventListener('blur', release);
    };
  }, [containerElement, pointerId]);

  const onPointerDown = (event: React.PointerEvent) => {
    const target = event.target;
    if (
      streamKey &&
      event.button === 0 &&
      event.isPrimary &&
      targetIsElement(target) &&
      target.closest('[data-log-index]') &&
      !target.closest('button, a, input, textarea, select, [contenteditable]')
    ) {
      // A frame batched with pointerdown would be applied before the pause effect runs.
      if (!streamPaused) {
        onPauseChange?.(true);
      }
      setPress({ id: event.pointerId, key: streamKey });
    }
  };

  return { streamPaused, stalePress, onPointerDown: streamKey ? onPointerDown : undefined };
}

const LogListComponent = ({
  containerElement,
  dataFrames,
  eventBus = new EventBusSrv(),
  getFieldLinks,
  grammar,
  initialScrollPosition = 'top',
  infiniteScrollMode = 'interval',
  infiniteScrollTop,
  keepScrollOnLogsChange,
  loadingState,
  loadMore,
  logs,
  stream,
  showControls,
  showFieldSelector,
  timeRange,
  timeZone,
}: LogListComponentProps) => {
  const {
    app,
    displayedFields,
    dedupStrategy,
    filterLevels,
    fontSize,
    forceEscape,
    hasLogsFromTimeMachine,
    hasLogsWithErrors,
    hasLogsWithErrorAttributes,
    hasSampledLogs,
    onClickFilterString,
    onClickFilterOutString,
    permalinkedLogId,
    prettifyJSON,
    showLevel,
    showTime,
    showUniqueLabels,
    sortOrder,
    timestampResolution,
    unwrappedColumns,
    wrapLogMessage,
  } = useLogListContext();
  const { closeDetails, detailsMode, enableLogDetails, showDetails, toggleDetails } = useLogDetailsContext();
  const { setSearch, showSearch } = useLogListSearchContext();
  const [processedLogs, setProcessedLogs] = useState<LogListModel[]>([]);
  const [listHeight, setListHeight] = useState(getListHeight(containerElement, app));
  const theme = useTheme2();
  const listRef = useRef<VariableSizeList | null>(null);
  const widthRef = useRef(containerElement.clientWidth);
  const wrapperRef = useRef<HTMLDivElement | null>(null);
  const scrollRef = useRef<HTMLDivElement | null>(null);
  const virtualization = useMemo(() => new LogLineVirtualization(theme, fontSize), [theme, fontSize]);
  const dimensions = useMemo(
    () =>
      wrapLogMessage
        ? []
        : virtualization.calculateFieldDimensions(
            processedLogs,
            displayedFields,
            showTime ? timestampResolution : undefined,
            showUniqueLabels,
            showLevel
          ),
    [
      displayedFields,
      processedLogs,
      showLevel,
      showTime,
      showUniqueLabels,
      timestampResolution,
      virtualization,
      wrapLogMessage,
    ]
  );
  const styles = useStyles2(getStyles, dimensions, displayedFields, { unwrappedColumns }, listHeight);
  const otelLogsFormattingEnabled = useBooleanFlagValue('otelLogsFormatting', false);
  useOTelRegistryPrefetch(processedLogs, enableLogDetails);
  const timeMachineLogsEnabled = useFlagAdaptivelogsEnableTimeMachine();
  const widthContainer = wrapperRef.current ?? containerElement;
  const {
    closePopoverMenu,
    handleTextSelection,
    onDisableCancel,
    onDisableConfirm,
    onDisablePopoverMenu,
    popoverState,
    showDisablePopoverOptions,
  } = usePopoverMenu(wrapperRef.current);
  useKeyBindings();
  const { filterLogs, matchingUids, searchVisible } = useLogListSearchContext();

  const { streamPaused, stalePress, onPointerDown } = useStreamPause(stream, containerElement);

  const levelFilteredLogs = useMemo(
    () =>
      filterLevels.length === 0 ? processedLogs : processedLogs.filter((log) => filterLevels.includes(log.logLevel)),
    [filterLevels, processedLogs]
  );

  const filteredLogs = useMemo(
    () =>
      matchingUids && filterLogs
        ? levelFilteredLogs.filter((log) => matchingUids.includes(log.uid))
        : levelFilteredLogs,
    [filterLogs, levelFilteredLogs, matchingUids]
  );

  // When log lines report size discrepancies, we debounce the calculation reset to give time to
  // use the smallest log index to reset the heights.
  const debouncedResetAfterIndex = useMemo(() => {
    return debounce((index: number) => {
      listRef.current?.resetAfterIndex(index);
      overflowIndexRef.current = Infinity;
    }, 0);
  }, []);

  const debouncedScrollToItem = useMemo(() => {
    return debounce((index: number, align?: Align) => {
      listRef.current?.scrollToItem(index, align);
    }, 250);
  }, []);

  useEffect(() => {
    const subscription = eventBus.subscribe(ScrollToLogsEvent, (e: ScrollToLogsEvent) =>
      handleScrollToEvent(e, filteredLogs, listRef.current)
    );
    return () => subscription.unsubscribe();
  }, [eventBus, filteredLogs]);

  const processLogs = useCallback(() => {
    setProcessedLogs(
      preProcessLogs(
        logs,
        {
          timeMachineLogsEnabled,
          getFieldLinks,
          escape: forceEscape ?? false,
          otelLogsFormattingEnabled,
          prettifyJSON,
          order: sortOrder,
          timeZone,
          virtualization,
          wrapLogMessage,
        },
        grammar
      )
    );
  }, [
    timeMachineLogsEnabled,
    forceEscape,
    getFieldLinks,
    grammar,
    logs,
    otelLogsFormattingEnabled,
    prettifyJSON,
    sortOrder,
    timeZone,
    virtualization,
    wrapLogMessage,
  ]);

  const isStream = Boolean(stream);
  useLogProcessing(processLogs, isStream && enableLogDetails, listRef);

  // Only wipe the cached row heights when something that can change how an already-rendered line looks changes.
  useEffect(() => {
    virtualization.resetLogLineSizes();
    listRef.current?.resetAfterIndex(0);
  }, [
    timeMachineLogsEnabled,
    forceEscape,
    otelLogsFormattingEnabled,
    prettifyJSON,
    sortOrder,
    timeZone,
    virtualization,
    wrapLogMessage,
  ]);

  // Cached height is only safe to carry over to a new `logs` array when it is the same underlying result set.
  const prevDataFramesRef = useRef(dataFrames);
  useEffect(() => {
    const prevConfigs = prevDataFramesRef.current?.flatMap((frame) => frame.fields.map((field) => field.config));
    const isSameResultSet =
      !!prevConfigs?.length &&
      !!dataFrames?.length &&
      dataFrames.some(
        (frame) =>
          prevDataFramesRef.current!.includes(frame) || frame.fields.some((field) => prevConfigs.includes(field.config))
      );
    prevDataFramesRef.current = dataFrames;
    if (!isSameResultSet) {
      virtualization.resetLogLineSizes();
    }
    listRef.current?.resetAfterIndex(0);
  }, [dataFrames, logs, virtualization]);

  useEffect(() => {
    listRef.current?.resetAfterIndex(0);
  }, [wrapLogMessage, showDetails, displayedFields, dedupStrategy]);

  useLayoutEffect(() => {
    const handleResize = (entry: ResizeObserverEntry) => {
      setListHeight(getListHeight(containerElement, app, searchVisible));
      if (widthRef.current !== entry.contentRect.width) {
        widthRef.current = entry.contentRect.width;
      }
    };
    const observer = new ResizeObserver((entries: ResizeObserverEntry[]) => {
      if (entries.length) {
        handleResize(entries[0]);
      }
    });
    observer.observe(containerElement);
    return () => observer.disconnect();
  }, [app, containerElement, searchVisible]);

  const overflowIndexRef = useRef(Infinity);
  const handleOverflow = useCallback(
    (index: number, id: string, height?: number) => {
      if (height !== undefined) {
        virtualization.storeLogLineSize(id, widthContainer, height);
      }
      if (index === overflowIndexRef.current) {
        return;
      }
      overflowIndexRef.current = index < overflowIndexRef.current ? index : overflowIndexRef.current;
      debouncedResetAfterIndex(overflowIndexRef.current);
    },
    [debouncedResetAfterIndex, virtualization, widthContainer]
  );

  const handleScrollPosition = useCallback(
    (log?: LogListModel) => {
      const scrollToUID = log ? log.uid : permalinkedLogId;
      if (scrollToUID) {
        const index = filteredLogs.findIndex((log) => log.uid === scrollToUID);
        if (index >= 0) {
          listRef.current?.scrollToItem(index, 'start');
          return;
        }
      }
      const el = scrollRef.current;
      const top = initialScrollPosition === 'top';
      if (!isStream || !el || (top ? el.scrollTop > 0 : el.scrollTop + el.clientHeight < el.scrollHeight)) {
        listRef.current?.scrollToItem(top ? 0 : filteredLogs.length - 1);
      }
    },
    [filteredLogs, initialScrollPosition, isStream, permalinkedLogId]
  );

  const handleLogLineClick = useCallback(
    (e: MouseEvent<HTMLElement>, log: LogListModel) => {
      if (stalePress && e.detail > 0) {
        return;
      }
      if (handleTextSelection(e, log)) {
        // Event handled by the parent.
        return;
      }
      const modifierKeyPressed = e.ctrlKey || e.metaKey || e.shiftKey;

      toggleDetails(log, modifierKeyPressed);
    },
    [handleTextSelection, stalePress, toggleDetails]
  );

  const focusLogLine = useCallback(
    (log: LogListModel, align: Align = 'start') => {
      const index = filteredLogs.findIndex((filteredLog) => filteredLog.uniqueKey === log.uniqueKey);
      if (index >= 0) {
        debouncedScrollToItem(index, align);
      }
    },
    [debouncedScrollToItem, filteredLogs]
  );

  const onClickSearchString = useCallback(
    (search: string) => {
      showSearch();
      setSearch(search);
    },
    [setSearch, showSearch]
  );

  const logLevels = useMemo(() => getLevelsFromLogs(processedLogs), [processedLogs]);

  if (!containerElement || listHeight == null) {
    // Wait for container to be rendered
    return null;
  }

  return (
    <div className={styles.logListContainer}>
      {showControls && <LogListControls logLevels={logLevels} eventBus={eventBus} />}
      {detailsMode === 'sidebar' && showDetails.length > 0 && (
        <LogLineDetails
          containerElement={containerElement}
          focusLogLine={focusLogLine}
          logs={filteredLogs}
          timeRange={timeRange}
          timeZone={timeZone}
          showControls={showControls}
          showFieldSelector={showFieldSelector}
        />
      )}
      <div className={styles.logListWrapper} ref={wrapperRef} onPointerDownCapture={onPointerDown}>
        {popoverState.selection && popoverState.selectedRow && (
          <PopoverMenu
            close={closePopoverMenu}
            refId={popoverState.selectedRow.dataFrame.refId}
            datasourceType={popoverState.selectedRow.datasourceType}
            selection={popoverState.selection}
            {...popoverState.popoverMenuCoordinates}
            onClickFilterString={onClickFilterString}
            onClickFilterOutString={onClickFilterOutString}
            onClickSearchString={onClickSearchString}
            onDisable={onDisablePopoverMenu}
          />
        )}
        {showDisablePopoverOptions && (
          <ConfirmModal
            isOpen
            title={t('logs.log-rows.disable-popover.title', 'Disable menu')}
            body={
              <>
                <Trans i18nKey="logs.log-rows.disable-popover.message">
                  You are about to disable the logs filter menu. To re-enable it, select text in a log line while
                  holding the alt key.
                </Trans>
                <div className={styles.shortcut}>
                  <Icon name="keyboard" />
                  <Trans i18nKey="logs.log-rows.disable-popover-message.shortcut">alt+select to enable again</Trans>
                </div>
              </>
            }
            confirmText={t('logs.log-rows.disable-popover.confirm', 'Confirm')}
            onConfirm={onDisableConfirm}
            onDismiss={onDisableCancel}
          />
        )}
        <LogListSearch logs={levelFilteredLogs} listRef={listRef.current} />
        <InfiniteScroll
          displayedFields={displayedFields}
          handleOverflow={handleOverflow}
          infiniteScrollMode={infiniteScrollMode}
          infiniteScrollTop={infiniteScrollTop}
          streamState={stream && (keepScrollOnLogsChange ? 'paused' : 'live')}
          loadingState={loadingState}
          logs={filteredLogs}
          keepScrollOnLogsChange={keepScrollOnLogsChange}
          loadMore={loadMore}
          onClick={handleLogLineClick}
          scrollElement={scrollRef.current}
          showTime={showTime}
          sortOrder={sortOrder}
          timeRange={timeRange}
          timeZone={timeZone}
          setInitialScrollPosition={handleScrollPosition}
          virtualization={virtualization}
          wrapLogMessage={wrapLogMessage}
        >
          {({ getItemKey, itemCount, itemData, onItemsRendered, Log }) => (
            <VariableSizeList
              className={styles.logList}
              height={
                streamPaused
                  ? Math.max(0, listHeight - theme.components.height.sm * theme.spacing.gridSize)
                  : listHeight
              }
              itemCount={itemCount}
              itemData={itemData}
              itemSize={getLogLineSize.bind(null, virtualization, filteredLogs, widthContainer, displayedFields, {
                hasLogsFromTimeMachine,
                hasLogsWithErrors,
                hasLogsWithErrorAttributes,
                hasSampledLogs,
                showDuplicates: dedupStrategy !== LogsDedupStrategy.none,
                showTime,
                wrap: wrapLogMessage,
              })}
              itemKey={getItemKey}
              layout="vertical"
              onItemsRendered={onItemsRendered}
              outerRef={scrollRef}
              overscanCount={5}
              ref={listRef}
              style={wrapLogMessage ? { overflowY: 'scroll' } : { overflow: 'scroll' }}
              width="100%"
            >
              {Log}
            </VariableSizeList>
          )}
        </InfiniteScroll>
        {streamPaused && (
          <Button
            size="sm"
            variant="secondary"
            icon="play"
            tooltip={t('logs.log-list.resume-tooltip', 'Close log details and resume live updates')}
            onClick={closeDetails}
          >
            <Trans i18nKey="logs.log-list.resume">Resume live updates</Trans>
          </Button>
        )}
      </div>
      {showFieldSelector && processedLogs.length > 0 && dataFrames && (
        <LogListFieldSelector containerElement={containerElement} dataFrames={dataFrames} logs={processedLogs} />
      )}
    </div>
  );
};

function getStyles(
  theme: GrafanaTheme2,
  dimensions: LogFieldDimension[],
  displayedFields: string[] = [],
  { unwrappedColumns }: { unwrappedColumns: boolean },
  listHeight: number
) {
  return {
    logList: css({
      '& .unwrapped-log-line': {
        display: 'grid',
        gridTemplateColumns: getGridTemplateColumns(dimensions, displayedFields, unwrappedColumns),
        '& .field': {
          overflow: 'hidden',
        },
      },
    }),
    logListContainer: css({
      display: 'flex',
      flexDirection: 'row-reverse',
      // A definite height is required, otherwise the tallest child sets it and the controls never overflow.
      height: listHeight,
      // Minimum width to prevent rendering issues and a sausage-like logs panel.
      minWidth: theme.spacing(35),
    }),
    logListWrapper: css({
      position: 'relative',
      width: '100%',
    }),
    shortcut: css({
      display: 'inline-flex',
      alignItems: 'center',
      gap: theme.spacing(1),
      color: theme.colors.text.secondary,
      opacity: 0.7,
      fontSize: theme.typography.bodySmall.fontSize,
      marginTop: theme.spacing(1),
    }),
  };
}

function handleScrollToEvent(event: ScrollToLogsEvent, logs: LogListModel[], list: VariableSizeList | null) {
  if (event.payload.scrollTo === 'top') {
    list?.scrollTo(0);
  } else if (event.payload.scrollTo === 'bottom') {
    list?.scrollToItem(logs.length - 1);
  } else {
    // uid
    const index = logs.findIndex((log) => log.uid === event.payload.scrollTo);
    if (index >= 0) {
      list?.scrollToItem(index, 'center');
    }
  }
}

function getListHeight(containerElement: HTMLDivElement, app: CoreApp, searchVisible = false) {
  return (
    (app === CoreApp.Explore
      ? Math.max(window.innerHeight * 0.8, containerElement.clientHeight)
      : containerElement.clientHeight) - (searchVisible ? LOG_LIST_SEARCH_HEIGHT : 0)
  );
}
