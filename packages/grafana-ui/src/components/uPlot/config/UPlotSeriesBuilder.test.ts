import uPlot from 'uplot';

import { createTheme } from '@grafana/data';
import { GraphDrawStyle } from '@grafana/schema';

import { getBarGeometry, UPlotSeriesBuilder } from './UPlotSeriesBuilder';

async function makeBarsPlot(width: number) {
  const series = new UPlotSeriesBuilder({
    scaleKey: 'y',
    drawStyle: GraphDrawStyle.Bars,
    theme: createTheme(),
  }).getConfig();

  const plot = new uPlot(
    { width, height: 300, scales: { x: { time: false } }, series: [{}, series] },
    [
      [1, 2, 3],
      [4, 5, 6],
    ],
    document.createElement('div')
  );
  // uPlot commits its first draw in a microtask
  await Promise.resolve();

  return plot;
}

describe('getBarGeometry', () => {
  it('keeps the bars of each plot apart, though plots share a path builder', async () => {
    const narrow = await makeBarsPlot(400);
    const wide = await makeBarsPlot(800);

    const [narrowBars, wideBars] = [getBarGeometry(narrow)[1], getBarGeometry(wide)[1]];

    expect(narrowBars).toHaveLength(3);
    expect(wideBars).toHaveLength(3);
    expect(wideBars[0].width).toBeGreaterThan(narrowBars[0].width);

    narrow.destroy();
    wide.destroy();
  });
});
