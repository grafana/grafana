import {
  type ComponentType,
  memo,
  type ReactNode,
  useCallback,
  useEffect,
  useMemo,
  useRef,
  useState,
  type MouseEvent,
} from 'react';
import { usePrevious } from 'react-use';
import { type ListChildComponentProps, type ListOnItemsRenderedProps } from 'react-window';

import { compareArrayValues, LoadingState, LogsSortOrder, type TimeRange } from '@grafana/data';
import { t } from '@grafana/i18n';
import { reportInteraction } from '@grafana/runtime';
import { Spinner, useStyles2 } from '@grafana/ui';

import {
  canScrollBottom,
  canScrollTop,
  getVisibleRange,
  type InfiniteScrollTimeRange,
  loadMoreRangeFromVisible,
  ScrollDirection,
  shouldLoadMore,
} from '../infiniteScrollUtils';

import { LogLine } from './LogLine';
import { LogLineMessage } from './LogLineMessage';
import { useLogListContext } from './LogListContext';
import { getStyles } from './logLineStyles';
import { type LogListModel } from './processing';
import { type LogLineVirtualization } from './virtualization';

const sameRow = (a: LogListModel, b: LogListModel) =>
  a.dataFrame === b.dataFrame && a.rowIndex === b.rowIndex && a.uid === b.uid;

// The data every LogLine needs
interface LogData {
  displayedFields: string[];
  handleOverflow: (index: number, id: string, height?: number) => void;
  infiniteLoaderState: InfiniteLoaderState;
  lastLogOfPage: string[];
  loadMoreBottom: () => void;
  logs: LogListModel[];
  onClick: (e: MouseEvent<HTMLElement>, log: LogListModel) => void;
  showTime: boolean;
  sortOrder: LogsSortOrder;
  styles: ReturnType<typeof getStyles>;
  timeRange: TimeRange;
  timeZone: string;
  virtualization: LogLineVirtualization;
  wrapLogMessage: boolean;
}

interface ChildrenProps {
  itemCount: number;
  itemData: LogData;
  getItemKey: (index: number) => string;
  onItemsRendered: (props: ListOnItemsRenderedProps) => void;
  Log: ComponentType<ListChildComponentProps<LogData>>;
}

export interface Props {
  children: (props: ChildrenProps) => ReactNode;
  displayedFields: string[];
  handleOverflow: (index: number, id: string, height?: number) => void;
  infiniteScrollMode: InfiniteScrollMode;
  // Load more when scrollng in the top direction. Always enabled in unlimited mode
  infiniteScrollTop?: boolean;
  streamState?: 'live' | 'paused';
  loadingState?: LoadingState;
  loadMore?: LoadMoreLogsType;
  logs: LogListModel[];
  /** The `logs` change merged rows into the current list instead of replacing it: don't reset paging and scroll. */
  keepScrollOnLogsChange?: boolean;
  onClick: (e: MouseEvent<HTMLElement>, log: LogListModel) => void;
  scrollElement: HTMLDivElement | null;
  setInitialScrollPosition: (log?: LogListModel) => void;
  showTime: boolean;
  sortOrder: LogsSortOrder;
  timeRange: TimeRange;
  timeZone: string;
  virtualization: LogLineVirtualization;
  wrapLogMessage: boolean;
}

type InfiniteLoaderState = 'paused' | 'idle' | 'out-of-bounds' | 'pre-scroll-top' | 'pre-scroll-bottom' | 'loading';
export type InfiniteScrollMode = 'interval' | 'unlimited';
export type LoadMoreLogsType =
  | ((range: InfiniteScrollTimeRange) => void)
  | ((range: InfiniteScrollTimeRange, scrollDirection: ScrollDirection) => void);

