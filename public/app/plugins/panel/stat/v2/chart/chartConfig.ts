import type uPlot from 'uplot';

import {
  colorManipulator,
  dateTimeFormat,
  type FieldConfig,
  type FieldSparkline,
  FieldType,
  formattedValueToString,
  getDisplayProcessor,
  type GrafanaTheme2,
  type TimeZone,
} from '@grafana/data';
import {
  AxisPlacement,
  GraphDrawStyle,
  GraphGradientMode,
  ScaleDirection,
  ScaleOrientation,
  VisibilityMode,
} from '@grafana/schema';
import { UPlotConfigBuilder } from '@grafana/ui';

import { type ChartSource, getYRange } from './prepareChart';

const LINE_WIDTH = 1.5;
const END_DOT_SIZE = 6;
const GRID_LINES = 2;
// Share of the y range left empty above and below the line so it is not clipped at the plot edge.
const Y_HEADROOM = 0.1;
const Y_HEADROOM_BLEED = 0.05;
const GRID_DASH = [4, 4];
const DAY_MS = 24 * 60 * 60 * 1000;

// Day-level labels for ranges of two days or more, with the time added for shorter ones.
export function formatChartTime(timestamp: number, spanMs: number, timeZone?: TimeZone): string {
  return dateTimeFormat(timestamp, { timeZone, format: spanMs >= 2 * DAY_MS ? 'MMM D' : 'MMM D, HH:mm' });
}

function getXRange(sparkline: FieldSparkline): [number, number] {
  if (sparkline.x) {
    if (sparkline.timeRange && sparkline.x.type === FieldType.time) {
      return [sparkline.timeRange.from.valueOf(), sparkline.timeRange.to.valueOf()];
    }
    const values = sparkline.x.values;
    return [values[0], values[values.length - 1]];
  }
  return [0, sparkline.y.values.length - 1];
}

/** The labels under a large chart: its first and last time. Undefined when the x values are not times. */
export function getXLabels(sparkline: FieldSparkline, timeZone?: TimeZone): [string, string] | undefined {
  if (sparkline.x?.type !== FieldType.time) {
    return undefined;
  }
  const [start, end] = getXRange(sparkline);
  return [formatChartTime(start, end - start, timeZone), formatChartTime(end, end - start, timeZone)];
}

/** Adds empty space above and below the range, except where the field sets a min or max itself. */
export function padRange(
  [rangeMin, rangeMax]: [number | null, number | null],
  field: FieldConfig,
  ratio: number
): [number, number] {
  const min = rangeMin ?? 0;
  const max = rangeMax ?? 1;
  const pad = (max - min) * ratio;
  return [field.min == null ? min - pad : min, field.max == null ? max + pad : max];
}

export interface ChartHover {
  index: number;
  value: number;
  /** Formatted with the field's display processor. */
  display: string;
  /** Formatted time of the hovered point, when the x values are times. */
  time?: string;
  left: number;
  top: number;
}

export interface ChartConfigOptions {
  getSource: () => ChartSource;
  unit?: string;
  theme: GrafanaTheme2;
  showArea: boolean;
  /** Large charts show a light grid and axis labels. */
  showAxes: boolean;
  /** The chart sits on the bottom edge of the panel, so it keeps no bottom or left room; the end dot still gets the right. */
  bleed?: boolean;
  timeZone?: TimeZone;
  onHover?: (hover: ChartHover | null) => void;
}

function createAreaFill(getSource: () => ChartSource) {
  return (u: uPlot) => {
    const { area, areaOpacity } = getSource().colors;
    const { top, height } = u.bbox;
    const gradient = u.ctx.createLinearGradient(0, top, 0, top + height);
    gradient.addColorStop(0, colorManipulator.alpha(area, areaOpacity));
    gradient.addColorStop(1, colorManipulator.alpha(area, 0));
    return gradient;
  };
}

// The shared series and axis builders have no option for a custom area fill or a dashed grid, so both are
// applied to the uPlot config they produce.
class ChartConfigBuilder extends UPlotConfigBuilder {
  constructor(
    timeZone: TimeZone | undefined,
    private readonly extras: { areaFill?: uPlot.Series.Fill; gridDash?: number[] }
  ) {
    super(timeZone);
  }

  getConfig() {
    const config = super.getConfig();
    const { areaFill, gridDash } = this.extras;
    if (areaFill && config.series[1]) {
      config.series[1].fill = areaFill;
    }
    if (gridDash) {
      config.axes?.forEach((axis) => {
        if (axis.grid) {
          axis.grid.dash = gridDash;
        }
      });
    }
    return config;
  }
}

