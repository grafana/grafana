import { VizOrientation } from '@grafana/data';

import { getMinBandHeight, getSeriesLayout } from './seriesLayout';

describe('getMinBandHeight', () => {
  it('fits the padding, label, stat and badge of each size', () => {
    expect(getMinBandHeight('medium')).toBe(112);
    expect(getMinBandHeight('large')).toBe(140);
  });
});

describe('getSeriesLayout', () => {
  it('leaves a single series as the format asks', () => {
    expect(getSeriesLayout('medium', 'tall', 1)).toEqual({ orientation: VizOrientation.Vertical, format: 'tall' });
  });

  it('puts wide series in columns that wrap', () => {
    const layout = getSeriesLayout('medium', 'wide', 3);

    expect(layout).toMatchObject({ orientation: VizOrientation.Vertical, format: 'wide', wrap: true });
    expect(layout.minWidth).toBeGreaterThan(0);
  });

  it('lets columns that only show a name get much shorter', () => {
    expect(getSeriesLayout('small', 'wide', 7).minHeight).toBe(144);
    expect(getSeriesLayout('small', 'wide', 7, true).minHeight).toBe(24);
  });

  it('moves the chart below the text in large columns', () => {
    expect(getSeriesLayout('large', 'wide', 2).format).toBe('tall');
  });

  it('stacks tall series as bands with the chart beside the text', () => {
    const layout = getSeriesLayout('large', 'tall', 2);

    expect(layout).toMatchObject({
      orientation: VizOrientation.Horizontal,
      format: 'wide',
      chartPlacement: 'beside',
    });
    expect(layout.minHeight).toBeGreaterThan(0);
  });
});
