import { act, render, screen, waitFor } from '@testing-library/react';
import { cloneElement, startTransition } from 'react';
import { VariableSizeList } from 'react-window';

import { createTheme, dateTimeForTimeZone, LoadingState, rangeUtil } from '@grafana/data';
import { LogsSortOrder } from '@grafana/schema';

import { ScrollDirection, SCROLLING_THRESHOLD } from '../infiniteScrollUtils';
import { createLogLine } from '../mocks/logRow';

import { clampIndicesToLogs, InfiniteScroll, type InfiniteScrollMode, type Props } from './InfiniteScroll';
import { LogListContextProvider } from './LogListContext';
import { defaultProps as logListContextDefaultProps } from './__mocks__/LogListContext';
import { type LogListModel } from './processing';
import { LogLineVirtualization } from './virtualization';

jest.mock('@grafana/assistant', () => ({
  ...jest.requireActual('@grafana/assistant'),
  useAssistant: jest.fn().mockReturnValue({ isLoading: false, isAvailable: true }),
}));

jest.mock('@openfeature/react-sdk', () => ({
  ...jest.requireActual('@openfeature/react-sdk'),
  useBooleanFlagValue: (_flag: string, defaultValue: boolean) => defaultValue,
  useFlag: (_flag: string, defaultValue: boolean) => ({ value: defaultValue }),
}));

const defaultTz = 'browser';

const absoluteRange = {
  from: 1702578600000,
  to: 1702578900000,
};
const defaultRange = rangeUtil.convertRawToRange({
  from: dateTimeForTimeZone(defaultTz, absoluteRange.from),
  to: dateTimeForTimeZone(defaultTz, absoluteRange.to),
});

const theme = createTheme();
const virtualization = new LogLineVirtualization(theme, 'default');
const defaultProps: Omit<Props, 'children' | 'scrollElement'> = {
  loadMore: jest.fn(),
  timeRange: defaultRange,
  logs: [],
  sortOrder: LogsSortOrder.Descending,
  timeZone: 'browser',
  displayedFields: [],
  handleOverflow: jest.fn(),
  infiniteScrollMode: 'interval',
  onClick: jest.fn(),
  setInitialScrollPosition: jest.fn(),
  showTime: false,
  virtualization,
  wrapLogMessage: false,
};

function setup(
  loadMoreMock: () => void,
  startPosition: number,
  logs: LogListModel[],
  order: LogsSortOrder,
  infiniteScrollMode: InfiniteScrollMode = 'interval',
  { element, events } = getMockElement(startPosition),
  infiniteScrollTop = true
) {
  function scrollTo(position: number, timeStamp?: number) {
    element.scrollTop = position;

    act(() => {
      const event = new Event('scroll');
      if (timeStamp) {
        jest.spyOn(event, 'timeStamp', 'get').mockReturnValue(timeStamp);
      }
      events['scroll'](event);
    });

    // When scrolling top, we wait for the user to reach the top, and then for a new scrolling event
    // in the same direction before triggering a new query.
    if (position === 0) {
      wheel(-1);
    }
  }
  function wheel(deltaY: number, timeStamp?: number) {
    element.scrollTop += deltaY;
    if (element.scrollTop < 0) {
      element.scrollTop = 0;
    }

    act(() => {
      const event = new WheelEvent('wheel', { deltaY });
      if (timeStamp) {
        jest.spyOn(event, 'timeStamp', 'get').mockReturnValue(timeStamp);
      }
      events['wheel'](event);
    });
  }

  render(
    <InfiniteScroll
      {...defaultProps}
      sortOrder={order}
      logs={logs}
      scrollElement={element as unknown as HTMLDivElement}
      loadMore={loadMoreMock}
      infiniteScrollMode={infiniteScrollMode}
      infiniteScrollTop={infiniteScrollTop}
    >
      {({ getItemKey, itemCount, itemData, onItemsRendered, Log }) => (
        <VariableSizeList
          height={100}
          itemCount={itemCount}
          itemData={itemData}
          itemSize={() => virtualization.getLineHeight()}
          itemKey={getItemKey}
          layout="vertical"
          onItemsRendered={onItemsRendered}
          style={{ overflow: 'scroll' }}
          width="100%"
        >
          {Log}
        </VariableSizeList>
      )}
    </InfiniteScroll>
  );

  return { element, events, scrollTo, wheel };
}

