import { toDataFrame } from '../../dataframe/processDataFrame';
import { FieldType, type Field } from '../../types/dataFrame';
import { type DataTransformerConfig } from '../../types/transformations';
import { mockTransformationsRegistry } from '../../utils/tests/mockTransformationsRegistry';
import { transformDataFrame } from '../transformDataFrame';

import { DataTransformerID } from './ids';
import { limitTransformer, type LimitTransformerOptions } from './limit';

describe('Limit transformer', () => {
  beforeAll(() => {
    mockTransformationsRegistry([limitTransformer]);
  });

  it('should limit the number of items by removing from the end if the number is positive', async () => {
    const testSeries = toDataFrame({
      name: 'A',
      fields: [
        { name: 'time', type: FieldType.time, values: [3000, 4000, 5000, 6000, 7000, 8000] },
        { name: 'message', type: FieldType.string, values: ['one', 'two', 'two', 'three', 'three', 'three'] },
        { name: 'values', type: FieldType.number, values: [1, 2, 2, 3, 3, 3] },
      ],
    });

    const cfg: DataTransformerConfig<LimitTransformerOptions> = {
      id: DataTransformerID.limit,
      options: {
        limitField: 3,
      },
    };

    await expect(transformDataFrame([cfg], [testSeries])).toEmitValuesWith((received) => {
      const result = received[0];
      const expected: Field[] = [
        {
          name: 'time',
          type: FieldType.time,
          state: { calcs: undefined },
          values: [3000, 4000, 5000],
          config: {},
        },
        {
          name: 'message',
          type: FieldType.string,
          state: { calcs: undefined },
          values: ['one', 'two', 'two'],
          config: {},
        },
        {
          name: 'values',
          type: FieldType.number,
          state: { calcs: undefined },
          values: [1, 2, 2],
          config: {},
        },
      ];

      expect(result[0].fields).toEqual(expected);
    });
  });

  it('should limit the number of items by removing from the front if the limit is negative', async () => {
    const testSeries = toDataFrame({
      name: 'A',
      fields: [
        { name: 'time', type: FieldType.time, values: [3000, 4000, 5000, 6000, 7000, 8000] },
        { name: 'message', type: FieldType.string, values: ['one', 'two', 'two', 'three', 'three', 'three'] },
        { name: 'values', type: FieldType.number, values: [1, 2, 2, 3, 3, 3] },
      ],
    });

    const cfg: DataTransformerConfig<LimitTransformerOptions> = {
      id: DataTransformerID.limit,
      options: {
        limitField: -3,
      },
    };

    await expect(transformDataFrame([cfg], [testSeries])).toEmitValuesWith((received) => {
      const result = received[0];
      const expected: Field[] = [
        {
          name: 'time',
          type: FieldType.time,
          state: { calcs: undefined },
          values: [6000, 7000, 8000],
          config: {},
        },
        {
          name: 'message',
          type: FieldType.string,
          state: { calcs: undefined },
          values: ['three', 'three', 'three'],
          config: {},
        },
        {
          name: 'values',
          type: FieldType.number,
          state: { calcs: undefined },
          values: [3, 3, 3],
          config: {},
        },
      ];

      expect(result[0].fields).toEqual(expected);
    });
  });

  it('should not limit the number of items if limit > number of items', async () => {
    const testSeries = toDataFrame({
      name: 'A',
      fields: [
        { name: 'time', type: FieldType.time, values: [3000, 4000, 5000, 6000, 7000, 8000] },
        { name: 'message', type: FieldType.string, values: ['one', 'two', 'two', 'three', 'three', 'three'] },
        { name: 'values', type: FieldType.number, values: [1, 2, 2, 3, 3, 3] },
      ],
    });

    const cfg: DataTransformerConfig<LimitTransformerOptions> = {
      id: DataTransformerID.limit,
      options: {
        limitField: 7,
      },
    };

    await expect(transformDataFrame([cfg], [testSeries])).toEmitValuesWith((received) => {
      const result = received[0];
      const expected: Field[] = [
        {
          name: 'time',
          type: FieldType.time,
          values: [3000, 4000, 5000, 6000, 7000, 8000],
          config: {},
        },
        {
          name: 'message',
          type: FieldType.string,
          values: ['one', 'two', 'two', 'three', 'three', 'three'],
          config: {},
        },
        {
          name: 'values',
          type: FieldType.number,
          values: [1, 2, 2, 3, 3, 3],
          config: {},
        },
      ];

      expect(result[0].fields).toEqual(expected);
    });
  });

  it.each([7, 6, -7, -6, '-7', '-6'])(
    'should keep the original frame when the limit %p does not trim it',
    async (limitField) => {
      const frame = toDataFrame({
        fields: [
          {
            name: 'time',
            type: FieldType.time,
            values: [1000, 1001, 1002, 1003, 1004, 1005],
            nanos: [1, 2, 3, 4, 5, 6],
          },
        ],
      });
      const cfg: DataTransformerConfig<LimitTransformerOptions> = {
        id: DataTransformerID.limit,
        options: { limitField },
      };

      await expect(transformDataFrame([cfg], [frame])).toEmitValuesWith(([[result]]) => {
        expect(result).toBe(frame);
        expect(result.length).toBe(6);
      });
    }
  );

  it.each([
    { limitField: 2, values: [1000, 1001], nanos: [1, 2] },
    { limitField: '-2', values: [1004, 1005], nanos: [5, 6] },
    { limitField: 0, values: [], nanos: [] },
  ])('should slice nanosecond offsets along with values for $limitField', async ({ limitField, values, nanos }) => {
    const frame = toDataFrame({
      fields: [
        {
          name: 'time',
          type: FieldType.time,
          values: [1000, 1001, 1002, 1003, 1004, 1005],
          nanos: [1, 2, 3, 4, 5, 6],
        },
      ],
    });
    frame.fields[0].state = { calcs: { min: 1000 } };
    const cfg: DataTransformerConfig<LimitTransformerOptions> = {
      id: DataTransformerID.limit,
      options: { limitField },
    };

    await expect(transformDataFrame([cfg], [frame])).toEmitValuesWith(([[result]]) => {
      expect(result.length).toBe(values.length);
      expect(result.fields[0].values).toEqual(values);
      expect(result.fields[0].nanos).toEqual(nanos);
      expect(result.fields[0].state?.calcs).toBeUndefined();
      expect(frame.fields[0].nanos).toEqual([1, 2, 3, 4, 5, 6]);
      expect(frame.fields[0].state?.calcs).toEqual({ min: 1000 });
    });
  });
});
