import { render } from '@testing-library/react';

import { CoreApp, getDefaultTimeRange, LogsDedupStrategy, LogsSortOrder } from '@grafana/data';

import { createLogRow } from '../mocks/logRow';

import { LogList, type Props } from './LogList';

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

const infiniteScrollPropsSpy = jest.fn();
jest.mock('./InfiniteScroll', () => ({
  InfiniteScroll: (props: { logsUpdateReason?: string }) => {
    infiniteScrollPropsSpy(props.logsUpdateReason);
    return null;
  },
}));

describe('LogList logsUpdateReason threading', () => {
  let defaultProps: Props;

  beforeEach(() => {
    infiniteScrollPropsSpy.mockClear();
    defaultProps = {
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
  });

  it('forwards the reason to InfiniteScroll when logs actually change', () => {
    const { rerender } = render(<LogList {...defaultProps} logsResultChangeSource="query" />);

    const merged = [...defaultProps.logs, createLogRow({ uid: '3' })];
    rerender(<LogList {...defaultProps} logs={merged} logsResultChangeSource="includeAdditionalLogs" />);

    expect(infiniteScrollPropsSpy).toHaveBeenLastCalledWith('includeAdditionalLogs');
  });

  it('does not forward a stale reason when logs are reprocessed without the logs prop changing', () => {
    const { rerender } = render(<LogList {...defaultProps} logsResultChangeSource="query" />);

    const merged = [...defaultProps.logs, createLogRow({ uid: '3' })];
    rerender(<LogList {...defaultProps} logs={merged} logsResultChangeSource="includeAdditionalLogs" />);
    expect(infiniteScrollPropsSpy).toHaveBeenLastCalledWith('includeAdditionalLogs');

    // Same `logs`, but sortOrder changes - the stale reason must not carry over to this unrelated reprocess.
    rerender(
      <LogList
        {...defaultProps}
        logs={merged}
        logsResultChangeSource="includeAdditionalLogs"
        sortOrder={LogsSortOrder.Ascending}
      />
    );

    expect(infiniteScrollPropsSpy).toHaveBeenLastCalledWith('processed');
  });
});
