// TODO: migrate tests below to the builder

import type { Scale } from 'uplot';

import { createTheme, ThresholdsMode } from '@grafana/data';
import {
  GraphGradientMode,
  AxisPlacement,
  GraphDrawStyle,
  VisibilityMode,
  ScaleOrientation,
  ScaleDirection,
  GraphThresholdsStyleMode,
  ScaleDistribution,
} from '@grafana/schema';

import { UPlotConfigBuilder } from './UPlotConfigBuilder';
import { type ScaleProps } from './UPlotScaleBuilder';

describe('UPlotConfigBuilder', () => {
  const darkTheme = createTheme();

  describe('default config', () => {
    it('builds default config', () => {
      const builder = new UPlotConfigBuilder();
      expect(builder.getConfig()).toMatchInlineSnapshot(`
        {
          "axes": [],
          "cursor": {
            "drag": {
              "setScale": false,
            },
            "focus": {
              "prox": 30,
            },
            "points": {
              "fill": [Function],
              "size": [Function],
              "stroke": [Function],
              "width": [Function],
            },
          },
          "focus": {
            "alpha": 1,
          },
          "hooks": {},
          "legend": {
            "show": false,
          },
          "mode": 1,
          "ms": 1,
          "padding": [
            [Function],
            [Function],
            [Function],
            [Function],
          ],
          "scales": {},
          "select": undefined,
          "series": [
            {
              "value": [Function],
            },
          ],
          "tzDate": [Function],
        }
      `);
    });
  });

  describe('scales config', () => {
    // `distr` below is uPlot's own distribution code, which DISTR_MAP translates ScaleDistribution
    // into: 1 linear, 2 ordinal, 3 log, 4 symlog (asinh).
    const scaleOf = (props: Partial<ScaleProps>) => {
      const builder = new UPlotConfigBuilder();

      builder.addScale({
        scaleKey: 'scale-y',
        orientation: ScaleOrientation.Vertical,
        direction: ScaleDirection.Up,
        isTime: false,
        ...props,
      });

      return builder.getConfig().scales!['scale-y']!;
    };

    it('keys each scale by its scaleKey and forwards orientation and direction independently', () => {
      const builder = new UPlotConfigBuilder();

      builder.addScale({
        scaleKey: 'scale-x',
        orientation: ScaleOrientation.Horizontal,
        direction: ScaleDirection.Right,
        isTime: true,
      });

      // a reversed y scale, so ori and dir hold different values and cannot be swapped unnoticed
      builder.addScale({
        scaleKey: 'scale-y',
        orientation: ScaleOrientation.Vertical,
        direction: ScaleDirection.Down,
        isTime: false,
      });

      expect(builder.getConfig().scales).toEqual({
        'scale-x': {
          time: true,
          auto: false,
          ori: ScaleOrientation.Horizontal,
          dir: ScaleDirection.Right,
          range: expect.any(Function),
        },
        'scale-y': {
          time: false,
          auto: true,
          ori: ScaleOrientation.Vertical,
          dir: ScaleDirection.Down,
          distr: 1,
          range: expect.any(Function),
        },
      });
    });

    it.each<{ desc: string; props: Partial<ScaleProps>; distr: Scale.Distr; log?: Scale.LogBase; asinh?: number }>([
      { desc: 'a linear scale when no distribution is set', props: {}, distr: 1 },
      { desc: 'a linear scale', props: { distribution: ScaleDistribution.Linear }, distr: 1 },
      { desc: 'an ordinal scale', props: { distribution: ScaleDistribution.Ordinal }, distr: 2 },
      {
        desc: 'a log scale, base 10 by default',
        props: { distribution: ScaleDistribution.Log },
        distr: 3,
        log: 10,
      },
      {
        desc: 'a log scale with an explicit base',
        props: { distribution: ScaleDistribution.Log, log: 2 },
        distr: 3,
        log: 2,
      },
      {
        desc: 'a log scale, falling back to base 10 for a base uPlot cannot plot',
        props: { distribution: ScaleDistribution.Log, log: 7 },
        distr: 3,
        log: 10,
      },
      {
        desc: 'a symlog scale, base 10 with a linear threshold of 1 by default',
        props: { distribution: ScaleDistribution.Symlog },
        distr: 4,
        log: 10,
        asinh: 1,
      },
      {
        desc: 'a symlog scale with an explicit base and linear threshold',
        props: { distribution: ScaleDistribution.Symlog, log: 2, linearThreshold: 0.5 },
        distr: 4,
        log: 2,
        asinh: 0.5,
      },
      {
        desc: 'a symlog scale, falling back to a linear threshold of 1 when it is not positive',
        props: { distribution: ScaleDistribution.Symlog, linearThreshold: 0 },
        distr: 4,
        log: 10,
        asinh: 1,
      },
    ])('builds $desc', ({ props, distr, log, asinh }) => {
      expect(scaleOf(props)).toEqual({
        time: false,
        auto: true,
        ori: ScaleOrientation.Vertical,
        dir: ScaleDirection.Up,
        range: expect.any(Function),
        distr,
        log,
        asinh,
      });
    });

    it('leaves distr, log and asinh off a time scale, whatever distribution is asked for', () => {
      expect(scaleOf({ isTime: true, distribution: ScaleDistribution.Log, log: 2 })).toEqual({
        time: true,
        auto: false,
        ori: ScaleOrientation.Vertical,
        dir: ScaleDirection.Up,
        range: expect.any(Function),
      });
    });

    it('keeps the first scale when a key is added twice, merging only the widest min and max', () => {
      const builder = new UPlotConfigBuilder();

      builder.addScale({
        scaleKey: 'scale-y',
        orientation: ScaleOrientation.Vertical,
        direction: ScaleDirection.Up,
        isTime: false,
        min: -10,
        max: 10,
      });

      builder.addScale({
        scaleKey: 'scale-y',
        orientation: ScaleOrientation.Horizontal,
        direction: ScaleDirection.Down,
        isTime: true,
        distribution: ScaleDistribution.Log,
        min: -50,
        max: 5,
      });

      // the second call's orientation, direction, isTime and distribution are all discarded
      expect(builder.getConfig().scales).toEqual({
        'scale-y': {
          time: false,
          auto: false,
          ori: ScaleOrientation.Vertical,
          dir: ScaleDirection.Up,
          distr: 1,
          range: expect.any(Function),
        },
      });

      const scale = builder.getConfig().scales!['scale-y']!;
      const { range } = scale;
      if (typeof range !== 'function') {
        throw new Error(`expected scale.range to be a range function, got ${typeof range}`);
      }

      // uPlot asks range() for the axis limits; the merged hard limits take the lowest min and the
      // highest max of the two calls, and override the data bounds uPlot passes in.
      const plot = { scales: { 'scale-y': scale } } as unknown as Parameters<typeof range>[0];
      expect(range(plot, -999, 999, 'scale-y')).toEqual([-50, 10]);
    });
  });

  it('removes only the given hook', () => {
    const builder = new UPlotConfigBuilder();
    const first = jest.fn();
    const second = jest.fn();
    builder.addHook('init', first);
    builder.addHook('init', second);

    builder.removeHook('init', first);
    // removing a hook that isn't there, or from a type with no hooks, is a no-op
    builder.removeHook('init', first);
    builder.removeHook('ready', first);

    expect(builder.getConfig().hooks?.init).toEqual([second]);
  });

  it('disables autoscaling when both (and only) hardMin and hardMax are specified', () => {
    const builder = new UPlotConfigBuilder();

    builder.addScale({
      isTime: false,
      scaleKey: 'scale-y',
      orientation: ScaleOrientation.Vertical,
      direction: ScaleDirection.Up,
      min: -100,
      max: 100,
    });

    builder.addScale({
      isTime: false,
      scaleKey: 'scale-y2',
      orientation: ScaleOrientation.Vertical,
      direction: ScaleDirection.Up,
      min: -100,
      max: 100,
      softMin: -50,
    });

    expect(builder.getConfig().scales!['scale-y']!.auto).toEqual(false);
    expect(builder.getConfig().scales!['scale-y2']!.auto).toEqual(true);
  });

  it('allows axes configuration', () => {
    const builder = new UPlotConfigBuilder();

    builder.addAxis({
      scaleKey: 'scale-x',
      label: 'test label',
      timeZone: 'browser',
      placement: AxisPlacement.Bottom,
      isTime: false,
      formatValue: () => 'test value',
      grid: { show: false },
      show: true,
      theme: darkTheme,
      values: [],
    });

    expect(builder.getConfig()).toMatchInlineSnapshot(`
      {
        "axes": [
          {
            "filter": undefined,
            "font": "12px 'Inter', 'Helvetica', 'Arial', sans-serif",
            "gap": 5,
            "grid": {
              "show": false,
              "stroke": "rgba(240, 250, 255, 0.09)",
              "width": 1,
            },
            "incrs": undefined,
            "label": "test label",
            "labelFont": "12px 'Inter', 'Helvetica', 'Arial', sans-serif",
            "labelGap": 8,
            "labelSize": 20,
            "rotate": undefined,
            "scale": "scale-x",
            "show": true,
            "side": 2,
            "size": [Function],
            "space": [Function],
            "splits": undefined,
            "stroke": "rgb(204, 204, 220)",
            "ticks": {
              "show": true,
              "size": 4,
              "stroke": "rgba(240, 250, 255, 0.09)",
              "width": 1,
            },
            "timeZone": "browser",
            "values": [],
          },
        ],
        "cursor": {
          "drag": {
            "setScale": false,
          },
          "focus": {
            "prox": 30,
          },
          "points": {
            "fill": [Function],
            "size": [Function],
            "stroke": [Function],
            "width": [Function],
          },
        },
        "focus": {
          "alpha": 1,
        },
        "hooks": {},
        "legend": {
          "show": false,
        },
        "mode": 1,
        "ms": 1,
        "padding": [
          [Function],
          [Function],
          [Function],
          [Function],
        ],
        "scales": {},
        "select": undefined,
        "series": [
          {
            "value": [Function],
          },
        ],
        "tzDate": [Function],
      }
    `);
  });

  it('handles auto axis placement', () => {
    const builder = new UPlotConfigBuilder();

    builder.addAxis({
      scaleKey: 'y1',
      placement: AxisPlacement.Auto,
      theme: darkTheme,
    });

    builder.addAxis({
      scaleKey: 'y2',
      placement: AxisPlacement.Auto,
      theme: darkTheme,
    });

    expect(builder.getAxisPlacement('y1')).toBe(AxisPlacement.Left);
    expect(builder.getAxisPlacement('y2')).toBe(AxisPlacement.Right);
  });

  it('when fillColor is not set fill', () => {
    const builder = new UPlotConfigBuilder();
    builder.addSeries({
      drawStyle: GraphDrawStyle.Line,
      scaleKey: 'scale-x',
      lineColor: '#0000ff',
      theme: darkTheme,
    });

    expect(builder.getConfig().series[1].fill).toBe(undefined);
  });

  it('when fillOpacity is set', () => {
    const builder = new UPlotConfigBuilder();
    builder.addSeries({
      drawStyle: GraphDrawStyle.Line,
      scaleKey: 'scale-x',
      lineColor: '#FFAABB',
      fillOpacity: 50,
      theme: darkTheme,
    });

    expect(builder.getConfig().series[1].fill).toBe('#FFAABB80');
  });

  it('when fillColor is set ignore fillOpacity', () => {
    const builder = new UPlotConfigBuilder();
    builder.addSeries({
      drawStyle: GraphDrawStyle.Line,
      scaleKey: 'scale-x',
      lineColor: '#FFAABB',
      fillOpacity: 50,
      fillColor: '#FF0000',
      theme: darkTheme,
    });

    expect(builder.getConfig().series[1].fill).toBe('#FF0000');
  });

  it('when fillGradient mode is opacity', () => {
    const builder = new UPlotConfigBuilder();
    builder.addSeries({
      drawStyle: GraphDrawStyle.Line,
      scaleKey: 'scale-x',
      lineColor: '#FFAABB',
      fillOpacity: 50,
      gradientMode: GraphGradientMode.Opacity,
      theme: darkTheme,
    });

    expect(builder.getConfig().series[1].fill).toBeInstanceOf(Function);
  });

  it('allows series configuration', () => {
    const builder = new UPlotConfigBuilder();
    builder.addSeries({
      drawStyle: GraphDrawStyle.Line,
      scaleKey: 'scale-x',
      fillOpacity: 50,
      gradientMode: GraphGradientMode.Opacity,
      showPoints: VisibilityMode.Auto,
      pointSize: 5,
      lineColor: '#0000ff',
      lineWidth: 1,
      spanNulls: false,
      theme: darkTheme,
    });

    expect(builder.getConfig()).toMatchInlineSnapshot(`
      {
        "axes": [],
        "cursor": {
          "drag": {
            "setScale": false,
          },
          "focus": {
            "prox": 30,
          },
          "points": {
            "fill": [Function],
            "size": [Function],
            "stroke": [Function],
            "width": [Function],
          },
        },
        "focus": {
          "alpha": 1,
        },
        "hooks": {},
        "legend": {
          "show": false,
        },
        "mode": 1,
        "ms": 1,
        "padding": [
          [Function],
          [Function],
          [Function],
          [Function],
        ],
        "scales": {},
        "select": undefined,
        "series": [
          {
            "value": [Function],
          },
          {
            "facets": undefined,
            "fill": [Function],
            "paths": [Function],
            "points": {
              "fill": "#0000ff",
              "filter": undefined,
              "size": 5,
              "stroke": "#0000ff",
            },
            "pxAlign": undefined,
            "scale": "scale-x",
            "show": true,
            "spanGaps": false,
            "stroke": "#0000ff",
            "value": [Function],
            "width": 1,
          },
        ],
        "tzDate": [Function],
      }
    `);
  });

  describe('Stacking', () => {
    it('allows stacking config', () => {
      const builder = new UPlotConfigBuilder();
      builder.addSeries({
        drawStyle: GraphDrawStyle.Line,
        scaleKey: 'scale-x',
        fillOpacity: 50,
        gradientMode: GraphGradientMode.Opacity,
        showPoints: VisibilityMode.Auto,
        lineColor: '#0000ff',
        lineWidth: 1,
        spanNulls: false,
        theme: darkTheme,
      });
      builder.addSeries({
        drawStyle: GraphDrawStyle.Line,
        scaleKey: 'scale-x',
        fillOpacity: 50,
        gradientMode: GraphGradientMode.Opacity,
        showPoints: VisibilityMode.Auto,
        pointSize: 5,
        lineColor: '#00ff00',
        lineWidth: 1,
        spanNulls: false,
        theme: darkTheme,
      });

      builder.addSeries({
        drawStyle: GraphDrawStyle.Line,
        scaleKey: 'scale-x',
        fillOpacity: 50,
        gradientMode: GraphGradientMode.Opacity,
        showPoints: VisibilityMode.Auto,
        pointSize: 5,
        lineColor: '#ff0000',
        lineWidth: 1,
        spanNulls: false,
        theme: darkTheme,
      });

      builder.addBand({
        series: [3, 2],
        fill: 'red',
      });
      builder.addBand({
        series: [2, 1],
        fill: 'blue',
      });

      expect(builder.getConfig()).toMatchInlineSnapshot(`
        {
          "axes": [],
          "bands": [
            {
              "fill": "red",
              "series": [
                3,
                2,
              ],
            },
            {
              "fill": "blue",
              "series": [
                2,
                1,
              ],
            },
          ],
          "cursor": {
            "drag": {
              "setScale": false,
            },
            "focus": {
              "prox": 30,
            },
            "points": {
              "fill": [Function],
              "size": [Function],
              "stroke": [Function],
              "width": [Function],
            },
          },
          "focus": {
            "alpha": 1,
          },
          "hooks": {},
          "legend": {
            "show": false,
          },
          "mode": 1,
          "ms": 1,
          "padding": [
            [Function],
            [Function],
            [Function],
            [Function],
          ],
          "scales": {},
          "select": undefined,
          "series": [
            {
              "value": [Function],
            },
            {
              "facets": undefined,
              "fill": [Function],
              "paths": [Function],
              "points": {
                "fill": "#0000ff",
                "filter": undefined,
                "size": undefined,
                "stroke": "#0000ff",
              },
              "pxAlign": undefined,
              "scale": "scale-x",
              "show": true,
              "spanGaps": false,
              "stroke": "#0000ff",
              "value": [Function],
              "width": 1,
            },
            {
              "facets": undefined,
              "fill": [Function],
              "paths": [Function],
              "points": {
                "fill": "#00ff00",
                "filter": undefined,
                "size": 5,
                "stroke": "#00ff00",
              },
              "pxAlign": undefined,
              "scale": "scale-x",
              "show": true,
              "spanGaps": false,
              "stroke": "#00ff00",
              "value": [Function],
              "width": 1,
            },
            {
              "facets": undefined,
              "fill": [Function],
              "paths": [Function],
              "points": {
                "fill": "#ff0000",
                "filter": undefined,
                "size": 5,
                "stroke": "#ff0000",
              },
              "pxAlign": undefined,
              "scale": "scale-x",
              "show": true,
              "spanGaps": false,
              "stroke": "#ff0000",
              "value": [Function],
              "width": 1,
            },
          ],
          "tzDate": [Function],
        }
      `);
    });
  });

  describe('Thresholds', () => {
    it('Only adds one threshold per scale', () => {
      const builder = new UPlotConfigBuilder();
      const addHookFn = jest.fn();
      builder.addHook = addHookFn;

      builder.addThresholds({
        scaleKey: 'A',
        thresholds: {
          mode: ThresholdsMode.Absolute,
          steps: [],
        },
        config: {
          mode: GraphThresholdsStyleMode.Area,
        },
        theme: darkTheme,
      });
      builder.addThresholds({
        scaleKey: 'A',
        thresholds: {
          mode: ThresholdsMode.Absolute,
          steps: [],
        },
        config: {
          mode: GraphThresholdsStyleMode.Area,
        },
        theme: darkTheme,
      });

      expect(addHookFn).toHaveBeenCalledTimes(1);
    });
  });

  describe('Grid lines visibility', () => {
    it('handles auto behaviour', () => {
      const builder = new UPlotConfigBuilder();
      builder.addAxis({
        scaleKey: 'x',
        placement: AxisPlacement.Bottom,
        theme: darkTheme,
      });

      builder.addAxis({
        scaleKey: 'y1',
        theme: darkTheme,
      });

      builder.addAxis({
        scaleKey: 'y2',
        theme: darkTheme,
      });
      builder.addAxis({
        scaleKey: 'y3',
        theme: darkTheme,
      });

      const axesConfig = builder.getConfig().axes!;

      expect(axesConfig[0].grid!.show).toBe(true);
      expect(axesConfig[1].grid!.show).toBe(true);
      expect(axesConfig[2].grid!.show).toBe(false);
      expect(axesConfig[3].grid!.show).toBe(false);
    });

    it('handles auto behaviour with explicite grid settings', () => {
      const builder = new UPlotConfigBuilder();
      builder.addAxis({
        scaleKey: 'x',
        placement: AxisPlacement.Bottom,
        theme: darkTheme,
      });

      builder.addAxis({
        scaleKey: 'y1',
        theme: darkTheme,
      });

      builder.addAxis({
        scaleKey: 'y2',
        grid: { show: true },
        theme: darkTheme,
      });
      builder.addAxis({
        scaleKey: 'y3',
        theme: darkTheme,
      });

      const axesConfig = builder.getConfig().axes!;

      expect(axesConfig[0].grid!.show).toBe(true);
      expect(axesConfig[1].grid!.show).toBe(true);
      expect(axesConfig[2].grid!.show).toBe(true);
      expect(axesConfig[3].grid!.show).toBe(false);
    });

    it('handles explicit grid settings', () => {
      const builder = new UPlotConfigBuilder();
      builder.addAxis({
        scaleKey: 'x',
        grid: { show: false },
        placement: AxisPlacement.Bottom,
        theme: darkTheme,
      });

      builder.addAxis({
        scaleKey: 'y1',
        grid: { show: false },
        theme: darkTheme,
      });

      builder.addAxis({
        scaleKey: 'y2',
        grid: { show: true },
        theme: darkTheme,
      });

      const axesConfig = builder.getConfig().axes!;

      expect(axesConfig[0].grid!.show).toBe(false);
      expect(axesConfig[1].grid!.show).toBe(false);
      expect(axesConfig[2].grid!.show).toBe(true);
    });
  });
});