describe('InfiniteScroll', () => {
  describe.each([LogsSortOrder.Descending, LogsSortOrder.Ascending])(
    'When the sort order is descending',
    (order: LogsSortOrder) => {
      let logs: LogListModel[];
      beforeEach(() => {
        logs = createLogs(absoluteRange.from + 2 * SCROLLING_THRESHOLD, absoluteRange.to - 2 * SCROLLING_THRESHOLD);
      });

      test.each([
        ['top', 10, 0],
        ['bottom', 50, 60],
      ])(
        'Requests more logs when scrolling %s',
        async (direction: string, startPosition: number, endPosition: number) => {
          const loadMoreMock = jest.fn();
          const { scrollTo } = setup(loadMoreMock, startPosition, logs, order);

          expect(await screen.findByText('log line 1')).toBeInTheDocument();

          scrollTo(endPosition - 1, 1);
          scrollTo(endPosition, 600);

          expect(loadMoreMock).toHaveBeenCalled();
          expect(await screen.findByTestId('Spinner')).toBeInTheDocument();
        }
      );

      test.each([
        ['up', -5, 0],
        ['down', 5, 60],
      ])(
        'Requests more logs when moving the mousewheel %s',
        async (_: string, deltaY: number, startPosition: number) => {
          const loadMoreMock = jest.fn();
          const { wheel } = setup(loadMoreMock, startPosition, logs, order);

          expect(await screen.findByText('log line 1')).toBeInTheDocument();

          wheel(deltaY, 1);
          wheel(deltaY, 600);

          expect(loadMoreMock).toHaveBeenCalled();
          expect(await screen.findByTestId('Spinner')).toBeInTheDocument();
        }
      );

      test('Does not request more logs when there is no scroll', async () => {
        const loadMoreMock = jest.fn();
        const { element, events } = getMockElement(0);
        element.clientHeight = 40;
        element.scrollHeight = element.clientHeight;

        const { scrollTo } = setup(loadMoreMock, 0, logs, order, undefined, { element, events });

        expect(await screen.findByText('log line 1')).toBeInTheDocument();

        scrollTo(39, 1);
        scrollTo(40, 600);

        expect(loadMoreMock).not.toHaveBeenCalled();
        expect(screen.queryByTestId('Spinner')).not.toBeInTheDocument();
      });

      test('Requests newer logs from the most recent timestamp', async () => {
        const startPosition = order === LogsSortOrder.Descending ? 10 : 50; // Scroll top
        const endPosition = order === LogsSortOrder.Descending ? 0 : 60; // Scroll bottom

        const loadMoreMock = jest.fn();
        const { scrollTo } = setup(loadMoreMock, startPosition, logs, order);

        expect(await screen.findByText('log line 1')).toBeInTheDocument();

        scrollTo(endPosition - 1, 1);
        scrollTo(endPosition, 600);

        expect(loadMoreMock).toHaveBeenCalledWith(
          {
            from: logs[logs.length - 1].timeEpochMs,
            to: absoluteRange.to,
            startNs: '1702578898000000001',
          },
          order === LogsSortOrder.Descending ? -1 : 1
        );
      });

      test('Requests older logs from the oldest timestamp', async () => {
        const startPosition = order === LogsSortOrder.Ascending ? 10 : 50; // Scroll top
        const endPosition = order === LogsSortOrder.Ascending ? 0 : 60; // Scroll bottom

        const loadMoreMock = jest.fn();
        const { scrollTo } = setup(loadMoreMock, startPosition, logs, order);

        expect(await screen.findByText('log line 1')).toBeInTheDocument();

        scrollTo(endPosition - 1, 1);
        scrollTo(endPosition, 600);

        expect(loadMoreMock).toHaveBeenCalledWith(
          {
            from: absoluteRange.from,
            to: logs[0].timeEpochMs,
            endNs: '1702578602000000000',
          },
          order === LogsSortOrder.Ascending ? -1 : 1
        );
      });

      describe('With absolute range matching visible range', () => {
        test('It does not request more when scrolling bottom', async () => {
          // Visible range matches the current range
          const logs = createLogs(absoluteRange.from, absoluteRange.to);
          const loadMoreMock = jest.fn();
          const { scrollTo } = setup(loadMoreMock, 50, logs, order);

          expect(await screen.findByText('log line 1')).toBeInTheDocument();

          scrollTo(59, 1);
          scrollTo(60, 600);

          expect(loadMoreMock).not.toHaveBeenCalled();
          expect(screen.queryByTestId('Spinner')).not.toBeInTheDocument();
          expect(await screen.findByText('End of the selected time range.')).toBeInTheDocument();
        });
      });

      describe('With relative range matching visible range', () => {
        test('It does not request more when scrolling bottom', async () => {
          // Visible range matches the current range
          const logs = createLogs(absoluteRange.from, absoluteRange.to);
          const loadMoreMock = jest.fn();
          const { scrollTo } = setup(loadMoreMock, 50, logs, order);

          expect(await screen.findByText('log line 1')).toBeInTheDocument();

          scrollTo(59, 1);
          scrollTo(60, 600);

          expect(loadMoreMock).not.toHaveBeenCalled();
          expect(screen.queryByTestId('Spinner')).not.toBeInTheDocument();
          expect(await screen.findByText('End of the selected time range.')).toBeInTheDocument();
        });
      });

      describe('Chain of events', () => {
        test('Ingnores chains of events', async () => {
          const loadMoreMock = jest.fn();
          const { wheel } = setup(loadMoreMock, 57, logs, order);

          expect(await screen.findByText('log line 1')).toBeInTheDocument();

          const timeStamps = [1, 2, 3, 4];
          timeStamps.forEach((timeStamp) => {
            wheel(1, timeStamp);
          });

          expect(loadMoreMock).not.toHaveBeenCalled();
        });

        test('Detects when chain of events ends', async () => {
          const loadMoreMock = jest.fn();
          const { wheel } = setup(loadMoreMock, 57, logs, order);

          expect(await screen.findByText('log line 1')).toBeInTheDocument();

          const timeStamps = [1, 2, 3, 600, 1];
          timeStamps.forEach((timeStamp) => {
            wheel(1, timeStamp);
          });

          expect(loadMoreMock).toHaveBeenCalledTimes(1);
        });

        test('Detects when the user wants to scroll', async () => {
          const loadMoreMock = jest.fn();
          const { wheel } = setup(loadMoreMock, 57, logs, order);

          expect(await screen.findByText('log line 1')).toBeInTheDocument();

          for (let i = 0; i <= 25; i++) {
            wheel(1, 399 * i + 399);
          }

          expect(loadMoreMock).toHaveBeenCalledTimes(1);
        });
      });

      describe('Scrolling to the top', () => {
        test('Does not request more logs when the top direction is disabled', async () => {
          const loadMoreMock = jest.fn();
          const { wheel } = setup(loadMoreMock, 0, logs, order, 'interval', getMockElement(0), false);

          expect(await screen.findByText('log line 1')).toBeInTheDocument();

          wheel(-5, 1);
          wheel(-5, 600);

          expect(loadMoreMock).not.toHaveBeenCalled();
          expect(screen.queryByTestId('Spinner')).not.toBeInTheDocument();
        });

        test('Requests more logs in the top direction', async () => {
          const loadMoreMock = jest.fn();
          const { wheel } = setup(loadMoreMock, 0, logs, order);

          expect(await screen.findByText('log line 1')).toBeInTheDocument();

          wheel(-5, 1);
          wheel(-5, 600);

          expect(loadMoreMock).toHaveBeenCalledTimes(1);
          expect(loadMoreMock).toHaveBeenCalledWith(expect.anything(), ScrollDirection.Top);
        });

        test('Shows the loading message for the direction of the request', async () => {
          const loadMoreMock = jest.fn();
          const { wheel } = setup(loadMoreMock, 0, logs, order);

          expect(await screen.findByText('log line 1')).toBeInTheDocument();

          wheel(-5, 1);
          wheel(-5, 600);

          // Scrolling to the top loads newer logs in descending order, and older logs in ascending order.
          expect(
            await screen.findByText(
              order === LogsSortOrder.Descending ? 'Loading newer logs...' : 'Loading older logs...'
            )
          ).toBeInTheDocument();
          expect(await screen.findByTestId('Spinner')).toBeInTheDocument();
        });

        test('Shows the end of the range when there are no more logs in the top direction', async () => {
          // Visible range matches the current range
          const logs = createLogs(absoluteRange.from, absoluteRange.to);
          const loadMoreMock = jest.fn();
          const { wheel } = setup(loadMoreMock, 0, logs, order);

          expect(await screen.findByText('log line 1')).toBeInTheDocument();

          wheel(-5, 1);
          wheel(-5, 600);

          expect(loadMoreMock).not.toHaveBeenCalled();
          expect(await screen.findByText('End of the selected time range.')).toBeInTheDocument();
        });
      });

      describe('With scroll mode unlimited', () => {
        test('Allows infinite scroll in the top direction', async () => {
          const loadMoreMock = jest.fn();
          const { wheel } = setup(loadMoreMock, 0, logs, order, 'unlimited');

          expect(await screen.findByText('log line 1')).toBeInTheDocument();

          wheel(-5, 1);
          wheel(-5, 600);

          expect(loadMoreMock).toHaveBeenCalledWith(expect.anything(), ScrollDirection.Top);
        });
      });
    }
  );
});

