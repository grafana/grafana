import { type Range } from 'uplot';

import {
  applyNullInsertThreshold,
  type DataFrame,
  type Field,
  type FieldSparkline,
  FieldType,
  guessDecimals,
  isLikelyAscendingVector,
  nullToValue,
  reduceField,
  ReducerID,
  roundDecimals,
  sortDataFrame,
} from '@grafana/data';

import { type StatColors } from '../color/statColors';

// Owned by Stat v2: adapted from the shared Sparkline so the chart can evolve independently.

export interface ChartSource {
  sparkline: FieldSparkline;
  frame: DataFrame;
  markedIndex: number;
  colors: StatColors['chart'];
}

export function prepareChartSource(sparkline: FieldSparkline, colors: StatColors['chart']): ChartSource | undefined {
  const frame = prepareChartFrame(sparkline);
  return frame && { sparkline, frame, markedIndex: getMarkedIndex(sparkline, frame), colors };
}

/** Builds the aligned x/y frame for a sparkline, or undefined when there are too few values to draw. */
export function prepareChartFrame(sparkline: FieldSparkline): DataFrame | undefined {
  const length = sparkline.y.values.length;
  const xField: Field = sparkline.x ?? {
    name: '',
    values: [...Array(length).keys()],
    type: FieldType.number,
    config: {},
  };

  let frame: DataFrame = { refId: 'sparkline', fields: [xField, sparkline.y], length };

  if (!isLikelyAscendingVector(xField.values)) {
    frame = sortDataFrame(frame, 0);
  }

  frame = nullToValue(
    applyNullInsertThreshold({
      frame,
      refFieldPseudoMin: sparkline.timeRange?.from.valueOf(),
      refFieldPseudoMax: sparkline.timeRange?.to.valueOf(),
    })
  );

  return frame.fields.some((f) => f.values.length <= 1) ? undefined : frame;
}

/** Index of the last point that has a real value, which is where the end dot goes. */
export function getLastValueIndex(frame: DataFrame): number {
  const values = frame.fields[1].values;
  for (let i = values.length - 1; i >= 0; i--) {
    if (typeof values[i] === 'number' && Number.isFinite(values[i])) {
      return i;
    }
  }
  return -1;
}

/**
 * Index in the prepared frame of the point to mark with the dot. It is the point the stat's calculation
 * picked (for example the max or the first value), or the last real value for calculations that do not
 * pick a single point, such as the mean.
 */
export function getMarkedIndex(sparkline: FieldSparkline, frame: DataFrame): number {
  const highlight = sparkline.highlightIndex;
  if (typeof highlight === 'number') {
    // The frame can be sorted or gain null points, so find the point again. Timestamps can repeat, so the time
    // alone can land on another row. The value picks the row the calculation selected among those.
    const time = sparkline.x ? sparkline.x.values[highlight] : highlight;
    const selected = sparkline.y.values[highlight];
    const times = frame.fields[0].values;
    const values = frame.fields[1].values;
    let index = -1;
    if (time != null) {
      index = times.findIndex((t, i) => t === time && values[i] === selected);
      if (index < 0) {
        index = times.indexOf(time);
      }
    }
    const value = values[index];
    if (index >= 0 && typeof value === 'number' && Number.isFinite(value)) {
      return index;
    }
  }
  return getLastValueIndex(frame);
}

/** The y range, never two equal values, honoring the field's min and max. */
export function getYRange(field: Field): Range.MinMax {
  const reduced = reduceField({ field, reducers: [ReducerID.min, ReducerID.max] });
  let min = Math.min(reduced.min ?? 0, field.config.min ?? Infinity);
  let max = Math.max(reduced.max ?? 0, field.config.max ?? -Infinity);

  const decimals = field.config.decimals ?? Math.max(guessDecimals(min), guessDecimals(max));
  let roundedMin = roundDecimals(min, decimals);
  let roundedMax = roundDecimals(max, decimals);

  if (roundedMin !== roundedMax) {
    return [min, max];
  }

  // uPlot would treat the rounded min and max as equal, so widen the range. The widened range still holds the
  // original values, which can be outside the rounded ones, for example -0.4 and -0.2 with no decimals.
  if (roundedMin === 0) {
    roundedMax = 1;
  } else if (roundedMin < 0) {
    roundedMin *= 2;
  } else {
    roundedMax *= 2;
  }
  return [Math.min(roundedMin, min), Math.max(roundedMax, max)];
}
