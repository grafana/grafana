import { difference } from 'lodash';

import { guessFieldTypeFromValue } from '../dataframe/guessFieldType';
import { createDataFrame } from '../dataframe/processDataFrame';
import { NullValueMode } from '../types/data';
import { type Field, FieldType } from '../types/dataFrame';

import { fieldReducers, ReducerID, reduceField, defaultCalcs, getFieldTypeForReducer } from './fieldReducer';

/**
 * Run a reducer and get back the value
 */
function reduce(field: Field, id: string) {
  return reduceField({ field, reducers: [id] })[id];
}

function createField<T>(name: string, values?: T[], type?: FieldType): Field<T> {
  const arr = values ?? [];
  return {
    name,
    config: {},
    type: type ? type : guessFieldTypeFromValue(arr[0]),
    values: arr,
  };
}

describe('fieldReducer.ts', () => {
  it.each([
    [ReducerID.last, true],
    ['avg', true],
    ['p95', true],
    [ReducerID.delta, false],
    [ReducerID.allIsNull, false],
    [ReducerID.allValues, false],
  ])('reports whether %s preserves the input range', (id, preservesRange) => {
    expect(fieldReducers.get(id).preservesRange ?? false).toBe(preservesRange);
  });

  describe('Stats Calculators', () => {
    const basicTable = createDataFrame({
      fields: [
        { name: 'a', values: [10, 20] },
        { name: 'b', values: [20, 30] },
        { name: 'c', values: [30, 40] },
      ],
    });

    it('should load all standard stats', () => {
      for (const id of Object.keys(ReducerID)) {
        const reducer = fieldReducers.getIfExists(id);
        const found = reducer ? reducer.id : '<NOT FOUND>';
        expect(found).toEqual(id);
      }
    });

    it('should fail to load unknown stats', () => {
      const names = ['not a stat', ReducerID.max, ReducerID.min, 'also not a stat'];
      const stats = fieldReducers.list(names);
      expect(stats.length).toBe(2);

      const found = stats.map((v) => v.id);
      const notFound = difference(names, found);
      expect(notFound.length).toBe(2);

      expect(notFound[0]).toBe('not a stat');
    });

    it('should calculate basic stats', () => {
      const stats = reduceField({
        field: basicTable.fields[0],
        reducers: [
          ReducerID.first,
          ReducerID.last,
          ReducerID.mean,
          ReducerID.count,
          ReducerID.diffperc,
          ReducerID.delta,
        ],
      });

      expect(stats.first).toEqual(10);
      expect(stats.last).toEqual(20);
      expect(stats.mean).toEqual(15);
      expect(stats.count).toEqual(2);
      expect(stats.diffperc).toEqual(100);
      expect(stats.delta).toEqual(10);
    });

    it('should handle undefined field data without crashing', () => {
      const stats = reduceField({
        field: { name: 'a', values: undefined as unknown as unknown[], config: {}, type: FieldType.number },
        reducers: [ReducerID.first, ReducerID.last, ReducerID.mean, ReducerID.count],
      });

      expect(stats).toEqual(defaultCalcs);
    });

    it('should support a single stat also', () => {
      basicTable.fields[0].state = undefined; // clear the cache
      const stats = reduceField({
        field: basicTable.fields[0],
        reducers: [ReducerID.first],
      });

      // Should do the simple version that just looks up value
      expect(Object.keys(stats).length).toEqual(1);
      expect(stats.first).toEqual(10);
    });

    it('should get non standard stats', () => {
      const stats = reduceField({
        field: basicTable.fields[0],
        reducers: [ReducerID.distinctCount, ReducerID.changeCount, ReducerID.variance, ReducerID.stdDev],
      });

      expect(stats.distinctCount).toEqual(2);
      expect(stats.changeCount).toEqual(1);
      expect(stats.variance).toEqual(25);
      expect(stats.stdDev).toEqual(5);
    });

    it('should calculate step', () => {
      const stats = reduceField({
        field: createField('x', [100, 200, 300, 400]),
        reducers: [ReducerID.step, ReducerID.delta],
      });

      expect(stats.step).toEqual(100);
      expect(stats.delta).toEqual(300);
    });

    it('should calculate unique values', () => {
      const stats = reduceField({
        field: createField('x', [1, 2, 2, 3, 1]),
        reducers: [ReducerID.uniqueValues],
      });

      expect(stats.uniqueValues).toEqual([1, 2, 3]);
    });

    it('consistently check allIsNull/allIsZero', () => {
      const empty = createField('x');
      const allNull = createField('x', [null, null, null, null]);
      const allUndefined = createField('x', [undefined, undefined, undefined, undefined]);
      const allZero = createField('x', [0, 0, 0, 0]);

      expect(reduce(empty, ReducerID.allIsNull)).toEqual(true);
      expect(reduce(allNull, ReducerID.allIsNull)).toEqual(true);
      expect(reduce(allUndefined, ReducerID.allIsNull)).toEqual(true);

      expect(reduce(empty, ReducerID.allIsZero)).toEqual(false);
      expect(reduce(allNull, ReducerID.allIsZero)).toEqual(false);
      expect(reduce(allZero, ReducerID.allIsZero)).toEqual(true);
    });

    it('consistent results for first/last value with null', () => {
      const info = [
        {
          data: [null, 200, null], // first/last value is null
          result: 200,
        },
        {
          data: [null, null, null], // All null
          result: null,
        },
        {
          data: [undefined, undefined, undefined], // Empty row
          result: null,
        },
      ];

      const stats = reduceField({
        field: createField('x', info[0].data),
        reducers: [ReducerID.first, ReducerID.last, ReducerID.firstNotNull, ReducerID.lastNotNull, ReducerID.diffperc], // uses standard path
      });
      expect(stats[ReducerID.first]).toEqual(null);
      expect(stats[ReducerID.last]).toEqual(null);
      expect(stats[ReducerID.firstNotNull]).toEqual(200);
      expect(stats[ReducerID.lastNotNull]).toEqual(200);
      expect(stats[ReducerID.diffperc]).toEqual(0);

      const reducers = [ReducerID.lastNotNull, ReducerID.firstNotNull];
      for (const input of info) {
        for (const reducer of reducers) {
          const v1 = reduceField({
            field: createField('x', input.data),
            reducers: [reducer, ReducerID.mean], // uses standard path
          })[reducer];

          const v2 = reduceField({
            field: createField('x', input.data),
            reducers: [reducer], // uses optimized path
          })[reducer];

          if (v1 !== v2 || v1 !== input.result) {
            const msg =
              `Invalid ${reducer} result for: ` +
              input.data.join(', ') +
              ` Expected: ${input.result}` + // configured
              ` Received: Multiple: ${v1}, Single: ${v2}`;
            expect(msg).toEqual(null);
          }
        }
      }
    });

    it('consistent results for first/last value with NaN', () => {
      const info = [
        {
          data: [NaN, 200, NaN], // first/last value is NaN
          result: 200,
        },
        {
          data: [NaN, NaN, NaN], // All NaN
          result: null,
        },
        {
          data: [undefined, undefined, undefined], // Empty row
          result: null,
        },
      ];

      const stats = reduceField({
        field: createField('x', info[0].data),
        reducers: [
          ReducerID.first,
          ReducerID.last,
          ReducerID.firstNotNull,
          ReducerID.lastNotNull,
          ReducerID.diffperc,
          ReducerID.delta,
        ],
      });

      expect(stats[ReducerID.first]).toEqual(NaN);
      expect(stats[ReducerID.last]).toEqual(NaN);
      expect(stats[ReducerID.firstNotNull]).toEqual(200);
      expect(stats[ReducerID.lastNotNull]).toEqual(200);
      expect(stats[ReducerID.diffperc]).toEqual(0);
      expect(stats[ReducerID.delta]).toEqual(0);

      const reducers = [ReducerID.lastNotNull, ReducerID.firstNotNull];
      for (const input of info) {
        for (const reducer of reducers) {
          const v1 = reduceField({
            field: createField('x', input.data),
            reducers: [reducer, ReducerID.mean], // uses standard path
          })[reducer];

          const v2 = reduceField({
            field: createField('x', input.data),
            reducers: [reducer], // uses optimized path
          })[reducer];

          if (v1 !== v2 || v1 !== input.result) {
            const msg =
              `Invalid ${reducer} result for: ` +
              input.data.join(', ') +
              ` Expected: ${input.result}` + // configured
              ` Received: Multiple: ${v1}, Single: ${v2}`;
            expect(msg).toEqual(null);
          }
        }
      }
    });

    it('count should ignoreNulls by default', () => {
      const someNulls = createField('x', [1, null, null, 1]);
      expect(reduce(someNulls, ReducerID.count)).toEqual(2);
    });

    it('count should use fieldConfig nullValueMode.Ignore and not count nulls', () => {
      const someNulls = createField('x', [1, null, null, 1]);
      someNulls.config.nullValueMode = NullValueMode.Ignore;

      expect(reduce(someNulls, ReducerID.count)).toEqual(2);
    });

    it('count should use fieldConfig nullValueMode.Null and count nulls', () => {
      const someNulls = createField('x', [1, null, null, 1]);
      someNulls.config.nullValueMode = NullValueMode.Null;

      expect(reduce(someNulls, ReducerID.count)).toEqual(4);
    });

    it('median should ignoreNulls by default', () => {
      const someNulls = createField('y', [3, null, 2, 1, 4]);
      expect(reduce(someNulls, ReducerID.median)).toEqual(2.5);
    });

    it('median should use fieldConfig nullValueMode.Ignore and not count nulls', () => {
      const someNulls = createField('y', [3, null, 2, 1, 4]);
      someNulls.config.nullValueMode = NullValueMode.Ignore;
      expect(reduce(someNulls, ReducerID.median)).toEqual(2.5);
    });

    it('median should use fieldConfig nullValueMode.Null and count nulls', () => {
      const someNulls = createField('y', [3, null, 2, 1, 4]);
      someNulls.config.nullValueMode = NullValueMode.Null;
      expect(reduce(someNulls, ReducerID.median)).toEqual(2);
    });

    it('median should use fieldConfig nullValueMode.AsZero and count nulls as zero', () => {
      const someNulls = createField('y', [3, null, 2, 1, 4]);
      someNulls.config.nullValueMode = NullValueMode.AsZero;
      expect(reduce(someNulls, ReducerID.median)).toEqual(2);
    });

    it.each([
      [ReducerID.median, 30],
      [ReducerID.p50, 30],
      [ReducerID.p95, 50],
      [ReducerID.variance, 200],
    ])('%s should ignore NaN and undefined', (id, expected) => {
      const field = createField('y', [10, 50, NaN, 20, undefined, 30, 40]);
      expect(reduce(field, id)).toBeCloseTo(expected);
    });

    it.each([
      [ReducerID.p95, undefined],
      [ReducerID.variance, 0],
      [ReducerID.stdDev, 0],
    ])('%s of only NaN should be the same as of only nulls', (id, expected) => {
      expect(reduce(createField('y', [NaN, NaN]), id)).toEqual(expected);
      expect(reduce(createField('y', [null, null], FieldType.number), id)).toEqual(expected);
    });

    it('delta should not baseline at initial value', () => {
      const someNulls = createField('y', [67, 71, 66]);
      someNulls.config.nullValueMode = NullValueMode.AsZero;
      expect(reduce(someNulls, ReducerID.delta)).toEqual(4);
    });

    it('can reduce to percentiles', () => {
      // This `Array.from` will build an array of elements from 1 to 99
      const percentiles = [...Array.from({ length: 99 }, (_, i) => i + 1)];
      percentiles.forEach((percentile) => {
        const preciseStats = reduceField({
          field: createField(
            'x',
            Array.from({ length: 101 }, (_, index) => index)
          ),
          reducers: [(ReducerID as Record<string, ReducerID>)[`p${percentile}`]],
        });

        expect(preciseStats[`p${percentile}`]).toEqual(percentile);
      });
    });

    // a number field can have empty strings as a result from previous transformations
    it('should count an empty string as 0 if the field type is number', () => {
      const numberField = createField('x', [1, '', 2], FieldType.number);
      expect(reduce(numberField, ReducerID.sum)).toEqual(3);
    });
  });

  describe('getFieldTypeForReducer', () => {
    it.each`
      reducer            | expectedType
      ${'sum'}           | ${'string'}
      ${'max'}           | ${'string'}
      ${'mean'}          | ${'string'}
      ${'first'}         | ${'string'}
      ${'uniqueValues'}  | ${'string'}
      ${'count'}         | ${'number'}
      ${'distinctCount'} | ${'number'}
      ${'changeCount'}   | ${'number'}
      ${'allIsNull'}     | ${'boolean'}
      ${'allIsZero'}     | ${'boolean'}
      ${'p70'}           | ${'string'}
    `('Reducer $reducer should return the field type of $expectedType', ({ reducer, expectedType }) => {
      // no automatic conversion uses string, so if its string, its using the fallback
      const result = getFieldTypeForReducer(reducer, FieldType.string);
      expect(result).toEqual(expectedType);
    });
  });
});
