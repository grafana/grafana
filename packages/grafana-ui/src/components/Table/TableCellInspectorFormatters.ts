import { type Geometry } from 'ol/geom';

import { type Field, type FieldSparkline, FieldType, isDataFrame } from '@grafana/data';

import { isJsonObjectOrArrayString, isSparklineValue } from './cellUtils';
import { isGeometry } from './geo/utils';

export type GeometryFormatter = (value: Geometry) => string;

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

/**
 * Pretty-prints valid JSON text with two-space indentation, like JSON.stringify(JSON.parse(text), null, 2),
 * but copies every token (numbers, strings, literals) verbatim so numeric text keeps its original digits.
 */
function prettyPrintJson(text: string): string {
  let pos = 0;
  const parts: string[] = [];

  const skipWhitespace = () => {
    while (pos < text.length && (text[pos] === ' ' || text[pos] === '\n' || text[pos] === '\r' || text[pos] === '\t')) {
      pos++;
    }
  };

  const readString = (): string => {
    const start = pos;
    pos++; // opening quote
    while (pos < text.length) {
      const ch = text[pos];
      if (ch === '\\') {
        pos += 2;
      } else if (ch === '"') {
        pos++;
        return text.slice(start, pos);
      } else {
        pos++;
      }
    }
    throw new Error('Unterminated string');
  };

  const newline = (depth: number) => '\n' + '  '.repeat(depth);

  const readValue = (depth: number): void => {
    skipWhitespace();
    const ch = text[pos];
    if (ch === '{' || ch === '[') {
      const isObject = ch === '{';
      const close = isObject ? '}' : ']';
      pos++;
      skipWhitespace();
      if (text[pos] === close) {
        pos++;
        parts.push(ch + close);
        return;
      }
      parts.push(ch);
      let first = true;
      while (true) {
        if (!first) {
          skipWhitespace();
          if (text[pos] !== ',') {
            throw new Error('Expected comma');
          }
          pos++;
          parts.push(',');
        }
        first = false;
        parts.push(newline(depth + 1));
        if (isObject) {
          skipWhitespace();
          if (text[pos] !== '"') {
            throw new Error('Expected key');
          }
          parts.push(readString(), ': ');
          skipWhitespace();
          if (text[pos] !== ':') {
            throw new Error('Expected colon');
          }
          pos++;
        }
        readValue(depth + 1);
        skipWhitespace();
        if (text[pos] === close) {
          pos++;
          parts.push(newline(depth), close);
          return;
        }
      }
    }
    if (ch === '"') {
      parts.push(readString());
      return;
    }
    // Number or literal (true, false, null): copy verbatim.
    const start = pos;
    while (pos < text.length && !/[\s,\]}:]/.test(text[pos])) {
      pos++;
    }
    if (pos === start) {
      throw new Error('Unexpected token');
    }
    parts.push(text.slice(start, pos));
  };

  readValue(0);
  return parts.join('');
}

/** Only the code view gets the formatted version; the plain text tab keeps the raw value. */
const formatJsonForCodeEditor = (value: unknown): string => {
  if (value === null) {
    return 'null';
  }
  if (typeof value === 'string') {
    if (isJsonObjectOrArrayString(value)) {
      // Re-indent the original text instead of round-tripping through JSON.parse, which would
      // round integers beyond Number.MAX_SAFE_INTEGER (e.g. 9007199254740993 -> 9007199254740992).
      try {
        return prettyPrintJson(value.trim());
      } catch {
        return value;
      }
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
