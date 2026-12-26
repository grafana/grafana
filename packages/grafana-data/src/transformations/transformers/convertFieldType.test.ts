import { toDataFrame } from '../../dataframe/processDataFrame';
import { type Field, FieldType } from '../../types/dataFrame';
import { mockTransformationsRegistry } from '../../utils/tests/mockTransformationsRegistry';

import {
  type ConvertFieldTypeOptions,
  ensureTimeField,
  convertFieldType,
  convertFieldTypes,
  convertFieldTypeTransformer,
  fieldToTimeField,
} from './convertFieldType';

describe('enum conversion', () => {
  const saved = { text: ['down', 'up'], color: ['red', 'green'] };
  const options: ConvertFieldTypeOptions = { destinationType: FieldType.enum, enumConfig: saved };
  const field: Field = { name: 'status', type: FieldType.string, values: ['up', 'new', 'up'], config: {} };

  it('keeps saved order, metadata and unknown values unchanged by default', () => {
    const result = convertFieldType(field, options);
    expect(result.values).toEqual([1, undefined, 1]);
    expect(result.config.type?.enum).toEqual(saved);
    expect(convertFieldType(field, { destinationType: FieldType.enum })).toBe(field);
  });

  it('rebuilds the mapping on refresh without modifying the saved mapping or previous output', () => {
    const dynamic: ConvertFieldTypeOptions = { ...options, autoGenerateEnum: true };
    const first = convertFieldType(field, dynamic);
    const next = convertFieldType({ ...field, values: ['new', 'down'] }, dynamic);

    expect(first.type).toBe(FieldType.enum);
    expect(first.config.type?.enum).toEqual({ text: ['up', 'new'] });
    expect(first.values).toEqual([0, 1, 0]);
    expect(next.config.type?.enum).toEqual({ text: ['new', 'down'] });
    expect(next.values).toEqual([0, 1]);
    expect(field.values).toEqual(['up', 'new', 'up']);
    expect(dynamic.enumConfig).toEqual({ text: ['down', 'up'], color: ['red', 'green'] });
  });

  it('matches raw numbers and skips missing values without a saved config', () => {
    const result = convertFieldType(
      { ...field, type: FieldType.number, values: [42, null, 0, 42] },
      { destinationType: FieldType.enum, autoGenerateEnum: true }
    );
    expect(result.config.type?.enum?.text).toEqual(['42', '0']);
    expect(result.values).toEqual([0, undefined, 1, 0]);
  });
});

describe('field convert type', () => {
  it('will parse properly formatted strings to time', () => {
    const options = { targetField: 'proper dates', destinationType: FieldType.time };

    const stringTime = {
      name: 'proper dates',
      type: FieldType.string,
      values: [
        '2021-07-19 00:00:00.000',
        '2021-07-23 00:00:00.000',
        '2021-07-25 00:00:00.000',
        '2021-08-01 00:00:00.000',
        '2021-08-02 00:00:00.000',
      ],
      config: {},
    };

    const timefield = convertFieldType(stringTime, options);
    expect(timefield).toEqual({
      name: 'proper dates',
      type: FieldType.time,
      values: [1626674400000, 1627020000000, 1627192800000, 1627797600000, 1627884000000],
      config: {},
    });
  });
  it('will parse string time to specified format in time', () => {
    const options = { targetField: 'format to year', destinationType: FieldType.time, dateFormat: 'YYYY' };

    const yearFormat = {
      name: 'format to year',
      type: FieldType.string,
      values: [
        '2017-07-19 00:00:00.000',
        '2018-07-23 00:00:00.000',
        '2019-07-25 00:00:00.000',
        '2020-08-01 00:00:00.000',
        '2021-08-02 00:00:00.000',
      ],
      config: {},
    };

    const timefield = convertFieldType(yearFormat, options);
    expect(timefield).toEqual({
      name: 'format to year',
      type: FieldType.time,
      values: [1483246800000, 1514782800000, 1546318800000, 1577854800000, 1609477200000],
      config: {},
    });
  });

  it.each([
    ['utc', 'YYYY-MM-DD HH:mm:ss', Date.UTC(2024, 0, 1)],
    ['Asia/Kolkata', 'YYYY-MM-DD HH:mm:ss', Date.UTC(2023, 11, 31, 18, 30)],
    ['utc', '', Date.UTC(2024, 0, 1)],
  ])('will parse string time in the specified timezone', (timezone, dateFormat, expected) => {
    const field: Field = {
      name: 'date',
      type: FieldType.string,
      values: ['2024-01-01 00:00:00'],
      config: {},
    };

    const result = convertFieldType(field, {
      destinationType: FieldType.time,
      dateFormat,
      timezone,
    });

    expect(result.values).toEqual([expected]);
  });

  it('will not parse improperly formatted date strings', () => {
    const options = { targetField: 'misformatted dates', destinationType: FieldType.time };

    const misformattedStrings = {
      name: 'misformatted dates',
      type: FieldType.string,
      values: ['2021/08-01 00:00.00:000', '2021/08/01 00.00-000', '2021/08-01 00:00.00:000'],
      config: { unit: 'time' },
    };

    const timefield = convertFieldType(misformattedStrings, options);
    expect(timefield).toEqual({
      name: 'misformatted dates',
      type: FieldType.time,
      values: [null, null, null],
      config: { unit: 'time' },
    });
  });

  it('can convert strings to numbers', () => {
    const options = { targetField: 'stringy nums', destinationType: FieldType.number };

    const stringyNumbers = {
      name: 'stringy nums',
      type: FieldType.string,
      values: ['10', '12', '30', '14', '10'],
      config: {},
    };

    const numbers = convertFieldType(stringyNumbers, options);

    expect(numbers).toEqual({
      name: 'stringy nums',
      type: FieldType.number,
      values: [10, 12, 30, 14, 10],
      config: {},
    });
  });
});