describe('InfiniteScroll top direction with a long list', () => {
  const pageFrom = absoluteRange.from + 20 * SCROLLING_THRESHOLD;
  const pageTo = absoluteRange.from + 50 * SCROLLING_THRESHOLD;

  function makeLongLogs(n: number): LogListModel[] {
    return Array.from({ length: n }, (_, i) => {
      const ts = pageFrom + Math.round(((pageTo - pageFrom) * i) / (n - 1));
      return createLogLine({ entry: `line ${i}`, uid: `log-${i}`, timeEpochMs: ts });
    });
  }

  test('Requires a second scroll after reaching the top to load more', async () => {
    const loadMoreMock = jest.fn();
    const { wheel } = setup(loadMoreMock, 0, makeLongLogs(30), LogsSortOrder.Ascending);

    expect(await screen.findByText('line 0')).toBeInTheDocument();

    // The first event is only registered, the second one reaches the top.
    wheel(-5, 1);
    wheel(-5, 600);

    expect(loadMoreMock).not.toHaveBeenCalled();
    expect(await screen.findByText('Scroll to load more')).toBeInTheDocument();

    wheel(-5, 1200);

    expect(loadMoreMock).toHaveBeenCalledTimes(1);
    expect(loadMoreMock).toHaveBeenCalledWith(expect.anything(), ScrollDirection.Top);
    expect(await screen.findByText('Loading older logs...')).toBeInTheDocument();
  });

  test('Does not arm the top direction when it is disabled', async () => {
    const loadMoreMock = jest.fn();
    const { wheel } = setup(
      loadMoreMock,
      0,
      makeLongLogs(30),
      LogsSortOrder.Ascending,
      'interval',
      getMockElement(0),
      false
    );

    expect(await screen.findByText('line 0')).toBeInTheDocument();

    wheel(-5, 1);
    wheel(-5, 600);
    wheel(-5, 1200);

    expect(screen.queryByText('Scroll to load more')).not.toBeInTheDocument();
    expect(loadMoreMock).not.toHaveBeenCalled();
  });

  test('Marks the previously first line as the start of a page loaded from the top', async () => {
    const { element, events } = getMockElement(0);
    const loadMoreMock = jest.fn();
    const page1 = makeLongLogs(30);
    const ui = (logs: LogListModel[], loadingState: LoadingState) => (
      <InfiniteScroll
        {...defaultProps}
        sortOrder={LogsSortOrder.Ascending}
        logs={logs}
        scrollElement={element as unknown as HTMLDivElement}
        loadMore={loadMoreMock}
        loadingState={loadingState}
        infiniteScrollMode="interval"
        infiniteScrollTop
      >
        {({ getItemKey, itemCount, itemData, onItemsRendered, Log }) => (
          <VariableSizeList
            height={100}
            itemCount={itemCount}
            itemData={itemData}
            itemSize={() => virtualization.getLineHeight()}
            itemKey={getItemKey}
            layout="vertical"
            onItemsRendered={onItemsRendered}
            style={{ overflow: 'scroll' }}
            width="100%"
          >
            {Log}
          </VariableSizeList>
        )}
      </InfiniteScroll>
    );
    const { rerender } = render(ui(page1, LoadingState.Done));
    expect(await screen.findByText('line 0')).toBeInTheDocument();

    const wheelUp = (timeStamp: number) =>
      act(() => {
        const event = new WheelEvent('wheel', { deltaY: -5 });
        jest.spyOn(event, 'timeStamp', 'get').mockReturnValue(timeStamp);
        events['wheel'](event);
      });
    wheelUp(1);
    wheelUp(600);
    wheelUp(1200);
    expect(loadMoreMock).toHaveBeenCalledTimes(1);

    act(() => {
      rerender(ui(page1, LoadingState.Loading));
    });
    const olderLogs = [0, 1, 2].map((i) =>
      createLogLine({ entry: `older ${i}`, uid: `older-${i}`, timeEpochMs: pageFrom - (3 - i) * SCROLLING_THRESHOLD })
    );
    act(() => {
      rerender(ui([...olderLogs, ...page1], LoadingState.Done));
    });

    expect(await screen.findByText('older 0')).toBeInTheDocument();
    expect(screen.getByText('line 0').closest('.infinite-scroll')).toBeInTheDocument();
    expect(screen.getByText('older 2').closest('.infinite-scroll')).not.toBeInTheDocument();
    expect(screen.getByText('line 1').closest('.infinite-scroll')).not.toBeInTheDocument();
  });
});

