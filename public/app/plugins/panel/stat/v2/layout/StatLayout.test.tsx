import { render, screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';

import { type DisplayValue } from '@grafana/data';

import { getChartPlacement, StatLayout, type StatLayoutProps } from './StatLayout';

const value: DisplayValue = { text: '4.82', suffix: ' M', numeric: 4.82, title: 'Requests' };

function setup(overrides?: Partial<StatLayoutProps>) {
  return render(<StatLayout value={value} size="small" format="wide" width={256} height={88} {...overrides} />);
}

describe('StatLayout', () => {
  it('renders the label above the stat, then the unit', () => {
    setup();

    const label = screen.getByText('Requests');
    const stat = screen.getByText('4.82');

    expect(label.compareDocumentPosition(stat) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
    expect(screen.getByText('M')).toBeInTheDocument();
  });

  it('omits the label when the value has no title', () => {
    setup({ value: { text: '4.82', numeric: 4.82 } });

    expect(screen.queryByText('Requests')).not.toBeInTheDocument();
    expect(screen.getByText('4.82')).toBeInTheDocument();
  });

  it('applies the type table for the size', () => {
    setup({ size: 'large' });

    const statStyles = getComputedStyle(screen.getByText('4.82').parentElement!);
    expect(statStyles.fontSize).toBe('56px');
    expect(statStyles.fontWeight).toBe('200');
    expect(statStyles.fontFamily).toContain('Inter Tight');
  });

  it('left-aligns text', () => {
    const { container } = setup();

    expect(getComputedStyle(container.firstElementChild!).textAlign).toBe('left');
  });

  it('exposes the layout format', () => {
    const { container } = setup({ size: 'medium', format: 'tall' });

    expect(container.firstElementChild).toHaveAttribute('data-layout', 'tall');
  });

  it('renders the comparison slot', () => {
    setup({ comparison: <span>comparison</span> });

    expect(screen.getByText('comparison')).toBeInTheDocument();
  });

  describe('comparison', () => {
    it('sits top right beside the label on small', () => {
      setup({ size: 'small', comparison: <span>comparison</span> });

      const label = screen.getByText('Requests');
      const comparison = screen.getByText('comparison');
      const stat = screen.getByText('4.82');

      expect(label.parentElement).toBe(comparison.parentElement);
      expect(comparison.compareDocumentPosition(stat) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
    });

    it.each(['medium', 'large'] as const)('sits below the stat on %s', (size) => {
      setup({ size, comparison: <span>comparison</span> });

      const comparison = screen.getByText('comparison');
      const stat = screen.getByText('4.82');

      expect(stat.compareDocumentPosition(comparison) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
    });
  });

  describe('getChartPlacement', () => {
    it.each([
      ['small', 'wide', 'backdrop'],
      ['medium', 'wide', 'backdrop'],
      ['large', 'wide', 'beside'],
      ['medium', 'tall', 'below-bleed'],
      ['large', 'tall', 'below'],
    ] as const)('%s %s places the chart as %s', (size, format, placement) => {
      expect(getChartPlacement(size, format)).toBe(placement);
    });
  });

  describe('chart', () => {
    it('is inset by the smaller small-size padding', () => {
      const renderChart = jest.fn(() => <span>chart</span>);
      setup({ size: 'small', width: 256, height: 88, renderChart });

      expect(renderChart).toHaveBeenCalledWith(expect.objectContaining({ width: 256 - 24 }));
    });

    it('runs along the bottom, behind the text, inset by the padding, on small and medium wide', () => {
      const renderChart = jest.fn(() => <span>chart</span>);
      setup({ size: 'medium', format: 'wide', width: 256, height: 128, renderChart });

      expect(screen.getByText('chart')).toBeInTheDocument();
      expect(renderChart).toHaveBeenCalledWith({ placement: 'backdrop', width: 256 - 32, height: 64 });
    });

    it('gets the space beside the text on large wide', () => {
      const renderChart = jest.fn(() => <span>chart</span>);
      setup({ size: 'large', format: 'wide', width: 528, height: 176, renderChart });

      // 16px padding on each side, then the gap to the text. The text measures 0 in jsdom.
      expect(renderChart).toHaveBeenCalledWith({ placement: 'beside', width: 528 - 32 - 8, height: 176 - 32 });
    });

    it('runs along the bottom, inset by the padding, on medium tall', () => {
      const renderChart = jest.fn(() => <span>chart</span>);
      setup({ size: 'medium', format: 'tall', width: 256, height: 260, renderChart });

      expect(renderChart).toHaveBeenCalledWith({ placement: 'below-bleed', width: 256 - 32, height: 260 - 16 - 8 });
    });

    it('is padded below the stat on large tall', () => {
      const renderChart = jest.fn(() => <span>chart</span>);
      setup({ size: 'large', format: 'tall', width: 256, height: 360, renderChart });

      expect(renderChart).toHaveBeenCalledWith({ placement: 'below', width: 256 - 32, height: 360 - 32 - 8 });
    });

    it('is not rendered when there is too little room', () => {
      const renderChart = jest.fn(() => <span>chart</span>);
      setup({ size: 'large', width: 60, height: 176, renderChart });

      expect(renderChart).not.toHaveBeenCalled();
      expect(screen.queryByText('chart')).not.toBeInTheDocument();
    });
  });

  it('renders as a button and forwards clicks when onClick is set', async () => {
    const onClick = jest.fn();
    setup({ onClick });

    await userEvent.click(screen.getByRole('button'));

    expect(onClick).toHaveBeenCalledTimes(1);
  });

  it('is not a button without onClick', () => {
    setup();

    expect(screen.queryByRole('button')).not.toBeInTheDocument();
  });
});
