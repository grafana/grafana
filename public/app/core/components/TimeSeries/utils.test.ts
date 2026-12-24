import uPlot from 'uplot';

import {
  createDataFrame,
  createTheme,
  type DataFrame,
  dateTime,
  type DateTimeInput,
  type EventBus,
  FieldColorModeId,
  FieldType,
  getDisplayProcessor,
  type TimeRange,
} from '@grafana/data';
import { BarAlignment, GraphDrawStyle, StackingMode, VizOrientation } from '@grafana/schema';
import { getTheme, UPlotConfigBuilder } from '@grafana/ui';

import { getXAxisConfig, preparePlotConfigBuilder, UPLOT_DEFAULT_AXIS_GAP } from './utils';

/** Minimal time + value frame; enough to exercise the shared x-axis and cursor config. */
function makeTimeFrame(): DataFrame {
  return createDataFrame({
    fields: [
      { name: 'Time', type: FieldType.time, config: {}, values: [1000, 2000, 3000] },
      { name: 'Value', type: FieldType.number, config: {}, values: [10, 20, 30] },
    ],
  });
}

function makeTimeRange(from: number, to: number): TimeRange {
  return { from: dateTime(from), to: dateTime(to), raw: { from: dateTime(from), to: dateTime(to) } };
}

function buildBuilder(frame: DataFrame, overrides: Partial<Parameters<typeof preparePlotConfigBuilder>[0]> = {}) {
  return preparePlotConfigBuilder({
    frame,
    theme: createTheme(),
    timeZones: ['browser'],
    getTimeRange: () => makeTimeRange(1000, 3000),
    allFrames: [frame],
    renderers: [],
    ...overrides,
  });
}