it('can convert proper numeric strings to numbers, but also treat edge-cases', () => {
  const options = { targetField: 'stringy nums', destinationType: FieldType.number };

  //there are scenarios where string fields have numeric values, or the strings are non-numeric and cannot pe converted
  const stringyNumbers = {
    name: 'stringy nums',
    type: FieldType.string,
    values: ['10', '1asd2', '30', 14, 10, '23', '', null],
    config: {},
  };

  const numbers = convertFieldType(stringyNumbers, options);

  expect(numbers).toEqual({
    name: 'stringy nums',
    type: FieldType.number,
    values: [10, null, 30, 14, 10, 23, null, null],
    config: {},
  });
});

it('can convert strings with commas to numbers', () => {
  const options = { targetField: 'stringy nums', destinationType: FieldType.number };

  const stringyNumbers = {
    name: 'stringy nums',
    type: FieldType.string,
    values: ['1,000', '1,000,000'],
    config: {},
  };

  const numbers = convertFieldType(stringyNumbers, options);

  expect(numbers).toEqual({
    name: 'stringy nums',
    type: FieldType.number,
    values: [1000, 1000000],
    config: {},
  });
});

it('converts booleans to numbers', () => {
  const options = { targetField: 'booleans', destinationType: FieldType.number };

  const stringyNumbers = {
    name: 'booleans',
    type: FieldType.boolean,
    values: [true, false],
    config: {},
  };

  const numbers = convertFieldType(stringyNumbers, options);

  expect(numbers).toEqual({
    name: 'booleans',
    type: FieldType.number,
    values: [1, 0],
    config: {},
  });
});

