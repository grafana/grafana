import {
  createTheme,
  dateTime,
  FieldType,
  getFieldDisplayValues,
  getDefaultTimeRange,
  toDataFrame,
  type FieldDisplay,
} from '@grafana/data';

import { getComparisonInput } from './getComparisonInput';

const theme = createTheme();

function displayValue(values: Array<number | null>, unit?: string): FieldDisplay {
  const frame = toDataFrame({
    fields: [
      { name: 'time', type: FieldType.time, values: values.map((_, i) => i + 1) },
      { name: 'value', type: FieldType.number, values, config: unit ? { unit } : {} },
    ],
  });

  return getFieldDisplayValues({
    data: [frame],
    reduceOptions: { calcs: ['lastNotNull'], values: false },
    fieldConfig: { defaults: unit ? { unit } : {}, overrides: [] },
    replaceVariables: (v: string) => v,
    percentChange: true,
    theme,
  })[0];
}

describe('getComparisonInput', () => {
  it.each([
    ['rising', [10, 20, 30]],
    ['falling', [30, 20, 10]],
    ['with leading and trailing nulls', [null, 10, 25, null]],
    ['negative values', [-10, -5, -20]],
  ])('absolute and percent change come from the same first and last values: %s', (_name, values) => {
    const value = displayValue(values);

    const input = getComparisonInput(value, theme, 'utc', undefined)!;

    const nonNull = values.filter((v): v is number => v != null);
    const first = nonNull[0];
    const diff = nonNull[nonNull.length - 1] - first;
    expect(input.percentChange).toBeCloseTo((diff / first) * 100);
    expect(input.absoluteText).toBe(String(Math.abs(diff)));
    expect(input.previousText).toBe(String(first));
  });

  it('formats the absolute change and previous value with the field unit', () => {
    const input = getComparisonInput(displayValue([1000, 1291], 'bytes'), theme, 'utc', undefined)!;

    expect(input.absoluteText).toBe('291 B');
    expect(input.previousText).toBe('1000 B');
  });

  it('describes the time range', () => {
    const range = getDefaultTimeRange();
    const to = dateTime(range.to);
    const from = dateTime(to).subtract(7, 'days');
    const input = getComparisonInput(displayValue([1, 2]), theme, 'utc', { ...range, from, to })!;

    expect(input.durationText).toBe('7d');
  });

  it('returns undefined when there is no percent change', () => {
    const value = displayValue([1, 2]);
    value.display.percentChange = undefined;

    expect(getComparisonInput(value, theme, 'utc', undefined)).toBeUndefined();
  });
});