describe('when fill below to option is used', () => {
  let eventBus: EventBus;
  // eslint-disable-next-line
  let renderers: any[];
  // eslint-disable-next-line
  let tests: any;

  beforeEach(() => {
    eventBus = {
      publish: jest.fn(),
      getStream: jest.fn(),
      subscribe: jest.fn(),
      removeAllListeners: jest.fn(),
      newScopedBus: jest.fn(),
    };
    renderers = [];

    tests = [
      {
        alignedFrame: {
          fields: [
            {
              config: {},
              values: [1667406900000, 1667407170000, 1667407185000],
              name: 'Time',
              state: { multipleFrames: true, displayName: 'Time', origin: { fieldIndex: 0, frameIndex: 0 } },
              type: FieldType.time,
            },
            {
              config: { displayNameFromDS: 'Test1', custom: { fillBelowTo: 'Test2' }, min: 0, max: 100 },
              values: [1, 2, 3],
              name: 'Value',
              state: { multipleFrames: true, displayName: 'Test1', origin: { fieldIndex: 1, frameIndex: 0 } },
              type: FieldType.number,
            },
            {
              config: { displayNameFromDS: 'Test2', min: 0, max: 100 },
              values: [4, 5, 6],
              name: 'Value',
              state: { multipleFrames: true, displayName: 'Test2', origin: { fieldIndex: 1, frameIndex: 1 } },
              type: FieldType.number,
            },
          ],
          length: 3,
        },
        allFrames: [
          {
            name: 'Test1',
            refId: 'A',
            fields: [
              {
                config: {},
                values: [1667406900000, 1667407170000, 1667407185000],
                name: 'Time',
                state: { multipleFrames: true, displayName: 'Time', origin: { fieldIndex: 0, frameIndex: 0 } },
                type: FieldType.time,
              },
              {
                config: { displayNameFromDS: 'Test1', custom: { fillBelowTo: 'Test2' }, min: 0, max: 100 },
                values: [1, 2, 3],
                name: 'Value',
                state: { multipleFrames: true, displayName: 'Test1', origin: { fieldIndex: 1, frameIndex: 0 } },
                type: FieldType.number,
              },
            ],
            length: 2,
          },
          {
            name: 'Test2',
            refId: 'B',
            fields: [
              {
                config: {},
                values: [1667406900000, 1667407170000, 1667407185000],
                name: 'Time',
                state: { multipleFrames: true, displayName: 'Time', origin: { fieldIndex: 0, frameIndex: 1 } },
                type: FieldType.time,
              },
              {
                config: { displayNameFromDS: 'Test2', min: 0, max: 100 },
                values: [1, 2, 3],
                name: 'Value',
                state: { multipleFrames: true, displayName: 'Test2', origin: { fieldIndex: 1, frameIndex: 1 } },
                type: FieldType.number,
              },
            ],
            length: 2,
          },
        ],
        expectedResult: 1,
      },
      {
        alignedFrame: {
          fields: [
            {
              config: {},
              values: [1667406900000, 1667407170000, 1667407185000],
              name: 'time',
              state: { multipleFrames: true, displayName: 'time', origin: { fieldIndex: 0, frameIndex: 0 } },
              type: FieldType.time,
            },
            {
              config: { custom: { fillBelowTo: 'below_value1' } },
              values: [1, 2, 3],
              name: 'value1',
              state: { multipleFrames: true, displayName: 'value1', origin: { fieldIndex: 1, frameIndex: 0 } },
              type: FieldType.number,
            },
            {
              config: { custom: { fillBelowTo: 'below_value2' } },
              values: [4, 5, 6],
              name: 'value2',
              state: { multipleFrames: true, displayName: 'value2', origin: { fieldIndex: 2, frameIndex: 0 } },
              type: FieldType.number,
            },
            {
              config: {},
              values: [4, 5, 6],
              name: 'below_value1',
              state: { multipleFrames: true, displayName: 'below_value1', origin: { fieldIndex: 1, frameIndex: 1 } },
              type: FieldType.number,
            },
            {
              config: {},
              values: [4, 5, 6],
              name: 'below_value2',
              state: { multipleFrames: true, displayName: 'below_value2', origin: { fieldIndex: 2, frameIndex: 1 } },
              type: FieldType.number,
            },
          ],
          length: 5,
        },
        allFrames: [
          {
            refId: 'A',
            fields: [
              {
                config: {},
                values: [1667406900000, 1667407170000, 1667407185000],
                name: 'time',
                state: { multipleFrames: true, displayName: 'time', origin: { fieldIndex: 0, frameIndex: 0 } },
                type: FieldType.time,
              },
              {
                config: { custom: { fillBelowTo: 'below_value1' } },
                values: [1, 2, 3],
                name: 'value1',
                state: { multipleFrames: true, displayName: 'value1', origin: { fieldIndex: 1, frameIndex: 0 } },
                type: FieldType.number,
              },
              {
                config: { custom: { fillBelowTo: 'below_value2' } },
                values: [4, 5, 6],
                name: 'value2',
                state: { multipleFrames: true, displayName: 'value2', origin: { fieldIndex: 2, frameIndex: 0 } },
                type: FieldType.number,
              },
            ],
            length: 3,
          },
          {
            refId: 'B',
            fields: [
              {
                config: {},
                values: [1667406900000, 1667407170000, 1667407185000],
                name: 'time',
                state: { multipleFrames: true, displayName: 'time', origin: { fieldIndex: 0, frameIndex: 1 } },
                type: FieldType.time,
              },
              {
                config: {},
                values: [4, 5, 6],
                name: 'below_value1',
                state: { multipleFrames: true, displayName: 'below_value1', origin: { fieldIndex: 1, frameIndex: 1 } },
                type: FieldType.number,
              },
              {
                config: {},
                values: [4, 5, 6],
                name: 'below_value2',
                state: { multipleFrames: true, displayName: 'below_value2', origin: { fieldIndex: 2, frameIndex: 1 } },
                type: FieldType.number,
              },
            ],
            length: 3,
          },
        ],
        expectedResult: 2,
      },
    ];
  });

  it('should verify if fill below to is set then builder bands are set', () => {
    for (const test of tests) {
      const builder = preparePlotConfigBuilder({
        frame: test.alignedFrame,
        //@ts-ignore
        theme: getTheme(),
        timeZones: ['browser'],
        getTimeRange: jest.fn(),
        eventBus,
        sync: jest.fn(),
        allFrames: test.allFrames,
        renderers,
      });

      //@ts-ignore
      expect(builder.bands.length).toBe(test.expectedResult);
    }
  });

  it('should verify if fill below to is not set then builder bands are empty', () => {
    tests[0].alignedFrame.fields[1].config.custom.fillBelowTo = undefined;
    tests[0].allFrames[0].fields[1].config.custom.fillBelowTo = undefined;
    tests[1].alignedFrame.fields[1].config.custom.fillBelowTo = undefined;
    tests[1].alignedFrame.fields[2].config.custom.fillBelowTo = undefined;
    tests[1].allFrames[0].fields[1].config.custom.fillBelowTo = undefined;
    tests[1].allFrames[0].fields[2].config.custom.fillBelowTo = undefined;
    tests[0].expectedResult = 0;
    tests[1].expectedResult = 0;

    for (const test of tests) {
      const builder = preparePlotConfigBuilder({
        frame: test.alignedFrame,
        //@ts-ignore
        theme: getTheme(),
        timeZones: ['browser'],
        getTimeRange: jest.fn(),
        eventBus,
        sync: jest.fn(),
        allFrames: test.allFrames,
        renderers,
      });

      //@ts-ignore
      expect(builder.bands.length).toBe(test.expectedResult);
    }
  });

  it('should verify if fill below to is set and field name is overriden then builder bands are set', () => {
    tests[0].alignedFrame.fields[2].config.displayName = 'newName';
    tests[0].alignedFrame.fields[2].state.displayName = 'newName';
    tests[0].allFrames[1].fields[1].config.displayName = 'newName';
    tests[0].allFrames[1].fields[1].state.displayName = 'newName';

    tests[1].alignedFrame.fields[3].config.displayName = 'newName';
    tests[1].alignedFrame.fields[3].state.displayName = 'newName';
    tests[1].allFrames[1].fields[1].config.displayName = 'newName';
    tests[1].allFrames[1].fields[1].state.displayName = 'newName';

    for (const test of tests) {
      const builder = preparePlotConfigBuilder({
        frame: test.alignedFrame,
        //@ts-ignore
        theme: getTheme(),
        timeZones: ['browser'],
        getTimeRange: jest.fn(),
        eventBus,
        sync: jest.fn(),
        allFrames: test.allFrames,
        renderers,
      });

      //@ts-ignore
      expect(builder.bands.length).toBe(test.expectedResult);
    }
  });
});

