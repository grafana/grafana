import { fireEvent, waitFor } from '@testing-library/react';
import uPlot from 'uplot';

import { createTheme, type FieldSparkline, FieldType } from '@grafana/data';

import { type ChartHover, formatChartTime, getXLabels, padRange, prepareChartConfig } from './chartConfig';
import { type ChartSource, prepareChartSource } from './prepareChart';

const theme = createTheme();
// A realistic series with spikes and dips, not a line that only trends upward.
const VALUES = [12, 40, 8, 25, 31, 6, 18];

const COLORS: ChartSource['colors'] = { line: '#73BF69', area: '#73BF69', areaOpacity: 0.35 };

type SetupOptions = Partial<Parameters<typeof prepareChartConfig>[0]> & {
  highlightIndex?: number;
  colors?: ChartSource['colors'];
};

function setup(overrides: SetupOptions = {}) {
  const { highlightIndex, colors = COLORS, ...configOverrides } = overrides;
  const sparkline: FieldSparkline = {
    highlightIndex,
    x: { name: 'time', type: FieldType.time, values: VALUES.map((_, i) => (i + 1) * 60000), config: {} },
    y: { name: 'value', type: FieldType.number, values: VALUES, config: {} },
  };
  let source = prepareChartSource(sparkline, colors)!;
  const builder = prepareChartConfig({
    getSource: () => source,
    theme,
    showArea: true,
    showAxes: false,
    timeZone: 'utc',
    ...configOverrides,
  });
  return {
    builder,
    frame: source.frame,
    config: builder.getConfig(),
    setSource: (next: ChartSource) => {
      source = next;
    },
  };
}

