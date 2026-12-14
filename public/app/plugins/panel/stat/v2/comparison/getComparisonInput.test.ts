import {
  createTheme,
  dateTime,
  FieldType,
  NullValueMode,
  getFieldDisplayValues,
  getDefaultTimeRange,
  MappingType,
  toDataFrame,
  type FieldDisplay,
  type ValueMapping,
} from '@grafana/data';

import { getComparisonInput } from './getComparisonInput';

const theme = createTheme();

function displayValue(
  values: Array<number | null>,
  unit?: string,
  mappings?: ValueMapping[],
  nullValueMode?: NullValueMode
): FieldDisplay {
  const frame = toDataFrame({
    fields: [
      { name: 'time', type: FieldType.time, values: values.map((_, i) => i + 1) },
      { name: 'value', type: FieldType.number, values, config: { ...(unit ? { unit } : {}), mappings, nullValueMode } },
    ],
  });

  return getFieldDisplayValues({
    data: [frame],
    reduceOptions: { calcs: ['lastNotNull'], values: false },
    fieldConfig: { defaults: { ...(unit ? { unit } : {}), mappings, nullValueMode }, overrides: [] },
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
    expect(input.startText).toBe(String(first));
    expect(input.absoluteChange).toBe(diff);
  });

  it('formats the absolute change and previous value with the field unit', () => {
    const input = getComparisonInput(displayValue([1000, 1291], 'bytes'), theme, 'utc', undefined)!;

    expect(input.absoluteText).toBe('291 B');
    expect(input.startText).toBe('1000 B');
  });

  it('describes the time range', () => {
    const range = getDefaultTimeRange();
    const to = dateTime(range.to);
    const from = dateTime(to).subtract(7, 'days');
    const input = getComparisonInput(displayValue([1, 2]), theme, 'utc', { ...range, from, to })!;

    expect(input.durationText).toBe('7d');
  });

  it('keeps the absolute change when the start is zero and the percent is infinite', () => {
    const value = displayValue([0, 10]);
    expect(value.display.percentChange).toBe(Infinity);

    const input = getComparisonInput(value, theme, 'utc', undefined)!;

    expect(input.percentChange).toBeUndefined();
    expect(input.absoluteChange).toBe(10);
    expect(input.absoluteText).toBe('10');
  });

  it('keeps the absolute change when nothing changes from zero to zero and the percent is not a number', () => {
    const value = displayValue([0, 0]);
    expect(value.display.percentChange).toBeNaN();

    const input = getComparisonInput(value, theme, 'utc', undefined)!;

    expect(input.percentChange).toBeUndefined();
    expect(input.absoluteChange).toBe(0);
    expect(input.absoluteText).toBe('0');
  });

  it.each([
    ['one value', [5]],
    ['one value between nulls', [null, 5, null]],
  ])('returns undefined for %s, which has nothing to compare', (_, values) => {
    expect(getComparisonInput(displayValue(values), theme, 'utc', undefined)).toBeUndefined();
  });

  it('formats the change without value mappings and the starting value with them', () => {
    const mappings: ValueMapping[] = [
      { type: MappingType.RangeToText, options: { from: 0, to: 10, result: { text: 'OK' } } },
    ];

    const input = getComparisonInput(displayValue([20, 25], undefined, mappings), theme, 'utc', undefined)!;
    expect(input.absoluteText).toBe('5');

    const mapped = getComparisonInput(displayValue([5, 25], undefined, mappings), theme, 'utc', undefined)!;
    expect(mapped.startText).toBe('OK');
    expect(mapped.absoluteText).toBe('20');
  });

  it('formats the change with the unit of the field', () => {
    const input = getComparisonInput(displayValue([20, 25], 'percent'), theme, 'utc', undefined)!;
    expect(input.absoluteText).toBe('5%');
  });

  it('compares a single value with the null that is treated as zero', () => {
    const input = getComparisonInput(
      displayValue([null, 5], undefined, undefined, NullValueMode.AsZero),
      theme,
      'utc',
      undefined
    );

    expect(input?.absoluteChange).toBe(5);
    expect(input?.absoluteText).toBe('5');
  });

  it('shows the change of a boolean field as a number, not as a state', () => {
    const input = getComparisonInput(displayValue([0, 1], 'bool'), theme, 'utc', undefined)!;
    expect(input.absoluteText).toBe('1');
  });

  it('shows the change of a date field as a duration, not as a timestamp', () => {
    const input = getComparisonInput(displayValue([0, 120000], 'dateTimeAsIso'), theme, 'utc', undefined)!;
    expect(input.absoluteText).toBe('2 minutes');
  });

  it('shows the change of a time field as a duration, with or without a unit', () => {
    const timeValue = (unit?: string) => {
      const frame = toDataFrame({
        fields: [{ name: 'when', type: FieldType.time, values: [0, 120000], config: unit ? { unit } : {} }],
      });
      return getFieldDisplayValues({
        data: [frame],
        reduceOptions: { calcs: ['lastNotNull'], values: false, fields: '/.*/' },
        fieldConfig: { defaults: unit ? { unit } : {}, overrides: [] },
        replaceVariables: (v: string) => v,
        percentChange: true,
        theme,
      })[0];
    };

    for (const unit of [undefined, 'dateTimeAsIso', 'time:YYYY-MM-DD']) {
      const input = getComparisonInput(timeValue(unit), theme, 'utc', undefined);
      expect(input?.absoluteText).toBe('2 minutes');
    }
  });

  it('returns undefined when there is no percent change', () => {
    const value = displayValue([1, 2]);
    value.display.percentChange = undefined;

    expect(getComparisonInput(value, theme, 'utc', undefined)).toBeUndefined();
  });
});