describe('time axis units', () => {
  it('should use default time unit formatting if no custom unit provided ', () => {
    const frame = createDataFrame({
      fields: [
        {
          config: {},
          values: [1667406900000, 1667407170000, 1667407185000],
          name: 'Time',
          type: FieldType.time,
        },
        {
          config: {},
          values: [1, 2, 3],
          name: 'Value',
          type: FieldType.number,
        },
        {
          config: {},
          values: [4, 5, 6],
          name: 'Value',
          type: FieldType.number,
        },
      ],
    });
    const eventBus = {
      publish: jest.fn(),
      getStream: jest.fn(),
      subscribe: jest.fn(),
      removeAllListeners: jest.fn(),
      newScopedBus: jest.fn(),
    };
    const builder = preparePlotConfigBuilder({
      frame,
      //@ts-ignore
      theme: getTheme(),
      timeZones: ['browser'],
      getTimeRange: jest.fn(),
      eventBus,
      sync: jest.fn(),
      allFrames: [frame],
      renderers: [],
    });
    const config = builder.getConfig();
    expect(config.axes![0]!.values).toEqual(expect.any(Function));
    // @ts-ignore
    expect(config.axes![0]!.values(config, [1667406900000, 1761316576114], 0, 100, 1000)).toEqual([
      '11:35:00',
      '09:36:16',
    ]);
  });

  it('should use custom time unit if provided ', () => {
    const frame = createDataFrame({
      fields: [
        {
          config: { unit: 'time: MM-DD' },
          values: [1667406900000, 1667407170000, 1667407185000],
          name: 'Time',
          state: { multipleFrames: true, displayName: 'Time', origin: { fieldIndex: 0, frameIndex: 0 } },
          type: FieldType.time,
          display: jest.fn((v) => ({ text: dateTime(v as DateTimeInput).format('MM-DD'), numeric: Number(v) })),
        },
        {
          config: {},
          values: [1, 2, 3],
          name: 'Value',
          state: { multipleFrames: true, displayName: 'Test1', origin: { fieldIndex: 1, frameIndex: 0 } },
          type: FieldType.number,
        },
        {
          config: {},
          values: [4, 5, 6],
          name: 'Value',
          state: { multipleFrames: true, displayName: 'Test2', origin: { fieldIndex: 1, frameIndex: 1 } },
          type: FieldType.number,
        },
      ],
    });
    const eventBus = {
      publish: jest.fn(),
      getStream: jest.fn(),
      subscribe: jest.fn(),
      removeAllListeners: jest.fn(),
      newScopedBus: jest.fn(),
    };
    const builder = preparePlotConfigBuilder({
      frame,
      //@ts-ignore
      theme: getTheme(),
      timeZones: ['browser'],
      getTimeRange: jest.fn(),
      eventBus,
      sync: jest.fn(),
      allFrames: [frame],
      renderers: [],
    });
    const config = builder.getConfig();
    expect(config.axes![0]!.values).toEqual(expect.any(Function));
    // @ts-ignore
    expect(config.axes![0]!.values(config, [1667406900000, 1761316576114], 0, 100, 1000)).toEqual(['11-02', '10-24']);
  });
});

