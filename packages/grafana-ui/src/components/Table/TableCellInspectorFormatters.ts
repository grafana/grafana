import { type Geometry } from 'ol/geom';

import { type Field, type FieldSparkline, FieldType, isDataFrame, isTimeSeriesFrame } from '@grafana/data';
import { TableCellDisplayMode } from '@grafana/schema';

import { isGeometry } from './geo/utils';

export type GeometryFormatter = (value: Geometry) => string;

const AUTO_CELL_TYPE = 'auto';

/**
 * Mirrors `getCellOptions` in `TableNG/utils`: a legacy `displayMode` wins over `cellOptions.type`.
 * Kept local so the inspector formatters do not import back into `TableNG/utils`.
 */
const getCellType = (field: Field): string | undefined => {
  return field.config.custom?.displayMode ?? field.config.custom?.cellOptions?.type;
};

const toString = (value: unknown): string => {
  if (typeof value === 'string') {
    return value;
  }
  return value?.toString?.() ?? '';
};

/** The value is a geometry and should be inspected as WKT rather than as its raw OpenLayers object. */
export function isGeoValue(field: Field, value: unknown): value is Geometry {
  return field.type === FieldType.geo && isGeometry(value);
}

/** The value is rendered as a sparkline, so its inspector shows the coordinate tuples. */
export function isSparklineValue(field: Field, value: unknown): boolean {
  const cellType = getCellType(field);
  if (cellType === TableCellDisplayMode.Sparkline) {
    return true;
  }

  // Auto mode still renders a time-series frame as a sparkline; any other explicit type wins.
  if (cellType != null && cellType !== TableCellDisplayMode.Auto && cellType !== AUTO_CELL_TYPE) {
    return false;
  }

  return field.type === FieldType.frame && isDataFrame(value) && isTimeSeriesFrame(value);
}

export function prepareSparklineValue(value: unknown, field: Field): FieldSparkline | undefined {
  if (Array.isArray(value)) {
    return {
      y: {
        name: `${field.name}-sparkline`,
        type: FieldType.number,
        values: value,
        config: {},
      },
    };
  }

  if (isDataFrame(value)) {
    const timeField = value.fields.find((x) => x.type === FieldType.time);
    const numberField = value.fields.find((x) => x.type === FieldType.number);

    if (timeField && numberField) {
      return { x: timeField, y: numberField };
    }
  }

  return;
}

const formatSparkline = (value: unknown, field: Field): string => {
  const fieldSparkline = prepareSparklineValue(value, field);
  let sparklineText = '[';
  if (fieldSparkline != null) {
    // if an x value exists, render as a tuple [x,y], otherwise just y
    const buildValString: (idx: number) => string =
      fieldSparkline.x != null
        ? (idx) => `[${fieldSparkline.x!.values[idx] ?? 'null'}, ${fieldSparkline.y.values[idx] ?? 'null'}]`
        : (idx) => `${fieldSparkline.y.values[idx] ?? 'null'}`;
    for (let i = 0; i < fieldSparkline.y.values.length; i++) {
      sparklineText += `\n  ${buildValString(i)}${i === fieldSparkline.y.values.length - 1 ? '\n' : ','}`;
    }
  }
  sparklineText += ']';
  return sparklineText;
};

const formatGeometry = (value: Geometry, formatter?: GeometryFormatter): string => {
  if (formatter) {
    return formatter(value);
  }
  try {
    return JSON.stringify(value, null, 2);
  } catch {
    return toString(value);
  }
};

/** Only the code view gets the formatted version; the plain text tab keeps the raw value. */
const formatJsonForCodeEditor = (value: unknown): string => {
  if (value === null) {
    return 'null';
  }
  if (typeof value === 'string') {
    try {
      const parsed = JSON.parse(value);
      if (parsed != null && typeof parsed === 'object') {
        return JSON.stringify(parsed, null, 2);
      }
    } catch {
      // Not JSON, show it as it came.
    }
    return value.trim();
  }
  if (value != null && typeof value === 'object') {
    try {
      return JSON.stringify(value, null, 2);
    } catch {
      // Circular structures fall through to the string form.
    }
  }
  return toString(value);
};

export const formatForCodeEditor = (value: unknown, field?: Field, geometryFormatter?: GeometryFormatter): string => {
  if (field && isGeoValue(field, value)) {
    return formatGeometry(value, geometryFormatter);
  }
  if (field && isSparklineValue(field, value)) {
    return formatSparkline(value, field);
  }
  return formatJsonForCodeEditor(value);
};

export const formatForPlainText = (value: unknown, field?: Field, geometryFormatter?: GeometryFormatter): string => {
  if (field && isGeoValue(field, value)) {
    return formatGeometry(value, geometryFormatter);
  }
  if (field && isSparklineValue(field, value)) {
    return formatSparkline(value, field);
  }
  if (value != null && typeof value === 'object') {
    try {
      return JSON.stringify(value);
    } catch {
      // Circular structures fall through to the string form.
    }
  }
  return toString(value);
};