function getMarkedPoints({ series }: Pick<uPlot.Options, 'series'>) {
  const filter = series[1].points!.filter as () => number[];
  return filter();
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

  it('marks the point the calculation picked, such as the max, with the dot', () => {
    const max = VALUES.indexOf(Math.max(...VALUES));
    const { config } = setup({ highlightIndex: max });

    expect(getMarkedPoints(config)).toEqual([max]);
  });

  it('marks only the end point with a dot', () => {
    const { config } = setup();
    const points = config.series[1].points!;

    expect(points.show).toBe(true);
    expect(points.size).toBe(6);
    expect(getMarkedPoints(config)).toEqual([VALUES.length - 1]);
  });

  it('follows new data, marked point and color without a new config', () => {
    const { config, setSource } = setup();
    const refreshed: FieldSparkline = {
      highlightIndex: 1,
      x: { name: 'time', type: FieldType.time, values: [600000, 1200000, 1800000], config: {} },
      y: { name: 'value', type: FieldType.number, values: [100, 300, 200], config: {} },
    };

    setSource(prepareChartSource(refreshed, { ...COLORS, line: '#F2495C' })!);

    const { x, __fixed: y } = config.scales!;
    expect((x.range as () => [number, number])()).toEqual([600000, 1800000]);
    expect((y.range as () => [number, number])()).toEqual([80, 320]);
    expect(getMarkedPoints(config)).toEqual([1]);
    expect((config.series[1].stroke as (u: unknown, seriesIdx: number) => string)({}, 1)).toBe('#F2495C');
  });

  it('marks no point when the series has no values', () => {
    const { config, setSource } = setup();
    const empty: FieldSparkline = {
      y: { name: 'value', type: FieldType.number, values: [null, null], config: {} },
    };

    setSource(prepareChartSource(empty, COLORS)!);

    expect(getMarkedPoints(config)).toEqual([]);
  });

  it('hides axes and grid unless axes are requested', () => {
    expect(setup().config.axes!.every((axis) => axis.show === false)).toBe(true);
  });

  it('shows dashed grid lines on the y axis only when axes are requested', () => {
    const [xAxis, yAxis] = setup({ showAxes: true }).config.axes!;

    expect(yAxis.show).toBe(true);
    expect(yAxis.grid?.show).toBe(true);
    // The first and last time are drawn by StatChart, so the x axis stays hidden.
    expect(xAxis.show).toBe(false);
  });

  it('draws two grid lines', () => {
    const u = { scales: { __fixed: { min: 0, max: 30 } } } as unknown as uPlot;
    const yAxis = setup({ showAxes: true }).config.axes![1];

    expect((yAxis.splits as (u: uPlot) => number[])(u)).toEqual([10, 20]);
  });

  it('leaves room above and below the line so it is not clipped', () => {
    const range = setup().config.scales!.__fixed.range as () => [number, number];
    const [min, max] = range();

    expect(min).toBeLessThan(Math.min(...VALUES));
    expect(max).toBeGreaterThan(Math.max(...VALUES));
  });

  it('keeps a min and max set on the field exactly', () => {
    expect(padRange([5, 10], { min: 0, max: 100 }, 0.1)).toEqual([5, 10]);
    expect(padRange([5, 10], {}, 0.1)).toEqual([4.5, 10.5]);
  });

  it('fades the area out toward the bottom', () => {
    const fill = setup().config.series[1].fill;

    // A gradient is a function of the plot. A solid fill would be a plain color string.
    expect(typeof fill).toBe('function');
  });

  it('builds the area fade from the area color and opacity', () => {
    const stops: Array<[number, string]> = [];
    const gradient = { addColorStop: (offset: number, color: string) => stops.push([offset, color]) };
    const plot = {
      bbox: { top: 10, height: 100 },
      ctx: { createLinearGradient: jest.fn(() => gradient) },
    } as unknown as uPlot;
    const colors = { ...COLORS, area: '#FFFFFF', areaOpacity: 0.4 };
    const fill = setup({ colors }).config.series[1].fill as (u: uPlot) => unknown;

    fill(plot);

    expect(plot.ctx.createLinearGradient).toHaveBeenCalledWith(0, 10, 0, 110);
    expect(stops).toEqual([
      [0, '#FFFFFF66'],
      [1, '#FFFFFF00'],
    ]);
  });

  it('draws the grid dashed', () => {
    const yAxis = setup({ showAxes: true }).config.axes![1];

    expect(yAxis.grid?.dash).toEqual([4, 4]);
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
      return { plot, container, data };
    }

    async function mountRightAligned(onHover: (hover: ChartHover | null) => void) {
      const mounted = mount(onHover);
      const { plot } = mounted;
      await waitFor(() => expect(plot.status).toBe(1));
      const rect = plot.over.getBoundingClientRect();
      jest.spyOn(plot.over, 'getBoundingClientRect').mockImplementation(() => {
        const width = parseFloat(plot.over.style.width);
        return { ...rect, left: 294 - width, width, height: parseFloat(plot.over.style.height) };
      });
      return mounted;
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

    it('reports the point under the pointer after a resize and the refresh that follows', async () => {
      const onHover = jest.fn();
      const { plot, container, data } = await mountRightAligned(onHover);

      fireEvent.mouseMove(plot.over, { clientX: 147, clientY: 20 });
      expect(onHover).toHaveBeenLastCalledWith(expect.objectContaining({ index: 3, left: 147, top: 20 }));

      plot.setSize({ width: 200, height: 100 });
      await waitFor(() =>
        expect(onHover).toHaveBeenLastCalledWith(expect.objectContaining({ index: 1, left: 147, top: 20 }))
      );

      onHover.mockClear();
      plot.setData([...data]);
      await waitFor(() => expect(onHover).toHaveBeenCalled());
      expect(onHover).toHaveBeenLastCalledWith(expect.objectContaining({ index: 1, left: 147, top: 20 }));
      plot.destroy();
      container.remove();
    });

    it('moves the hover to the pointer when a resize leaves it on the same point', async () => {
      const onHover = jest.fn();
      const { plot, container } = await mountRightAligned(onHover);

      fireEvent.mouseMove(plot.over, { clientX: 140, clientY: 20 });
      fireEvent.mouseMove(plot.over, { clientX: 165, clientY: 20 });
      plot.setSize({ width: 286, height: 100 });

      await waitFor(() => expect(onHover).toHaveBeenLastCalledWith(expect.objectContaining({ index: 3, left: 165 })));
      plot.destroy();
      container.remove();
    });

    it('does not bring the hover back on a resize after the pointer has left', async () => {
      const onHover = jest.fn();
      const { plot, container } = await mountRightAligned(onHover);

      fireEvent.mouseMove(plot.over, { clientX: 147, clientY: 20 });
      fireEvent.mouseLeave(plot.over, { clientX: 147, clientY: 20 });
      plot.setSize({ width: 200, height: 100 });

      await waitFor(() => expect(plot.over).toHaveStyle({ width: '194px' }));
      expect(onHover).toHaveBeenLastCalledWith(null);
      plot.destroy();
      container.remove();
    });

    it.each([
      { width: 100, height: 100 },
      { width: 300, height: 20 },
    ])('clears the hover when a resize to $width x $height moves the chart away from the pointer', async (size) => {
      const onHover = jest.fn();
      const { plot, container } = await mountRightAligned(onHover);

      fireEvent.mouseMove(plot.over, { clientX: 147, clientY: 20 });
      plot.setSize(size);

      await waitFor(() => expect(onHover).toHaveBeenLastCalledWith(null));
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

describe('getXLabels', () => {
  const DAY = 24 * 60 * 60 * 1000;
  const start = Date.UTC(2025, 10, 23);

  function sparkline(span: number): FieldSparkline {
    return {
      x: { name: 'time', type: FieldType.time, values: [start, start + span], config: {} },
      y: { name: 'value', type: FieldType.number, values: [1, 2], config: {} },
    };
  }

  it('labels the first and last day of a long range', () => {
    expect(getXLabels(sparkline(7 * DAY), 'utc')).toEqual(['Nov 23', 'Nov 30']);
  });

  it('includes the time of day on a short range', () => {
    expect(getXLabels(sparkline(6 * 60 * 60 * 1000), 'utc')).toEqual(['Nov 23, 00:00', 'Nov 23, 06:00']);
  });

  it('has no labels when the x values are not times', () => {
    const numeric = sparkline(DAY);
    numeric.x = { ...numeric.x!, type: FieldType.number };

    expect(getXLabels(numeric, 'utc')).toBeUndefined();
  });
});