describe('calculateAnnotationLaneSizes', () => {
  it('should not regress', () => {
    expect(getXAxisConfig()).toEqual(undefined);
    expect(getXAxisConfig(0)).toEqual(undefined);
  });
  it('should return config to resize x-axis size, gap, and ticks size', () => {
    expect(getXAxisConfig(2)).toEqual({
      gap: UPLOT_DEFAULT_AXIS_GAP,
      size: 36,
      ticks: {
        size: 19,
      },
    });
    expect(getXAxisConfig(3)).toEqual({
      gap: UPLOT_DEFAULT_AXIS_GAP,
      size: 43,
      ticks: {
        size: 26,
      },
    });
  });
});

describe('colorblind line style patterns', () => {
  const eventBus: EventBus = {
    publish: jest.fn(),
    getStream: jest.fn() as EventBus['getStream'],
    subscribe: jest.fn(),
    removeAllListeners: jest.fn(),
    newScopedBus: jest.fn(),
  };

  function buildWithLineStyle(lineStyle: object | undefined, fieldCount: number) {
    const fields: Array<Record<string, unknown>> = [
      {
        config: {},
        values: [1000, 2000, 3000],
        name: 'Time',
        state: { multipleFrames: false, displayName: 'Time', origin: { fieldIndex: 0, frameIndex: 0 } },
        type: FieldType.time,
      },
    ];

    for (let i = 0; i < fieldCount; i++) {
      fields.push({
        config: {
          color: { mode: FieldColorModeId.PaletteClassic },
          custom: lineStyle ? { lineStyle } : {},
        },
        values: [i + 1, i + 2, i + 3],
        name: `Series${i}`,
        state: {
          multipleFrames: false,
          displayName: `Series${i}`,
          origin: { fieldIndex: i + 1, frameIndex: 0 },
        },
        type: FieldType.number,
      });
    }

    const frame = createDataFrame({ fields });

    return preparePlotConfigBuilder({
      frame,
      // @ts-ignore
      theme: getTheme(),
      timeZones: ['browser'],
      getTimeRange: jest.fn(),
      eventBus,
      sync: jest.fn(),
      allFrames: [frame],
      renderers: [],
    });
  }

  it('should assign different patterns per series when colorblind line style is selected', () => {
    const builder = buildWithLineStyle({ fill: 'accessible' }, 3);
    const series = builder.getSeries();

    expect(series[0].props.lineStyle).toEqual({ fill: 'solid' });
    expect(series[1].props.lineStyle).toEqual({ fill: 'dash', dash: [10, 10] });
    expect(series[2].props.lineStyle).toEqual({ fill: 'dash', dash: [20, 10] });
  });

  it('should cycle patterns after 9 series', () => {
    const builder = buildWithLineStyle({ fill: 'accessible' }, 10);
    const series = builder.getSeries();

    // 10th series (index 9) wraps to first pattern (9 % 9 = 0)
    expect(series[9].props.lineStyle).toEqual({ fill: 'solid' });
  });

  it('should assign all 9 distinct patterns before cycling', () => {
    const builder = buildWithLineStyle({ fill: 'accessible' }, 9);
    const series = builder.getSeries();
    const styles = series.map((s) => JSON.stringify(s.props.lineStyle));
    const unique = new Set(styles);
    expect(unique.size).toBe(9);
  });

  it('should use only solid and dash fills (no dot patterns)', () => {
    const builder = buildWithLineStyle({ fill: 'accessible' }, 9);
    const series = builder.getSeries();

    for (const s of series) {
      expect(s.props.lineStyle?.fill).toMatch(/^(solid|dash)$/);
    }
  });

  it('should not modify non-colorblind line styles', () => {
    const dashStyle = { fill: 'dash', dash: [50, 50] };
    const builder = buildWithLineStyle(dashStyle, 2);
    const series = builder.getSeries();

    expect(series[0].props.lineStyle).toEqual(dashStyle);
    expect(series[1].props.lineStyle).toEqual(dashStyle);
  });

  it('should pass through solid line style unchanged', () => {
    const builder = buildWithLineStyle({ fill: 'solid' }, 2);
    const series = builder.getSeries();

    expect(series[0].props.lineStyle).toEqual({ fill: 'solid' });
    expect(series[1].props.lineStyle).toEqual({ fill: 'solid' });
  });

  it('should pass through undefined line style', () => {
    const builder = buildWithLineStyle(undefined, 2);
    const series = builder.getSeries();

    expect(series[0].props.lineStyle).toBeUndefined();
    expect(series[1].props.lineStyle).toBeUndefined();
  });

  it('should work with any color palette (decoupled from color mode)', () => {
    // Uses PaletteClassic (not colorblind palette) but colorblind line style
    const builder = buildWithLineStyle({ fill: 'accessible' }, 2);
    const series = builder.getSeries();

    expect(series[0].props.lineStyle).toEqual({ fill: 'solid' });
    expect(series[1].props.lineStyle).toEqual({ fill: 'dash', dash: [10, 10] });
  });

  it('should handle single series', () => {
    const builder = buildWithLineStyle({ fill: 'accessible' }, 1);
    const series = builder.getSeries();

    expect(series).toHaveLength(1);
    expect(series[0].props.lineStyle).toEqual({ fill: 'solid' });
  });
});

