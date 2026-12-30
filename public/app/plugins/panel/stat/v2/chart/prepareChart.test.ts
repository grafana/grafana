import { createTheme, type FieldSparkline, FieldType, getFieldDisplayValues, toDataFrame } from '@grafana/data';

import { getLastValueIndex, getMarkedIndex, getYRange, prepareChartFrame } from './prepareChart';

function sparkline(y: Array<number | null>, x?: number[]): FieldSparkline {
  return {
    x: { name: 'time', type: FieldType.time, values: x ?? y.map((_, i) => (i + 1) * 1000), config: {} },
    y: { name: 'value', type: FieldType.number, values: y, config: {} },
  };
}

describe('prepareChartFrame', () => {
  it('returns an aligned time and value frame', () => {
    const frame = prepareChartFrame(sparkline([1, 2, 3]))!;

    expect(frame.fields).toHaveLength(2);
    expect(frame.fields[1].values).toEqual([1, 2, 3]);
  });

  it('sorts points that arrive out of order by time', () => {
    const frame = prepareChartFrame(sparkline([3, 1, 2], [3000, 1000, 2000]))!;

    expect(frame.fields[0].values).toEqual([1000, 2000, 3000]);
    expect(frame.fields[1].values).toEqual([1, 2, 3]);
  });

  it('returns undefined when there are fewer than two values', () => {
    expect(prepareChartFrame(sparkline([1]))).toBeUndefined();
  });
});

describe('getLastValueIndex', () => {
  it('is the last point', () => {
    expect(getLastValueIndex(prepareChartFrame(sparkline([1, 5, 2]))!)).toBe(2);
  });

  it('skips trailing gaps so the dot sits on a real value', () => {
    const frame = prepareChartFrame(sparkline([1, 5, 2, 7]))!;
    frame.fields[1].values = [1, 5, 2, null];

    expect(getLastValueIndex(frame)).toBe(2);
  });

  it('is -1 when there are no values', () => {
    const frame = prepareChartFrame(sparkline([1, 2]))!;
    frame.fields[1].values = [null, null];

    expect(getLastValueIndex(frame)).toBe(-1);
  });
});

describe('getYRange', () => {
  it('spans the min and max of a series with spikes and dips', () => {
    expect(getYRange(sparkline([5, 40, 2, 18, 33]).y)).toEqual([2, 40]);
  });

  it('widens a flat series so the range is never empty', () => {
    const [min, max] = getYRange(sparkline([5, 5, 5]).y);

    expect(Number(max)).toBeGreaterThan(Number(min));
  });

  it.each([
    ['negative values that round to zero', [-0.4, -0.2]],
    ['positive values that round to zero', [0.2, 0.4]],
    ['negative values that round to the same integer', [-4.6, -4.5]],
    ['positive values that round to the same integer', [4.5, 4.6]],
  ])('keeps every sample inside the widened range: %s', (_name, values) => {
    const { y } = sparkline(values);
    y.config = { decimals: 0 };

    const [min, max] = getYRange(y);

    expect(Number(max)).toBeGreaterThan(Number(min));
    values.forEach((v) => {
      expect(v).toBeGreaterThanOrEqual(Number(min));
      expect(v).toBeLessThanOrEqual(Number(max));
    });
  });

  it('respects the configured min and max', () => {
    const { y } = sparkline([5, 6, 7]);
    y.config = { min: 0, max: 100 };

    expect(getYRange(y)).toEqual([0, 100]);
  });
});

describe('getMarkedIndex', () => {
  it('marks the point the calculation picked', () => {
    const s = { ...sparkline([5, 40, 2, 18]), highlightIndex: 1 };

    expect(getMarkedIndex(s, prepareChartFrame(s)!)).toBe(1);
  });

  it('marks the last value for calculations that pick no point', () => {
    const s = sparkline([5, 40, 2, 18]);

    expect(getMarkedIndex(s, prepareChartFrame(s)!)).toBe(3);
  });

  it('finds the point again when the frame is sorted', () => {
    // The max (40, at original index 0) ends up at index 2 after sorting by time.
    const s = { ...sparkline([40, 5, 18], [3000, 1000, 2000]), highlightIndex: 0 };

    expect(getMarkedIndex(s, prepareChartFrame(s)!)).toBe(2);
  });

  it('marks the selected row when timestamps repeat', () => {
    // Max picks index 1 (9), which shares its time with index 0 (2).
    const s = { ...sparkline([2, 9, 3], [1000, 1000, 2000]), highlightIndex: 1 };
    const frame = prepareChartFrame(s)!;

    expect(frame.fields[1].values[getMarkedIndex(s, frame)]).toBe(9);
  });

  it('marks the selected row when timestamps repeat and the frame is sorted', () => {
    const s = { ...sparkline([3, 2, 9], [3000, 1000, 1000]), highlightIndex: 2 };
    const frame = prepareChartFrame(s)!;

    expect(frame.fields[1].values[getMarkedIndex(s, frame)]).toBe(9);
  });

  it('falls back to the last value when the marked point has no value', () => {
    const s = { ...sparkline([5, null, 18]), highlightIndex: 1 };

    expect(getMarkedIndex(s, prepareChartFrame(s)!)).toBe(2);
  });
});

describe('getMarkedIndex with the calculation from the panel', () => {
  const values = [12, 40, 8, 25, 31, 6, 18];

  function marked(calc: string) {
    const [value] = getFieldDisplayValues({
      data: [
        toDataFrame({
          fields: [
            { name: 'time', type: FieldType.time, values: values.map((_, i) => (i + 1) * 1000) },
            { name: 'value', type: FieldType.number, values },
          ],
        }),
      ],
      reduceOptions: { calcs: [calc], values: false },
      fieldConfig: { defaults: {}, overrides: [] },
      replaceVariables: (v: string) => v,
      sparkline: true,
      theme: createTheme(),
    });
    return getMarkedIndex(value.sparkline!, prepareChartFrame(value.sparkline!)!);
  }

  it.each([
    ['max', 1],
    ['min', 5],
    ['first', 0],
    ['last', 6],
    ['lastNotNull', 6],
    ['firstNotNull', 0],
  ])('%s marks index %s', (calc, index) => {
    expect(marked(calc)).toBe(index);
  });

  it.each(['mean', 'median', 'sum'])('%s marks the last value', (calc) => {
    expect(marked(calc)).toBe(values.length - 1);
  });
});