describe('field convert types transformer', () => {
  beforeAll(() => {
    mockTransformationsRegistry([convertFieldTypeTransformer]);
  });

  it('shares automatic enum indexes across matching frames only within a refresh', () => {
    const conversions = [{ targetField: 'status', destinationType: FieldType.enum, autoGenerateEnum: true }];
    const first = toDataFrame({ fields: [{ name: 'status', values: ['up', 'new'] }] });
    const second = toDataFrame({ fields: [{ name: 'status', values: ['new', 'down'] }] });
    const [a, b] = convertFieldTypes({ conversions }, [first, second]);

    expect(a.fields[0].values).toEqual([0, 1]);
    expect(b.fields[0].values).toEqual([1, 2]);
    expect(a.fields[0].config.type?.enum?.text).toEqual(['up', 'new', 'down']);
    expect(b.fields[0].config.type?.enum).toEqual(a.fields[0].config.type?.enum);
    expect(convertFieldTypes({ conversions }, [second])[0].fields[0].values).toEqual([0, 1]);
  });

  it('can convert multiple fields', () => {
    const options = {
      conversions: [
        { targetField: 'stringy nums', destinationType: FieldType.number },
        { targetField: 'proper dates', destinationType: FieldType.time },
      ],
    };

    const stringyNumbers = toDataFrame({
      fields: [
        { name: 'A', type: FieldType.number, values: [1, 2, 3, 4, 5] },
        {
          name: 'proper dates',
          type: FieldType.string,
          values: [
            '2021-07-19 00:00:00.000',
            '2021-07-23 00:00:00.000',
            '2021-07-25 00:00:00.000',
            '2021-08-01 00:00:00.000',
            '2021-08-02 00:00:00.000',
          ],
        },
        { name: 'stringy nums', type: FieldType.string, values: ['10', '12', '30', '14', '10'] },
      ],
    });

    const numbers = convertFieldTypes(options, [stringyNumbers]);
    expect(
      numbers[0].fields.map((f) => ({
        type: f.type,
        values: f.values,
      }))
    ).toEqual([
      { type: FieldType.number, values: [1, 2, 3, 4, 5] },
      {
        type: FieldType.time,
        values: [1626674400000, 1627020000000, 1627192800000, 1627797600000, 1627884000000],
      },
      {
        type: FieldType.number,
        values: [10, 12, 30, 14, 10],
      },
    ]);
  });

  it('will convert field to booleans', () => {
    const options = {
      conversions: [
        { targetField: 'numbers', destinationType: FieldType.boolean },
        { targetField: 'strings', destinationType: FieldType.boolean },
      ],
    };

    const comboTypes = toDataFrame({
      fields: [
        { name: 'numbers', type: FieldType.number, values: [-100, 0, 1, null, NaN] },
        {
          name: 'strings',
          type: FieldType.string,
          values: ['true', 'false', '0', '99', '2021-08-02 00:00:00.000'],
        },
      ],
    });

    const booleans = convertFieldTypes(options, [comboTypes]);
    expect(
      booleans[0].fields.map((f) => ({
        type: f.type,
        values: f.values,
      }))
    ).toEqual([
      {
        type: FieldType.boolean,
        values: [true, false, true, false, false],
      },
      { type: FieldType.boolean, values: [true, true, true, true, true] },
    ]);
  });

  it('will convert field to complex objects', () => {
    const options = {
      conversions: [
        { targetField: 'numbers', destinationType: FieldType.other },
        { targetField: 'objects', destinationType: FieldType.other },
        { targetField: 'arrays', destinationType: FieldType.other },
        { targetField: 'invalids', destinationType: FieldType.other },
        { targetField: 'mixed', destinationType: FieldType.other },
      ],
    };

    const comboTypes = toDataFrame({
      fields: [
        {
          name: 'numbers',
          type: FieldType.number,
          values: [-1, 1, null],
        },
        {
          name: 'objects',
          type: FieldType.string,
          values: [
            '{ "neg": -100, "zero": 0, "pos": 1, "null": null, "array": [0, 1, 2], "nested": { "number": 1 } }',
            '{ "string": "abcd" }',
            '{}',
          ],
        },
        {
          name: 'arrays',
          type: FieldType.string,
          values: ['[true]', '[99]', '["2021-08-02 00:00:00.000"]'],
        },
        {
          name: 'invalids',
          type: FieldType.string,
          values: ['abcd', '{ invalidJson }', '[unclosed array'],
        },
        {
          name: 'mixed',
          type: FieldType.string,
          values: [
            '{ "neg": -100, "zero": 0, "pos": 1, "null": null, "array": [0, 1, 2], "nested": { "number": 1 } }',
            '["a string", 1234, {"a complex": "object"}]',
            '["this is invalid JSON]',
          ],
        },
      ],
    });

    const complex = convertFieldTypes(options, [comboTypes]);
    expect(
      complex[0].fields.map((f) => ({
        type: f.type,
        values: f.values,
      }))
    ).toEqual([
      {
        type: FieldType.other,
        values: [-1, 1, null],
      },
      {
        type: FieldType.other,
        values: [
          { neg: -100, zero: 0, pos: 1, null: null, array: [0, 1, 2], nested: { number: 1 } },
          { string: 'abcd' },
          {},
        ],
      },
      { type: FieldType.other, values: [[true], [99], ['2021-08-02 00:00:00.000']] },
      { type: FieldType.other, values: [null, null, null] },
      {
        type: FieldType.other,
        values: [
          { neg: -100, zero: 0, pos: 1, null: null, array: [0, 1, 2], nested: { number: 1 } },
          ['a string', 1234, { 'a complex': 'object' }],
          null,
        ],
      },
    ]);
  });

  it('will convert field to strings', () => {
    const options = {
      conversions: [{ targetField: 'numbers', destinationType: FieldType.string }],
    };

    const comboTypes = toDataFrame({
      fields: [
        { name: 'numbers', type: FieldType.number, values: [-100, 0, 1, null, NaN] },
        {
          name: 'strings',
          type: FieldType.string,
          values: ['true', 'false', '0', '99', '2021-08-02 00:00:00.000'],
        },
      ],
    });

    const stringified = convertFieldTypes(options, [comboTypes]);
    expect(
      stringified[0].fields.map((f) => ({
        type: f.type,
        values: f.values,
      }))
    ).toEqual([
      {
        type: FieldType.string,
        values: ['-100', '0', '1', 'null', 'NaN'],
      },
      {
        type: FieldType.string,
        values: ['true', 'false', '0', '99', '2021-08-02 00:00:00.000'],
      },
    ]);
  });

  it('will support custom join separators for field type other', () => {
    const options = {
      conversions: [{ targetField: 'vals', destinationType: FieldType.string, joinWith: '|' }],
    };

    const arrayValues = toDataFrame({
      fields: [
        {
          name: 'vals',
          type: FieldType.other,
          values: [
            ['a', 'b', 2],
            [3, 'x', 'y'],
          ],
        },
      ],
    });

    const stringified = convertFieldTypes(options, [arrayValues]);
    expect(
      stringified[0].fields.map((f) => ({
        type: f.type,
        values: f.values,
      }))
    ).toEqual([
      {
        type: FieldType.string,
        values: ['a|b|2', '3|x|y'],
      },
    ]);
  });

  it('will support custom join separators for field type string', () => {
    const options = {
      conversions: [{ targetField: 'string_arrays', destinationType: FieldType.string, joinWith: '&' }],
    };

    const stringArrayValues = toDataFrame({
      fields: [
        {
          name: 'string_arrays',
          type: FieldType.string,
          values: [
            ['a', 'b', 'c'],
            ['d', 'e', 'f'],
          ],
        },
      ],
    });

    const stringified = convertFieldTypes(options, [stringArrayValues]);
    expect(
      stringified[0].fields.map(({ type, values }) => ({
        type,
        values,
      }))
    ).toEqual([
      {
        type: FieldType.string,
        values: ['a&b&c', 'd&e&f'],
      },
    ]);
  });

  it('will support custom join separators for field type string, correctly handling undefined and null', () => {
    const options = {
      conversions: [{ targetField: 'mixed_values', destinationType: FieldType.string, joinWith: '&' }],
    };

    const mixedValues = toDataFrame({
      fields: [
        {
          name: 'mixed_values',
          type: FieldType.string,
          values: [['a', 'b', 'c'], ['d', undefined, 'f'], undefined, 'regular string', null],
        },
      ],
    });

    const stringified = convertFieldTypes(options, [mixedValues]);
    expect(
      stringified[0].fields.map(({ type, values }) => ({
        type,
        values,
      }))
    ).toEqual([
      {
        type: FieldType.string,
        values: ['a&b&c', 'd&&f', undefined, '"regular string"', 'null'],
      },
    ]);
  });

  it('will convert time fields to strings', () => {
    const options = {
      conversions: [{ targetField: 'time', destinationType: FieldType.string, dateFormat: 'YYYY-MM' }],
    };

    const stringified = convertFieldTypes(options, [
      toDataFrame({
        fields: [
          {
            name: 'time',
            type: FieldType.time,
            values: [1626674400000, 1627020000000, 1627192800000, 1627797600000, 1627884000000],
          },
        ],
      }),
    ])[0].fields[0];
    expect(stringified.values).toEqual([
      '2021-07',
      '2021-07',
      '2021-07', // can group by month
      '2021-08',
      '2021-08',
    ]);
  });
});