describe('cursor proximity', () => {
  // The hover.prox callback only reads `self.data`, so a minimal stand-in is enough to drive it.
  type MockUPlot = { data: Array<Array<number | null>> };

  function getHoverProx(builder: ReturnType<typeof preparePlotConfigBuilder>) {
    const prox = builder.getConfig().cursor?.hover?.prox;

    return prox as (self: MockUPlot, seriesIdx: number, hoveredIdx: number) => number | null;
  }

  it('uses no proximity limit when hovering a non-null value', () => {
    const prox = getHoverProx(buildBuilder(makeTimeFrame()));
    const u: MockUPlot = {
      data: [
        [1000, 2000, 3000],
        [10, null, 30],
      ],
    };

    expect(prox(u, 1, 0)).toBeNull();
  });

  it('limits proximity to 15px when hovering a null value', () => {
    const prox = getHoverProx(buildBuilder(makeTimeFrame()));
    const u: MockUPlot = {
      data: [
        [1000, 2000, 3000],
        [10, null, 30],
      ],
    };

    expect(prox(u, 1, 1)).toBe(15);
  });

  it('uses the configured hoverProximity for both hover and focus when provided', () => {
    const builder = buildBuilder(makeTimeFrame(), { hoverProximity: 42 });
    const prox = getHoverProx(builder);
    const u: MockUPlot = { data: [[1000], [null]] };

    // an explicit proximity overrides the null-value default
    expect(prox(u, 1, 0)).toBe(42);
    expect(builder.getConfig().cursor?.focus?.prox).toBe(42);
  });

  it('defaults focus proximity to 30px', () => {
    const builder = buildBuilder(makeTimeFrame());

    expect(builder.getConfig().cursor?.focus?.prox).toBe(30);
  });
});

