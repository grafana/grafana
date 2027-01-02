import { act, fireEvent, render, screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { type ComponentProps, useState } from 'react';
import { Provider } from 'react-redux';
import { VariableSizeList } from 'react-window';
import { Subject } from 'rxjs';
import { DatasourceSrvMock, MockDataSourceApi } from 'test/mocks/datasource_srv';

import {
  CircularDataFrame,
  type DataQueryResponse,
  LoadingState,
  createDataFrame,
  FieldType,
  LogsSortOrder,
  CoreApp,
  getDefaultTimeRange,
  LogsDedupStrategy,
  EventBusSrv,
  DataFrameType,
  LogSortOrderChangeEvent,
} from '@grafana/data';
import { getAppEvents } from '@grafana/runtime';
// eslint-disable-next-line no-restricted-imports
import * as grafanaUI from '@grafana/ui';
import { type LogLineContext } from 'app/features/logs/components/panel/LogLineContext';
import { configureStore } from 'app/store/configureStore';

import { LogsPanel } from './LogsPanel';
import * as useDatasourcesFromTargetsModule from './useDatasourcesFromTargets';

jest.mock('@grafana/ui', () => makeSpyable('@grafana/ui'));
jest.mock('./useDatasourcesFromTargets', () => makeSpyable('./useDatasourcesFromTargets'));

type LogsPanelProps = ComponentProps<typeof LogsPanel>;
type LogLineContextProps = ComponentProps<typeof LogLineContext>;

const logLineContextMock = jest.fn().mockReturnValue(<div>LogLineContext</div>);
jest.mock('app/features/logs/components/panel/LogLineContext', () => ({
  LogLineContext: (props: LogLineContextProps) => logLineContextMock(props),
}));

const logListMock = jest.fn();
jest.mock('app/features/logs/components/panel/LogList', () => {
  const actual = jest.requireActual('app/features/logs/components/panel/LogList');
  const { createElement } = jest.requireActual('react');
  return {
    ...actual,
    LogList: (props: ComponentProps<typeof actual.LogList>) => {
      logListMock(props);
      return createElement(actual.LogList, props);
    },
  };
});

const defaultDs = new MockDataSourceApi('default datasource', { data: ['default data'] });
const noShowContextDs = new MockDataSourceApi('no-show-context');
const showContextDs = new MockDataSourceApi('show-context') as MockDataSourceApi & { getLogRowContext: jest.Mock };

const datasourceSrv = new DatasourceSrvMock(defaultDs, {
  'no-show-context': noShowContextDs,
  'show-context': showContextDs,
});
const getDataSourceSrvMock = jest.fn().mockReturnValue(datasourceSrv);
jest.mock('@grafana/runtime', () => ({
  ...jest.requireActual('@grafana/runtime'),
  getAppEvents: jest.fn(),
  getDataSourceSrv: () => getDataSourceSrvMock(),
  usePluginLinks: jest.fn().mockReturnValue({ links: [] }),
}));

const hasLogsContextSupport = jest.fn().mockImplementation((ds) => {
  if (!ds) {
    return false;
  }
  return ds.name === 'show-context';
});
jest.mock('@grafana/data', () => ({
  ...jest.requireActual('@grafana/data'),
  hasLogsContextSupport: (ds: MockDataSourceApi) => hasLogsContextSupport(ds),
}));

jest.mock('@grafana/assistant', () => {
  return {
    ...jest.requireActual('@grafana/assistant'),
    useAssistant: jest.fn().mockReturnValue({ isLoading: false, isAvailable: true }),
  };
});

const useBooleanFlagValueMock = jest.fn((_: string, defaultValue: boolean) => defaultValue);
const useFlagMock = jest.fn((_: string, defaultValue: boolean) => ({ value: defaultValue }));

jest.mock('@openfeature/react-sdk', () => ({
  ...jest.requireActual('@openfeature/react-sdk'),
  useBooleanFlagValue: (flag: string, defaultValue: boolean) => useBooleanFlagValueMock(flag, defaultValue),
  useFlag: (flag: string, defaultValue: boolean) => useFlagMock(flag, defaultValue),
}));

const defaultProps = {
  data: {
    error: undefined,
    request: {
      panelId: 4,
      app: 'dashboard',
      requestId: 'A',
      timezone: 'browser',
      interval: '30s',
      intervalMs: 30000,
      maxDataPoints: 823,
      targets: [],
      range: getDefaultTimeRange(),
      scopedVars: {},
      startTime: 1,
    },
    series: [
      createDataFrame({
        refId: 'A',
        fields: [
          {
            name: 'timestamp',
            type: FieldType.time,
            values: ['2019-04-26T09:28:11.352440161Z'],
          },
          {
            name: 'body',
            type: FieldType.string,
            values: ['logline text'],
          },
          {
            name: 'labels',
            type: FieldType.other,
            values: [
              {
                app: 'common_app',
              },
            ],
          },
        ],
        meta: {
          type: DataFrameType.LogLines,
        },
      }),
    ],
    state: LoadingState.Done,
    timeRange: getDefaultTimeRange(),
  },
  timeZone: 'utc',
  timeRange: getDefaultTimeRange(),
  options: {
    showLabels: false,
    showTime: false,
    wrapLogMessage: false,
    showCommonLabels: false,
    prettifyLogMessage: false,
    sortOrder: LogsSortOrder.Descending,
    dedupStrategy: LogsDedupStrategy.none,
    enableLogDetails: false,
    showLogContextToggle: false,
  },
  title: 'Logs panel',
  id: 1,
  transparent: false,
  width: 400,
  height: 100,
  renderCounter: 0,
  fieldConfig: {
    defaults: {},
    overrides: [],
  },
  eventBus: new EventBusSrv(),
  onOptionsChange: jest.fn(),
  onFieldConfigChange: jest.fn(),
  replaceVariables: jest.fn(),
  onChangeTimeRange: jest.fn(),
};

const publishMock = jest.fn();
beforeAll(() => {
  jest.mocked(getAppEvents).mockReturnValue({
    publish: publishMock,
    getStream: jest.fn(),
    subscribe: jest.fn(),
    removeAllListeners: jest.fn(),
    newScopedBus: jest.fn(),
  });
});

describe('LogsPanel missing time field', () => {
  it('shows "Data is missing a time field" when frames have rows but no time field', async () => {
    setupWithStore({
      data: {
        ...defaultProps.data,
        series: [
          createDataFrame({
            refId: 'A',
            fields: [{ name: 'body', type: FieldType.string, values: ['logline text'] }],
          }),
        ],
      },
    });

    expect(await screen.findByText('Data is missing a time field')).toBeInTheDocument();
  });

  it('shows "No data" instead when frames have no rows', async () => {
    setupWithStore({
      data: {
        ...defaultProps.data,
        series: [
          createDataFrame({
            refId: 'A',
            fields: [{ name: 'body', type: FieldType.string, values: [] }],
          }),
        ],
      },
    });

    expect(await screen.findByText('No data')).toBeInTheDocument();
    expect(screen.queryByText('Data is missing a time field')).not.toBeInTheDocument();
  });
});

describe('Streaming log details', () => {
  const request = { ...defaultProps.data.request, targets: [{ refId: 'A', datasource: { uid: 'logs' } }], endTime: 10 };
  const overlapping = { ...request, requestId: 'B', startTime: 3, endTime: 11 };
  const options = { ...defaultProps.options, enableLogDetails: true };

  function stream(line: string, time = 1000, capacity = 1) {
    const frame = new CircularDataFrame({ capacity, append: 'tail' });
    frame.refId = 'A';
    frame.addField({ name: 'time', type: FieldType.time });
    frame.addField({ name: 'line', type: FieldType.string });
    frame.addField({ name: 'host', type: FieldType.string });
    frame.appendRow([time, line, 'host-' + line]);
    return { ...defaultProps.data, state: LoadingState.Streaming, request, series: [frame] };
  }

  afterEach(() => void jest.restoreAllMocks());

  it.each(['inline', 'sidebar'] as const)('keeps a second %s press on the same pointer', async (detailsMode) => {
    const user = userEvent.setup({ delay: null });
    const data = stream('first');
    const { props, rerender } = setup({ data, options: { ...options, detailsMode } });
    const target = await screen.findByText('first');
    data.series[0].appendRow([2000, 'second', 'host-second']);
    for (const type of ['pointerdown', 'pointercancel']) {
      fireEvent(target, Object.assign(new MouseEvent(type, { bubbles: true }), { pointerId: 1, isPrimary: true }));
    }
    await user.pointer({ keys: '[MouseLeft>]', target });
    // Let the first release run while the second press is still held.
    await act(() => new Promise<void>((done) => setTimeout(done, 0)));
    rerender(<LogsPanel {...props} data={{ ...stream('other'), request: overlapping }} />);
    await user.pointer({ keys: '[/MouseLeft]', target });
    expect(await screen.findByText('host-first')).toBeInTheDocument();
    const search = screen.getByPlaceholderText('Search field names and values');
    await user.type(search, 'host');
    rerender(<LogsPanel {...props} data={{ ...data }} />);
    expect(search).toHaveFocus();
    expect(search).toHaveValue('host');
    expect(screen.queryByText('second')).not.toBeInTheDocument();
    await user.click(screen.getByRole('button', { name: 'Resume live updates' }));
    expect(await screen.findByText('second')).toBeInTheDocument();
    expect(search).not.toBeInTheDocument();
  });

  it('stays live when details are disabled and re-enabled', async () => {
    const { props, rerender } = setup({ data: stream('first'), options });
    await userEvent.click(await screen.findByText('first'));
    expect(await screen.findByText('host-first')).toBeInTheDocument();
    rerender(<LogsPanel {...props} options={{ ...options, enableLogDetails: false }} />);
    rerender(<LogsPanel {...props} />);
    rerender(<LogsPanel {...props} data={stream('next', 2000)} />);
    expect(await screen.findByText('next')).toBeInTheDocument();
    expect(screen.queryByRole('button', { name: 'Resume live updates' })).not.toBeInTheDocument();
  });

  it.each(['frame A', 'frame B', 'disabling details'])('handles a press batched with %s', async (change) => {
    const next = { ...stream('second', 2000), request: change === 'frame B' ? overlapping : request };
    function Panel() {
      const [data, setData] = useState(() => stream('first'));
      const enableLogDetails = change !== 'disabling details' || data !== next;
      return (
        <div onPointerDown={() => setData(next)}>
          <LogsPanel {...defaultProps} data={data} options={{ ...options, enableLogDetails }} />
        </div>
      );
    }
    render(<Panel />);
    await userEvent.click(await screen.findByText('first'));
    if (change !== 'disabling details') {
      expect(await screen.findByText('host-first')).toBeInTheDocument();
      await userEvent.click(screen.getByRole('button', { name: 'Resume live updates' }));
    }
    expect(await screen.findByText('second')).toBeInTheDocument();
  });

  it.each([false, true])('reanchors and ignores stale presses with details open = %s', async (open) => {
    const user = userEvent.setup();
    const { props, rerender } = setup({ data: stream('first'), options });
    const target = await screen.findByText('first');
    if (open) {
      await user.click(target);
      expect(await screen.findByText('host-first')).toBeInTheDocument();
    }
    await user.pointer({ keys: '[MouseLeft>]', target });
    jest.spyOn(Element.prototype, 'scrollTop', 'get').mockReturnValue(42);
    const scroll = jest.spyOn(VariableSizeList.prototype, 'scrollToItem');
    const refreshed = { ...request, requestId: 'C', startTime: 20, endTime: 21 };
    rerender(<LogsPanel {...props} data={{ ...stream('replacement'), request: refreshed }} />);
    const replacement = await screen.findByText('replacement');
    expect(scroll).toHaveBeenCalledWith(0);
    expect(screen.queryByRole('button', { name: 'Resume live updates' })).not.toBeInTheDocument();
    await user.pointer({ keys: '[/MouseLeft]', target: replacement });
    expect(screen.queryByText('host-replacement')).not.toBeInTheDocument();

    await user.click(replacement);
    expect(await screen.findByText('host-replacement')).toBeInTheDocument();
  });

  it.each([request, overlapping])('merges a retry with $requestId and keeps it on blur', async (execution) => {
    const user = userEvent.setup();
    jest.spyOn(Element.prototype, 'scrollHeight', 'get').mockReturnValue(200);
    jest.spyOn(Element.prototype, 'clientHeight', 'get').mockReturnValue(100);
    const page = new Subject<DataQueryResponse>();
    const retry = new Subject<DataQueryResponse>();
    const source = new MockDataSourceApi();
    jest.spyOn(source, 'query').mockReturnValueOnce(page).mockReturnValueOnce(retry);
    jest.spyOn(useDatasourcesFromTargetsModule, 'useDatasourcesFromTargets').mockReturnValue(new Map([['A', source]]));
    const data = stream('first', 1000, 2);
    data.series[0].appendRow([1050, 'next', 'host-next']);
    const { props, rerender } = setup({ data, options: { ...options, enableInfiniteScrolling: true } });

    await user.click(await screen.findByText('Scroll to load more'));
    expect(page.observed).toBe(true);
    await user.click(screen.getByText('first'));
    expect(page.observed).toBe(false);
    await user.click(screen.getByRole('button', { name: 'Resume live updates' }));
    await user.click(await screen.findByText('Scroll to load more'));
    rerender(<LogsPanel {...props} data={{ ...stream('newest', 2000), request: execution }} />);
    expect(retry.observed).toBe(true);
    await act(async () => {
      retry.next({ data: stream('older', 500).series });
      retry.complete();
    });
    const older = await screen.findByText('older');
    expect(screen.queryByText('End of the selected time range.')).not.toBeInTheDocument();
    expect(screen.getByText('newest')).toBeInTheDocument();

    await user.pointer({ keys: '[MouseLeft>]', target: older });
    fireEvent.blur(window);
    expect(older).toBeInTheDocument();
    expect(screen.getByText('Scroll to load more')).toBeInTheDocument();
  });
});

describe('Infinite scrolling from the top', () => {
  afterEach(() => {
    useFlagMock.mockImplementation((_: string, defaultValue: boolean) => ({ value: defaultValue }));
  });

  it.each([
    { flag: true, enableInfiniteScrolling: true, expected: true },
    { flag: false, enableInfiniteScrolling: true, expected: false },
    { flag: true, enableInfiniteScrolling: false, expected: false },
  ])(
    'passes infiniteScrollTop=$expected when flag=$flag and enableInfiniteScrolling=$enableInfiniteScrolling',
    async ({ flag, enableInfiniteScrolling, expected }) => {
      useFlagMock.mockImplementation((key: string, defaultValue: boolean) => ({
        value: key === 'grafana.logsInfiniteScrollTop' ? flag : defaultValue,
      }));
      logListMock.mockClear();

      setup({ options: { ...defaultProps.options, enableInfiniteScrolling } });

      await screen.findByText('logline text');
      expect(logListMock).toHaveBeenLastCalledWith(expect.objectContaining({ infiniteScrollTop: expected }));
    }
  );
});

describe.each([false, true])('LogsPanel with controls = %s', (showControls: boolean) => {
  it('publishes an event with the current sort order', async () => {
    publishMock.mockClear();
    setup({}, showControls);

    await screen.findByText('logline text');

    expect(publishMock).toHaveBeenCalledTimes(1);
    expect(publishMock).toHaveBeenCalledWith(
      new LogSortOrderChangeEvent({
        order: LogsSortOrder.Descending,
      })
    );
  });

  describe('log context', () => {
    let useDatasourcesSpy: jest.SpyInstance;

    beforeEach(() => {
      useDatasourcesSpy = jest
        .spyOn(useDatasourcesFromTargetsModule, 'useDatasourcesFromTargets')
        .mockImplementation((targets) => {
          const map = new Map<string, MockDataSourceApi>();
          const target = targets?.[0];
          if (target?.refId && target.datasource?.uid) {
            if (target.datasource.uid === 'show-context') {
              map.set(target.refId, showContextDs);
            } else if (target.datasource.uid === 'no-show-context') {
              map.set(target.refId, noShowContextDs);
            }
          }
          return map;
        });
    });

    afterEach(() => {
      useDatasourcesSpy.mockRestore();
    });

    const series = [
      createDataFrame({
        refId: 'A',
        fields: [
          {
            name: 'timestamp',
            type: FieldType.time,
            values: ['2019-04-26T09:28:11.352440161Z', '2019-04-26T14:42:50.991981292Z'],
          },
          {
            name: 'body',
            type: FieldType.string,
            values: ['logline text', 'more text'],
          },
          {
            name: 'labels',
            type: FieldType.other,
            values: [
              {
                app: 'common_app',
                job: 'common_job',
              },
              {
                app: 'common_app',
                job: 'common_job',
              },
            ],
          },
        ],
        meta: {
          type: DataFrameType.LogLines,
        },
      }),
    ];

    beforeEach(() => {
      showContextDs.getLogRowContext = jest.fn().mockImplementation(() => {});
    });

    it('should not show the toggle if the datasource does not support show context', async () => {
      setup(
        {
          data: {
            ...defaultProps.data,
            series,
            request: {
              ...defaultProps.data.request,
              app: CoreApp.Dashboard,
              targets: [{ refId: 'A', datasource: { uid: 'no-show-context' } }],
            },
          },
        },
        showControls
      );

      await userEvent.click((await screen.findAllByLabelText('Log menu'))[0]);
      expect(screen.queryByText('Show context')).not.toBeInTheDocument();
    });

    it('shows the context toggle, opens LogLineContext, and delegates context requests to the datasource', async () => {
      setup(
        {
          data: {
            ...defaultProps.data,
            series,
            request: {
              ...defaultProps.data.request,
              app: CoreApp.Dashboard,
              targets: [{ refId: 'A', datasource: { uid: 'show-context' } }],
            },
          },
        },
        showControls
      );

      await userEvent.click((await screen.findAllByLabelText('Log menu'))[0]);
      expect(await screen.findByText('Show context')).toBeInTheDocument();
      await userEvent.click(screen.getByText('Show context'));
      expect(screen.getByText(/LogLineContext/i)).toBeInTheDocument();

      const getRowContextCb = logLineContextMock.mock.calls[0][0].getRowContext;
      getRowContextCb({}, {});
      expect(showContextDs.getLogRowContext).toBeCalled();
    });

    it('should not show the toggle if the datasource does support show context but the app is not Dashboard', async () => {
      setup(
        {
          data: {
            ...defaultProps.data,
            series,
            request: {
              ...defaultProps.data.request,
              app: CoreApp.CloudAlerting,
              targets: [{ refId: 'A', datasource: { uid: 'show-context' } }],
            },
          },
        },
        showControls
      );

      await userEvent.click((await screen.findAllByLabelText('Log menu'))[0]);
      expect(screen.queryByText('Show context')).not.toBeInTheDocument();
    });

    it('passes the computed storage key to LogLineContext', async () => {
      setup(
        {
          id: 42,
          data: {
            ...defaultProps.data,
            series,
            request: {
              ...defaultProps.data.request,
              app: CoreApp.Dashboard,
              dashboardUID: 'abc123',
              targets: [{ refId: 'A', datasource: { uid: 'show-context' } }],
            },
          },
        },
        showControls
      );
      await userEvent.click((await screen.findAllByLabelText('Log menu'))[0]);
      await userEvent.click(screen.getByText('Show context'));

      expect(logLineContextMock).toHaveBeenCalledWith(
        expect.objectContaining({
          logOptionsStorageKey: 'abc123.42',
        })
      );
    });

    it('supports adding custom options to the log row menu', async () => {
      const customOptionClick = jest.fn();

      setup(
        {
          data: {
            ...defaultProps.data,
            series,
          },
          options: {
            ...defaultProps.options,
            logLineMenuCustomItems: [{ label: 'Custom option', onClick: customOptionClick }],
          },
        },
        showControls
      );

      await userEvent.click((await screen.findAllByLabelText('Log menu'))[0]);
      expect(screen.getByText('Custom option')).toBeInTheDocument();
    });
  });

  describe('Performance regressions', () => {
    const series = [
      createDataFrame({
        refId: 'A',
        fields: [
          {
            name: 'timestamp',
            type: FieldType.time,
            values: ['2019-04-26T09:28:11.352440161Z'],
          },
          {
            name: 'body',
            type: FieldType.string,
            values: ['logline text'],
          },
          {
            name: 'labels',
            type: FieldType.other,
            values: [
              {
                app: 'common_app',
                job: 'common_job',
              },
            ],
          },
        ],
        meta: {
          type: DataFrameType.LogLines,
        },
      }),
    ];

    it('does not rerender without changes', async () => {
      const { rerender, props } = setup(
        {
          data: {
            ...defaultProps.data,
            series,
          },
        },
        showControls
      );

      expect(await screen.findByText('logline text')).toBeInTheDocument();

      rerender(<LogsPanel {...props} />);

      expect(await screen.findByText('logline text')).toBeInTheDocument();
    });

    it('rerenders when prop changes', async () => {
      const { rerender, props } = setup(
        {
          data: {
            ...defaultProps.data,
            series,
          },
        },
        showControls
      );

      expect(await screen.findByText('logline text')).toBeInTheDocument();

      const updatedSeries = [
        createDataFrame({
          refId: 'A',
          fields: [
            {
              name: 'timestamp',
              type: FieldType.time,
              values: ['2019-04-26T09:28:11.352440161Z'],
            },
            {
              name: 'body',
              type: FieldType.string,
              values: ['updated logline text'],
            },
            {
              name: 'labels',
              type: FieldType.other,
              values: [
                {
                  app: 'common_app',
                  job: 'common_job',
                },
              ],
            },
          ],
          meta: {
            type: DataFrameType.LogLines,
          },
        }),
      ];

      rerender(<LogsPanel {...props} data={{ ...props.data, series: updatedSeries }} />);

      expect(await screen.findByText('updated logline text')).toBeInTheDocument();
      expect(screen.queryByText('logline text')).not.toBeInTheDocument();
    });

    it('does not re-render when data is loading', async () => {
      const { rerender, props } = setup(
        {
          data: {
            ...defaultProps.data,
            series,
          },
        },
        showControls
      );

      expect(await screen.findByText('logline text')).toBeInTheDocument();

      rerender(<LogsPanel {...props} data={{ ...props.data, state: LoadingState.Loading }} />);

      expect(await screen.findByText('logline text')).toBeInTheDocument();
    });
  });

  describe('Filters', () => {
    const series = [
      createDataFrame({
        refId: 'A',
        fields: [
          {
            name: 'timestamp',
            type: FieldType.time,
            values: ['2019-04-26T09:28:11.352440161Z'],
          },
          {
            name: 'body',
            type: FieldType.string,
            values: ['logline text'],
          },
          {
            name: 'labels',
            type: FieldType.other,
            values: [
              {
                app: 'common_app',
              },
            ],
          },
        ],
        meta: {
          type: DataFrameType.LogLines,
        },
      }),
    ];

    it('allows to filter for a value or filter out a value', async () => {
      const filterForMock = jest.fn();
      const filterOutMock = jest.fn();
      const isFilterLabelActiveMock = jest.fn();
      setup(
        {
          data: {
            ...defaultProps.data,
            series,
          },
          options: {
            ...defaultProps.options,
            showLabels: false,
            showTime: false,
            wrapLogMessage: false,
            showCommonLabels: false,
            prettifyLogMessage: false,
            sortOrder: LogsSortOrder.Descending,
            dedupStrategy: LogsDedupStrategy.none,
            enableLogDetails: true,
            onClickFilterLabel: filterForMock,
            onClickFilterOutLabel: filterOutMock,
            isFilterLabelActive: isFilterLabelActiveMock,
          },
        },
        showControls
      );

      expect(await screen.findByText('logline text')).toBeInTheDocument();

      await userEvent.click(screen.getByText('logline text'));
      await userEvent.click(screen.getByLabelText('Filter for value'));
      expect(filterForMock).toHaveBeenCalledTimes(1);
      await userEvent.click(screen.getByLabelText('Filter out value'));
      expect(filterOutMock).toHaveBeenCalledTimes(1);

      expect(isFilterLabelActiveMock).toHaveBeenCalledTimes(1);
    });

    describe('invalid handlers', () => {
      it('does not show the controls if onAddAdHocFilter is not defined', async () => {
        jest.spyOn(grafanaUI, 'usePanelContext').mockReturnValue({
          eventsScope: 'global',
          eventBus: new EventBusSrv(),
        });

        setup(
          {
            data: {
              ...defaultProps.data,
              series,
            },
            options: {
              ...defaultProps.options,
              enableLogDetails: true,
            },
          },
          showControls
        );

        expect(await screen.findByText('logline text')).toBeInTheDocument();

        await userEvent.click(screen.getByText('logline text'));

        expect(screen.queryByLabelText('Filter for value')).not.toBeInTheDocument();
        expect(screen.queryByLabelText('Filter out value')).not.toBeInTheDocument();
      });
      it('shows the controls if onAddAdHocFilter is defined', async () => {
        jest.spyOn(grafanaUI, 'usePanelContext').mockReturnValue({
          eventsScope: 'global',
          eventBus: new EventBusSrv(),
          onAddAdHocFilter: jest.fn(),
        });

        setup(
          {
            data: {
              ...defaultProps.data,
              series,
            },
            options: {
              ...defaultProps.options,
              enableLogDetails: true,
            },
          },
          showControls
        );

        expect(await screen.findByText('logline text')).toBeInTheDocument();

        await userEvent.click(screen.getByText('logline text'));

        expect(await screen.findByText('common_app')).toBeInTheDocument();

        expect(screen.getByLabelText('Filter for value')).toBeInTheDocument();
        expect(screen.getByLabelText('Filter out value')).toBeInTheDocument();
      });
    });
  });

  describe('Field selector', () => {
    const series = [
      createDataFrame({
        refId: 'A',
        fields: [
          {
            name: 'timestamp',
            type: FieldType.time,
            values: ['2019-04-26T09:28:11.352440161Z'],
          },
          {
            name: 'body',
            type: FieldType.string,
            values: ['logline text'],
          },
          {
            name: 'labels',
            type: FieldType.other,
            values: [
              {
                app: 'common_app',
              },
            ],
          },
        ],
        meta: {
          type: DataFrameType.LogLines,
        },
      }),
    ];

    it('shows field selector when showFieldSelector is enabled', async () => {
      setup(
        {
          data: {
            ...defaultProps.data,
            series,
          },
          options: {
            ...defaultProps.options,
            showFieldSelector: true,
            enableLogDetails: true,
          },
        },
        showControls
      );

      expect(await screen.findByText('logline text')).toBeInTheDocument();

      expect(screen.queryByPlaceholderText('Search fields by name')).toBeInTheDocument();
    });

    it('does not show field selector when showFieldSelector is disabled', async () => {
      setup(
        {
          data: {
            ...defaultProps.data,
            series,
          },
          options: {
            ...defaultProps.options,
            showFieldSelector: false,
            enableLogDetails: true,
          },
        },
        showControls
      );

      expect(await screen.findByText('logline text')).toBeInTheDocument();

      expect(screen.queryByPlaceholderText('Search fields by name')).not.toBeInTheDocument();
    });
  });

  describe('Show/hide fields', () => {
    const series = [
      createDataFrame({
        refId: 'A',
        fields: [
          {
            name: 'timestamp',
            type: FieldType.time,
            values: ['2019-04-26T09:28:11.352440161Z'],
          },
          {
            name: 'body',
            type: FieldType.string,
            values: ['logline text'],
          },
          {
            name: 'labels',
            type: FieldType.other,
            values: [
              {
                app: 'common_app',
              },
            ],
          },
        ],
        meta: {
          type: DataFrameType.LogLines,
        },
      }),
    ];

    it('displays the provided fields instead of the log line', async () => {
      setup(
        {
          data: {
            ...defaultProps.data,
            series,
          },
          options: {
            ...defaultProps.options,
            showLabels: false,
            showTime: false,
            wrapLogMessage: false,
            showCommonLabels: false,
            prettifyLogMessage: false,
            sortOrder: LogsSortOrder.Descending,
            dedupStrategy: LogsDedupStrategy.none,
            enableLogDetails: true,
            displayedFields: ['app'],
            onClickHideField: undefined,
            onClickShowField: undefined,
          },
        },
        showControls
      );

      expect(await screen.findByText('common_app')).toBeInTheDocument();
      expect(screen.queryByText('logline text')).not.toBeInTheDocument();

      await userEvent.click(screen.getByText('common_app'));

      expect(screen.getByLabelText('Hide this field')).toBeInTheDocument();

      await userEvent.click(screen.getByLabelText('Hide this field'));

      expect(screen.getByText('logline text')).toBeInTheDocument();
    });

    it('updates the provided fields instead of the log line', async () => {
      const { rerender, props } = setup(
        {
          data: {
            ...defaultProps.data,
            series,
          },
          options: {
            ...defaultProps.options,
            showLabels: false,
            showTime: false,
            wrapLogMessage: false,
            showCommonLabels: false,
            prettifyLogMessage: false,
            sortOrder: LogsSortOrder.Descending,
            dedupStrategy: LogsDedupStrategy.none,
            enableLogDetails: true,
            onClickHideField: undefined,
            onClickShowField: undefined,
          },
        },
        showControls
      );

      expect(await screen.findByText('logline text')).toBeInTheDocument();
      expect(screen.getByText('logline text')).toBeInTheDocument();

      rerender(<LogsPanel {...props} options={{ ...props.options, displayedFields: ['app'] }} />);

      expect(screen.queryByText('logline text')).not.toBeInTheDocument();
      expect(screen.getByText('common_app')).toBeTruthy();
    });

    it('enables the behavior with a default implementation', async () => {
      setup(
        {
          data: {
            ...defaultProps.data,
            series,
          },
          options: {
            ...defaultProps.options,
            showLabels: false,
            showTime: false,
            wrapLogMessage: false,
            showCommonLabels: false,
            prettifyLogMessage: false,
            sortOrder: LogsSortOrder.Descending,
            dedupStrategy: LogsDedupStrategy.none,
            enableLogDetails: true,
            displayedFields: [],
            onClickHideField: undefined,
            onClickShowField: undefined,
          },
        },
        showControls
      );

      expect(await screen.findByText('logline text')).toBeInTheDocument();

      await userEvent.click(screen.getByText('logline text'));
      await userEvent.click(screen.getByLabelText('Show this field instead of the message'));

      expect(screen.queryByText('logline text')).not.toBeInTheDocument();

      await userEvent.click(screen.getByLabelText('Hide this field'));

      expect(screen.getByText('logline text')).toBeInTheDocument();
    });

    it('overrides the default implementation when the callbacks are provided', async () => {
      const onClickShowFieldMock = jest.fn();

      setup(
        {
          data: {
            ...defaultProps.data,
            series,
          },
          options: {
            ...defaultProps.options,
            showLabels: false,
            showTime: false,
            wrapLogMessage: false,
            showCommonLabels: false,
            prettifyLogMessage: false,
            sortOrder: LogsSortOrder.Descending,
            dedupStrategy: LogsDedupStrategy.none,
            enableLogDetails: true,
            onClickHideField: jest.fn(),
            onClickShowField: onClickShowFieldMock,
          },
        },
        showControls
      );

      expect(await screen.findByText('logline text')).toBeInTheDocument();

      await userEvent.click(screen.getByText('logline text'));
      await userEvent.click(screen.getByLabelText('Show this field instead of the message'));

      expect(onClickShowFieldMock).toHaveBeenCalledTimes(1);
    });

    it('calls onOptionsChange with updated displayedFields when showing a field', async () => {
      const onOptionsChangeMock = jest.fn();

      setup(
        {
          data: {
            ...defaultProps.data,
            series,
          },
          options: {
            ...defaultProps.options,
            showLabels: false,
            showTime: false,
            wrapLogMessage: false,
            showCommonLabels: false,
            prettifyLogMessage: false,
            sortOrder: LogsSortOrder.Descending,
            dedupStrategy: LogsDedupStrategy.none,
            enableLogDetails: true,
            displayedFields: [],
            onClickHideField: undefined,
            onClickShowField: undefined,
          },
          onOptionsChange: onOptionsChangeMock,
        },
        showControls
      );

      expect(await screen.findByText('logline text')).toBeInTheDocument();
      expect(screen.getByText('logline text')).toBeInTheDocument();

      // Click to open log details
      await userEvent.click(screen.getByText('logline text'));
      // Click to show the 'app' field
      await userEvent.click(screen.getByLabelText('Show this field instead of the message'));

      // Verify onOptionsChange was called with the field shown
      expect(onOptionsChangeMock).toHaveBeenCalledWith(
        expect.objectContaining({
          displayedFields: ['app'],
        })
      );
    });

    it('calls onOptionsChange with updated displayedFields when hiding a field', async () => {
      const onOptionsChangeMock = jest.fn();

      setup(
        {
          data: {
            ...defaultProps.data,
            series,
          },
          options: {
            ...defaultProps.options,
            showLabels: false,
            showTime: false,
            wrapLogMessage: false,
            showCommonLabels: false,
            prettifyLogMessage: false,
            sortOrder: LogsSortOrder.Descending,
            dedupStrategy: LogsDedupStrategy.none,
            enableLogDetails: true,
            displayedFields: ['app'],
            onClickHideField: undefined,
            onClickShowField: undefined,
          },
          onOptionsChange: onOptionsChangeMock,
        },
        showControls
      );

      expect(await screen.findByText('common_app')).toBeInTheDocument();
      expect(screen.queryByText('logline text')).not.toBeInTheDocument();

      await userEvent.click(screen.getByText('common_app'));
      // Click to hide the 'app' field
      await userEvent.click(screen.getByLabelText('Hide this field'));

      // Verify onOptionsChange was called with the field hidden
      expect(onOptionsChangeMock).toHaveBeenCalledWith(
        expect.objectContaining({
          displayedFields: [],
        })
      );
    });
  });
});

describe('Timestamp controls and panel options', () => {
  const setupTimestamps = (app: CoreApp, onOptionsChange: jest.Mock, showTime = true) => {
    jest.spyOn(grafanaUI, 'usePanelContext').mockReturnValue({
      eventsScope: 'global',
      eventBus: new EventBusSrv(),
      app,
    });
    return setup(
      {
        options: { ...defaultProps.options, showTime, timestampResolution: 'ms' },
        onOptionsChange,
      },
      true
    );
  };

  afterEach(() => {
    jest.restoreAllMocks();
  });

  it('updates showTime in the panel options when hiding timestamps in the panel editor', async () => {
    const onOptionsChange = jest.fn();
    setupTimestamps(CoreApp.PanelEditor, onOptionsChange);

    await userEvent.click(await screen.findByLabelText('Log timestamps'));
    await userEvent.click(screen.getByText('Hide timestamps'));

    expect(onOptionsChange).toHaveBeenCalledWith(expect.objectContaining({ showTime: false }));
  });

  it('ends with timestamps shown at the chosen resolution when showing nanosecond timestamps in the panel editor', async () => {
    const onOptionsChange = jest.fn();
    setupTimestamps(CoreApp.PanelEditor, onOptionsChange, false);

    await userEvent.click(await screen.findByLabelText('Log timestamps'));
    await userEvent.click(screen.getByText('Show nanosecond timestamps'));

    expect(onOptionsChange).toHaveBeenLastCalledWith(
      expect.objectContaining({ showTime: true, timestampResolution: 'ns' })
    );
  });

  it('passes the caller onLogOptionsChange through untouched outside the panel editor', async () => {
    const onLogOptionsChange = jest.fn();
    jest.spyOn(grafanaUI, 'usePanelContext').mockReturnValue({
      eventsScope: 'global',
      eventBus: new EventBusSrv(),
      app: CoreApp.Dashboard,
    });
    logListMock.mockClear();
    const { rerender, props } = setup({ options: { ...defaultProps.options, onLogOptionsChange } }, true);
    await screen.findByText('logline text');

    rerender(<LogsPanel {...props} options={{ ...props.options, showTime: true }} />);

    const handlers = logListMock.mock.calls.map(([listProps]) => listProps.onLogOptionsChange);
    expect(handlers.length).toBeGreaterThan(1);
    expect(new Set(handlers)).toEqual(new Set([onLogOptionsChange]));
  });

  it('does not update the panel options from the dashboard', async () => {
    const onOptionsChange = jest.fn();
    setupTimestamps(CoreApp.Dashboard, onOptionsChange);

    await userEvent.click(await screen.findByLabelText('Log timestamps'));
    await userEvent.click(screen.getByText('Hide timestamps'));

    expect(onOptionsChange).not.toHaveBeenCalled();
  });
});

const setup = (propsOverrides?: Partial<LogsPanelProps>, showControls = false) => {
  const props: LogsPanelProps = {
    ...defaultProps,
    ...propsOverrides,
    data: {
      ...(propsOverrides?.data || defaultProps.data),
    },
    options: {
      ...(propsOverrides?.options || defaultProps.options),
      showControls,
    },
  };

  return { ...render(<LogsPanel {...props} />), props };
};

const setupWithStore = (propsOverrides?: Partial<LogsPanelProps>) => {
  const props: LogsPanelProps = {
    ...defaultProps,
    ...propsOverrides,
    data: {
      ...(propsOverrides?.data || defaultProps.data),
    },
    options: propsOverrides?.options || defaultProps.options,
  };

  const store = configureStore();
  return {
    ...render(
      <Provider store={store}>
        <LogsPanel {...props} />
      </Provider>
    ),
    props,
  };
};
