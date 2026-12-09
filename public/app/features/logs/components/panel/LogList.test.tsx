import { fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';

import {
  CoreApp,
  type DataFrame,
  FieldType,
  getDefaultTimeRange,
  LogLevel,
  type LogRowModel,
  LogsDedupStrategy,
  LogsSortOrder,
  store,
  toDataFrame,
} from '@grafana/data';
import { reportInteraction } from '@grafana/runtime';

import { disablePopoverMenu, enablePopoverMenu, isPopoverMenuDisabled } from '../../utils';
import { LOG_LINE_BODY_FIELD_NAME, OTEL_LOG_LINE_ATTRIBUTES_FIELD_NAME } from '../fieldSelector/logFields';
import { createLogLine, createLogRow } from '../mocks/logRow';
import { OTEL_PROBE_FIELD } from '../otel/formats';

import { LogList, type Props } from './LogList';
import { type TempoDatasource, createTempoDatasource } from './__mocks__/createTempoDatasource';

const useBooleanFlagValueMock = jest.fn((_: string, defaultValue: boolean) => defaultValue);
const useFlagMock = jest.fn((_: string, defaultValue: boolean) => ({ value: defaultValue }));

const setBooleanFlags = (flags: Record<string, boolean>) => {
  const getFlagValue = (flag: string, defaultValue: boolean) =>
    Object.prototype.hasOwnProperty.call(flags, flag) ? flags[flag] : defaultValue;

  useBooleanFlagValueMock.mockImplementation((flag: string, defaultValue: boolean) => getFlagValue(flag, defaultValue));
  useFlagMock.mockImplementation((flag: string, defaultValue: boolean) => ({
    value: getFlagValue(flag, defaultValue),
  }));
};

jest.mock('@openfeature/react-sdk', () => ({
  ...jest.requireActual('@openfeature/react-sdk'),
  useBooleanFlagValue: (flag: string, defaultValue: boolean) => useBooleanFlagValueMock(flag, defaultValue),
  useFlag: (flag: string, defaultValue: boolean) => useFlagMock(flag, defaultValue),
}));

jest.mock('@grafana/assistant', () => ({
  ...jest.requireActual('@grafana/assistant'),
  useAssistant: jest.fn().mockReturnValue({
    isLoading: false,
    isAvailable: true,
  }),
}));

const FIELDS_LABEL = 'TestLabelType';

const tempoDS: TempoDatasource & {
  getLabelDisplayTypeFromFrame?: (key: string, frame: DataFrame | undefined, index: number | null) => string | null;
} = createTempoDatasource(undefined, { uid: 'abc-123' });
// Test-only override: Mocked data source does not expose getLabelDisplayTypeFromFrame, so we patch it here to show that the viz should work with any data source that returns logs.
tempoDS.getLabelDisplayTypeFromFrame = () => {
  return FIELDS_LABEL;
};

jest.mock('@grafana/runtime', () => {
  return {
    ...jest.requireActual('@grafana/runtime'),
    usePluginLinks: jest.fn().mockReturnValue({ links: [] }),
    reportInteraction: jest.fn(),
    getDataSourceSrv: () => ({
      get: (uid: string) => Promise.resolve(tempoDS),
    }),
    getDataSourceInstance: () => Promise.resolve(tempoDS),
  };
});
jest.mock('../../utils', () => ({
  ...jest.requireActual('../../utils'),
  isPopoverMenuDisabled: jest.fn(),
  disablePopoverMenu: jest.fn(),
  enablePopoverMenu: jest.fn(),
}));

// Keep field selector sidebar visible in tests (otherwise flex layout collapses it to max-width: 0)
jest.mock('re-resizable', () => {
  const React = require('react');
  return {
    Resizable: ({ children, size }: { children: React.ReactNode; size?: { width?: number; height?: number } }) =>
      React.createElement(
        'div',
        {
          'data-testid': 'resizable-mock',
          style: {
            width: size?.width ?? 220,
            minWidth: 220,
            flexShrink: 0,
            height: size?.height ?? 400,
            position: 'relative',
          },
        },
        children
      ),
  };
});

describe('LogList', () => {
  let logs: LogRowModel[], defaultProps: Props;
  beforeEach(() => {
    setBooleanFlags({ otelLogsFormatting: true });
    logs = [
      createLogRow({ uid: '1', labels: { name_of_the_label: 'value of the label' } }),
      createLogRow({ uid: '2' }),
    ];
    defaultProps = {
      app: CoreApp.Explore,
      containerElement: document.createElement('div'),
      dedupStrategy: LogsDedupStrategy.none,
      displayedFields: [],
      dataFrames: [],
      enableLogDetails: true,
      logs,
      showControls: false,
      showLevel: true,
      showTime: false,
      sortOrder: LogsSortOrder.Descending,
      timeRange: getDefaultTimeRange(),
      timeZone: 'browser',
      wrapLogMessage: false,
    };
  });

  test('Renders a list of logs without controls ', async () => {
    render(<LogList {...defaultProps} />);
    expect(screen.getByText('log message 1')).toBeInTheDocument();
    expect(screen.getByText('log message 2')).toBeInTheDocument();
    expect(screen.queryByLabelText('Scroll to bottom')).not.toBeInTheDocument();
  });

  describe('Available height', () => {
    // 28px single-line rows; the default Explore height is 80% of jsdom's 768px window.
    const manyLogs = Array.from({ length: 40 }, (_, i) => createLogRow({ uid: `${i}` }));

    test('fits the list to the available height', () => {
      render(<LogList {...defaultProps} logs={manyLogs} availableHeight={300} />);

      expect(screen.getByText('log message 0')).toBeInTheDocument();
      expect(screen.queryByText('log message 20')).not.toBeInTheDocument();
    });

    test('keeps the default height when the available height fits fewer than 5 lines', () => {
      render(<LogList {...defaultProps} logs={manyLogs} availableHeight={130} />);

      expect(screen.getByText('log message 20')).toBeInTheDocument();
    });
  });

  test('Renders a list of logs with controls', async () => {
    render(<LogList {...defaultProps} showControls={true} />);
    expect(screen.getByText('log message 1')).toBeInTheDocument();
    expect(screen.getByText('log message 2')).toBeInTheDocument();
    expect(screen.getByLabelText('Scroll to bottom')).toBeInTheDocument();
  });

  test('Reports mouse over events', async () => {
    const onLogRowHover = jest.fn();
    render(<LogList {...defaultProps} onLogLineHover={onLogRowHover} />);
    await userEvent.hover(screen.getByText('log message 1'));
    expect(onLogRowHover).toHaveBeenCalledTimes(1);
    expect(onLogRowHover).toHaveBeenCalledWith(expect.objectContaining(logs[0]));
  });

  test('Shows controls with level filters based on the displayed logs', async () => {
    logs = [createLogRow({ uid: '1', logLevel: LogLevel.info }), createLogRow({ uid: '2', logLevel: LogLevel.debug })];

    render(<LogList {...defaultProps} showControls logs={logs} />);

    expect(screen.getByText('info')).toBeInTheDocument();
    expect(screen.getByText('debug')).toBeInTheDocument();

    await userEvent.click(screen.getByLabelText('Filter levels'));

    expect(await screen.findByText('All levels')).toBeVisible();
    expect(screen.getByText('Info')).toBeVisible();
    expect(screen.getByText('Debug')).toBeVisible();

    await userEvent.click(screen.getByText('Debug'));

    expect(screen.queryByText('info')).not.toBeInTheDocument();
    expect(screen.getByText('debug')).toBeInTheDocument();
  });

  test('Allows to toggle between ms and ns precision timestamps', async () => {
    logs = [createLogRow({ uid: '1', timeEpochMs: 1754472919504, timeEpochNs: '1754472919504133766' })];

    render(<LogList {...defaultProps} showTime showControls logs={logs} />);

    expect(screen.getByText('2025-08-06 03:35:19.504')).toBeInTheDocument();

    await userEvent.click(screen.getByLabelText('Log timestamps'));
    await userEvent.click(screen.getByText('Show nanosecond timestamps'));

    expect(screen.getByText('2025-08-06 03:35:19.504133766')).toBeInTheDocument();

    await userEvent.click(screen.getByLabelText('Log timestamps'));
    await userEvent.click(screen.getByText('Hide timestamps'));

    expect(screen.queryByText(/2025-08-06 03:35:19/)).not.toBeInTheDocument();
  });

  test('Allows to toggle the display style of logs', async () => {
    const { container } = render(
      <LogList
        {...defaultProps}
        logs={[logs[0]]}
        displayedFields={['name_of_the_label', LOG_LINE_BODY_FIELD_NAME, 'empty_field_without_value']}
        showTime
        showControls
        wrapLogMessage
        unwrappedColumns={false}
      />
    );

    // 3 displayed fields - 1 empty field + time + level
    expect(container.querySelectorAll('.field')).toHaveLength(4);
    expect(screen.queryByLabelText('Enable columns')).not.toBeInTheDocument();
    expect(screen.queryByLabelText('Disable columns')).not.toBeInTheDocument();

    await userEvent.click(screen.getByLabelText('Set line wrap'));
    await userEvent.click(screen.getByText('Disable line wrapping'));

    // 3 displayed fields - 1 empty field + time + level
    expect(container.querySelectorAll('.field')).toHaveLength(4);
    expect(screen.getByLabelText('Enable columns')).toBeInTheDocument();

    await userEvent.click(screen.getByLabelText('Enable columns'));

    // 3 displayed fields + time + level
    expect(container.querySelectorAll('.field')).toHaveLength(5);
    expect(screen.getByLabelText('Disable columns')).toBeInTheDocument();
    expect(screen.queryByLabelText('Enable columns')).not.toBeInTheDocument();
  });

  describe('OTel log lines', () => {
    test('Does not perform OTel-related actions when the flag is disabled', () => {
      setBooleanFlags({ otelLogsFormatting: false });
      const onLogOptionsChange = jest.fn();
      const setDisplayedFields = jest.fn();

      render(
        <LogList {...defaultProps} onLogOptionsChange={onLogOptionsChange} setDisplayedFields={setDisplayedFields} />
      );
      expect(screen.getByText('log message 1')).toBeInTheDocument();
      expect(onLogOptionsChange).not.toHaveBeenCalled();
      expect(setDisplayedFields).not.toHaveBeenCalled();
    });

    test('Reports the default displayed fields for non-OTel logs', () => {
      setBooleanFlags({ otelLogsFormatting: true });
      const onLogOptionsChange = jest.fn();
      const setDisplayedFields = jest.fn();

      render(
        <LogList {...defaultProps} onLogOptionsChange={onLogOptionsChange} setDisplayedFields={setDisplayedFields} />
      );
      expect(screen.getByText('log message 1')).toBeInTheDocument();
      expect(onLogOptionsChange).toHaveBeenCalledWith('defaultDisplayedFields', []);

      // No fields to display, no call
      expect(setDisplayedFields).not.toHaveBeenCalled();
    });

    test('Reports the default OTel displayed fields', () => {
      setBooleanFlags({ otelLogsFormatting: true });
      const onLogOptionsChange = jest.fn();
      const setDisplayedFields = jest.fn();

      const logs = [createLogRow({ uid: '1', labels: { [OTEL_PROBE_FIELD]: '1' } })];

      render(
        <LogList
          {...defaultProps}
          logs={logs}
          onLogOptionsChange={onLogOptionsChange}
          setDisplayedFields={setDisplayedFields}
        />
      );
      expect(screen.getByText('log message 1')).toBeInTheDocument();
      expect(onLogOptionsChange).toHaveBeenCalledWith('defaultDisplayedFields', [
        LOG_LINE_BODY_FIELD_NAME,
        OTEL_LOG_LINE_ATTRIBUTES_FIELD_NAME,
      ]);
      expect(setDisplayedFields).toHaveBeenCalledWith([LOG_LINE_BODY_FIELD_NAME, OTEL_LOG_LINE_ATTRIBUTES_FIELD_NAME]);
    });

    test('Calls setDisplayedFields when showLogAttributes is toggled off externally', async () => {
      setBooleanFlags({ otelLogsFormatting: true });
      const setDisplayedFields = jest.fn();
      const otelLogs = [createLogRow({ uid: '1', labels: { [OTEL_PROBE_FIELD]: '1' } })];

      const { rerender } = render(
        <LogList {...defaultProps} logs={otelLogs} setDisplayedFields={setDisplayedFields} showLogAttributes={true} />
      );

      await waitFor(() => {
        expect(setDisplayedFields).toHaveBeenCalledWith([
          LOG_LINE_BODY_FIELD_NAME,
          OTEL_LOG_LINE_ATTRIBUTES_FIELD_NAME,
        ]);
      });

      setDisplayedFields.mockClear();

      rerender(
        <LogList {...defaultProps} logs={otelLogs} setDisplayedFields={setDisplayedFields} showLogAttributes={false} />
      );

      await waitFor(() => {
        expect(setDisplayedFields).toHaveBeenCalledWith([]);
      });
    });
  });

  describe('Time Machine log lines', () => {
    test('Shows the Time Machine icon and tooltip when the flag is enabled', async () => {
      setBooleanFlags({ 'adaptivelogs.enableTimeMachine': true });
      const user = userEvent.setup();
      const timeMachineLogs = [createLogRow({ uid: '1', labels: { __time_machine__: 'true' } })];

      render(<LogList {...defaultProps} logs={timeMachineLogs} />);
      const icon = screen.getByLabelText('Dropped log, temporarily available');

      await user.hover(icon);

      expect(
        await screen.findByText('This log line was dropped by Adaptive Logs but remains available for a limited time')
      ).toBeInTheDocument();
    });

    test('Hides the Time Machine icon when the flag is disabled, even if the log has the marker', () => {
      setBooleanFlags({ 'adaptivelogs.enableTimeMachine': false });
      const timeMachineLogs = [createLogRow({ uid: '1', labels: { __time_machine__: 'true' } })];

      render(<LogList {...defaultProps} logs={timeMachineLogs} />);

      expect(screen.getByText('log message 1')).toBeInTheDocument();
      expect(screen.queryByLabelText('Dropped log, temporarily available')).not.toBeInTheDocument();
    });

    // A log line shouldn't have both markers in practice: Time Machine only returns lines that
    // Adaptive Logs dropped, while the sampled marker is on lines that were kept. Both icons share
    // one width-reserved slot, though, so rendering both would overflow it.
    const bothMarkersLogs = [
      createLogRow({ uid: '1', labels: { __time_machine__: 'true', __adaptive_logs_sampled__: '10' } }),
    ];

    test('Shows only the Time Machine icon when a log has both the Time Machine and sampled markers', () => {
      setBooleanFlags({ 'adaptivelogs.enableTimeMachine': true });

      render(<LogList {...defaultProps} logs={bothMarkersLogs} />);

      expect(screen.getByLabelText('Dropped log, temporarily available')).toBeInTheDocument();
      expect(screen.queryByLabelText('Is sampled')).not.toBeInTheDocument();
    });

    test('Shows the sampled icon for a log with both markers when the flag is disabled', () => {
      setBooleanFlags({ 'adaptivelogs.enableTimeMachine': false });

      render(<LogList {...defaultProps} logs={bothMarkersLogs} />);

      expect(screen.getByLabelText('Is sampled')).toBeInTheDocument();
      expect(screen.queryByLabelText('Dropped log, temporarily available')).not.toBeInTheDocument();
    });
  });

  describe('Popover menu', () => {
    function setup(overrides: Partial<Props> = {}) {
      return render(
        <LogList {...defaultProps} onClickFilterString={jest.fn()} onClickFilterOutString={jest.fn()} {...overrides} />
      );
    }
    let orgGetSelection: () => Selection | null;
    beforeEach(() => {
      jest.mocked(isPopoverMenuDisabled).mockReturnValue(false);
    });
    beforeAll(() => {
      orgGetSelection = document.getSelection;
      jest.spyOn(document, 'getSelection').mockReturnValue({
        toString: () => 'selected log line',
        removeAllRanges: () => {},
        addRange: (range: Range) => {},
      } as Selection);
    });
    afterAll(() => {
      document.getSelection = orgGetSelection;
    });
    it('Does not appear in the document', () => {
      setup();
      expect(screen.queryByText('Copy selection')).not.toBeInTheDocument();
    });
    it('Appears after selecting text', async () => {
      setup();
      await userEvent.click(screen.getByText('log message 1'));
      expect(screen.getByText('Copy selection')).toBeInTheDocument();
      expect(screen.getByText('Add as line contains filter')).toBeInTheDocument();
      expect(screen.getByText('Add as line does not contain filter')).toBeInTheDocument();
    });
    it('Can be disabled', async () => {
      setup();
      await userEvent.click(screen.getByText('log message 1'));
      await userEvent.click(screen.getByText('Disable menu'));
      await userEvent.click(screen.getByText('Confirm'));
      expect(disablePopoverMenu).toHaveBeenCalledTimes(1);
    });
    // A Document Picture-in-Picture window (the Grafana Assistant pop-out) is another realm, as an iframe is: text
    // selected there is that window's selection.
    it('Appears after selecting text in another window, and closes on Escape or a press outside the list there', () => {
      const iframe = document.createElement('iframe');
      document.body.appendChild(iframe);
      const otherDocument = iframe.contentDocument!;
      const container = otherDocument.body.appendChild(otherDocument.createElement('div'));
      const outside = otherDocument.body.appendChild(otherDocument.createElement('div'));
      // nothing is selected in this window
      const tabGetSelection = document.getSelection;
      document.getSelection = () => null;
      jest.spyOn(otherDocument, 'getSelection').mockReturnValue({
        toString: () => 'selected log line',
        removeAllRanges: () => {},
        addRange: (range: Range) => {},
      } as Selection);
      const { unmount } = render(
        <LogList {...defaultProps} onClickFilterString={jest.fn()} onClickFilterOutString={jest.fn()} />,
        { container }
      );

      try {
        // user-event drives pointer input through this window's document, so fire the other window's event directly
        fireEvent.click(within(otherDocument.body).getByText('log message 1'));
        expect(within(otherDocument.body).getByText('Copy selection')).toBeInTheDocument();

        // Escape pressed in that window closes it
        fireEvent.keyUp(otherDocument, { key: 'Escape' });
        expect(within(otherDocument.body).queryByText('Copy selection')).not.toBeInTheDocument();

        // so does a press outside the list there, while the text stays selected
        fireEvent.click(within(otherDocument.body).getByText('log message 1'));
        expect(within(otherDocument.body).getByText('Copy selection')).toBeInTheDocument();
        fireEvent.contextMenu(outside);
        expect(within(otherDocument.body).queryByText('Copy selection')).not.toBeInTheDocument();
      } finally {
        // Unmount before the iframe goes, or React cannot remove the list from it.
        unmount();
        iframe.remove();
        document.getSelection = tabGetSelection;
      }
    });
    it('Does not appear when disabled', async () => {
      jest.mocked(isPopoverMenuDisabled).mockReturnValue(true);
      setup();
      await userEvent.click(screen.getByText('log message 1'));
      expect(screen.queryByText('Copy selection')).not.toBeInTheDocument();
    });
    it('Can be re-enabled', async () => {
      jest.mocked(isPopoverMenuDisabled).mockReturnValue(true);
      const user = userEvent.setup();
      setup();
      await user.keyboard('[AltLeft>]'); // Press Alt (without releasing it)
      await user.click(screen.getByText('log message 1'));
      expect(enablePopoverMenu).toHaveBeenCalledTimes(1);
    });
    it('Does not appear when the props are not defined', async () => {
      setup({
        onClickFilterOutString: undefined,
        onClickFilterString: undefined,
      });
      await userEvent.click(screen.getByText('log message 1'));
      expect(screen.queryByText('Copy selection')).not.toBeInTheDocument();
    });
    it('Appears after selecting text', async () => {
      const onClickFilterOutString = jest.fn();
      const onClickFilterString = jest.fn();
      setup({
        onClickFilterOutString,
        onClickFilterString,
      });
      await userEvent.click(screen.getByText('log message 1'));
      expect(screen.getByText('Copy selection')).toBeInTheDocument();
      await userEvent.click(screen.getByText('Add as line contains filter'));

      await userEvent.click(screen.getByText('log message 1'));
      expect(screen.getByText('Copy selection')).toBeInTheDocument();
      await userEvent.click(screen.getByText('Add as line does not contain filter'));

      expect(onClickFilterOutString).toHaveBeenCalledTimes(1);
      expect(onClickFilterString).toHaveBeenCalledTimes(1);
    });
    describe('Interacting with log details', () => {
      it('Allows text selection even if the popover menu is not available', async () => {
        setup({
          onClickFilterOutString: undefined,
          onClickFilterString: undefined,
        });
        await userEvent.click(screen.getByText('log message 1'));
        expect(screen.queryByText('Copy selection')).not.toBeInTheDocument();
        expect(screen.queryByText(/details/)).not.toBeInTheDocument();
      });

      it('Displays Log Details if there is no text selection', async () => {
        jest.spyOn(document, 'getSelection').mockReturnValue(null);
        setup({
          onClickFilterOutString: undefined,
          onClickFilterString: undefined,
        });
        await userEvent.click(screen.getByText('log message 1'));
        expect(screen.queryByText('Copy selection')).not.toBeInTheDocument();
        expect(screen.getByText(FIELDS_LABEL)).toBeInTheDocument();
      });
    });
  });
  describe('Text search', () => {
    test('Supports text search', async () => {
      render(<LogList {...defaultProps} />);

      expect(screen.queryByPlaceholderText('Search in logs')).not.toBeInTheDocument();
      expect(screen.getByText('log message 1')).toBeInTheDocument();
      expect(screen.getByText('log message 2')).toBeInTheDocument();

      await userEvent.keyboard('{Control>}{f}{/Control}');

      expect(screen.getByPlaceholderText('Search in logs')).toBeInTheDocument();

      await userEvent.type(screen.getByPlaceholderText('Search in logs'), 'message 2');

      expect(screen.getByText('log message 1')).toBeInTheDocument();
      expect(screen.queryByText('log message 2')).not.toBeInTheDocument();
      expect(screen.getByText('message 2')).toBeInTheDocument();

      await userEvent.click(screen.getByLabelText('Filter matching logs'));

      expect(screen.queryByText('log message 1')).not.toBeInTheDocument();
      expect(screen.getByText('message 2')).toBeInTheDocument();

      await userEvent.keyboard('{Escape}');

      expect(screen.queryByPlaceholderText('Search in logs')).not.toBeInTheDocument();
    });

    test('Does not conflict with search words', async () => {
      logs = [
        createLogRow({ uid: '1' }),
        createLogRow({ uid: '2', entry: '(?i)some text', searchWords: ['some text'] }),
      ];

      render(<LogList {...defaultProps} logs={logs} />);

      expect(screen.queryByPlaceholderText('Search in logs')).not.toBeInTheDocument();
      expect(screen.getByText('log message 1')).toBeInTheDocument();
      expect(screen.getByText('some text')).toBeInTheDocument();

      await userEvent.keyboard('{Control>}{f}{/Control}');

      expect(screen.getByPlaceholderText('Search in logs')).toBeInTheDocument();

      await userEvent.type(screen.getByPlaceholderText('Search in logs'), '(?i)');

      expect(screen.getByText('log message 1')).toBeInTheDocument();
      expect(screen.getByText('(?i)')).toBeInTheDocument();
      expect(screen.getByText('some text')).toBeInTheDocument();

      await userEvent.clear(screen.getByPlaceholderText('Search in logs'));

      expect(screen.getByText('log message 1')).toBeInTheDocument();
      expect(screen.getByText('some text')).toBeInTheDocument();
    });
  });
  describe('Interactions', () => {
    beforeEach(() => {
      sessionStorage.clear();
      jest.mocked(reportInteraction).mockClear();
    });
    test('Reports interactions ', async () => {
      render(<LogList {...defaultProps} />);
      await screen.findByText('log message 1');
      expect(reportInteraction).toHaveBeenCalled();
    });
    test('Can disable interaction report ', async () => {
      render(<LogList {...defaultProps} noInteractions={true} />);
      await screen.findByText('log message 1');
      expect(reportInteraction).not.toHaveBeenCalled();
    });
  });
  describe('Field selector', () => {
    const logs = [
      createLogLine({ uid: '1', entry: 'log 1', labels: { service: 'frontend', level: 'info' } }),
      createLogLine({ uid: '2', entry: 'log 2', labels: { service: 'backend', level: 'error' } }),
    ];

    const dataFrames = [
      toDataFrame({
        fields: [
          { name: 'timestamp', type: FieldType.time, values: [1, 2] },
          { name: 'body', type: FieldType.string, values: ['log 1', 'log 2'] },
          {
            name: 'labels',
            type: FieldType.other,
            values: [
              { service: 'frontend', level: 'info' },
              { service: 'backend', level: 'error' },
            ],
          },
        ],
      }),
    ];

    const extraProps = {
      onClickShowField: jest.fn(),
      onClickHideField: jest.fn(),
      setDisplayedFields: jest.fn(),
      logs,
      dataFrames,
    };

    test('Does not display the field selector if not enabled', async () => {
      render(<LogList {...defaultProps} {...extraProps} showFieldSelector={false} />);

      expect(screen.queryByPlaceholderText('Search fields by name')).not.toBeInTheDocument();
      expect(screen.queryByText('Fields')).not.toBeInTheDocument();
    });

    test('Displays the field selector if enabled', async () => {
      render(<LogList {...defaultProps} {...extraProps} showFieldSelector />);

      expect(screen.getByPlaceholderText('Search fields by name')).toBeInTheDocument();
      expect(screen.getByText('Fields')).toBeInTheDocument();
    });

    test('Toggles displayed fields on and off', async () => {
      // Disable OTel suggested fields so each label renders once in the selector.
      setBooleanFlags({ otelLogsFormatting: false });
      const { rerender } = render(<LogList {...defaultProps} {...extraProps} showFieldSelector />);

      await screen.findByText('log 1');
      await screen.findByText('log 2');

      await userEvent.click(screen.getByText('service'));

      expect(extraProps.onClickShowField).toHaveBeenCalledWith('service');

      rerender(<LogList {...defaultProps} displayedFields={['service']} {...extraProps} showFieldSelector />);

      expect(screen.getByText('frontend')).toBeInTheDocument();
      expect(screen.getByText('backend')).toBeInTheDocument();

      await userEvent.click(screen.getByText('service'));

      expect(extraProps.onClickHideField).toHaveBeenCalledWith('service');
    });

    test('Applies OTel default displayed fields and suggested fields', () => {
      setBooleanFlags({ otelLogsFormatting: true });

      const logs = [
        createLogRow({
          uid: '1',
          entry: 'log message 1',
          labels: { service: 'frontend', level: 'info', [OTEL_PROBE_FIELD]: '1', scope_name: 'test' },
        }),
      ];

      render(<LogList {...defaultProps} {...extraProps} showFieldSelector logs={logs} />);

      // Log line message
      expect(screen.getByText('log message 1')).toBeInTheDocument();

      // Label (also rendered as a suggested field when OTel formatting is enabled)
      expect(screen.getAllByText('service').length).toBeGreaterThan(0);

      // Default displayed fields
      expect(screen.getByText('Log line')).toBeInTheDocument();
      expect(screen.getByText('Log attributes')).toBeInTheDocument();

      // Suggested field
      expect(screen.getByText('scope_name')).toBeInTheDocument();
    });

    test('Toggles show log level by clicking the Log Level checkbox in the field selector', async () => {
      const logsWithLevel = [
        createLogRow({
          uid: '1',
          logLevel: LogLevel.info,
          entry: 'log 1',
          labels: { service: 'frontend' },
        }),
        createLogRow({
          uid: '2',
          logLevel: LogLevel.debug,
          entry: 'log 2',
          labels: { service: 'backend' },
        }),
      ];

      render(
        <LogList
          {...defaultProps}
          {...extraProps}
          logs={logsWithLevel}
          displayedFields={['service']}
          showFieldSelector
          showControls={false}
          showLevel={true}
        />
      );

      await screen.findByText('frontend');
      expect(screen.getByText('backend')).toBeInTheDocument();

      // Log level is shown in the list (real LogListContext)
      expect(screen.getByText('info')).toBeInTheDocument();
      expect(screen.getByText('debug')).toBeInTheDocument();

      // Click the "Log Level" checkbox in the field selector to hide log level
      const logLevelCheckbox = screen.getByRole('checkbox', { name: 'Show log level' });
      expect(logLevelCheckbox).toBeChecked();
      await userEvent.click(logLevelCheckbox);

      // Level column is hidden
      expect(screen.queryByText('info')).not.toBeInTheDocument();
      expect(screen.queryByText('debug')).not.toBeInTheDocument();
      expect(logLevelCheckbox).not.toBeChecked();
      expect(screen.getByText('frontend')).toBeInTheDocument();
      expect(screen.getByText('backend')).toBeInTheDocument();

      // Click again to show log level (checkbox is now in Suggested section)
      const logLevelCheckboxAfter = screen.getByRole('checkbox', { name: 'Show log level' });
      await userEvent.click(logLevelCheckboxAfter);

      // Level is shown again (wait for list to re-render)
      expect(await screen.findByText('info')).toBeInTheDocument();
      expect(screen.getByText('debug')).toBeInTheDocument();
      expect(screen.getByRole('checkbox', { name: 'Show log level' })).toBeChecked();
    });
  });

  describe('Log details', () => {
    test('Supports showing log details', async () => {
      setBooleanFlags({ otelLogsFormatting: true });
      jest.spyOn(store, 'get').mockImplementation((option: string) => {
        if (option === 'storage-key.detailsMode') {
          return 'sidebar';
        }
        return undefined;
      });
      const onClickFilterLabel = jest.fn();
      const onClickFilterOutLabel = jest.fn();
      const onClickShowField = jest.fn();

      render(
        <LogList
          {...defaultProps}
          enableLogDetails={true}
          onClickFilterLabel={onClickFilterLabel}
          onClickFilterOutLabel={onClickFilterOutLabel}
          onClickShowField={onClickShowField}
          logOptionsStorageKey="storage-key"
        />
      );

      await userEvent.click(screen.getByText('log message 1'));
      await screen.findByText(FIELDS_LABEL);

      expect(screen.getByText('name_of_the_label')).toBeInTheDocument();
      expect(screen.getByText('value of the label')).toBeInTheDocument();

      await userEvent.click(screen.getByLabelText('Filter for value in query A'));
      expect(onClickFilterLabel).toHaveBeenCalledTimes(1);

      await userEvent.click(screen.getByLabelText('Filter out value in query A'));
      expect(onClickFilterOutLabel).toHaveBeenCalledTimes(1);

      await userEvent.click(screen.getByLabelText('Show this field instead of the message'));
      expect(onClickShowField).toHaveBeenCalledTimes(1);

      await userEvent.click(screen.getByLabelText('Close log details sidebar'));

      expect(screen.queryByText('Fields')).not.toBeInTheDocument();
      expect(screen.queryByLabelText('Close log details sidebar')).not.toBeInTheDocument();
    });

    test('Supports showing inline log details', async () => {
      setBooleanFlags({ otelLogsFormatting: true });
      jest.spyOn(store, 'get').mockImplementation((option: string) => {
        if (option === 'storage-key.detailsMode') {
          return 'inline';
        }
        return undefined;
      });
      const onClickFilterLabel = jest.fn();
      const onClickFilterOutLabel = jest.fn();
      const onClickShowField = jest.fn();

      render(
        <LogList
          {...defaultProps}
          enableLogDetails={true}
          onClickFilterLabel={onClickFilterLabel}
          onClickFilterOutLabel={onClickFilterOutLabel}
          onClickShowField={onClickShowField}
          logOptionsStorageKey="storage-key"
        />
      );

      await userEvent.click(screen.getByText('log message 1'));
      await screen.findByText(FIELDS_LABEL);

      expect(screen.getByText('name_of_the_label')).toBeInTheDocument();
      expect(screen.getByText('value of the label')).toBeInTheDocument();

      await userEvent.click(screen.getByLabelText('Filter for value in query A'));
      expect(onClickFilterLabel).toHaveBeenCalledTimes(1);

      await userEvent.click(screen.getByLabelText('Filter out value in query A'));
      expect(onClickFilterOutLabel).toHaveBeenCalledTimes(1);

      await userEvent.click(screen.getByLabelText('Show this field instead of the message'));
      expect(onClickShowField).toHaveBeenCalledTimes(1);

      await userEvent.click(screen.getByLabelText('Close details for this log'));

      expect(screen.queryByText('Fields')).not.toBeInTheDocument();
      expect(screen.queryByLabelText('Close details for this log')).not.toBeInTheDocument();
    });

    test('Allows people to select text without opening log details', async () => {
      const spy = jest.spyOn(document, 'getSelection');
      spy.mockReturnValue({
        toString: () => 'selected log line',
        removeAllRanges: () => {},
        addRange: (range: Range) => {},
      } as Selection);

      render(<LogList {...defaultProps} enableLogDetails={true} />);

      await userEvent.click(screen.getByText('log message 1'));

      expect(screen.queryByText('name_of_the_label')).not.toBeInTheDocument();
      expect(screen.queryByText('value of the label')).not.toBeInTheDocument();
      expect(screen.queryByText('Fields')).not.toBeInTheDocument();
      expect(screen.queryByLabelText('Close log details sidebar')).not.toBeInTheDocument();

      spy.mockRestore();
    });

    test('Renders multiple log details', async () => {
      const user = userEvent.setup();
      const logs = [
        createLogLine({ uid: '1', logLevel: LogLevel.error, timeEpochMs: 1546297200000, entry: 'First log' }),
        createLogLine({ uid: '2', logLevel: LogLevel.error, timeEpochMs: 1546297200000, entry: 'Second log' }),
      ];

      render(<LogList {...defaultProps} enableLogDetails={true} logs={logs} detailsMode="sidebar" />);

      // Open details of 2 logs
      await userEvent.click(screen.getByText('First log'));
      await user.keyboard('{Control>}');
      await user.click(screen.getByText('Second log'));
      await user.keyboard('{/Control}');

      // 2 tabs
      expect(screen.queryAllByRole('tab')).toHaveLength(2);

      // Expand Log line section inside Details
      await userEvent.click(screen.getByText('Log line'));

      // Tab + log line in the list
      expect(screen.getAllByText('First log')).toHaveLength(2);
      // Tab + log line in the list + Log details (active tab)
      expect(screen.getAllByText('Second log')).toHaveLength(3);

      // Make first log active
      await userEvent.click(screen.queryAllByRole('tab')[1]);

      // Tab + log line in the list + Log details (active tab)
      expect(screen.getAllByText('First log')).toHaveLength(3);
      // Tab + log line in the list
      expect(screen.getAllByText('Second log')).toHaveLength(2);
    });

    test('Changes details focus when logs are added and removed', async () => {
      const user = userEvent.setup();
      const logs = [
        createLogLine({ uid: '1', logLevel: LogLevel.error, timeEpochMs: 1546297200000, entry: 'First log' }),
        createLogLine({ uid: '2', logLevel: LogLevel.error, timeEpochMs: 1546297200000, entry: 'Second log' }),
        createLogLine({ uid: '3', logLevel: LogLevel.error, timeEpochMs: 1546297200000, entry: 'Third log' }),
      ];

      render(<LogList {...defaultProps} enableLogDetails={true} logs={logs} detailsMode="sidebar" />);

      // No details shown
      expect(screen.queryByPlaceholderText('Search field names and values')).not.toBeInTheDocument();

      await userEvent.click(screen.getByText('First log'));

      // Details shown
      expect(screen.getByPlaceholderText('Search field names and values')).toBeInTheDocument();

      // No tabs, only one details displayed
      expect(screen.queryAllByRole('tab')).toHaveLength(0);

      await user.keyboard('{Control>}');
      await user.click(screen.getByText('Second log'));
      await user.keyboard('{/Control}');

      // 2 details displayed, Second log is the first tab
      expect(screen.queryAllByRole('tab')).toHaveLength(2);
      expect(screen.queryAllByRole('tab')[0]).toHaveTextContent('Second log');

      await user.keyboard('{Control>}');
      await user.click(screen.getByText('Third log'));
      await user.keyboard('{/Control}');

      // 3 details displayed, Second log is the first tab
      expect(screen.queryAllByRole('tab')).toHaveLength(3);
      expect(screen.queryAllByRole('tab')[0]).toHaveTextContent('Third log');

      await userEvent.click(screen.getAllByText('Third log')[1]);

      // 2 details displayed, Second log is the first tab
      expect(screen.queryAllByRole('tab')).toHaveLength(2);
      expect(screen.queryAllByRole('tab')[0]).toHaveTextContent('Second log');

      await userEvent.click(screen.getAllByText('Second log')[1]);

      // No tabs, only one details displayed
      expect(screen.queryAllByRole('tab')).toHaveLength(0);

      await userEvent.click(screen.getByText('First log'));

      // No details shown
      expect(screen.queryByPlaceholderText('Search field names and values')).not.toBeInTheDocument();
    });
  });
});
