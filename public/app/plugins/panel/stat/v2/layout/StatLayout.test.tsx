import { render, screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';

import { type DisplayValue } from '@grafana/data';

import { StatLayout, type StatLayoutProps } from './StatLayout';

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

  describe('chart', () => {
    it('gets the space beside the text in the wide format', () => {
      const renderChart = jest.fn(() => <span>chart</span>);
      setup({ size: 'medium', format: 'wide', width: 528, height: 128, renderChart });

      expect(screen.getByText('chart')).toBeInTheDocument();
      // 16px padding on each side, then the gap to the text. The text measures 0 in jsdom.
      expect(renderChart).toHaveBeenCalledWith({ width: 528 - 32 - 8, height: 128 - 32 });
    });

    it('gets the space below the text in the tall format', () => {
      const renderChart = jest.fn(() => <span>chart</span>);
      setup({ size: 'medium', format: 'tall', width: 256, height: 260, renderChart });

      expect(renderChart).toHaveBeenCalledWith({ width: 256 - 32, height: 260 - 32 - 8 });
    });

    it('is not rendered when there is too little room', () => {
      const renderChart = jest.fn(() => <span>chart</span>);
      setup({ width: 60, height: 88, renderChart });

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
