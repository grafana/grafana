import uPlot from 'uplot';

import { createTheme, type FieldSparkline, FieldType } from '@grafana/data';

import { type ChartHover, formatChartTime, prepareChartConfig } from './chartConfig';
import { prepareChartFrame } from './prepareChart';

const theme = createTheme();
// A realistic series with spikes and dips, not a line that only trends upward.
const VALUES = [12, 40, 8, 25, 31, 6, 18];

function setup(overrides: Partial<Parameters<typeof prepareChartConfig>[0]> = {}) {
  const sparkline: FieldSparkline = {
    x: { name: 'time', type: FieldType.time, values: VALUES.map((_, i) => (i + 1) * 60000), config: {} },
    y: { name: 'value', type: FieldType.number, values: VALUES, config: {} },
  };
  const frame = prepareChartFrame(sparkline)!;
  const builder = prepareChartConfig({
    sparkline,
    frame,
    theme,
    color: '#73BF69',
    showArea: true,
    showAxes: false,
    timeZone: 'utc',
    ...overrides,
  });
  return { builder, frame, config: builder.getConfig() };
}

describe('prepareChartConfig', () => {
  it('draws a 1.5px line with a faint area fill', () => {
    const { config } = setup();
    const series = config.series[1];

    expect(series.width).toBe(1.5);
    expect(series.stroke).toBeDefined();
    expect(series.fill).toBeDefined();
  });

  it('omits the fill for a line chart', () => {
    expect(setup({ showArea: false }).config.series[1].fill).toBeUndefined();
  });

  it('marks only the end point with a dot', () => {
    const { config } = setup();
    const points = config.series[1].points!;

    expect(points.show).toBe(true);
    expect(points.size).toBe(6);
    expect(points.filter).toEqual([VALUES.length - 1]);
  });

  it('hides axes and grid unless axes are requested', () => {
    expect(setup().config.axes!.every((axis) => axis.show === false)).toBe(true);
  });

  it('shows dashed grid lines and end labels when axes are requested', () => {
    const { config } = setup({ showAxes: true });
    const [xAxis, yAxis] = config.axes!;

    expect(xAxis.show).toBe(true);
    expect(yAxis.show).toBe(true);
    expect(yAxis.grid?.show).toBe(true);
  });

  it('labels only the first and last time on the x axis', () => {
    const { config, frame } = setup({ showAxes: true });
    const xAxis = config.axes![0];
    const xValues = frame.fields[0].values;
    const splits = (xAxis.splits as () => number[])();

    expect(splits).toEqual([xValues[0], xValues[xValues.length - 1]]);
    // A one day range keeps the time of day so the two labels differ.
    expect((xAxis.values as (u: unknown, s: number[]) => string[])({}, splits)).toEqual([
      'Jan 1, 00:01',
      'Jan 1, 00:07',
    ]);
  });

  it('draws the y grid without labels', () => {
    const yAxis = setup({ showAxes: true }).config.axes![1];

    expect((yAxis.values as (u: unknown, s: number[]) => string[])({}, [1, 2, 3])).toEqual(['', '', '']);
    expect(yAxis.size).toBe(0);
  });

  it('pads the plot so the end dot is not clipped', () => {
    expect(setup().config.padding).toEqual([3, 3, 3, 3]);
  });

  it('runs to the left and bottom edges when it bleeds, keeping room for the end dot', () => {
    expect(setup({ bleed: true }).config.padding).toEqual([3, 3, 0, 0]);
  });

  it('has no cursor without a hover handler', () => {
    expect(setup().config.cursor?.show).toBe(false);
  });

  describe('hover', () => {
    function mount(onHover: (hover: ChartHover | null) => void) {
      const { builder, frame } = setup({ onHover });
      const container = document.createElement('div');
      document.body.appendChild(container);
      const data = frame.fields.map((f) => Array.from(f.values)) as uPlot.AlignedData;
      const plot = new uPlot({ width: 300, height: 100, ...builder.getConfig() }, data, container);
      return { plot, container };
    }

    it('reports the value and time under the cursor', () => {
      const onHover = jest.fn();
      const { plot, container } = mount(onHover);

      plot.setCursor({ left: 0, top: 10 });

      expect(onHover).toHaveBeenCalledWith(
        expect.objectContaining({ index: 0, value: VALUES[0], display: '12', time: expect.any(String) })
      );
      plot.destroy();
      container.remove();
    });

    it('clears the hover when the cursor leaves', () => {
      const onHover = jest.fn();
      const { plot, container } = mount(onHover);

      plot.setCursor({ left: 0, top: 10 });
      plot.setCursor({ left: -10, top: -10 });

      expect(onHover).toHaveBeenLastCalledWith(null);
      plot.destroy();
      container.remove();
    });
  });
});

describe('formatChartTime', () => {
  const DAY = 24 * 60 * 60 * 1000;
  const noon = Date.UTC(2025, 10, 28, 12, 30);

  it('shows only the day for ranges of two days or more', () => {
    expect(formatChartTime(noon, 7 * DAY, 'utc')).toBe('Nov 28');
  });

  it('adds the time for shorter ranges', () => {
    expect(formatChartTime(noon, 6 * 60 * 60 * 1000, 'utc')).toBe('Nov 28, 12:30');
  });
});
