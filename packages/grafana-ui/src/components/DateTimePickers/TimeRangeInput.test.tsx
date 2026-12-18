import { render, screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';

import { dateTime, type TimeRange } from '@grafana/data';
import { selectors } from '@grafana/e2e-selectors';

import { TimeRangeInput } from './TimeRangeInput';

describe('TimeRangeInput', () => {
  // TODO: This test is evergreen - the check that we haven't accidentally closed
  // the picker still passes without the appropriate fix
  // Seems to be related to jest-dom and how it handles clicking outside the node etc.
  it('handles selecting dates over multiple months', async () => {
    const user = userEvent.setup();
    const from = dateTime('2024-01-01T00:00:00Z');
    const to = dateTime('2024-01-01T00:00:00Z');
    const onChange = jest.fn();

    render(
      <TimeRangeInput
        timeZone="utc"
        onChange={(payload) => {
          const { from, to } = payload;
          onChange({ from: from.toISOString(), to: to.toISOString() });
        }}
        value={{
          from,
          to,
          raw: {
            from,
            to,
          },
        }}
      />
    );

    // TimeRangeInput renders as a button that looks like an input -
    // the only one we can see at the start is the button to open the picker
    await user.click(screen.getByRole('button'));

    const [firstOpenCalendarButton] = await screen.findAllByRole('button', { name: /open calendar/i });
    await user.click(firstOpenCalendarButton);

    // Select two dates that are on different "screens" of the calendar picker - this is where the bug would occur
    await user.click(await screen.findByLabelText(/january 1, 2024/i));
    await user.click(await screen.findByLabelText(/next month/i));
    await user.click(await screen.findByLabelText(/february 28, 2024/i));

    await user.click(await screen.findByText(/apply time range/i));

    expect(onChange).toHaveBeenCalledWith({
      from: '2024-01-01T00:00:00.000Z',
      to: '2024-02-28T23:59:59.000Z',
    });
  });

  describe('data attributes', () => {
    const from = dateTime('2024-01-01T00:00:00Z');
    const to = dateTime('2024-01-02T00:00:00Z');
    const value: TimeRange = { from, to, raw: { from, to } };

    it('forwards data attributes to the root element only', async () => {
      const user = userEvent.setup();
      const { container } = render(
        <TimeRangeInput value={value} onChange={jest.fn()} data-analytics-id="time_range" data-analytics-position="2" />
      );

      const root = container.firstElementChild;
      const button = screen.getByRole('button');
      expect(root).toHaveAttribute('data-analytics-id', 'time_range');
      expect(root).toHaveAttribute('data-analytics-position', '2');
      expect(root).toContainElement(button);
      expect(button).not.toHaveAttribute('data-analytics-id');
      expect(container.querySelectorAll('[data-analytics-id]')).toHaveLength(1);
      expect(container.querySelectorAll('[data-analytics-position]')).toHaveLength(1);

      // The open picker renders inside the root, and none of it is tagged.
      await user.click(button);
      expect(root).toContainElement(await screen.findByRole('button', { name: /apply time range/i }));
      expect(root).toHaveAttribute('data-analytics-id', 'time_range');
      expect(root).toHaveAttribute('data-analytics-position', '2');
      expect(document.querySelectorAll('[data-analytics-id]')).toHaveLength(1);
      expect(document.querySelectorAll('[data-analytics-position]')).toHaveLength(1);
    });

    it('puts a passed data-testid on the root element and keeps the E2E test id on the button', () => {
      const { container } = render(<TimeRangeInput value={value} onChange={jest.fn()} data-testid="custom" />);

      expect(container.firstElementChild).toHaveAttribute('data-testid', 'custom');
      expect(screen.getByRole('button')).toHaveAttribute('data-testid', selectors.components.TimePicker.openButton);
    });

    it('does not forward props that are not data attributes to the root element', () => {
      const spreadProps = { title: 'Spread title', 'data-analytics-id': 'time_range' };
      const { container } = render(<TimeRangeInput value={value} onChange={jest.fn()} {...spreadProps} />);

      expect(container.firstElementChild).toHaveAttribute('data-analytics-id', 'time_range');
      expect(container.querySelector('[title="Spread title"]')).not.toBeInTheDocument();
    });
  });
});