describe('x-axis time range', () => {
  // The range callback ignores its uPlot arguments, so it can be called with none.
  function getXTimeRange(builder: ReturnType<typeof preparePlotConfigBuilder>) {
    const range = builder.getConfig().scales?.x?.range;
    return range as () => [number, number];
  }

  it('returns the current time range when not panning', () => {
    const builder = buildBuilder(makeTimeFrame(), { getTimeRange: () => makeTimeRange(1000, 5000) });

    expect(getXTimeRange(builder)()).toEqual([1000, 5000]);
  });

  it('returns the panned min/max while panning', () => {
    const builder = buildBuilder(makeTimeFrame(), { getTimeRange: () => makeTimeRange(1000, 5000) });
    builder.setState({ isPanning: true, min: 2000, max: 4000 });

    expect(getXTimeRange(builder)()).toEqual([2000, 4000]);
  });

  it('keeps panning while the props time range has not caught up', () => {
    const builder = buildBuilder(makeTimeFrame(), { getTimeRange: () => makeTimeRange(1000, 5000) });
    builder.setState({ isPanning: true, min: 2000, max: 4000, isTimeRangePending: true });

    expect(getXTimeRange(builder)()).toEqual([2000, 4000]);
    expect(builder.getState().isPanning).toBe(true);
  });

  it('commits the props time range and stops panning once it catches up', () => {
    const builder = buildBuilder(makeTimeFrame(), { getTimeRange: () => makeTimeRange(2000, 4000) });
    builder.setState({ isPanning: true, min: 2000, max: 4000, isTimeRangePending: true });

    expect(getXTimeRange(builder)()).toEqual([2000, 4000]);
    expect(builder.getState().isPanning).toBe(false);
  });
});

