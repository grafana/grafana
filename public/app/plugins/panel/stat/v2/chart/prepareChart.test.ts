import { type FieldSparkline, FieldType } from '@grafana/data';

import { getLastValueIndex, getYRange, prepareChartFrame } from './prepareChart';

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

  it('respects the configured min and max', () => {
    const { y } = sparkline([5, 6, 7]);
    y.config = { min: 0, max: 100 };

    expect(getYRange(y)).toEqual([0, 100]);
  });
});
