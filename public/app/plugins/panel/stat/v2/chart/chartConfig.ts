import {
  colorManipulator,
  type DataFrame,
  dateTimeFormat,
  type FieldSparkline,
  FieldType,
  formattedValueToString,
  getDisplayProcessor,
  type GrafanaTheme2,
  type TimeZone,
} from '@grafana/data';
import { AxisPlacement, GraphDrawStyle, ScaleDirection, ScaleOrientation, VisibilityMode } from '@grafana/schema';
import { UPlotConfigBuilder } from '@grafana/ui';

import { getLastValueIndex, getYRange } from './prepareChart';

export const LINE_WIDTH = 1.5;
export const END_DOT_SIZE = 6;
const AREA_FILL_ALPHA = 0.2;
const AXIS_TICKS = 4;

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
  timeZone?: TimeZone;
  onHover?: (hover: ChartHover | null) => void;
}

export function prepareChartConfig(options: ChartConfigOptions): UPlotConfigBuilder {
  const { sparkline, frame, theme, color, showArea, showAxes, timeZone, onHover } = options;
  const builder = new UPlotConfigBuilder(timeZone);

  const xField = frame.fields[0];
  const yField = frame.fields[1];
  const display = yField.display ?? getDisplayProcessor({ field: yField, theme, timeZone });
  const isTimeX = xField.type === FieldType.time;

  // Leave room for the end dot so it is not clipped at the edge of the plot.
  const pad = END_DOT_SIZE / 2;
  builder.setPadding([pad, pad, pad, pad]);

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

  const grid = { show: showAxes };
  builder.addAxis({
    scaleKey: 'x',
    theme,
    placement: showAxes ? AxisPlacement.Bottom : AxisPlacement.Hidden,
    show: showAxes,
    grid,
    ticks: { show: false },
    splits: () => {
      const [min, max] = getXRange();
      return Array.from({ length: AXIS_TICKS }, (_, i) => min + ((max - min) * i) / (AXIS_TICKS - 1));
    },
    values: (_u, splits) =>
      splits.map((v) => (isTimeX ? dateTimeFormat(v, { timeZone, format: 'HH:mm' }) : String(Math.round(v)))),
  });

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
    formatValue: (v) => formattedValueToString(display(v)),
  });

  const lastIndex = getLastValueIndex(frame);
  builder.addSeries({
    pxAlign: false,
    scaleKey,
    theme,
    drawStyle: GraphDrawStyle.Line,
    lineColor: color,
    lineWidth: LINE_WIDTH,
    fillColor: showArea ? colorManipulator.alpha(color, AREA_FILL_ALPHA) : undefined,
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
        time: timestamp != null ? dateTimeFormat(timestamp, { timeZone }) : undefined,
        left: u.rect.left + (u.cursor.left ?? 0),
        top: u.rect.top + (u.cursor.top ?? 0),
      });
    });
    builder.addHook('destroy', () => onHover(null));
  }

  return builder;
}