describe('show values', () => {
  // The draw hook only reads data, series state, the plot box and the canvas context.
  type MockUPlot = {
    data: number[][];
    series: Array<{ show: boolean; points: { show: () => boolean }; scale: string }>;
    bbox: { width: number };
    ctx: Partial<CanvasRenderingContext2D>;
    valToPos: () => number;
  };

  function makeValuesFrame(): DataFrame {
    const frame = createDataFrame({
      fields: [
        { name: 'Time', type: FieldType.time, config: {}, values: [1000, 2000, 3000, 4000] },
        { name: 'A', type: FieldType.number, config: { custom: { showValues: true } }, values: [1, 2, 3, 2] },
        // B lands on or next to A at the second and fourth points, so its labels collide with A's
        { name: 'B', type: FieldType.number, config: { custom: { showValues: true } }, values: [3, 2.01, 1, 2] },
      ],
    });

    frame.fields.forEach((field) => {
      field.display = getDisplayProcessor({ field, theme: createTheme() });
    });

    return frame;
  }

  function drawValues(visible: boolean[]) {
    const fillText = jest.fn();
    const frame = makeValuesFrame();
    const builder = buildBuilder(frame);
    const draw = builder.getConfig().hooks!.draw![0] as unknown as (u: MockUPlot) => void;

    draw({
      data: frame.fields.map((field) => field.values),
      series: [
        { show: true, points: { show: () => false }, scale: 'x' },
        ...visible.map((show) => ({ show, points: { show: () => true }, scale: 'y' })),
      ],
      bbox: { width: 200 },
      ctx: { save: jest.fn(), restore: jest.fn(), fillText },
      valToPos: () => 0,
    });

    return fillText.mock.calls.map((call) => call[0]);
  }

  it('draws a value for every point of both series', () => {
    expect(drawValues([true, true])).toEqual(['1', '2', '3', '2', '3', '2.01', '1', '2']);
  });

  it('draws no values for a series hidden through the legend', () => {
    expect(drawValues([true, false])).toEqual(['1', '2', '3', '2']);
  });

  describe('on bars', () => {
    // Values stay off the y-axis ticks, so that the only text matching a value is its label.
    function makeBarsFrame(
      barAlignment: BarAlignment,
      series: Array<Array<number | undefined>>,
      stacked = false,
      times?: number[],
      showValues?: boolean[],
      groups?: string[]
    ): DataFrame {
      const custom = (i: number) => ({
        drawStyle: GraphDrawStyle.Bars,
        barAlignment,
        showValues: showValues?.[i] ?? true,
        stacking: stacked ? { mode: StackingMode.Normal, group: groups?.[i] ?? 'A' } : undefined,
      });
      const frame = createDataFrame({
        fields: [
          {
            name: 'Time',
            type: FieldType.time,
            config: {},
            values: times ?? series[0].map((_, i) => (i + 1) * 1000),
          },
          ...series.map((values, i) => ({
            name: `S${i}`,
            type: FieldType.number,
            config: { custom: custom(i) },
            values,
          })),
        ],
      });

      frame.fields.forEach((field) => {
        field.display = getDisplayProcessor({ field, theme: createTheme() });
      });

      return frame;
    }

    // Renders a real plot, since the bar geometry comes out of uPlot's path builder.
    async function drawBars(frame: DataFrame, labelTexts: string[], orientation = VizOrientation.Horizontal) {
      const builder = buildBuilder(frame, { getTimeRange: () => makeTimeRange(0, 5000), orientation });
      const rect = jest.spyOn(CanvasRenderingContext2D.prototype, 'rect');
      const fillText = jest.spyOn(CanvasRenderingContext2D.prototype, 'fillText');

      const plot = new uPlot(
        { ...builder.getConfig(), width: 800, height: 300 },
        // a time series frame always preps to aligned data, never to facets
        builder.prepData!([frame]) as uPlot.AlignedData,
        document.createElement('div')
      );
      // uPlot commits its first draw in a microtask
      await Promise.resolve();

      const plotLeft = plot.bbox.left;
      const plotRight = plotLeft + plot.bbox.width;
      // labels inside the plot area only, so a y-axis tick that reads the same as a value is left out
      const labels = fillText.mock.calls
        .filter(([text, x]) => labelTexts.includes(text) && x >= plotLeft && x <= plotRight)
        .map(([, x]) => x);
      // the remaining rect is the clip of the whole plotting area
      const barCenters = rect.mock.calls.filter(([, , w]) => w < plot.bbox.width).map(([x, , w]) => x + w / 2);

      const texts = [...fillText.mock.calls];

      const pointXs = Array.from(plot.data[0], (time) => plot.valToPos(time, 'x', true));

      plot.destroy();
      rect.mockRestore();
      fillText.mockRestore();

      return { labels, barCenters, plotLeft, plotRight, texts, pointXs };
    }

    it.each([
      ['before', BarAlignment.Before],
      ['center', BarAlignment.Center],
      ['after', BarAlignment.After],
    ])('centers each value on its bar when bars are aligned %s the point', async (_name, barAlignment) => {
      const frame = makeBarsFrame(barAlignment, [[11, 23, 37, 41]]);
      const { labels, barCenters } = await drawBars(frame, ['11', '23', '37', '41']);

      expect(barCenters).toHaveLength(4);
      expect(labels).toEqual(barCenters);
    });

    it('leaves values at the point in vertical orientation', async () => {
      const frame = makeBarsFrame(BarAlignment.After, [[11, 23]]);
      const { texts, pointXs } = await drawBars(frame, [], VizOrientation.Vertical);
      // the value labels are drawn last, after any axis tick that reads the same
      const labels = texts.filter(([text]) => text === '11' || text === '23').slice(-2);

      expect(labels.map(([, x]) => x)).toEqual(pointXs);
    });

    it('keeps the value of a stacked series that adds nothing at a point over the bar below it', async () => {
      // the second series has no bar of its own at the first point
      const frame = makeBarsFrame(
        BarAlignment.After,
        [
          [11, 23],
          [0, 6],
        ],
        true
      );
      const { labels, barCenters } = await drawBars(frame, ['11', '23', '29']);

      expect(barCenters).toHaveLength(3);
      expect([labels[0], labels[1], labels[3]]).toEqual(barCenters);
      // placed from the offset of the series' other bars, whose edges snap to whole pixels on their own
      expect(labels[2]).toBeCloseTo(barCenters[0], 0);
    });

    it('keeps the values of a stacked series that draws no bar over the bars below it', async () => {
      const frame = makeBarsFrame(
        BarAlignment.After,
        [
          [11, 23],
          [0, 0],
        ],
        true
      );
      const { labels, barCenters } = await drawBars(frame, ['11', '23']);

      expect(barCenters).toHaveLength(2);
      expect(labels.slice(0, 2)).toEqual(barCenters);
      expect(labels[2]).toBeCloseTo(barCenters[0], 0);
      expect(labels[3]).toBeCloseTo(barCenters[1], 0);
    });

    it('keeps the label of a bar that is clipped at the edge of the axis inside the plot', async () => {
      // the first point sits at the left end of the time range, so its Before bar falls past the frame
      const frame = makeBarsFrame(BarAlignment.Before, [[11, 23, 37]], false, [0, 1000, 2000]);
      const { labels, barCenters, plotLeft, plotRight } = await drawBars(frame, ['11', '23', '37']);

      expect(barCenters[0]).toBeLessThan(plotLeft);
      expect(labels[0]).toBeGreaterThanOrEqual(plotLeft);
      expect(labels[0]).toBeLessThanOrEqual(plotRight);
      expect(labels[0]).toBeGreaterThan(barCenters[0]);
      expect(labels.slice(1)).toEqual(barCenters.slice(1));
    });

    it('keeps the value of a stacked series that adds nothing over the visible part of a clipped bar', async () => {
      // the first point sits close to the left end of the time range, so its Before bar is cut by the frame
      const frame = makeBarsFrame(
        BarAlignment.Before,
        [
          [11, 23],
          [0, 6],
        ],
        true,
        [200, 1200]
      );
      const { labels, barCenters, plotLeft } = await drawBars(frame, ['11', '23', '29']);

      // the center of the whole bar and the plot edge are both left of the center of its visible part
      expect(labels[0]).toBeGreaterThan(Math.max(barCenters[0], plotLeft) + 1);
      expect(labels[2]).toBeCloseTo(labels[0], 0);
    });

    it('takes the bar offset of a stacked series from a sibling that draws no values', async () => {
      // the second series draws its values but no bar of its own, the first draws bars and no values
      const frame = makeBarsFrame(
        BarAlignment.After,
        [
          [11, 23],
          [0, 0],
        ],
        true,
        undefined,
        [false, true]
      );
      const { labels, barCenters } = await drawBars(frame, ['11', '23']);

      expect(barCenters).toHaveLength(2);
      expect(labels).toHaveLength(2);
      expect(labels[0]).toBeCloseTo(barCenters[0], 0);
      expect(labels[1]).toBeCloseTo(barCenters[1], 0);
    });

    it('takes the bar offset of a stacked series from its own stacking group', async () => {
      // the second group has a value at every other point, so its bars are wider than the first group's
      const frame = makeBarsFrame(
        BarAlignment.After,
        [
          [11, 23, 37, 41],
          [13, undefined, 17, undefined],
          [0, undefined, 0, undefined],
        ],
        true,
        undefined,
        undefined,
        ['A', 'B', 'B']
      );
      const { labels, barCenters } = await drawBars(frame, ['11', '23', '37', '41', '13', '17']);

      expect(barCenters).toHaveLength(6);
      expect(labels.slice(0, 6)).toEqual(barCenters);
      expect(labels[6]).toBeCloseTo(barCenters[4], 0);
      expect(labels[7]).toBeCloseTo(barCenters[5], 0);
    });
  });
});

