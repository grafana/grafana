import { render, screen, waitFor } from '@testing-library/react';

import { type DisplayValue } from '@grafana/data';

import { StatLayout, type ChartBox, type StatLayoutProps } from './StatLayout';

const value: DisplayValue = { text: '80.0', numeric: 80, title: 'Requests' };

let headHeight: number;

beforeEach(() => {
  headHeight = 70;
  jest.spyOn(window, 'getComputedStyle').mockImplementation((element) => {
    const isTextBlock = element.parentElement?.hasAttribute('data-layout');
    return { width: '120px', height: isTextBlock ? '100px' : `${headHeight}px` } as CSSStyleDeclaration;
  });
});

afterEach(() => {
  jest.restoreAllMocks();
});

function setup(overrides?: Partial<StatLayoutProps>) {
  const renderChart = jest.fn((box: ChartBox) => <span data-testid="chart">{box.height}</span>);
  render(
    <StatLayout
      value={value}
      size="medium"
      format="wide"
      width={256}
      height={128}
      renderChart={renderChart}
      {...overrides}
    />
  );
  return renderChart;
}

function chartBoxFor(height: number, size: 'small' | 'medium' = 'medium') {
  return setup({ height, size }).mock.lastCall?.[0];
}

describe('StatLayout backdrop chart', () => {
  it('stops below the stat, with a gap, when half the panel would run behind it', () => {
    expect(chartBoxFor(128)?.height).toBe(34);
  });

  it('stops below the stat on small too, with a tighter gap', () => {
    expect(chartBoxFor(100, 'small')).toBeUndefined();
    expect(chartBoxFor(140, 'small')?.height).toBe(54);
  });

  it('keeps half the panel height when the stat is clear of it', () => {
    expect(chartBoxFor(300)?.height).toBe(150);
  });
});

describe('StatLayout measurement', () => {
  it('never renders the chart at a size it has not measured yet', () => {
    const renderChart = setup({ height: 128 });

    expect(renderChart.mock.calls.map(([box]) => box.height)).toEqual([34]);
  });

  it('leaves the width of the text block free beside a chart', () => {
    const renderChart = setup({ size: 'large', width: 528, height: 176 });

    expect(renderChart.mock.lastCall?.[0]).toEqual({ placement: 'beside', width: 368, height: 144 });
  });

  it('leaves the height of the text block free above a chart', () => {
    const renderChart = setup({ size: 'large', format: 'tall', height: 360 });

    expect(renderChart.mock.lastCall?.[0]).toEqual({ placement: 'below', width: 224, height: 220 });
  });

  it('shrinks the chart when the text grows', async () => {
    setup({ height: 200 });
    expect(screen.getByTestId('chart')).toHaveTextContent('100');

    headHeight = 110;

    await waitFor(() => expect(screen.getByTestId('chart')).toHaveTextContent('66'));
  });

  it.each([
    { desc: 'one element with a chart', overrides: {}, observed: 1 },
    { desc: 'nothing without a chart', overrides: { renderChart: undefined }, observed: 0 },
  ])('observes $desc', ({ overrides, observed }) => {
    const observe = jest.spyOn(ResizeObserver.prototype, 'observe');

    setup(overrides);

    expect(screen.getByText('80.0')).toBeInTheDocument();
    expect(observe).toHaveBeenCalledTimes(observed);
  });
});
