import userEvent from '@testing-library/user-event';
import { act, render, screen } from 'test/test-utils';

import { AppEvents, dateTime, getDefaultTimeRange, store, systemDateFormats } from '@grafana/data';
import { setTestFlags } from '@grafana/test-utils/unstable';
import { appEvents } from 'app/core/app_events';
import { appendToTimePickerHistory } from 'app/core/utils/timePickerHistory';

import { TimePickerWithHistory } from './TimePickerWithHistory';

describe('TimePickerWithHistory', () => {
  // In some of the tests we close and re-open the picker. When we do that we must re-find these inputs
  // as new elements will have been mounted
  const getFromField = () => screen.getByLabelText('From');
  const getToField = () => screen.getByLabelText('To');
  const getApplyButton = () => screen.getByRole('button', { name: 'Apply time range' });

  const LOCAL_STORAGE_KEY = 'grafana.dashboard.timepicker.history';

  const NEW_LOCAL_STORAGE = [
    { from: '2022-12-03T00:00:00.000Z', to: '2022-12-03T23:59:59.000Z' },
    { from: '2022-12-02T00:00:00.000Z', to: '2022-12-02T23:59:59.000Z' },
  ];

  const props = {
    timeZone: 'utc',
    onChange: () => {},
    onChangeTimeZone: () => {},
    onMoveBackward: () => {},
    onMoveForward: () => {},
    onZoom: () => {},
  };

  afterEach(() => {
    act(() => setTestFlags({}));
    window.localStorage.clear();
  });

  it.each([true, false])('reports invalid pasted ranges with hideHistory=%s', async (hideHistory) => {
    const user = userEvent.setup();
    await navigator.clipboard.writeText('invalid range');
    const onError = jest.spyOn(appEvents, 'emit');
    try {
      render(
        <TimePickerWithHistory
          value={getDefaultTimeRange()}
          {...props}
          hideHistory={hideHistory}
          widthOverride={1200}
        />
      );
      await user.click(screen.getByLabelText(/Time range selected/));
      await user.click(screen.getByTestId('data-testid TimePicker paste button'));
      expect(onError).toHaveBeenCalledWith(AppEvents.alertError, [
        'Invalid time range',
        'invalid range is not a valid time range',
      ]);
    } finally {
      onError.mockRestore();
    }
  });

  it.each([true, false])('uses tabbed compact design when rollout is %s', async (enabled) => {
    setTestFlags({ 'grafana.responsiveTimePickerTabs': enabled });
    render(<TimePickerWithHistory value={getDefaultTimeRange()} {...props} widthOverride={600} />);
    await userEvent.click(screen.getByLabelText(/Time range selected/));
    if (enabled) {
      expect(screen.getByRole('tab', { name: 'Relative' })).toHaveAttribute('aria-selected', 'true');
    } else {
      expect(screen.getByRole('button', { name: 'Absolute time range' })).toHaveAttribute('aria-expanded', 'false');
    }
  });

  it.each([true, false])('applies absolute ranges with blocked storage and hideHistory=%s', async (hideHistory) => {
    const storage = jest.spyOn(window, 'localStorage', 'get').mockImplementation(() => {
      throw new DOMException('Storage blocked by host', 'SecurityError');
    });
    try {
      const user = userEvent.setup();
      const onChange = jest.fn();
      const { unmount } = render(
        <TimePickerWithHistory
          value={getDefaultTimeRange()}
          {...props}
          onChange={onChange}
          hideHistory={hideHistory}
          widthOverride={1200}
        />
      );
      await user.click(screen.getByLabelText(/Time range selected/));
      await user.clear(getFromField());
      await user.type(getFromField(), '2022-12-01 00:00:00');
      await user.clear(getToField());
      await user.type(getToField(), '2022-12-02 00:00:00');
      await user.click(getApplyButton());
      expect(onChange.mock.calls[0][0].from.toISOString()).toBe('2022-12-01T00:00:00.000Z');
      await user.click(screen.getByLabelText(/Time range selected/));
      expect(getFromField()).toHaveValue('now-6h');
      const recentRange = screen.queryByRole('checkbox', { name: '2022-12-01 00:00:00 to 2022-12-02 00:00:00' });
      if (!hideHistory) {
        expect(recentRange).toBeInTheDocument();
      } else {
        expect(screen.queryByText('Recently used absolute ranges')).not.toBeInTheDocument();
        expect(recentRange).not.toBeInTheDocument();
      }
      unmount();
    } finally {
      store.delete(LOCAL_STORAGE_KEY);
      storage.mockRestore();
    }
  });

  it('Should load with no history', async () => {
    const timeRange = getDefaultTimeRange();
    render(<TimePickerWithHistory value={timeRange} {...props} />);
    await userEvent.click(screen.getByLabelText(/Time range selected/));

    expect(screen.getByText(/It looks like you haven't used this time picker before/i)).toBeInTheDocument();
  });

  it('Should load with valid time picker history only', async () => {
    // TimePickerWithHistory only accepts TimePickerHistoryItem objects, invalid history items should be ignored
    const BAD_LOCAL_STORAGE = [
      { from: '2022-12-03T00:00:00.000Z', to: '2022-12-03T23:59:59.000Z' }, // valid
      {
        from: '2022-12-01T00:00:00.000Z',
        to: '2022-12-01T23:59:59.000Z',
        raw: { from: '2022-12-01T00:00:00.000Z', to: '022-12-01T23:59:59.000Z' }, // Invalid, because it has raw property which doesn't match TimePickerHistoryItem
      },
      {}, // Invalid, because empty
      { from: null, to: null }, // Invalid, because both value are null
      { from: '2022-12-04T00:00:00.000Z', to: null }, // Invalid because one value is null
    ];
    window.localStorage.setItem(LOCAL_STORAGE_KEY, JSON.stringify(BAD_LOCAL_STORAGE));

    const timeRange = getDefaultTimeRange();
    render(<TimePickerWithHistory value={timeRange} {...props} />);
    await userEvent.click(screen.getByLabelText(/Time range selected/));

    expect(screen.getByText(/2022-12-03 00:00:00 to 2022-12-03 23:59:59/i)).toBeInTheDocument();
    expect(screen.queryByText(/2022-12-01 00:00:00 to 2022-12-01 23:59:59/i)).not.toBeInTheDocument();
    expect(screen.queryByText(/2022-12-04 00:00:00 to 2022-12-04 23:59:59/i)).not.toBeInTheDocument();
  });

  it('Should load with new TimePickerHistoryItem history', async () => {
    window.localStorage.setItem(LOCAL_STORAGE_KEY, JSON.stringify(NEW_LOCAL_STORAGE));

    const timeRange = getDefaultTimeRange();
    render(<TimePickerWithHistory value={timeRange} {...props} />);
    await userEvent.click(screen.getByLabelText(/Time range selected/));

    expect(screen.queryByText(/2022-12-03 00:00:00 to 2022-12-03 23:59:59/i)).toBeInTheDocument();
    expect(screen.queryByText(/2022-12-02 00:00:00 to 2022-12-02 23:59:59/i)).toBeInTheDocument();
  });

  it('updates the mounted picker when storage drops a write', async () => {
    window.localStorage.setItem(LOCAL_STORAGE_KEY, '[]');
    render(<TimePickerWithHistory value={getDefaultTimeRange()} {...props} />);
    const { from, to } = NEW_LOCAL_STORAGE[0];
    const write = jest.spyOn(store, 'set').mockImplementationOnce(() => {});
    try {
      act(() => appendToTimePickerHistory({ from: dateTime(from), to: dateTime(to) }));
      await userEvent.click(screen.getByLabelText(/Time range selected/));
      expect(screen.getByText(/2022-12-03 00:00:00 to 2022-12-03 23:59:59/i)).toBeInTheDocument();
      expect(store.get(LOCAL_STORAGE_KEY)).toBe('[]');
    } finally {
      write.mockRestore();
    }
  });

  it('shows an externally added range without remounting the picker', async () => {
    render(<TimePickerWithHistory value={getDefaultTimeRange()} {...props} />);
    const { from, to } = NEW_LOCAL_STORAGE[0];
    act(() => appendToTimePickerHistory({ from: dateTime(from), to: dateTime(to) }));

    await userEvent.click(screen.getByLabelText(/Time range selected/));
    expect(screen.getByText(/2022-12-03 00:00:00 to 2022-12-03 23:59:59/i)).toBeInTheDocument();
  });

  it('Saves changes into local storage without duplicates', async () => {
    const timeRange = getDefaultTimeRange();
    render(<TimePickerWithHistory value={timeRange} {...props} />);
    await userEvent.click(screen.getByLabelText(/Time range selected/));

    await clearAndType(getFromField(), '2022-12-03 00:00:00');
    await clearAndType(getToField(), '2022-12-03 23:59:59');
    await userEvent.click(getApplyButton());

    await userEvent.click(screen.getByLabelText(/Time range selected/));

    // Same range again!
    await clearAndType(getFromField(), '2022-12-03 00:00:00');
    await clearAndType(getToField(), '2022-12-03 23:59:59');
    await userEvent.click(getApplyButton());

    const newLsValue = JSON.parse(window.localStorage.getItem(LOCAL_STORAGE_KEY) ?? '[]');
    expect(newLsValue).toEqual([{ from: '2022-12-03T00:00:00.000Z', to: '2022-12-03T23:59:59.000Z' }]);
  });

  it('Should show 4 most recently used time ranges', async () => {
    const inputRanges: Array<[string, string]> = [
      ['2022-12-10 00:00:00', '2022-12-10 23:59:59'],
      ['2022-12-11 00:00:00', '2022-12-11 23:59:59'],
      ['2022-12-12 00:00:00', '2022-12-12 23:59:59'],
      ['2022-12-13 00:00:00', '2022-12-13 23:59:59'],
      ['2022-12-14 00:00:00', '2022-12-14 23:59:59'],
    ];

    const expectedLocalStorage = [
      { from: '2022-12-14T00:00:00.000Z', to: '2022-12-14T23:59:59.000Z' },
      { from: '2022-12-13T00:00:00.000Z', to: '2022-12-13T23:59:59.000Z' },
      { from: '2022-12-12T00:00:00.000Z', to: '2022-12-12T23:59:59.000Z' },
      { from: '2022-12-11T00:00:00.000Z', to: '2022-12-11T23:59:59.000Z' },
    ];

    const timeRange = getDefaultTimeRange();
    render(<TimePickerWithHistory value={timeRange} {...props} />);

    for (const [inputFrom, inputTo] of inputRanges) {
      await userEvent.click(screen.getByLabelText(/Time range selected/));
      await clearAndType(getFromField(), inputFrom);
      await clearAndType(getToField(), inputTo);

      await userEvent.click(getApplyButton());
    }

    const newLsValue = JSON.parse(window.localStorage.getItem(LOCAL_STORAGE_KEY) ?? '[]');
    expect(newLsValue).toEqual(expectedLocalStorage);
  });

  it('Should display handle timezones correctly', async () => {
    const timeRange = getDefaultTimeRange();
    render(<TimePickerWithHistory value={timeRange} {...props} {...{ timeZone: 'Asia/Tokyo' }} />);
    await userEvent.click(screen.getByLabelText(/Time range selected/));

    await clearAndType(getFromField(), '2022-12-10 00:00:00');
    await clearAndType(getToField(), '2022-12-10 23:59:59');
    await userEvent.click(getApplyButton());

    await userEvent.click(screen.getByLabelText(/Time range selected/));

    expect(screen.getByText(/2022-12-10 00:00:00 to 2022-12-10 23:59:59/i)).toBeInTheDocument();
  });

  it('Should display history correctly with custom time format', async () => {
    const timeRange = getDefaultTimeRange();

    const interval = {
      millisecond: 'HH:mm:ss.SSS',
      second: 'HH:mm:ss',
      minute: 'HH:mm',
      hour: 'DD-MM HH:mm',
      day: 'DD-MM',
      month: 'MM-YYYY',
      year: 'YYYY',
    };

    systemDateFormats.update({
      fullDate: 'DD-MM-YYYY HH:mm:ss',
      interval: interval,
      useBrowserLocale: false,
    });
    render(<TimePickerWithHistory value={timeRange} {...props} />);
    await userEvent.click(screen.getByLabelText(/Time range selected/));

    await clearAndType(getFromField(), '03-12-2022 00:00:00');
    await clearAndType(getToField(), '03-12-2022 23:59:59');
    await userEvent.click(getApplyButton());

    await userEvent.click(screen.getByLabelText(/Time range selected/));

    expect(screen.getByText(/03-12-2022 00:00:00 to 03-12-2022 23:59:59/i)).toBeInTheDocument();
  });
});

async function clearAndType(field: HTMLElement, text: string) {
  await userEvent.clear(field);
  return await userEvent.type(field, text);
}