describe('InfiniteScroll when loadMore is removed while mounted', () => {
  const pageFrom = absoluteRange.from + 20 * SCROLLING_THRESHOLD;
  const logs = Array.from({ length: 30 }, (_, i) =>
    createLogLine({ entry: `line ${i}`, uid: `log-${i}`, timeEpochMs: pageFrom + i * SCROLLING_THRESHOLD })
  );

  function setupRemovable(startPosition: number, initialLogs = logs) {
    const { element, events } = getMockElement(startPosition);
    const ui = (loadMore: Props['loadMore'], loadingState = LoadingState.Done, currentLogs = logs) => (
      <InfiniteScroll
        {...defaultProps}
        sortOrder={LogsSortOrder.Ascending}
        logs={currentLogs}
        scrollElement={element as unknown as HTMLDivElement}
        loadMore={loadMore}
        loadingState={loadingState}
        infiniteScrollMode="interval"
        infiniteScrollTop
      >
        {({ getItemKey, itemCount, itemData, onItemsRendered, Log }) => (
          <VariableSizeList
            height={100}
            itemCount={itemCount}
            itemData={itemData}
            itemSize={() => virtualization.getLineHeight()}
            itemKey={getItemKey}
            layout="vertical"
            onItemsRendered={onItemsRendered}
            style={{ overflow: 'scroll' }}
            width="100%"
          >
            {Log}
          </VariableSizeList>
        )}
      </InfiniteScroll>
    );
    const loadMore = jest.fn();
    const { rerender } = render(ui(loadMore, LoadingState.Done, initialLogs));
    const update = (p: Partial<Props>) => rerender(cloneElement(ui(loadMore, LoadingState.Done, initialLogs), p));
    const fire = (type: 'scroll' | 'wheel', timeStamp: number, scrollTop?: number) =>
      act(() => {
        if (scrollTop !== undefined) {
          element.scrollTop = scrollTop;
        }
        const event = type === 'wheel' ? new WheelEvent('wheel', { deltaY: -5 }) : new Event('scroll');
        jest.spyOn(event, 'timeStamp', 'get').mockReturnValue(timeStamp);
        events[type](event);
      });
    return { fire, loadMore, update, rerender: (...args: Parameters<typeof ui>) => rerender(ui(...args)) };
  }

  test('keeps the bottom slot if a refresh removes pagination during a press', async () => {
    const { update } = setupRemovable(50, logs.slice(0, 2));
    const slot = (await screen.findByText('Scroll to load more')).parentElement;
    const pending = jest.fn(() => {
      throw new Promise(() => {});
    });
    act(() => startTransition(() => update({ loadMore: undefined, children: pending })));
    expect(pending).toHaveBeenCalled();
    update({ streamState: 'paused' });
    update({ streamState: 'paused', loadMore: undefined });
    expect(slot).toBeInTheDocument();
    expect(slot).toBeEmptyDOMElement();
    update({ loadMore: undefined });
    expect(slot).not.toBeInTheDocument();
  });

  test.each([false, true])('keeps the previous page divider unless rows change (replaced = %s)', async (replaced) => {
    const { fire, loadMore, update } = setupRemovable(50, logs.slice(0, 2));
    const page = logs.slice(0, 3);
    fire('scroll', 1, 59);
    fire('scroll', 600, 60);
    update({ loadingState: LoadingState.Loading });
    update({ logs: page });
    expect((await screen.findByText('line 2')).closest('.infinite-scroll')).toBeInTheDocument();
    fire('scroll', 1200, 59);
    fire('scroll', 1800, 60);
    expect(loadMore).toHaveBeenCalledTimes(2);
    const current = replaced ? logs.slice(0, 4) : page.slice();
    update({ streamState: 'live', logs: current, loadingState: LoadingState.Loading });
    const pause = { streamState: 'paused', keepScrollOnLogsChange: true } as const;
    update({ ...pause, logs: current, loadingState: LoadingState.NotStarted });
    update({ ...pause, logs: logs.slice(0, 4) });
    expect(screen.getByText('line 2').closest('.infinite-scroll') !== null).toBe(!replaced);
    expect(screen.getByText('line 3').closest('.infinite-scroll')).not.toBeInTheDocument();
    const reversed = { logs: [...page].reverse(), sortOrder: LogsSortOrder.Descending };
    update({ ...pause, ...reversed });
    update(reversed);
    expect(screen.getByText('line 0').closest('.infinite-scroll')).not.toBeInTheDocument();
  });

  test('hides "Scroll to load more" at the top', async () => {
    const { fire, rerender } = setupRemovable(0);
    expect(await screen.findByText('line 0')).toBeInTheDocument();
    fire('wheel', 1);
    fire('wheel', 600);
    expect(await screen.findByText('Scroll to load more')).toBeInTheDocument();

    rerender(undefined);

    expect(screen.getByText('line 0')).toBeInTheDocument();
    expect(screen.queryByText('Scroll to load more')).not.toBeInTheDocument();
  });

  test('shows "Scroll to load more" at the top again once loadMore is restored', async () => {
    const { fire, rerender } = setupRemovable(0);
    expect(await screen.findByText('line 0')).toBeInTheDocument();
    fire('wheel', 1);
    fire('wheel', 600);
    expect(await screen.findByText('Scroll to load more')).toBeInTheDocument();

    rerender(undefined);
    expect(screen.queryByText('Scroll to load more')).not.toBeInTheDocument();

    rerender(jest.fn());
    expect(screen.getByText('Scroll to load more')).toBeInTheDocument();
  });

  test('keeps the top loading message until a load already in flight settles', async () => {
    const { fire, loadMore, rerender } = setupRemovable(0);
    expect(await screen.findByText('line 0')).toBeInTheDocument();
    fire('wheel', 1);
    fire('wheel', 600);
    fire('wheel', 1200);
    expect(loadMore).toHaveBeenCalledWith(expect.anything(), ScrollDirection.Top);

    rerender(undefined, LoadingState.Loading);
    expect(screen.getByText('Loading older logs...')).toBeInTheDocument();

    const older = createLogLine({ entry: 'older', uid: 'older', timeEpochMs: pageFrom - SCROLLING_THRESHOLD });
    rerender(undefined, LoadingState.Done, [older, ...logs]);
    expect(await screen.findByText('older')).toBeInTheDocument();
    expect(screen.queryByText('Loading older logs...')).not.toBeInTheDocument();
  });

  test('keeps the bottom loading message until a load already in flight settles', async () => {
    // Short enough for the last line to be visible, so reaching the bottom arms loading more.
    const shortLogs = logs.slice(0, 2);
    const { fire, loadMore, rerender } = setupRemovable(50, shortLogs);
    expect(await screen.findByText('line 0')).toBeInTheDocument();
    fire('scroll', 1, 59);
    fire('scroll', 600, 60);
    expect(loadMore).toHaveBeenCalledWith(expect.anything(), ScrollDirection.Bottom);

    rerender(undefined, LoadingState.Loading, shortLogs);
    expect(screen.getByText('Loading newer logs...')).toBeInTheDocument();

    const newer = createLogLine({ entry: 'newer', uid: 'newer', timeEpochMs: pageFrom + 2 * SCROLLING_THRESHOLD });
    rerender(undefined, LoadingState.Done, [...shortLogs, newer]);
    expect(await screen.findByText('newer')).toBeInTheDocument();
    expect(screen.queryByText('Loading newer logs...')).not.toBeInTheDocument();
  });
});

