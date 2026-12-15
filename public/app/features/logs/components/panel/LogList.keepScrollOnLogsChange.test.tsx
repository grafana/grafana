import { render } from '@testing-library/react';

import { CoreApp, getDefaultTimeRange, LogsDedupStrategy, LogsSortOrder } from '@grafana/data';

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

describe('LogList keepScrollOnLogsChange', () => {
  const defaultProps: Props = {
    app: CoreApp.Explore,
    containerElement: document.createElement('div'),
    dedupStrategy: LogsDedupStrategy.none,
    displayedFields: [],
    dataFrames: [],
    enableLogDetails: true,
    logs: [createLogRow({ uid: '1' }), createLogRow({ uid: '2' })],
    showControls: false,
    showLevel: true,
    showTime: false,
    sortOrder: LogsSortOrder.Descending,
    timeRange: getDefaultTimeRange(),
    timeZone: 'browser',
    wrapLogMessage: false,
  };

  beforeEach(() => {
    infiniteScrollRenders.length = 0;
  });

  it('passes the flag to InfiniteScroll along with the merged logs', () => {
    const { rerender } = render(<LogList {...defaultProps} />);

    rerender(
      <LogList {...defaultProps} logs={[...defaultProps.logs, createLogRow({ uid: '3' })]} keepScrollOnLogsChange />
    );

    const mergedRender = infiniteScrollRenders.find((render) => render.logs.some((log) => log.uid === '3'));
    expect(mergedRender?.keepScrollOnLogsChange).toBe(true);
  });
});
