import {
  type DataFrame,
  dateTimeFormat,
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

import { getLastValueIndex, getYRange } from './prepareChart';

export const LINE_WIDTH = 1.5;
export const END_DOT_SIZE = 6;
// The area fades out toward the bottom of the chart.
const AREA_FILL_OPACITY = 35;
const GRID_LINES = 3;
const GRID_DASH = [4, 4];
const DAY_MS = 24 * 60 * 60 * 1000;

// Day-level labels for ranges of two days or more, with the time added for shorter ones.
export function formatChartTime(timestamp: number, spanMs: number, timeZone?: TimeZone): string {
  return dateTimeFormat(timestamp, { timeZone, format: spanMs >= 2 * DAY_MS ? 'MMM D' : 'MMM D, HH:mm' });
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
  sparkline: FieldSparkline;
  frame: DataFrame;
  theme: GrafanaTheme2;
  /** Color of the line, the area and the end dot. */
  color: string;
  showArea: boolean;
  /** Large charts show a light grid and axis labels. */
  showAxes: boolean;
  /** The chart runs to the edge of the panel, so only the top and right keep room for the end dot. */
  bleed?: boolean;
  timeZone?: TimeZone;
  onHover?: (hover: ChartHover | null) => void;
}

export function prepareChartConfig(options: ChartConfigOptions): UPlotConfigBuilder {
  const { sparkline, frame, theme, color, showArea, showAxes, bleed, timeZone, onHover } = options;
  const builder = new UPlotConfigBuilder(timeZone);

  const xField = frame.fields[0];
  const yField = frame.fields[1];
  const display = yField.display ?? getDisplayProcessor({ field: yField, theme, timeZone });
  const isTimeX = xField.type === FieldType.time;

  // Leave room for the end dot so it is not clipped at the edge of the plot.
  const pad = END_DOT_SIZE / 2;
  builder.setPadding(bleed ? [pad, pad, 0, 0] : [pad, pad, pad, pad]);

  builder.setCursor({
    show: Boolean(onHover),
    x: true,
    y: false,
    drag: { x: false, y: false, setScale: false },
    focus: { prox: Infinity },
    points: { size: END_DOT_SIZE, stroke: color, fill: color },
  });

  const getXRange = (): [number, number] => {
    if (sparkline.x) {
      if (sparkline.timeRange && isTimeX) {
        return [sparkline.timeRange.from.valueOf(), sparkline.timeRange.to.valueOf()];
      }
      const values = sparkline.x.values;
      return [values[0], values[values.length - 1]];
    }
    return [0, sparkline.y.values.length - 1];
  };

  builder.addScale({
    scaleKey: 'x',
    orientation: ScaleOrientation.Horizontal,
    direction: ScaleDirection.Right,
    isTime: false,
    range: getXRange,
  });

  const [xMin, xMax] = getXRange();
  const spanMs = isTimeX ? xMax - xMin : 0;
  const grid = { show: showAxes };

  // Only the first and last point are labeled, so the axis stays quiet.
  builder.addAxis({
    scaleKey: 'x',
    theme,
    placement: showAxes ? AxisPlacement.Bottom : AxisPlacement.Hidden,
    show: showAxes,
    grid: { show: false },
    ticks: { show: false },
    splits: () => [xMin, xMax],
    values: (_u, splits) => splits.map((v) => (isTimeX ? formatChartTime(v, spanMs, timeZone) : String(Math.round(v)))),
  });

  // The y axis draws only dashed grid lines, with no labels.
  const scaleKey = yField.config.unit || '__fixed';
  builder.addScale({
    scaleKey,
    orientation: ScaleOrientation.Vertical,
    direction: ScaleDirection.Up,
    range: () => getYRange(yField),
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

  if (showAxes) {
    // The shared axis builder has no dash option, so set it once uPlot has built its axes.
    builder.addHook('init', (u) => {
      u.axes.forEach((axis) => {
        if (axis.grid) {
          axis.grid.dash = GRID_DASH;
        }
      });
    });
  }

  const lastIndex = getLastValueIndex(frame);
  builder.addSeries({
    pxAlign: false,
    scaleKey,
    theme,
    drawStyle: GraphDrawStyle.Line,
    lineColor: color,
    lineWidth: LINE_WIDTH,
    fillColor: showArea ? color : undefined,
    fillOpacity: showArea ? AREA_FILL_OPACITY : 0,
    gradientMode: showArea ? GraphGradientMode.Opacity : GraphGradientMode.None,
    showPoints: lastIndex >= 0 ? VisibilityMode.Always : VisibilityMode.Never,
    pointSize: END_DOT_SIZE,
    pointColor: color,
    pointsFilter: lastIndex >= 0 ? [lastIndex] : undefined,
  });

  if (onHover) {
    const seriesIdx = 1;
    let previous: number | null = null;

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
      if (idx === previous) {
        return;
      }

      previous = idx;
      const timestamp = isTimeX ? u.data[0][idx] : undefined;
      onHover({
        index: idx,
        value,
        display: formattedValueToString(display(value)),
        time: timestamp != null ? formatChartTime(timestamp, spanMs, timeZone) : undefined,
        left: u.rect.left + (u.cursor.left ?? 0),
        top: u.rect.top + (u.cursor.top ?? 0),
      });
    });
    builder.addHook('destroy', () => onHover(null));
  }

  return builder;
}