// Regression tests for https://github.com/grafana/grafana/issues/129033 (infinite scroll stopping early).
describe('InfiniteScroll consecutive loads (regression #129033)', () => {
  // Page 1 sits early in the range so canScrollBottom returns a valid next window.
  const pageFrom = absoluteRange.from + 2 * SCROLLING_THRESHOLD;
  const pageTo = absoluteRange.from + 50 * SCROLLING_THRESHOLD;

  // n log lines spread across [pageFrom, pageTo] (oldest first), a fresh array each call.
  function makeLogs(n: number): LogListModel[] {
    return Array.from({ length: n }, (_, i) => {
      const ts = pageFrom + Math.round(((pageTo - pageFrom) * i) / Math.max(n - 1, 1));
      return createLogLine({ entry: `line ${i}`, uid: `log-${i}`, timeEpochMs: ts });
    });
  }

  function ui(
    currentLogs: LogListModel[],
    element: ReturnType<typeof getMockElement>['element'],
    loadMore: jest.Mock,
    loadingState: LoadingState = LoadingState.Done
  ) {
    return (
      <InfiniteScroll
        {...defaultProps}
        sortOrder={LogsSortOrder.Ascending}
        logs={currentLogs}
        scrollElement={element as unknown as HTMLDivElement}
        loadMore={loadMore}
        loadingState={loadingState}
        infiniteScrollMode="interval"
      >
        {({ getItemKey, itemCount, itemData, onItemsRendered, Log }) => (
          <VariableSizeList
            height={100}
            itemCount={itemCount}
            itemData={itemData}
            itemSize={() => virtualization.getLineHeight()}
            itemKey={getItemKey}
            layout="vertical"
            onItemsRendered={onItemsRendered}
            style={{ overflow: 'scroll' }}
            width="100%"
          >
            {Log}
          </VariableSizeList>
        )}
      </InfiniteScroll>
    );
  }

  function scroll(
    element: { scrollTop: number },
    events: Record<string, (e: Event | WheelEvent) => void>,
    position: number,
    timeStamp: number
  ) {
    element.scrollTop = position;
    act(() => {
      const event = new Event('scroll');
      jest.spyOn(event, 'timeStamp', 'get').mockReturnValue(timeStamp);
      events['scroll'](event);
    });
  }

  test('resolves to idle when a settled load-more returns new rows (Ascending)', async () => {
    const loadMoreMock = jest.fn();
    const { element, events } = getMockElement(50);

    const page1 = createLogs(pageFrom, pageTo);
    const { rerender } = render(ui(page1, element, loadMoreMock, LoadingState.Done));

    expect(await screen.findByText('log line 1')).toBeInTheDocument();

    // First scroll to the bottom triggers the first load-more.
    scroll(element, events, 59, 1);
    scroll(element, events, 60, 600);
    expect(loadMoreMock).toHaveBeenCalledTimes(1);

    // In flight: an intermediate same-length emission must not latch 'out-of-bounds'.
    act(() => {
      rerender(ui(createLogs(pageFrom, pageTo), element, loadMoreMock, LoadingState.Loading));
    });
    expect(screen.queryByText('End of the selected time range.')).not.toBeInTheDocument();

    // Settles with new rows -> idle, not end-of-range.
    const grown = [...page1, createLogLine({ entry: 'log line 3', uid: 'log-3', timeEpochMs: pageTo })];
    act(() => {
      rerender(ui(grown, element, loadMoreMock, LoadingState.Done));
    });
    expect(screen.queryByText('End of the selected time range.')).not.toBeInTheDocument();
  });

  test('flags out-of-bounds only when a settled load-more returns no new rows (Ascending)', async () => {
    const loadMoreMock = jest.fn();
    const { element, events } = getMockElement(50);

    const page1 = createLogs(pageFrom, pageTo);
    const { rerender } = render(ui(page1, element, loadMoreMock, LoadingState.Done));

    expect(await screen.findByText('log line 1')).toBeInTheDocument();

    scroll(element, events, 59, 1);
    scroll(element, events, 60, 600);
    expect(loadMoreMock).toHaveBeenCalledTimes(1);

    // Settles with the same row count -> genuine end of range (fresh array each emission).
    act(() => {
      rerender(ui(createLogs(pageFrom, pageTo), element, loadMoreMock, LoadingState.Loading));
    });
    act(() => {
      rerender(ui(createLogs(pageFrom, pageTo), element, loadMoreMock, LoadingState.Done));
    });

    expect(await screen.findByText('End of the selected time range.')).toBeInTheDocument();
  });

  test('does not flag end-of-range when query splitting grows rows across in-flight emissions (Ascending)', async () => {
    const loadMoreMock = jest.fn();
    const { element, events } = getMockElement(50);

    const { rerender } = render(ui(makeLogs(2), element, loadMoreMock, LoadingState.Done));
    expect(await screen.findByText('line 0')).toBeInTheDocument();

    scroll(element, events, 59, 1);
    scroll(element, events, 60, 600);
    expect(loadMoreMock).toHaveBeenCalledTimes(1);

    // Query splitting grows the rows across in-flight emissions...
    act(() => {
      rerender(ui(makeLogs(4), element, loadMoreMock, LoadingState.Loading));
    });
    act(() => {
      rerender(ui(makeLogs(6), element, loadMoreMock, LoadingState.Loading));
    });
    // ...and Done carries the same rows as the last emission; comparing against the start count (2 -> 6) -> idle.
    act(() => {
      rerender(ui(makeLogs(6), element, loadMoreMock, LoadingState.Done));
    });

    expect(screen.queryByText('End of the selected time range.')).not.toBeInTheDocument();
  });

  test('treats Streaming emissions as in flight, settling only on Done (Ascending)', async () => {
    const loadMoreMock = jest.fn();
    const { element, events } = getMockElement(50);

    const page1 = createLogs(pageFrom, pageTo);
    const { rerender } = render(ui(page1, element, loadMoreMock, LoadingState.Done));

    expect(await screen.findByText('log line 1')).toBeInTheDocument();

    scroll(element, events, 59, 1);
    scroll(element, events, 60, 600);
    expect(loadMoreMock).toHaveBeenCalledTimes(1);

    // Streaming emissions must count as in flight — no settle or end-of-range mid-stream.
    act(() => {
      rerender(ui(createLogs(pageFrom, pageTo), element, loadMoreMock, LoadingState.Streaming));
    });
    expect(await screen.findByTestId('Spinner')).toBeInTheDocument();
    expect(screen.queryByText('End of the selected time range.')).not.toBeInTheDocument();

    // Settles on Done with new rows -> idle.
    const grown = [...page1, createLogLine({ entry: 'log line 3', uid: 'log-3', timeEpochMs: pageTo })];
    act(() => {
      rerender(ui(grown, element, loadMoreMock, LoadingState.Done));
    });
    expect(screen.queryByText('End of the selected time range.')).not.toBeInTheDocument();
  });

  test('recovers to idle (not stuck) when a load-more errors (Ascending)', async () => {
    const loadMoreMock = jest.fn();
    const { element, events } = getMockElement(50);

    const page1 = createLogs(pageFrom, pageTo);
    const { rerender } = render(ui(page1, element, loadMoreMock, LoadingState.Done));

    expect(await screen.findByText('log line 1')).toBeInTheDocument();

    scroll(element, events, 59, 1);
    scroll(element, events, 60, 600);
    expect(loadMoreMock).toHaveBeenCalledTimes(1);

    // In flight: the loading spinner is shown.
    act(() => {
      rerender(ui(createLogs(pageFrom, pageTo), element, loadMoreMock, LoadingState.Loading));
    });
    expect(await screen.findByTestId('Spinner')).toBeInTheDocument();

    // Errors (no new rows) must return to idle, not stick on the spinner or latch end-of-range.
    act(() => {
      rerender(ui(page1, element, loadMoreMock, LoadingState.Error));
    });
    expect(screen.queryByTestId('Spinner')).not.toBeInTheDocument();
    expect(screen.queryByText('End of the selected time range.')).not.toBeInTheDocument();
  });

  test('re-running the query clears a stale out-of-bounds (Ascending)', async () => {
    const loadMoreMock = jest.fn();
    const { element, events } = getMockElement(50);

    const page1 = createLogs(pageFrom, pageTo);
    const { rerender } = render(ui(page1, element, loadMoreMock, LoadingState.Done));

    expect(await screen.findByText('log line 1')).toBeInTheDocument();

    // Reach out-of-bounds: a settled load-more returns no new rows.
    scroll(element, events, 59, 1);
    scroll(element, events, 60, 600);
    act(() => {
      rerender(ui(createLogs(pageFrom, pageTo), element, loadMoreMock, LoadingState.Loading));
    });
    act(() => {
      rerender(ui(createLogs(pageFrom, pageTo), element, loadMoreMock, LoadingState.Done));
    });
    expect(await screen.findByText('End of the selected time range.')).toBeInTheDocument();

    // Re-running the query replaces the logs (not a load-more); the stale out-of-bounds must clear.
    act(() => {
      rerender(ui(makeLogs(3), element, loadMoreMock, LoadingState.Done));
    });
    expect(screen.queryByText('End of the selected time range.')).not.toBeInTheDocument();
  });
});