export const InfiniteScroll = ({
  children,
  displayedFields,
  handleOverflow,
  infiniteScrollMode,
  infiniteScrollTop = false,
  streamState,
  loadingState,
  loadMore: requestPage,
  logs,
  keepScrollOnLogsChange = false,
  onClick,
  scrollElement,
  setInitialScrollPosition,
  showTime,
  sortOrder,
  timeRange,
  timeZone,
  virtualization,
  wrapLogMessage,
}: Props) => {
  const paused = streamState === 'paused';
  const loadMore = paused ? undefined : requestPage;
  const [infiniteLoaderState, setInfiniteLoaderState] = useState<InfiniteLoaderState>('idle');
  const [loadDirection, setLoadDirection] = useState<ScrollDirection>(ScrollDirection.Bottom);
  const [autoScroll, setAutoScroll] = useState(false);
  const prevLogs = usePrevious(logs);
  const prevSortOrder = usePrevious(sortOrder);
  const lastScroll = useRef<number>(scrollElement?.scrollTop || 0);
  const lastEvent = useRef<Event | WheelEvent | null>(null);
  const countRef = useRef(0);
  const lastLogOfPage = useRef<string[]>([]);
  const styles = useStyles2(getStyles, virtualization, displayedFields);
  const resetStateTimeout = useRef<ReturnType<typeof setTimeout> | null>(null);
  const scrollToLogLineRef = useRef<LogListModel | undefined>(undefined);
  const noScrollRef = useRef<undefined | boolean>(undefined);
  const loadMoreCountRef = useRef<number | null>(null);
  const settledRef = useRef(false);
  const topScrollEnabled = infiniteScrollTop || infiniteScrollMode === 'unlimited';
  // The request backing a load-more is in flight while its state is Loading or Streaming.
  const requestInFlight = loadingState === LoadingState.Loading || loadingState === LoadingState.Streaming;
  const prevInFlight = usePrevious(requestInFlight);
  const rowsChanged = prevLogs && infiniteLoaderState === 'loading' && !compareArrayValues(prevLogs, logs, sameRow);
  const newFrame = streamState === 'live' && requestInFlight && rowsChanged;
  // Any logs change (new query, dedup strategy, sort, filter), unless from infinite scroll or keepScrollOnLogsChange.
  const isFreshQuery =
    Boolean(prevLogs) && prevLogs !== logs && infiniteLoaderState !== 'loading' && !keepScrollOnLogsChange;

  useEffect(() => {
    // Reset paging and scroll, and clear a stale 'out-of-bounds' so re-running the query re-enables scrolling
    // instead of latching end-of-range.
    if (isFreshQuery) {
      lastLogOfPage.current = [];
      scrollToLogLineRef.current = undefined;
      if (streamState && !requestInFlight) {
        setInitialScrollPosition();
      } else {
        setAutoScroll(true);
      }
      if (infiniteLoaderState !== 'idle') {
        setInfiniteLoaderState('idle');
      }
      return;
    }
    if (infiniteLoaderState === 'loading') {
      if (newFrame) {
        // The live frame replaced all pages. Rebase only the pending request.
        const bottom = loadDirection === ScrollDirection.Bottom;
        lastLogOfPage.current = bottom && logs.length ? [logs[logs.length - 1].uid] : [];
        scrollToLogLineRef.current = bottom ? undefined : logs[0];
        loadMoreCountRef.current = logs.length;
      }
      // Only resolve after the in-flight -> settled transition, ignoring the transient Done cancelQueries sets at the start.
      if (prevInFlight && !requestInFlight) {
        settledRef.current = true;
      }
      if (!settledRef.current) {
        return;
      }
      if (loadingState === LoadingState.Error || loadingState === LoadingState.NotStarted) {
        if (loadingState === LoadingState.NotStarted && (!paused || rowsChanged)) {
          lastLogOfPage.current = [];
        } else if (loadingState === LoadingState.NotStarted && loadDirection === ScrollDirection.Bottom) {
          // Only the pending bottom page has an unconfirmed divider.
          lastLogOfPage.current.pop();
        }
        settledRef.current = false;
        loadMoreCountRef.current = null;
        scrollToLogLineRef.current = undefined;
        setInfiniteLoaderState(paused && loadDirection === ScrollDirection.Bottom ? 'pre-scroll-bottom' : 'idle');
        return;
      }
      // New logs have been returned from the load-more request.
      if (prevLogs !== logs) {
        const startCount = loadMoreCountRef.current;
        settledRef.current = false;
        loadMoreCountRef.current = null;
        const outOfBounds = startCount !== null && logs.length === startCount && infiniteScrollMode === 'interval';
        setInfiniteLoaderState(outOfBounds ? 'out-of-bounds' : 'idle');
        if (scrollToLogLineRef.current) {
          // The new page ends right before the line that was first, which is where the page divider goes.
          const index = logs.findIndex((log) => log.uid === scrollToLogLineRef.current?.uid);
          if (index > 0) {
            lastLogOfPage.current.push(logs[index - 1].uid);
          }
          setAutoScroll(true);
        }
      }
    }
  }, [
    infiniteLoaderState,
    infiniteScrollMode,
    isFreshQuery,
    newFrame,
    rowsChanged,
    setInitialScrollPosition,
    loadDirection,
    paused,
    streamState,
    loadingState,
    requestInFlight,
    prevInFlight,
    logs,
    prevLogs,
  ]);

  useEffect(() => {
    if (prevSortOrder && prevSortOrder !== sortOrder) {
      lastLogOfPage.current = [];
      setInfiniteLoaderState('idle');
    }
  }, [prevSortOrder, sortOrder]);

  useEffect(() => {
    if (autoScroll && !requestInFlight) {
      setInitialScrollPosition(scrollToLogLineRef.current);
      scrollToLogLineRef.current = undefined;
      setAutoScroll(false);
    }
  }, [autoScroll, requestInFlight, setInitialScrollPosition]);

  const onLoadMore = useCallback(
    (scrollDirection: ScrollDirection) => {
      const visibleRange = getVisibleRange(logs);
      const newRange =
        scrollDirection === ScrollDirection.Bottom
          ? canScrollBottom(visibleRange, timeRange, timeZone, sortOrder)
          : canScrollTop(visibleRange, timeRange, timeZone, sortOrder);
      setLoadDirection(scrollDirection);
      if (!newRange && infiniteScrollMode === 'interval') {
        setInfiniteLoaderState('out-of-bounds');
        return;
      }
      if (scrollDirection === ScrollDirection.Bottom) {
        scrollToLogLineRef.current = undefined;
        lastLogOfPage.current.push(logs[logs.length - 1].uid);
      } else {
        // New logs are prepended, keep the current first line in view.
        scrollToLogLineRef.current = logs[0];
      }
      // Snapshot the row count so the completion effect can tell whether new rows arrived.
      loadMoreCountRef.current = logs.length;
      setInfiniteLoaderState('loading');
      loadMore?.(newRange ?? loadMoreRangeFromVisible(visibleRange, scrollDirection, sortOrder), scrollDirection);

      reportInteraction('grafana_logs_infinite_scrolling', {
        direction: scrollDirection,
        sort_order: sortOrder,
      });
    },
    [infiniteScrollMode, loadMore, logs, sortOrder, timeRange, timeZone]
  );

  useEffect(() => {
    if (!scrollElement || !loadMore) {
      return;
    }

    function handleScroll(event: Event | WheelEvent) {
      if (
        !scrollElement ||
        !loadMore ||
        !logs.length ||
        noScrollRef.current === undefined ||
        noScrollRef.current === true
      ) {
        return;
      }
      const scrollDirection = shouldLoadMore(event, lastEvent.current, countRef, scrollElement, lastScroll.current);
      lastEvent.current = event;
      lastScroll.current = scrollElement.scrollTop;
      if (infiniteLoaderState !== 'pre-scroll-bottom' && infiniteLoaderState !== 'pre-scroll-top') {
        const topEndOfRange = infiniteLoaderState === 'out-of-bounds' && loadDirection === ScrollDirection.Top;
        if (
          topScrollEnabled &&
          scrollDirection === ScrollDirection.Top &&
          infiniteLoaderState !== 'loading' &&
          !topEndOfRange
        ) {
          setInfiniteLoaderState('pre-scroll-top');
          resetStateTimeout.current = setTimeout(() => {
            setInfiniteLoaderState((state) => (state === 'pre-scroll-top' ? 'idle' : state));
          }, 10000);
          return;
        }
        return;
      }
      if (scrollDirection === ScrollDirection.NoScroll) {
        return;
      }
      if (scrollDirection === ScrollDirection.Top && !topScrollEnabled) {
        return;
      }
      onLoadMore(scrollDirection);
    }

    scrollElement.addEventListener('scroll', handleScroll);
    scrollElement.addEventListener('wheel', handleScroll);

    return () => {
      scrollElement.removeEventListener('scroll', handleScroll);
      scrollElement.removeEventListener('wheel', handleScroll);
    };
  }, [infiniteLoaderState, loadDirection, loadMore, logs.length, onLoadMore, scrollElement, topScrollEnabled]);

  useEffect(() => {
    return () => {
      if (resetStateTimeout.current) {
        clearTimeout(resetStateTimeout.current);
      }
    };
  }, []);

  const loadMoreTop = useCallback(() => {
    if (resetStateTimeout.current) {
      clearTimeout(resetStateTimeout.current);
    }
    onLoadMore(ScrollDirection.Top);
  }, [onLoadMore]);

  const loadMoreBottom = useCallback(() => {
    onLoadMore(ScrollDirection.Bottom);
  }, [onLoadMore]);

  const itemData = useMemo<LogData>(
    () => ({
      displayedFields,
      handleOverflow,
      infiniteLoaderState: paused ? 'paused' : infiniteLoaderState,
      lastLogOfPage: isFreshQuery || newFrame || prevSortOrder !== sortOrder ? [] : lastLogOfPage.current,
      loadMoreBottom,
      logs,
      onClick,
      showTime,
      sortOrder,
      styles,
      timeRange,
      timeZone,
      virtualization,
      wrapLogMessage,
    }),
    [
      displayedFields,
      handleOverflow,
      infiniteLoaderState,
      isFreshQuery,
      newFrame,
      prevSortOrder,
      paused,
      loadMoreBottom,
      logs,
      onClick,
      showTime,
      sortOrder,
      styles,
      timeRange,
      timeZone,
      virtualization,
      wrapLogMessage,
    ]
  );

  const { onRenderedLogsChanged } = useLogListContext();
  const cachedIndicesRef = useRef<ListOnItemsRenderedProps | undefined>(undefined);

  const onItemsRendered = useCallback(
    (props: ListOnItemsRenderedProps) => {
      // This only triggers if the indices are different, so we cache them for separate calls to onRenderedLogsChanged
      cachedIndicesRef.current = props;
      if (onRenderedLogsChanged) {
        // undefined means nothing real is visible (e.g. only the loading row) - still notify, so a
        // previous non-empty window doesn't linger once nothing is actually shown.
        onRenderedLogsChanged(clampIndicesToLogs(props, logs), logs);
      }

      if (!scrollElement) {
        return;
      }

      if (props.visibleStartIndex === 0) {
        noScrollRef.current = scrollElement.scrollHeight <= scrollElement.clientHeight;
      }
      if (noScrollRef.current) {
        setInfiniteLoaderState('idle');
        return;
      }
      if (infiniteLoaderState === 'loading') {
        return;
      }
      // The end of the range at the top overlays the first line, so it is dismissed once the user scrolls away.
      const topEndOfRange = infiniteLoaderState === 'out-of-bounds' && loadDirection === ScrollDirection.Top;
      if (infiniteLoaderState === 'out-of-bounds' && !(topEndOfRange && props.visibleStartIndex > 0)) {
        return;
      }
      const lastLogIndex = logs.length - 1;
      const preScrollIndex = logs.length - 2;
      if (props.visibleStopIndex >= lastLogIndex) {
        setInfiniteLoaderState('pre-scroll-bottom');
      } else if (props.visibleStartIndex < preScrollIndex) {
        setInfiniteLoaderState('idle');
      }
    },
    [infiniteLoaderState, loadDirection, logs, onRenderedLogsChanged, scrollElement]
  );

  useEffect(() => {
    if (!onRenderedLogsChanged) {
      return;
    }
    if (logs.length === 0) {
      // react-window never calls onItemsRendered for a zero-row list, so there's nothing cached to
      // notice the empty state from (e.g. remounting after a filter clears all rows). Report it explicitly
      // so a stale non-empty window doesn't linger.
      onRenderedLogsChanged(undefined, logs);
    } else if (cachedIndicesRef.current) {
      // Cached indices are needed when the indices don't change but the logs do
      onRenderedLogsChanged(clampIndicesToLogs(cachedIndicesRef.current, logs), logs);
    }
  }, [logs, onRenderedLogsChanged]);

  const getItemKey = useCallback((index: number) => (logs[index] ? logs[index].uniqueKey : index.toString()), [logs]);

  // `loadMore` is defined, or a previously defined `loadMore` is already in flight.
  const showLoadMore = Boolean(loadMore) || infiniteLoaderState === 'loading';

  // Messages related to the bottom direction are rendered as an extra line at the end of the list.
  const showBottomMessage =
    infiniteLoaderState === 'pre-scroll-bottom' ||
    ((infiniteLoaderState === 'loading' || infiniteLoaderState === 'out-of-bounds') &&
      loadDirection === ScrollDirection.Bottom);
  // A refresh can remove loadMore during a press. Keep the existing slot until release.
  const bottomSlot = showLoadMore && showBottomMessage;
  const [slot, setSlot] = useState(bottomSlot);
  if (!paused && slot !== bottomSlot) {
    setSlot(bottomSlot);
  }
  const itemCount = logs.length && slot ? logs.length + 1 : logs.length;

  const showTopMessage =
    showLoadMore &&
    (infiniteLoaderState === 'pre-scroll-top' ||
      ((infiniteLoaderState === 'loading' || infiniteLoaderState === 'out-of-bounds') &&
        loadDirection === ScrollDirection.Top));

  return (
    <>
      {showTopMessage && (
        <div className={styles.loadMoreTopContainer}>
          <LogLineMessage
            style={{}}
            styles={styles}
            onClick={infiniteLoaderState === 'pre-scroll-top' ? loadMoreTop : undefined}
          >
            {getMessageFromInfiniteLoaderState(infiniteLoaderState, sortOrder, ScrollDirection.Top)}
          </LogLineMessage>
        </div>
      )}
      {children({ getItemKey, itemCount, itemData, onItemsRendered, Log })}
    </>
  );
};