it('formats numeric axis values when the field has no display processor', () => {
  const addAxis = jest.spyOn(UPlotConfigBuilder.prototype, 'addAxis');
  try {
    buildBuilder(makeTimeFrame());
    const axis = addAxis.mock.calls.find(([axis]) => axis.scaleKey !== 'x')?.[0];
    expect(axis?.formatValue?.(12.34, 1)).toBe('12.3');
  } finally {
    addAxis.mockRestore();
  }
});

describe('IEC unit y-axis ticks', () => {
  it('draws ticks when byte values need a tick increment above 2 ** 52', async () => {
    const values = [23e15, 23e15, 23e15];
    const frame = createDataFrame({
      fields: [
        { name: 'Time', type: FieldType.time, config: {}, values: [1000, 2000, 3000] },
        { name: 'Value', type: FieldType.number, config: { unit: 'bytes' }, values },
      ],
    });
    const config = buildBuilder(frame).getConfig();
    const yAxisValues = jest.fn((_u: uPlot, splits: number[]) => splits.map(String));
    config.axes![1].values = yAxisValues;

    let u: uPlot | undefined;
    // `ready` fires once uPlot has done its first draw
    await new Promise<void>((resolve) => {
      u = new uPlot(
        { ...config, width: 600, height: 300, hooks: { ...config.hooks, ready: [() => resolve()] } },
        [[1000, 2000, 3000], values],
        document.createElement('div')
      );
    });
    u?.destroy();

    expect(yAxisValues).toHaveBeenCalled();
    expect(yAxisValues.mock.calls[0][1].length).toBeGreaterThan(1);
  });
});