describe('ensureTimeField', () => {
  it('will make the field have a type of time if already a number', () => {
    const stringTime = toDataFrame({
      fields: [
        {
          name: 'proper dates',
          type: FieldType.number,
          values: [1626674400000, 1627020000000, 1627192800000, 1627797600000, 1627884000000],
        },
        { name: 'A', type: FieldType.number, values: [1, 2, 3, 4, 5] },
      ],
    });

    expect(ensureTimeField(stringTime.fields[0])).toEqual({
      config: {},
      name: 'proper dates',
      type: FieldType.time,
      values: [1626674400000, 1627020000000, 1627192800000, 1627797600000, 1627884000000],
    });
  });
});

describe('fieldToTimeField', () => {
  // this needs to run in a non-UTC timezone env to ensure the parsing is not dependent on env tz settings
  //process.env.TZ = 'Pacific/Easter';

  it('should properly parse ISO 8601 date strings in UTC offset timezone', () => {
    const stringTimeField: Field = {
      config: {},
      name: 'ISO 8601 date strings',
      type: FieldType.time,
      values: ['2021-11-11T19:45:00Z'],
    };

    expect(fieldToTimeField(stringTimeField)).toEqual({
      config: {},
      name: 'ISO 8601 date strings',
      type: FieldType.time,
      values: [1636659900000],
    });
  });

  it('should properly parse additional ISO 8601 date strings with tz offsets and millis', () => {
    const stringTimeField: Field = {
      config: {},
      name: 'ISO 8601 date strings',
      type: FieldType.time,
      values: [
        '2021-11-11T19:45:00+05:30',
        '2021-11-11T19:45:00-05:30',
        '2021-11-11T19:45:00+0530',
        '2021-11-11T19:45:00-0530',
        '2021-11-11T19:45:00.0000000000+05:30',
        '2021-11-11T19:45:00.0000000000-0530',
        '2021-11-11T19:45:00.000Z',
        '2021-11-11T19:45:00.0000000000Z',
      ],
    };

    expect(fieldToTimeField(stringTimeField)).toEqual({
      config: {},
      name: 'ISO 8601 date strings',
      type: FieldType.time,
      values: [
        1636640100000, 1636679700000, 1636640100000, 1636679700000, 1636640100000, 1636679700000, 1636659900000,
        1636659900000,
      ],
    });
  });

  it('should properly parse Unix timestamps - in seconds', () => {
    const numberTimeField: Field = {
      config: {},
      name: 'Unix second timestamps',
      type: FieldType.number,
      values: [1728397800, 1728397815, 1728397830],
    };

    expect(fieldToTimeField(numberTimeField, 'X')).toEqual({
      config: {},
      name: 'Unix second timestamps',
      type: FieldType.time,
      values: [1728397800000, 1728397815000, 1728397830000],
    });
  });

  it('should properly parse Unix timestamps - in millseconds (with format)', () => {
    const numberTimeField: Field = {
      config: {},
      name: 'Unix MS timestamps',
      type: FieldType.number,
      values: [1728397800000, 1728397815000, 1728397830000],
    };

    expect(fieldToTimeField(numberTimeField, 'x')).toEqual({
      config: {},
      name: 'Unix MS timestamps',
      type: FieldType.time,
      values: [1728397800000, 1728397815000, 1728397830000],
    });
  });

  it('should properly parse Unix timestamps - in millseconds (without format)', () => {
    const numberTimeField: Field = {
      config: {},
      name: 'Unix MS timestamps',
      type: FieldType.number,
      values: [1728397800000, 1728397815000, 1728397830000],
    };

    expect(fieldToTimeField(numberTimeField)).toEqual({
      config: {},
      name: 'Unix MS timestamps',
      type: FieldType.time,
      values: [1728397800000, 1728397815000, 1728397830000],
    });
  });

  it('should properly parse string Unix timestamps - in seconds', () => {
    const stringTimeField: Field = {
      config: {},
      name: 'Unix second timestamps as strings',
      type: FieldType.string,
      values: ['1728397800', '1728397815', '1728397830'],
    };

    expect(fieldToTimeField(stringTimeField, 'X')).toEqual({
      config: {},
      name: 'Unix second timestamps as strings',
      type: FieldType.time,
      values: [1728397800000, 1728397815000, 1728397830000],
    });
  });

  it('should properly parse string Unix timestamps - in milliseconds', () => {
    const stringTimeField: Field = {
      config: {},
      name: 'Unix MS timestamps as strings',
      type: FieldType.string,
      values: ['1728397800000', '1728397815000', '1728397830000'],
    };

    expect(fieldToTimeField(stringTimeField, 'x')).toEqual({
      config: {},
      name: 'Unix MS timestamps as strings',
      type: FieldType.time,
      values: [1728397800000, 1728397815000, 1728397830000],
    });
  });

  it('should honour an all-digit date format for string values', () => {
    const stringTimeField: Field = {
      config: {},
      name: 'Compact dates',
      type: FieldType.string,
      values: ['20241008', '20241009'],
    };

    expect(fieldToTimeField(stringTimeField, 'YYYYMMDD')).toEqual({
      config: {},
      name: 'Compact dates',
      type: FieldType.time,
      values: [new Date(2024, 9, 8).valueOf(), new Date(2024, 9, 9).valueOf()],
    });
  });
});