/**
 * Narrows reported indices down to the first and last actual log indices
 * (some post-logs indices are components appended to the window, like the loading message).
 */
export function clampIndicesToLogs(
  indices: ListOnItemsRenderedProps,
  logs: LogListModel[]
): ListOnItemsRenderedProps | undefined {
  if (indices.visibleStartIndex >= logs.length) {
    return undefined;
  }
  let visibleStopIndex = indices.visibleStopIndex;
  while (visibleStopIndex > indices.visibleStartIndex && !logs[visibleStopIndex]) {
    visibleStopIndex--;
  }
  return {
    ...indices,
    visibleStopIndex,
  };
}

function getMessageFromInfiniteLoaderState(
  state: InfiniteLoaderState,
  order: LogsSortOrder,
  direction: ScrollDirection = ScrollDirection.Bottom
) {
  switch (state) {
    case 'out-of-bounds':
      return t('logs.infinite-scroll.end-of-range', 'End of the selected time range.');
    case 'loading':
      // Scrolling to the bottom loads older logs in descending order, and newer logs in ascending order. Top is the opposite.
      return (
        <>
          {(direction === ScrollDirection.Bottom) === (order === LogsSortOrder.Ascending)
            ? t('logs.infinite-scroll.load-newer', 'Loading newer logs...')
            : t('logs.infinite-scroll.load-older', 'Loading older logs...')}{' '}
          <Spinner inline />
        </>
      );
    case 'pre-scroll-bottom':
    case 'pre-scroll-top':
      return t('logs.infinite-scroll.load-more', 'Scroll to load more');
    default:
      return null;
  }
}

