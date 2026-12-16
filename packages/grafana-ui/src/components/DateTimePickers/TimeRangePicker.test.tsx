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

  it('forwards data attributes to the root element only', async () => {
    const { container } = render(
      <TimeRangePicker
        onChangeTimeZone={() => {}}
        onChange={() => {}}
        value={value}
        onMoveBackward={() => {}}
        onMoveForward={() => {}}
        onZoom={() => {}}
        data-analytics-id="time_range"
        data-analytics-position="2"
      />
    );

    const root = container.firstElementChild;
    const openButton = screen.getByTestId(selectors.openButton);
    expect(root).toHaveAttribute('data-analytics-id', 'time_range');
    expect(root).toHaveAttribute('data-analytics-position', '2');
    // The root wraps the move backward, open, move forward and zoom out buttons, and none of them is tagged.
    for (const testId of [
      selectors.moveBackwardButton,
      selectors.openButton,
      selectors.moveForwardButton,
      selectors.zoomOut,
    ]) {
      const button = screen.getByTestId(testId);
      expect(root).toContainElement(button);
      expect(button).not.toHaveAttribute('data-analytics-id');
    }
    expect(document.querySelectorAll('[data-analytics-id]')).toHaveLength(1);
    expect(document.querySelectorAll('[data-analytics-position]')).toHaveLength(1);

    // The open picker is portalled outside the root, and none of it is tagged.
    await userEvent.click(openButton);
    const overlay = screen.getByTestId(selectors.overlayContent);
    expect(root).not.toContainElement(overlay);
    expect(root).toHaveAttribute('data-analytics-id', 'time_range');
    expect(root).toHaveAttribute('data-analytics-position', '2');
    expect(overlay.querySelector('[data-analytics-id], [data-analytics-position]')).not.toBeInTheDocument();
    expect(document.querySelectorAll('[data-analytics-id]')).toHaveLength(1);
    expect(document.querySelectorAll('[data-analytics-position]')).toHaveLength(1);
  });

  it('puts a passed data-testid on the root element and keeps the E2E test id on the open button', () => {
    const { container } = render(
      <TimeRangePicker
        onChangeTimeZone={() => {}}
        onChange={() => {}}
        value={value}
        onMoveBackward={() => {}}
        onMoveForward={() => {}}
        onZoom={() => {}}
        data-testid="custom"
      />
    );

    expect(container.firstElementChild).toHaveAttribute('data-testid', 'custom');
    expect(screen.getByLabelText(/Time range selected/i)).toHaveAttribute('data-testid', selectors.openButton);
  });

  it('does not forward props that are not data attributes to the root element', () => {
    const spreadProps = { title: 'Spread title', 'data-analytics-id': 'time_range' };
    const { container } = render(
      <TimeRangePicker
        onChangeTimeZone={() => {}}
        onChange={() => {}}
        value={value}
        onMoveBackward={() => {}}
        onMoveForward={() => {}}
        onZoom={() => {}}
        {...spreadProps}
      />
    );

    expect(container.firstElementChild).toHaveAttribute('data-analytics-id', 'time_range');
    expect(container.querySelector('[title="Spread title"]')).not.toBeInTheDocument();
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

  it('renders time range with UTC timezone', () => {
    render(<TimePickerTooltip timeRange={timeRange} timeZone="utc" />);

    expect(screen.getByText(/2024-01-01 00:00:00/)).toBeInTheDocument();
    expect(screen.getByText('to')).toBeInTheDocument();
    expect(screen.getByText(/2024-01-02 00:00:00/)).toBeInTheDocument();
    expect(screen.getByText('UTC, GMT')).toBeInTheDocument();
  });

  it('shows the exact endpoints of a long range without adding zero fractions', () => {
    const range = makeTimeRange('2024-01-01T00:00:00.433Z', '2024-01-02T00:00:00Z');
    render(<TimePickerTooltip timeRange={range} timeZone="utc" />);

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
