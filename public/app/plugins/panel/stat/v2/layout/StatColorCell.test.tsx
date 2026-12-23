import { render, screen } from '@testing-library/react';

import { StatColorCell, type StatColorCellProps } from './StatColorCell';

jest.mock('@grafana/ui/src/utils/measureText', () => ({
  ...jest.requireActual('@grafana/ui/src/utils/measureText'),
  measureText: (text: string, fontSize: number) => ({ width: text.length * fontSize * 0.625 }),
}));

function setup(props: Pick<StatColorCellProps, 'width' | 'height' | 'renderChart'>) {
  render(<StatColorCell title="cpu" badge="change" badgeText="12.5%" {...props} />);
}

describe('StatColorCell', () => {
  it.each([
    { width: 56, height: 45, transform: 'scale(0.85)' },
    { width: 200, height: 20, transform: 'scale(1.00)' },
    { width: 1000, height: 600, transform: 'scale(4.00)' },
    { width: 113, height: 50, transform: 'scale(1.15)', renderChart: () => 'chart' },
    { width: 43, height: 45, transform: 'scale(0.66)' },
    { width: 42, height: 45, transform: undefined },
  ])('fits the badge into $width x $height with $transform', ({ transform, ...props }) => {
    setup(props);

    const badge = screen.queryByText('change');
    expect(badge?.style.transform.replace(/[\d.]+/, (scale) => Number(scale).toFixed(2))).toBe(transform);
  });

  it.each([
    { width: 113, height: 144.5, box: { placement: 'backdrop', width: 89, height: 79 } },
    { width: 72, height: 44, box: { placement: 'backdrop', width: 48, height: 24 } },
    { width: 71, height: 44, box: undefined },
    { width: 72, height: 43, box: undefined },
  ])('gives the chart $box in $width x $height', ({ width, height, box }) => {
    const renderChart = jest.fn();
    setup({ width, height, renderChart });

    expect(renderChart.mock.calls[0]?.[0]).toEqual(box);
  });

  it('keeps the pointer and the focus on the cell, not on the badge or the chart', () => {
    setup({ width: 113, height: 144, renderChart: () => 'chart' });

    expect(screen.getByText('change').closest('[inert]')).toBeInTheDocument();
    expect(screen.getByText('chart').closest('[inert]')).toBeInTheDocument();
  });
});