const Log = memo(({ index, style, data }: ListChildComponentProps<LogData>) => {
  const {
    displayedFields,
    handleOverflow,
    infiniteLoaderState,
    lastLogOfPage,
    loadMoreBottom,
    logs,
    onClick,
    showTime,
    sortOrder,
    styles,
    timeRange,
    timeZone,
    virtualization,
    wrapLogMessage,
  } = data;

  if (!logs[index] && infiniteLoaderState !== 'idle') {
    return (
      <LogLineMessage
        style={style}
        styles={styles}
        onClick={infiniteLoaderState === 'pre-scroll-bottom' ? loadMoreBottom : undefined}
      >
        {getMessageFromInfiniteLoaderState(infiniteLoaderState, sortOrder)}
      </LogLineMessage>
    );
  }
  return (
    <LogLine
      displayedFields={displayedFields}
      index={index}
      log={logs[index]}
      logs={logs}
      onClick={onClick}
      showTime={showTime}
      style={style}
      styles={styles}
      timeRange={timeRange}
      timeZone={timeZone}
      variant={getLogLineVariant(logs, index, lastLogOfPage)}
      virtualization={virtualization}
      wrapLogMessage={wrapLogMessage}
      onOverflow={handleOverflow}
    />
  );
});
Log.displayName = 'InfiniteScrollLog';

function getLogLineVariant(logs: LogListModel[], index: number, lastLogOfPage: string[]) {
  if (!lastLogOfPage.length || !logs[index - 1]) {
    return undefined;
  }
  const prevLog = logs[index - 1];
  for (const uid of lastLogOfPage) {
    if (prevLog.uid === uid) {
      // First log of an infinite scrolling page
      return 'infinite-scroll';
    }
  }
  return undefined;
}
