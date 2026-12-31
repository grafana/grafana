import { fireEvent, render, screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';

import { dateTime, dateTimeFormat, guessBrowserTimeZone, makeTimeRange, type TimeRange } from '@grafana/data';
import { selectors as e2eSelectors } from '@grafana/e2e-selectors';

import { TimeRangeProvider } from '../../graveyard/TimeRangeContext/TimeRangeContext';

import { TimePickerTooltip, TimeRangePicker } from './TimeRangePicker';

const selectors = e2eSelectors.components.TimePicker;

const from = dateTime('2019-12-17T07:48:27.433Z');
const to = dateTime('2019-12-18T07:48:27.433Z');

const value: TimeRange = {
  from,
  to,
  raw: { from, to },
};

const relativeValue: TimeRange = {
  from: from.subtract(1, 'hour'),
  to: to,
  raw: { from: 'now-1h', to: 'now' },
};

describe('TimePicker', () => {
  it.each([true, false])('shows the absolute range tooltip with hideText=%s', async (hideText) => {
    const user = userEvent.setup();
    render(
      <TimeRangePicker
        hideText={hideText}
        value={makeTimeRange('2024-01-01T00:00:00Z', '2024-01-02T00:00:00Z')}
        timeZone="utc"
        onChangeTimeZone={jest.fn()}
        onChange={jest.fn()}
        onMoveBackward={jest.fn()}
        onMoveForward={jest.fn()}
        onZoom={jest.fn()}
      />
    );

    await user.hover(screen.getByTestId(selectors.openButton));
    if (hideText) {
      expect(await screen.findByText(/2024-01-01 00:00:00/)).toBeInTheDocument();
      expect(screen.getByText(/2024-01-02 00:00:00/)).toBeInTheDocument();
    } else {
      expect(await screen.findByText('1 day')).toBeInTheDocument();
    }
  });

  it('renders buttons correctly', () => {
    render(
      <TimeRangePicker
        onChangeTimeZone={() => {}}
        onChange={(value) => {}}
        value={value}
        onMoveBackward={() => {}}
        onMoveForward={() => {}}
        onZoom={() => {}}
      />
    );

    expect(screen.getByLabelText(/Time range selected/i)).toBeInTheDocument();
  });

  it('renders move buttons with relative range', () => {
    render(
      <TimeRangePicker
        onChangeTimeZone={() => {}}
        onChange={(value) => {}}
        value={relativeValue}
        onMoveBackward={() => {}}
        onMoveForward={() => {}}
        onZoom={() => {}}
      />
    );

    expect(screen.getByLabelText(/Move time range backwards/i)).toBeInTheDocument();
    expect(screen.getByLabelText(/Move time range forwards/i)).toBeInTheDocument();
  });

  it('renders move buttons with absolute range', () => {
    render(
      <TimeRangePicker
        onChangeTimeZone={() => {}}
        onChange={(value) => {}}
        value={value}
        onMoveBackward={() => {}}
        onMoveForward={() => {}}
        onZoom={() => {}}
      />
    );

    expect(screen.getByLabelText(/Move time range backwards/i)).toBeInTheDocument();
    expect(screen.getByLabelText(/Move time range forwards/i)).toBeInTheDocument();
  });

  it.each([
    ['2024-01-01T00:00:00.100Z', '2024-01-01T00:00:00.200Z', '2024-01-01 00:00:00.100 to 2024-01-01 00:00:00.200'],
    ['2024-01-01T00:00:00.000Z', '2024-01-01T00:00:01.000Z', '2024-01-01 00:00:00 to 2024-01-01 00:00:01'],
    ['2024-01-01T00:00:00.100Z', '2024-01-01T00:01:00.100Z', '2024-01-01 00:00:00 to 2024-01-01 00:01:00'],
  ])(
    'labels the absolute range %s to %s with milliseconds only when present in a sub-minute range',
    (rawFrom, rawTo, label) => {
      render(
        <TimeRangePicker
          onChangeTimeZone={() => {}}
          onChange={() => {}}
          value={makeTimeRange(rawFrom, rawTo)}
          timeZone="utc"
          onMoveBackward={() => {}}
          onMoveForward={() => {}}
          onZoom={() => {}}
        />
      );

      expect(screen.getByTestId(selectors.openButton)).toHaveTextContent(label);
    }
  );

  it('switches overlay content visibility when toolbar button is clicked twice', async () => {
    render(
      <TimeRangePicker
        onChangeTimeZone={() => {}}
        onChange={(value) => {}}
        value={value}
        onMoveBackward={() => {}}
        onMoveForward={() => {}}
        onZoom={() => {}}
      />
    );

    const openButton = screen.getByTestId(selectors.openButton);
    const overlayContent = screen.queryByTestId(selectors.overlayContent);

    expect(overlayContent).not.toBeInTheDocument();
    await userEvent.click(openButton);
    expect(screen.getByTestId(selectors.overlayContent)).toBeInTheDocument();
    await userEvent.click(openButton);
    expect(overlayContent).not.toBeInTheDocument();
  });

  it('renders the open overlay outside the control and fixed to the viewport', async () => {
    render(
      <TimeRangePicker
        onChangeTimeZone={() => {}}
        onChange={() => {}}
        value={value}
        onMoveBackward={() => {}}
        onMoveForward={() => {}}
        onZoom={() => {}}
      />
    );

    const openButton = screen.getByTestId(selectors.openButton);
    const control = openButton.closest('.button-group');
    if (!control) {
      throw new Error('time picker control not found');
    }

    await userEvent.click(openButton);

    const overlay = screen.getByTestId(selectors.overlayContent);
    // Outside the control, so an overflow ancestor can't clip it.
    expect(control.contains(overlay)).toBe(false);
    const dialog = overlay.querySelector<HTMLElement>('[role="dialog"]');
    expect(dialog).toHaveStyle({ position: 'fixed' });
    // A transform would misplace the fixed time zone Select menu inside.
    expect(dialog?.style.transform).toBe('');
    // Toasts portal at zIndex.portal (1061) and must stay above the panel.
    expect(overlay.parentElement).toHaveStyle({ zIndex: '1060' });
  });

  it('closes when the backdrop is clicked', async () => {
    render(
      <TimeRangePicker
        onChangeTimeZone={() => {}}
        onChange={() => {}}
        value={value}
        onMoveBackward={() => {}}
        onMoveForward={() => {}}
        onZoom={() => {}}
      />
    );

    await userEvent.click(screen.getByTestId(selectors.openButton));
    const overlay = screen.getByTestId(selectors.overlayContent);
    const backdrop = overlay.querySelector('[role="presentation"]');
    if (!backdrop) {
      throw new Error('backdrop not found');
    }

    // jsdom has no PointerEvent, so react-aria listens for mouse events, which userEvent.click skips here.
    // eslint-disable-next-line testing-library/prefer-user-event
    fireEvent.mouseDown(backdrop);
    // eslint-disable-next-line testing-library/prefer-user-event
    fireEvent.mouseUp(backdrop);

    expect(screen.queryByTestId(selectors.overlayContent)).not.toBeInTheDocument();
  });

  it('shows the "change time settings" footer by default', async () => {
    render(
      <TimeRangePicker
        onChangeTimeZone={() => {}}
        onChange={() => {}}
        value={value}
        timeZone="utc"
        onMoveBackward={() => {}}
        onMoveForward={() => {}}
        onZoom={() => {}}
      />
    );

    await userEvent.click(screen.getByTestId(selectors.openButton));

    expect(screen.getByTestId(e2eSelectors.components.TimeZonePicker.changeTimeSettingsButton)).toBeInTheDocument();
  });

  it('hides the "change time settings" footer when hideTimeZone is set, without affecting the from/to fields', async () => {
    render(
      <TimeRangePicker
        onChangeTimeZone={() => {}}
        onChange={() => {}}
        value={value}
        timeZone="utc"
        hideTimeZone
        onMoveBackward={() => {}}
        onMoveForward={() => {}}
        onZoom={() => {}}
      />
    );

    await userEvent.click(screen.getByTestId(selectors.openButton));

    expect(
      screen.queryByTestId(e2eSelectors.components.TimeZonePicker.changeTimeSettingsButton)
    ).not.toBeInTheDocument();
    expect(screen.getByTestId(selectors.fromField)).toHaveValue(
      dateTimeFormat(value.raw.from, { timeZone: 'utc', defaultWithMS: true })
    );
    expect(screen.getByTestId(selectors.toField)).toHaveValue(
      dateTimeFormat(value.raw.to, { timeZone: 'utc', defaultWithMS: true })
    );
  });

  // TODO: Delete this test when TimeRangeProvider is removed.
  it('shows a sync button if two are rendered inside a TimeRangeProvider', async () => {
    const onChange1 = jest.fn();
    const onChange2 = jest.fn();
    const value1 = makeTimeRange('2024-01-01T00:00:00Z', '2024-01-01T01:00:00Z');
    const value2 = makeTimeRange('2024-01-01T00:00:00Z', '2024-01-01T02:00:00Z');

    render(
      <TimeRangeProvider>
        <TimeRangePicker
          onChangeTimeZone={() => {}}
          onChange={onChange1}
          value={value1}
          onMoveBackward={() => {}}
          onMoveForward={() => {}}
          onZoom={() => {}}
        />
        <TimeRangePicker
          onChangeTimeZone={() => {}}
          onChange={onChange2}
          value={value2}
          onMoveBackward={() => {}}
          onMoveForward={() => {}}
          onZoom={() => {}}
        />
      </TimeRangeProvider>
    );

    const syncButtons = screen.getAllByLabelText('Sync times');
    expect(syncButtons.length).toBe(2);
    await userEvent.click(syncButtons[0]);
    expect(onChange2).toBeCalledWith(value1);
    const unsyncButtons = screen.getAllByLabelText('Unsync times');
    expect(unsyncButtons.length).toBe(2);
  });
});

it('does not submit wrapping forms', async () => {
  const onSubmit = jest.fn();
  render(
    <form onSubmit={onSubmit}>
      <TimeRangePicker
        onChangeTimeZone={() => {}}
        onChange={(value) => {}}
        value={value}
        onMoveBackward={() => {}}
        onMoveForward={() => {}}
        onZoom={() => {}}
      />
    </form>
  );

  const buttons = screen.getAllByRole('button');

  for (const button of buttons) {
    await userEvent.click(button);
  }

  expect(onSubmit).not.toHaveBeenCalled();
});

it('shows t - in zoom out tooltip', async () => {
  render(
    <TimeRangePicker
      onChangeTimeZone={() => {}}
      onChange={(value) => {}}
      value={value}
      onMoveBackward={() => {}}
      onMoveForward={() => {}}
      onZoom={() => {}}
    />
  );

  const zoomButton = screen.getByLabelText('Zoom out time range');
  await userEvent.hover(zoomButton);

  expect(await screen.findByText(/t -/)).toBeInTheDocument();
});

describe('TimePickerTooltip', () => {
  beforeAll(() => {
    const mockIntl = {
      resolvedOptions: () => ({
        timeZone: 'America/New_York',
      }),
    };

    jest.spyOn(Intl, 'DateTimeFormat').mockImplementation(() => mockIntl as Intl.DateTimeFormat);

    // the browser timezone is cached process-wide and was already resolved (to jest's
    // Pacific/Easter TZ) before this mock was installed, so force a refresh through the mock
    guessBrowserTimeZone(true);
  });

  afterAll(() => {
    jest.restoreAllMocks();
    // re-resolve the real zone so the mocked America/New_York doesn't leak into later tests
    guessBrowserTimeZone(true);
  });

  const timeRange: TimeRange = {
    from: dateTime('2024-01-01T00:00:00Z'),
    to: dateTime('2024-01-02T00:00:00Z'),
    raw: {
      from: dateTime('2024-01-01T00:00:00Z'),
      to: dateTime('2024-01-02T00:00:00Z'),
    },
  };

  it.each([
    ['2024-01-01T00:00:00Z', '2024-01-01T00:00:00Z', '0 milliseconds'],
    ['2024-01-01T00:00:00Z', '2024-01-01T06:00:00Z', '6 hours'],
    ['2024-03-10T00:00:00-05:00', '2024-03-11T00:00:00-04:00', '23 hours'],
    ['2024-11-03T00:00:00-04:00', '2024-11-04T00:00:00-05:00', '1 day 1 hour'],
    ['2024-01-01T00:00:00Z', '2024-01-01T00:01:02.003Z', '1 minute 2 seconds 3 milliseconds'],
  ])('shows elapsed time from %s to %s as %s', (start, end, expected) => {
    const range = makeTimeRange(start, end);
    render(<TimePickerTooltip showDuration timeRange={range} timeZone="America/New_York" />);

    expect(screen.getByText(expected)).toBeInTheDocument();
  });

  it('keeps both timestamps for a reversed absolute range', () => {
    const range = makeTimeRange('2024-01-02T00:00:00Z', '2024-01-01T00:00:00Z');
    render(<TimePickerTooltip showDuration timeRange={range} timeZone="utc" />);

    expect(screen.getByText(/2024-01-02 00:00:00/)).toBeInTheDocument();
    expect(screen.getByText(/2024-01-01 00:00:00/)).toBeInTheDocument();
    expect(screen.getByText('to')).toBeInTheDocument();
  });

  it('shows both shifted panel timestamps by default', () => {
    const from = dateTime('2023-12-31T22:00:00Z');
    const to = dateTime('2024-01-01T22:00:00Z');
    render(<TimePickerTooltip timeRange={{ from, to, raw: { from, to } }} timeZone="utc" />);

    expect(screen.getByText(/2023-12-31 22:00:00/)).toBeInTheDocument();
    expect(screen.getByText(/2024-01-01 22:00:00/)).toBeInTheDocument();
    expect(screen.getByText('UTC, GMT')).toBeInTheDocument();
  });

  it('shows the duration and UTC timezone without absolute timestamps', () => {
    render(<TimePickerTooltip showDuration timeRange={timeRange} timeZone="utc" />);

    expect(screen.getByText('1 day')).toBeInTheDocument();
    expect(screen.queryByText(/2024-01-0[12]/)).not.toBeInTheDocument();
    expect(screen.queryByText('to')).not.toBeInTheDocument();
    expect(screen.getByText('UTC, GMT')).toBeInTheDocument();
  });

  it.each([
    { from: 'now-24h', to: 'now' },
    { from: timeRange.from, to: 'now' },
    { from: 'now-24h', to: timeRange.to },
  ])('shows resolved timestamps when either endpoint is relative ($from to $to)', (raw) => {
    render(<TimePickerTooltip showDuration timeRange={{ ...timeRange, raw }} timeZone="utc" />);

    expect(screen.getByText(/2024-01-01 00:00:00/)).toBeInTheDocument();
    expect(screen.getByText('to')).toBeInTheDocument();
    expect(screen.getByText(/2024-01-02 00:00:00/)).toBeInTheDocument();
    expect(screen.getByText('UTC, GMT')).toBeInTheDocument();
    expect(screen.queryByText('1 day')).not.toBeInTheDocument();
  });

  it('shows exact resolved endpoints without adding zero fractions', () => {
    const range = makeTimeRange('2024-01-01T00:00:00.433Z', '2024-01-02T00:00:00Z');
    range.raw.to = 'now';
    render(<TimePickerTooltip showDuration timeRange={range} timeZone="utc" />);

    expect(screen.getByText(/^2024-01-01 00:00:00\.433\s*2024-01-02 00:00:00$/)).toBeInTheDocument();
  });

  it('renders time range without timezone if timezone is not passed in', () => {
    render(<TimePickerTooltip timeRange={timeRange} />);
    expect(screen.queryByText(/United States, E[DS]T/)).not.toBeInTheDocument();
  });

  it('renders time range with browser timezone', () => {
    render(<TimePickerTooltip timeRange={timeRange} timeZone="browser" />);

    expect(screen.getByText('Browser Time')).toBeInTheDocument();
    expect(screen.getByText(/E[DS]T/)).toBeInTheDocument(); // this was mocked at the beginning, in beforeAll block. matches either daylight savings time or standard time
  });

  it('renders time range with specific timezone', () => {
    render(<TimePickerTooltip timeRange={timeRange} timeZone="Africa/Accra" />);

    expect(screen.getByText('Accra')).toBeInTheDocument();
    expect(screen.getByText('GMT')).toBeInTheDocument();
  });
});
