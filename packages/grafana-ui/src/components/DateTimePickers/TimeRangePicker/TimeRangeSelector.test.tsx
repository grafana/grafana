import { render, screen, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';

import { rangeUtil } from '@grafana/data';
import { selectors } from '@grafana/e2e-selectors';

import { TimeRangeSelector, type TimeRangeSelectorProps } from '../../../unstable';

describe('TimeRangeSelector', () => {
  it.each([
    { name: 'default', quickOptions: undefined, label: 'Last 5 minutes', from: 'now-5m' },
    {
      name: 'custom',
      quickOptions: [{ display: 'Last 17 minutes', from: 'now-17m', to: 'now' }],
      label: 'Last 17 minutes',
      from: 'now-17m',
    },
  ])('selects $name quick ranges', async ({ quickOptions, label, from }) => {
    const onChange = jest.fn();
    const props: TimeRangeSelectorProps = {
      value: rangeUtil.convertRawToRange({ from: 'now-6h', to: 'now' }),
      onChange,
      onChangeTimeZone: jest.fn(),
      quickOptions,
    };
    render(<TimeRangeSelector {...props} />);
    const ranges = screen.getByRole('presentation');
    await userEvent.click(within(ranges).getByText(label));
    expect(onChange).toHaveBeenCalledWith(expect.objectContaining({ raw: { from, to: 'now' } }));
    if (quickOptions) {
      expect(screen.queryByText('Last 5 minutes')).not.toBeInTheDocument();
    }
  });

  it.each([
    { layout: 'full-screen', widthOverride: 1600 },
    { layout: 'narrow', widthOverride: 640 },
    { layout: 'tabbed', widthOverride: 640, compactDesign: 'tabs' as const },
  ])(
    'can hide clipboard actions in the $layout layout without hiding Apply',
    async ({ widthOverride, compactDesign }) => {
      const raw = { from: 'now-6h', to: 'now' };
      const onChange = jest.fn();
      const props = {
        value: rangeUtil.convertRawToRange(raw),
        onChange,
        onChangeTimeZone: jest.fn(),
        hideQuickRanges: true,
        widthOverride,
        compactDesign,
      };
      const { copyTimeRange, pasteTimeRange } = selectors.components.TimePicker;
      const { rerender } = render(<TimeRangeSelector {...props} />);
      expect(screen.getByTestId(copyTimeRange)).toBeVisible();
      expect(screen.getByTestId(pasteTimeRange)).toBeVisible();

      const restrictedProps = { ...props, showClipboardActions: false };
      rerender(<TimeRangeSelector {...restrictedProps} />);
      expect(screen.queryByTestId(copyTimeRange)).not.toBeInTheDocument();
      expect(screen.queryByTestId(pasteTimeRange)).not.toBeInTheDocument();

      await userEvent.click(screen.getByRole('button', { name: 'Apply time range' }));
      expect(onChange).toHaveBeenCalledWith(expect.objectContaining({ raw }));
    }
  );
});
