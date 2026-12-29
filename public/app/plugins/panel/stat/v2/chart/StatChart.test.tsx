import { render, screen } from '@testing-library/react';

import { type FieldSparkline, FieldType } from '@grafana/data';

import { StatChart, type StatChartProps } from './StatChart';

const sparkline: FieldSparkline = {
  x: { name: 'time', type: FieldType.time, values: [1000, 2000, 3000, 4000], config: {} },
  y: { name: 'value', type: FieldType.number, values: [12, 40, 8, 25], config: {} },
};

function setup(overrides?: Partial<StatChartProps>) {
  return render(
    <StatChart
      sparkline={sparkline}
      width={200}
      height={80}
      color="#73BF69"
      areaColor="#73BF69"
      areaOpacity={0.35}
      showArea
      showAxes={false}
      {...overrides}
    />
  );
}

describe('StatChart', () => {
  it('renders a chart', () => {
    const { container } = setup();

    expect(screen.getByTestId('stat-chart')).toBeInTheDocument();
    expect(container.querySelector('.uplot')).toBeInTheDocument();
  });

  it('has no box, background or border', () => {
    setup();

    const styles = getComputedStyle(screen.getByTestId('stat-chart'));
    expect(styles.border === '' || styles.border === 'none').toBe(true);
    expect(styles.boxShadow === '' || styles.boxShadow === 'none').toBe(true);
    expect(styles.background === '' || styles.background === 'none').toBe(true);
  });

  it('labels the first and last time under a large chart', () => {
    setup({ showAxes: true, timeZone: 'utc' });

    expect(screen.getAllByText(/^Jan 1/)).toHaveLength(2);
  });

  it('drops the time labels when the chart is too narrow for both', () => {
    setup({ showAxes: true, timeZone: 'utc', width: 60 });

    expect(screen.queryByText(/^Jan 1/)).not.toBeInTheDocument();
    expect(screen.getByTestId('stat-chart')).toBeInTheDocument();
  });

  it('has no time labels without axes', () => {
    setup({ showAxes: false, timeZone: 'utc' });

    expect(screen.queryByText(/^Jan 1/)).not.toBeInTheDocument();
  });

  it('renders nothing with fewer than two values', () => {
    setup({ sparkline: { ...sparkline, y: { ...sparkline.y, values: [1] }, x: { ...sparkline.x!, values: [1000] } } });

    expect(screen.queryByTestId('stat-chart')).not.toBeInTheDocument();
  });

  it('renders nothing without room', () => {
    setup({ width: 0 });

    expect(screen.queryByTestId('stat-chart')).not.toBeInTheDocument();
  });
});