describe('clampIndicesToLogs', () => {
  const makeLogs = (count: number) => Array.from({ length: count }, (_, i) => createLogLine({ uid: `${i}` }));

  test('leaves in-bounds indices untouched', () => {
    expect(
      clampIndicesToLogs(
        { visibleStartIndex: 1, visibleStopIndex: 2, overscanStartIndex: 0, overscanStopIndex: 2 },
        makeLogs(5)
      )
    ).toEqual({ visibleStartIndex: 1, visibleStopIndex: 2, overscanStartIndex: 0, overscanStopIndex: 2 });
  });

  test('clamps visibleStopIndex to the last real log when it lands on the loader row', () => {
    const clamped = clampIndicesToLogs(
      { visibleStartIndex: 1, visibleStopIndex: 3, overscanStartIndex: 0, overscanStopIndex: 3 },
      makeLogs(3)
    );
    expect(clamped?.visibleStopIndex).toBe(2);
  });

  test('returns undefined when the loader row is the only item in view', () => {
    // Previously this landed on an inverted range (startRowIndex > endRowIndex) because only
    // visibleStopIndex was clamped - now neither end finds a real row, so there's nothing to report.
    const clamped = clampIndicesToLogs(
      { visibleStartIndex: 3, visibleStopIndex: 3, overscanStartIndex: 3, overscanStopIndex: 3 },
      makeLogs(3)
    );
    expect(clamped).toBeUndefined();
  });

  test('walks inward across multiple out-of-bounds indices, not just one', () => {
    const clamped = clampIndicesToLogs(
      { visibleStartIndex: 1, visibleStopIndex: 4, overscanStartIndex: 0, overscanStopIndex: 4 },
      makeLogs(2)
    );
    expect(clamped?.visibleStartIndex).toBe(1);
    expect(clamped?.visibleStopIndex).toBe(1);
  });

  test('returns undefined when no real log row is in the reported range at all', () => {
    const clamped = clampIndicesToLogs(
      { visibleStartIndex: 3, visibleStopIndex: 3, overscanStartIndex: 3, overscanStopIndex: 3 },
      makeLogs(0)
    );
    expect(clamped).toBeUndefined();
  });
});

