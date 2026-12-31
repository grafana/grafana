import { render } from '@testing-library/react';

import { createDataFrame, createTheme, type Field, FieldType, NullValueMode } from '@grafana/data';
import { TableCellDisplayMode } from '@grafana/schema';

import { getSparklineRangeForScope } from '../utils';

import { SparklineCell } from './SparklineCell';

jest.mock('../../../Sparkline/Sparkline', () => ({ Sparkline: () => null }));

describe('SparklineCell', () => {
  it('keeps row bounds independent of a previously rendered column range', () => {
    const series = (values: number[]) =>
      createDataFrame({
        fields: [
          { name: 'time', type: FieldType.time, values: [0, 1000] },
          { name: 'value', type: FieldType.number, values, config: { nullValueMode: NullValueMode.AsZero } },
        ],
      });
    const first = series([5, NaN]);
    const field: Field = {
      name: 'trend',
      type: FieldType.frame,
      config: {
        custom: { cellOptions: { type: TableCellDisplayMode.Sparkline, rangeScope: 'column', hideValue: true } },
      },
      values: [first, series([10, 100])],
    };
    const frame = createDataFrame({ fields: [field] });

    render(<SparklineCell field={field} frame={frame} rowIdx={0} value={first} theme={createTheme()} width={120} />);

    expect(getSparklineRangeForScope('row', field, frame, 0)).toEqual({ min: 0, max: 5, delta: 5 });
    expect(first.fields[1].values).toEqual([5, NaN]);
    expect(first.fields[0].config.interval).toBeUndefined();
  });
});