export function prepareChartConfig(options: ChartConfigOptions): UPlotConfigBuilder {
  const { getSource, unit, theme, showArea, showAxes, bleed, timeZone, onHover } = options;
  const getLineColor = () => getSource().colors.line;
  const builder = new ChartConfigBuilder(timeZone, {
    areaFill: showArea ? createAreaFill(getSource) : undefined,
    gridDash: showAxes ? GRID_DASH : undefined,
  });

  // Leave room for the end dot so it is not clipped at the edge of the plot.
  const pad = END_DOT_SIZE / 2;
  builder.setPadding(bleed ? [pad, pad, 0, 0] : [pad, pad, pad, pad]);

  builder.setCursor({
    show: Boolean(onHover),
    x: true,
    y: false,
    drag: { x: false, y: false, setScale: false },
    focus: { prox: Infinity },
    points: { size: END_DOT_SIZE, stroke: getLineColor, fill: getLineColor },
  });

  builder.addScale({
    scaleKey: 'x',
    orientation: ScaleOrientation.Horizontal,
    direction: ScaleDirection.Right,
    isTime: false,
    range: () => getXRange(getSource().sparkline),
  });

  const grid = { show: showAxes };

  // The first and last time are drawn under the chart by StatChart, where they cannot be clipped.
  builder.addAxis({
    scaleKey: 'x',
    theme,
    placement: AxisPlacement.Hidden,
    show: false,
  });

  // The y axis draws only dashed grid lines, with no labels.
  const scaleKey = unit || '__fixed';
  builder.addScale({
    scaleKey,
    orientation: ScaleOrientation.Vertical,
    direction: ScaleDirection.Up,
    range: () => {
      const field = getSource().frame.fields[1];
      return padRange(getYRange(field), field.config, bleed ? Y_HEADROOM_BLEED : Y_HEADROOM);
    },
  });
  builder.addAxis({
    scaleKey,
    theme,
    placement: showAxes ? AxisPlacement.Left : AxisPlacement.Hidden,
    show: showAxes,
    grid,
    ticks: { show: false },
    size: 0,
    splits: (u) => {
      const min = u.scales[scaleKey].min ?? 0;
      const max = u.scales[scaleKey].max ?? 1;
      return Array.from({ length: GRID_LINES }, (_, i) => min + ((max - min) * (i + 1)) / (GRID_LINES + 1));
    },
    values: (_u, splits) => splits.map(() => ''),
  });

  builder.addSeries({
    pxAlign: false,
    scaleKey,
    theme,
    drawStyle: GraphDrawStyle.Line,
    gradientMode: GraphGradientMode.None,
    dynamicSeriesColor: getLineColor,
    lineWidth: LINE_WIDTH,
    showPoints: VisibilityMode.Always,
    pointSize: END_DOT_SIZE,
    pointsFilter: () => {
      const { markedIndex } = getSource();
      return markedIndex >= 0 ? [markedIndex] : [];
    },
  });

  if (onHover) {
    const seriesIdx = 1;
    let previous: number | null = null;
    let previousData: uPlot.AlignedData | undefined;

    builder.addHook('setCursor', (u) => {
      const idx = u.cursor.idxs?.[seriesIdx] ?? null;
      const value = idx != null ? u.data[seriesIdx]?.[idx] : null;

      if (idx == null || value == null || !Number.isFinite(value)) {
        if (previous != null) {
          previous = null;
          onHover(null);
        }
        return;
      }
      if (idx === previous && u.data === previousData) {
        return;
      }

      previous = idx;
      previousData = u.data;
      const { sparkline, frame } = getSource();
      const [xField, yField] = frame.fields;
      const display = yField.display ?? getDisplayProcessor({ field: yField, theme, timeZone });
      const [xMin, xMax] = getXRange(sparkline);
      const timestamp = xField.type === FieldType.time ? u.data[0][idx] : undefined;
      onHover({
        index: idx,
        value,
        display: formattedValueToString(display(value)),
        time: timestamp != null ? formatChartTime(timestamp, xMax - xMin, timeZone) : undefined,
        left: u.rect.left + (u.cursor.left ?? 0),
        top: u.rect.top + (u.cursor.top ?? 0),
      });
    });
    builder.addHook('setSize', (u) => {
      const { event, left: cursorLeft = -1 } = u.cursor;
      if (!event || cursorLeft < 0) {
        return;
      }

      const left = event.clientX - u.rect.left;
      const top = event.clientY - u.rect.top;
      const isOverPlot = left >= 0 && left <= u.rect.width && top >= 0 && top <= u.rect.height;
      previousData = undefined;
      u.setCursor(isOverPlot ? { left, top } : { left: -10, top: -10 });
    });
    builder.addHook('destroy', () => onHover(null));
  }

  return builder;
}