describe('InfiniteScroll onRenderedLogsChanged', () => {
  test('calls the context callback when items render', async () => {
    const onRenderedLogsChanged = jest.fn();
    const { element } = getMockElement(0);
    const logs = createLogs(absoluteRange.from, absoluteRange.to);

    render(
      <LogListContextProvider {...logListContextDefaultProps} onRenderedLogsChanged={onRenderedLogsChanged}>
        <InfiniteScroll {...defaultProps} logs={logs} scrollElement={element as unknown as HTMLDivElement}>
          {({ getItemKey, itemCount, itemData, onItemsRendered, Log }) => (
            <VariableSizeList
              height={100}
              itemCount={itemCount}
              itemData={itemData}
              itemSize={() => virtualization.getLineHeight()}
              itemKey={getItemKey}
              layout="vertical"
              onItemsRendered={onItemsRendered}
              style={{ overflow: 'scroll' }}
              width="100%"
            >
              {Log}
            </VariableSizeList>
          )}
        </InfiniteScroll>
      </LogListContextProvider>
    );

    expect(await screen.findByText('log line 1')).toBeInTheDocument();
    expect(onRenderedLogsChanged).toHaveBeenCalledWith(
      expect.objectContaining({ visibleStartIndex: 0, visibleStopIndex: expect.any(Number) }),
      logs
    );
  });

  test('re-pairs cached indices with a new logs array when logs changes without a scroll', async () => {
    const onRenderedLogsChanged = jest.fn();
    const { element } = getMockElement(0);
    const logs = createLogs(absoluteRange.from, absoluteRange.to);

    const { rerender } = render(
      <LogListContextProvider {...logListContextDefaultProps} onRenderedLogsChanged={onRenderedLogsChanged}>
        <InfiniteScroll {...defaultProps} logs={logs} scrollElement={element as unknown as HTMLDivElement}>
          {({ getItemKey, itemCount, itemData, onItemsRendered, Log }) => (
            <VariableSizeList
              height={100}
              itemCount={itemCount}
              itemData={itemData}
              itemSize={() => virtualization.getLineHeight()}
              itemKey={getItemKey}
              layout="vertical"
              onItemsRendered={onItemsRendered}
              style={{ overflow: 'scroll' }}
              width="100%"
            >
              {Log}
            </VariableSizeList>
          )}
        </InfiniteScroll>
      </LogListContextProvider>
    );

    expect(await screen.findByText('log line 1')).toBeInTheDocument();
    onRenderedLogsChanged.mockClear();

    // Same count as before - react-window's own onItemsRendered won't necessarily re-fire, since
    // its internal memoization is keyed only on the index numbers, not on logs content.
    const newLogs = [
      createLogLine({ entry: 'new log line 1', uid: 'new-log-1' }),
      createLogLine({ entry: 'new log line 2', uid: 'new-log-2' }),
    ];

    rerender(
      <LogListContextProvider {...logListContextDefaultProps} onRenderedLogsChanged={onRenderedLogsChanged}>
        <InfiniteScroll {...defaultProps} logs={newLogs} scrollElement={element as unknown as HTMLDivElement}>
          {({ getItemKey, itemCount, itemData, onItemsRendered, Log }) => (
            <VariableSizeList
              height={100}
              itemCount={itemCount}
              itemData={itemData}
              itemSize={() => virtualization.getLineHeight()}
              itemKey={getItemKey}
              layout="vertical"
              onItemsRendered={onItemsRendered}
              style={{ overflow: 'scroll' }}
              width="100%"
            >
              {Log}
            </VariableSizeList>
          )}
        </InfiniteScroll>
      </LogListContextProvider>
    );

    await waitFor(() =>
      expect(onRenderedLogsChanged).toHaveBeenCalledWith(
        expect.objectContaining({ visibleStartIndex: 0, visibleStopIndex: expect.any(Number) }),
        newLogs
      )
    );
  });

  test('notifies with undefined indices when logs changes to nothing visible (e.g. filtered to zero)', async () => {
    const onRenderedLogsChanged = jest.fn();
    const { element } = getMockElement(0);
    const logs = createLogs(absoluteRange.from, absoluteRange.to);

    const { rerender } = render(
      <LogListContextProvider {...logListContextDefaultProps} onRenderedLogsChanged={onRenderedLogsChanged}>
        <InfiniteScroll {...defaultProps} logs={logs} scrollElement={element as unknown as HTMLDivElement}>
          {({ getItemKey, itemCount, itemData, onItemsRendered, Log }) => (
            <VariableSizeList
              height={100}
              itemCount={itemCount}
              itemData={itemData}
              itemSize={() => virtualization.getLineHeight()}
              itemKey={getItemKey}
              layout="vertical"
              onItemsRendered={onItemsRendered}
              style={{ overflow: 'scroll' }}
              width="100%"
            >
              {Log}
            </VariableSizeList>
          )}
        </InfiniteScroll>
      </LogListContextProvider>
    );

    expect(await screen.findByText('log line 1')).toBeInTheDocument();
    onRenderedLogsChanged.mockClear();

    rerender(
      <LogListContextProvider {...logListContextDefaultProps} onRenderedLogsChanged={onRenderedLogsChanged}>
        <InfiniteScroll {...defaultProps} logs={[]} scrollElement={element as unknown as HTMLDivElement}>
          {({ getItemKey, itemCount, itemData, onItemsRendered, Log }) => (
            <VariableSizeList
              height={100}
              itemCount={itemCount}
              itemData={itemData}
              itemSize={() => virtualization.getLineHeight()}
              itemKey={getItemKey}
              layout="vertical"
              onItemsRendered={onItemsRendered}
              style={{ overflow: 'scroll' }}
              width="100%"
            >
              {Log}
            </VariableSizeList>
          )}
        </InfiniteScroll>
      </LogListContextProvider>
    );

    await waitFor(() => expect(onRenderedLogsChanged).toHaveBeenCalledWith(undefined, []));
  });

  test('notifies with undefined indices on initial mount with zero logs', async () => {
    // react-window never calls onItemsRendered for a zero-item list, so there are no cached indices
    // to react to here. The notification has to happen without them.
    const onRenderedLogsChanged = jest.fn();
    const { element } = getMockElement(0);

    render(
      <LogListContextProvider {...logListContextDefaultProps} onRenderedLogsChanged={onRenderedLogsChanged}>
        <InfiniteScroll {...defaultProps} logs={[]} scrollElement={element as unknown as HTMLDivElement}>
          {({ getItemKey, itemCount, itemData, onItemsRendered, Log }) => (
            <VariableSizeList
              height={100}
              itemCount={itemCount}
              itemData={itemData}
              itemSize={() => virtualization.getLineHeight()}
              itemKey={getItemKey}
              layout="vertical"
              onItemsRendered={onItemsRendered}
              style={{ overflow: 'scroll' }}
              width="100%"
            >
              {Log}
            </VariableSizeList>
          )}
        </InfiniteScroll>
      </LogListContextProvider>
    );

    await waitFor(() => expect(onRenderedLogsChanged).toHaveBeenCalledWith(undefined, []));
  });

  test('does not throw when no context callback is provided', async () => {
    const { element } = getMockElement(0);
    const logs = createLogs(absoluteRange.from, absoluteRange.to);

    render(
      <InfiniteScroll {...defaultProps} logs={logs} scrollElement={element as unknown as HTMLDivElement}>
        {({ getItemKey, itemCount, itemData, onItemsRendered, Log }) => (
          <VariableSizeList
            height={100}
            itemCount={itemCount}
            itemData={itemData}
            itemSize={() => virtualization.getLineHeight()}
            itemKey={getItemKey}
            layout="vertical"
            onItemsRendered={onItemsRendered}
            style={{ overflow: 'scroll' }}
            width="100%"
          >
            {Log}
          </VariableSizeList>
        )}
      </InfiniteScroll>
    );

    expect(await screen.findByText('log line 1')).toBeInTheDocument();
  });

  test('calls the context callback even when scrollElement is null', async () => {
    const onRenderedLogsChanged = jest.fn();
    const logs = createLogs(absoluteRange.from, absoluteRange.to);

    render(
      <LogListContextProvider {...logListContextDefaultProps} onRenderedLogsChanged={onRenderedLogsChanged}>
        <InfiniteScroll {...defaultProps} logs={logs} scrollElement={null}>
          {({ getItemKey, itemCount, itemData, onItemsRendered, Log }) => (
            <VariableSizeList
              height={100}
              itemCount={itemCount}
              itemData={itemData}
              itemSize={() => virtualization.getLineHeight()}
              itemKey={getItemKey}
              layout="vertical"
              onItemsRendered={onItemsRendered}
              style={{ overflow: 'scroll' }}
              width="100%"
            >
              {Log}
            </VariableSizeList>
          )}
        </InfiniteScroll>
      </LogListContextProvider>
    );

    expect(await screen.findByText('log line 1')).toBeInTheDocument();
    expect(onRenderedLogsChanged).toHaveBeenCalled();
  });
});

