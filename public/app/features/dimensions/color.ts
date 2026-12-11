import { isNumber } from 'lodash';

import {
  type DataFrame,
  type Field,
  FieldType,
  getDisplayProcessor,
  getFieldColorModeForField,
  type GrafanaTheme2,
  getFieldConfigWithMinMax,
  type NumericRange,
  type PanelData,
  reduceField,
  ReducerID,
  toUtc,
} from '@grafana/data';
import { config } from '@grafana/runtime';
import { type ColorDimensionConfig } from '@grafana/schema';

import { type DimensionSupplier } from './types';
import { findField, getLastNotNullFieldValue } from './utils';

//---------------------------------------------------------
// Color dimension
//---------------------------------------------------------

export function getColorDimension(
  frame: DataFrame | undefined,
  config: ColorDimensionConfig,
  theme: GrafanaTheme2
): DimensionSupplier<string> {
  return getColorDimensionForField(findField(frame, config.field), config, theme);
}

function getColorDimensionForField(
  field: Field | undefined,
  config: ColorDimensionConfig,
  theme: GrafanaTheme2
): DimensionSupplier<string> {
  if (!field) {
    const v = theme.visualization.getColorByName(config.fixed ?? 'grey');
    return {
      isAssumed: Boolean(config.field?.length) || !config.fixed,
      fixed: v,
      value: () => v,
      get: (i) => v,
    };
  }

  // Use the expensive color calculation by value
  const mode = getFieldColorModeForField(field);
  if (mode.isByValue || field.config.mappings?.length) {
    // Force this to use local min/max for range
    if (field.type === FieldType.time) {
      // The local min/max is only calculated for number fields, so time fields need their own range
      const range = getTimeFieldRange(field);
      if (range) {
        field = {
          ...field,
          config: { ...field.config, min: range.min, max: range.max },
          state: { ...field.state, range },
        };
      }
    } else {
      const config = getFieldConfigWithMinMax(field, true);
      if (config !== field.config) {
        field = { ...field, config };
        field.state = undefined;
      }
    }

    const disp = getDisplayProcessor({ field, theme });
    const getColor = (value: unknown): string => {
      return disp(value).color ?? '#ccc';
    };

    return {
      field,
      get: (index: number): string => getColor(field!.values[index]),
      value: () => getColor(getLastNotNullFieldValue(field!)),
    };
  }

  // Typically series or fixed color (does not depend on value)
  const fixed = mode.getCalculator(field, theme)(0, 0);
  return {
    fixed,
    value: () => fixed,
    get: (i) => fixed,
    field,
  };
}

function getTimeFieldRange(field: Field): NumericRange | undefined {
  let { min, max } = field.config;

  if (!isNumber(min) || !isNumber(max)) {
    const stats = reduceField({ field, reducers: [ReducerID.min, ReducerID.max] });
    let valuesMin = stats[ReducerID.min];
    let valuesMax = stats[ReducerID.max];

    if (!isNumber(valuesMin) || !isNumber(valuesMax)) {
      [valuesMin, valuesMax] = getDateValuesMinMax(field.values);
    }
    if (!isNumber(min)) {
      min = valuesMin;
    }
    if (!isNumber(max)) {
      max = valuesMax;
    }
  }

  if (!isNumber(min) || !isNumber(max)) {
    return undefined;
  }

  return { min, max, delta: max - min };
}

// The reducer only compares numbers, but time values can be date strings that the display processor converts
function getDateValuesMinMax(values: unknown[]): [number | undefined, number | undefined] {
  let min = Infinity;
  let max = -Infinity;

  for (const value of values) {
    const time = typeof value === 'string' ? toUtc(value).valueOf() : value instanceof Date ? value.valueOf() : NaN;
    if (time < min) {
      min = time;
    }
    if (time > max) {
      max = time;
    }
  }

  return min <= max ? [min, max] : [undefined, undefined];
}

export function getColorDimensionFromData(
  data: PanelData | undefined,
  cfg: ColorDimensionConfig
): DimensionSupplier<string> {
  if (data?.series && cfg.field) {
    for (const frame of data.series) {
      const d = getColorDimension(frame, cfg, config.theme2);
      if (!d.isAssumed || data.series.length === 1) {
        return d;
      }
    }
  }
  return getColorDimension(undefined, cfg, config.theme2);
}
