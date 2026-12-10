import { render } from '@testing-library/react';

import { CoreApp, getDefaultTimeRange, LogLevel, LogsDedupStrategy, LogsSortOrder } from '@grafana/data';

import { createLogRow } from '../mocks/logRow';

import { LogList, type Props } from './LogList';
import { type LogListModel } from './processing';

jest.mock('@openfeature/react-sdk', () => ({
  ...jest.requireActual('@openfeature/react-sdk'),
  useBooleanFlagValue: (_: string, defaultValue: boolean) => defaultValue,
  useFlag: (_: string, defaultValue: boolean) => ({ value: defaultValue }),
}));

jest.mock('@grafana/assistant', () => ({
  ...jest.requireActual('@grafana/assistant'),
  useAssistant: jest.fn().mockReturnValue({ isLoading: false, isAvailable: true }),
}));

jest.mock('@grafana/runtime', () => ({
  ...jest.requireActual('@grafana/runtime'),
  usePluginLinks: jest.fn().mockReturnValue({ links: [] }),
  reportInteraction: jest.fn(),
}));

const infiniteScrollRenders: Array<{ logs: LogListModel[]; keepScrollOnLogsChange?: boolean }> = [];
jest.mock('./InfiniteScroll', () => ({
  InfiniteScroll: (props: { logs: LogListModel[]; keepScrollOnLogsChange?: boolean }) => {
    infiniteScrollRenders.push({ logs: props.logs, keepScrollOnLogsChange: props.keepScrollOnLogsChange });
    return null;
  },
}));

// The InfiniteScroll renders since `fromIndex` where its logs changed, which is when it decides whether to reset.
function logsChangesSince(fromIndex: number) {
  return infiniteScrollRenders.slice(fromIndex).filter((render, i, renders) => {
    const previous = i === 0 ? infiniteScrollRenders[fromIndex - 1] : renders[i - 1];
    return render.logs !== previous?.logs;
  });
}

describe('LogList keepScrollOnLogsChange', () => {
  let defaultProps: Props;

  beforeEach(() => {
    infiniteScrollRenders.length = 0;
    defaultProps = {
      app: CoreApp.Explore,
      containerElement: document.createElement('div'),
      dedupStrategy: LogsDedupStrategy.none,
      displayedFields: [],
      dataFrames: [],
      enableLogDetails: true,
      logs: [createLogRow({ uid: '1', logLevel: LogLevel.info }), createLogRow({ uid: '2', logLevel: LogLevel.error })],
      showControls: false,
      showLevel: true,
      showTime: false,
      sortOrder: LogsSortOrder.Descending,
      timeRange: getDefaultTimeRange(),
      timeZone: 'browser',
      wrapLogMessage: false,
    };
  });

  function renderThenMerge() {
    const utils = render(<LogList {...defaultProps} />);
    const merged = [...defaultProps.logs, createLogRow({ uid: '3', logLevel: LogLevel.info })];
    const beforeMerge = infiniteScrollRenders.length;
    utils.rerender(<LogList {...defaultProps} logs={merged} keepScrollOnLogsChange />);
    return { ...utils, merged, beforeMerge };
  }

  it('keeps scroll for the logs change it was flagged with', () => {
    const { beforeMerge } = renderThenMerge();

    const changes = logsChangesSince(beforeMerge);
    expect(changes.map((change) => change.logs.map((log) => log.uid))).toEqual([['1', '2', '3']]);
    expect(changes[0].keepScrollOnLogsChange).toBe(true);
  });

  it('does not keep scroll for a logs change without the flag', () => {
    const { rerender } = render(<LogList {...defaultProps} />);
    const beforeChange = infiniteScrollRenders.length;

    rerender(<LogList {...defaultProps} logs={[createLogRow({ uid: 'new-1' })]} />);

    const changes = logsChangesSince(beforeChange);
    expect(changes.map((change) => change.logs.map((log) => log.uid))).toEqual([['new-1']]);
    expect(changes[0].keepScrollOnLogsChange).toBe(false);
  });

  it('does not keep scroll for a sort change after a merge, even while the flag is still set', () => {
    const { rerender, merged } = renderThenMerge();
    const beforeSort = infiniteScrollRenders.length;

    rerender(<LogList {...defaultProps} logs={merged} keepScrollOnLogsChange sortOrder={LogsSortOrder.Ascending} />);

    const changes = logsChangesSince(beforeSort);
    expect(changes).toHaveLength(1);
    expect(changes[0].keepScrollOnLogsChange).toBe(false);
  });

  it('does not keep scroll for a level filter change after a merge, even while the flag is still set', () => {
    const { rerender, merged } = renderThenMerge();
    const beforeFilter = infiniteScrollRenders.length;

    rerender(<LogList {...defaultProps} logs={merged} keepScrollOnLogsChange filterLevels={[LogLevel.info]} />);

    const changes = logsChangesSince(beforeFilter);
    expect(changes.map((change) => change.logs.map((log) => log.uid))).toEqual([['1', '3']]);
    expect(changes[0].keepScrollOnLogsChange).toBe(false);
  });

  it('does not reprocess the logs when the flag turns off', () => {
    const { rerender, merged } = renderThenMerge();
    const afterMerge = infiniteScrollRenders.length;

    rerender(<LogList {...defaultProps} logs={merged} keepScrollOnLogsChange={false} />);

    expect(infiniteScrollRenders.length).toBeGreaterThan(afterMerge);
    expect(logsChangesSince(afterMerge)).toEqual([]);
  });
});