describe('InfiniteScroll keepScrollOnLogsChange', () => {
  function ui(
    currentLogs: LogListModel[],
    element: ReturnType<typeof getMockElement>['element'],
    keepScrollOnLogsChange: boolean,
    setInitialScrollPosition: jest.Mock
  ) {
    return (
      <LogListContextProvider {...logListContextDefaultProps}>
        <InfiniteScroll
          {...defaultProps}
          logs={currentLogs}
          keepScrollOnLogsChange={keepScrollOnLogsChange}
          scrollElement={element as unknown as HTMLDivElement}
          setInitialScrollPosition={setInitialScrollPosition}
        >
          {({ getItemKey, itemCount, itemData, onItemsRendered, Log }) => (
            <VariableSizeList
              height={100}
              itemCount={itemCount}
              itemData={itemData}
              itemSize={() => virtualization.getLineHeight()}
              itemKey={getItemKey}
              layout="vertical"
              onItemsRendered={onItemsRendered}
              style={{ overflow: 'scroll' }}
              width="100%"
            >
              {Log}
            </VariableSizeList>
          )}
        </InfiniteScroll>
      </LogListContextProvider>
    );
  }

  test('keeps the scroll position when keepScrollOnLogsChange is set for the logs change', async () => {
    const setInitialScrollPosition = jest.fn();
    const { element } = getMockElement(0);
    const logs = createLogs(absoluteRange.from, absoluteRange.to);

    const { rerender } = render(ui(logs, element, false, setInitialScrollPosition));
    expect(await screen.findByText('log line 1')).toBeInTheDocument();
    setInitialScrollPosition.mockClear();

    const merged = [...logs, createLogLine({ entry: 'merged log', uid: 'merged-1' })];
    act(() => {
      rerender(ui(merged, element, true, setInitialScrollPosition));
    });

    // Not treated as a fresh query, so no reset.
    expect(setInitialScrollPosition).not.toHaveBeenCalled();
  });

  test('does not touch scroll position on the first render even if keepScrollOnLogsChange already starts true', async () => {
    const setInitialScrollPosition = jest.fn();
    const { element } = getMockElement(0);
    const logs = createLogs(absoluteRange.from, absoluteRange.to);

    render(ui(logs, element, true, setInitialScrollPosition));
    expect(await screen.findByText('log line 1')).toBeInTheDocument();

    expect(setInitialScrollPosition).not.toHaveBeenCalled();
  });

  test('resets the scroll position when the logs change without keepScrollOnLogsChange', async () => {
    const setInitialScrollPosition = jest.fn();
    const { element } = getMockElement(0);
    const logs = createLogs(absoluteRange.from, absoluteRange.to);

    const { rerender } = render(ui(logs, element, false, setInitialScrollPosition));
    expect(await screen.findByText('log line 1')).toBeInTheDocument();
    setInitialScrollPosition.mockClear();

    const newLogs = [
      createLogLine({ entry: 'new log line 1', uid: 'new-log-1' }),
      createLogLine({ entry: 'new log line 2', uid: 'new-log-2' }),
    ];
    act(() => {
      rerender(ui(newLogs, element, false, setInitialScrollPosition));
    });

    await waitFor(() => expect(setInitialScrollPosition).toHaveBeenCalledWith(undefined));
  });
});

function createLogs(from: number, to: number) {
  const rows = [
    createLogLine({ entry: 'log line 1', uid: 'log-1' }),
    createLogLine({ entry: 'log line 2', uid: 'log-22' }),
  ];
  // Time field
  rows[0].dataFrame.fields[0].values = [from, to];
  rows[0].timeEpochMs = from;
  rows[0].timeEpochNs = `${from}000000`;
  rows[1].dataFrame.fields[0].values = [from, to];
  rows[1].timeEpochMs = to;
  rows[1].timeEpochNs = `${to}000000`;
  return rows;
}

// JSDOM doesn't support layout, so we will mock the expected attribute values for the test cases.
function getMockElement(scrollTop: number) {
  const events: Record<string, (e: Event | WheelEvent) => void> = {};
  const element = {
    addEventListener: (event: string, callback: (e: Event | WheelEvent) => void) => {
      events[event] = callback;
    },
    removeEventListener: jest.fn(),
    stopImmediatePropagation: jest.fn(),
    scrollHeight: 100,
    clientHeight: 40,
    scrollTop,
    scrollTo: jest.fn(),
    scroll: jest.fn(),
  };

  return { element, events };
}
