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

  it('renders the comparison and chart slots', () => {
    setup({ comparison: <span>comparison</span>, chart: <span>chart</span> });

    expect(screen.getByText('comparison')).toBeInTheDocument();
    expect(screen.getByText('chart')).toBeInTheDocument();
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
