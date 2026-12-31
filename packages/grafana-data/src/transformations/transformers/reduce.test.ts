import { DataFrameView } from '../../dataframe/DataFrameView';
import { toDataFrame } from '../../dataframe/processDataFrame';
import { type Field, FieldType } from '../../types/dataFrame';
import { type DataTransformerConfig } from '../../types/transformations';
import { mockTransformationsRegistry } from '../../utils/tests/mockTransformationsRegistry';
import { ReducerID } from '../fieldReducer';
import { notTimeFieldMatcher } from '../matchers/predicates';
import { transformDataFrame } from '../transformDataFrame';

import { DataTransformerID } from './ids';
import { reduceFields, reduceTransformer, ReduceTransformerMode, type ReduceTransformerOptions } from './reduce';

const seriesAWithSingleField = toDataFrame({
  refId: 'A',
  name: 'A',
  fields: [
    { name: 'time', type: FieldType.time, values: [3000, 4000, 5000, 6000] },
    { name: 'temperature', type: FieldType.number, values: [3, 4, 5, 6] },
  ],
});

const seriesAWithMultipleFields = toDataFrame({
  refId: 'B',
  name: 'A',
  fields: [
    { name: 'time', type: FieldType.time, values: [3000, 4000, 5000, 6000] },
    { name: 'temperature', type: FieldType.number, values: [3, 4, 5, 6, 6] },
    { name: 'humidity', type: FieldType.number, values: [10000.3, 10000.4, 10000.5, 10000.6] },
  ],
});

const seriesAWithAllNulls = toDataFrame({
  refId: 'C',
  name: 'A',
  fields: [
    { name: 'time', type: FieldType.time, values: [3000, 4000, 5000, 6000] },
    { name: 'temperature', type: FieldType.number, values: [null, null, null, null, null] },
  ],
});

const seriesBWithSingleField = toDataFrame({
  refId: 'D',
  name: 'B',
  fields: [
    { name: 'time', type: FieldType.time, values: [1000, 3000, 5000, 7000] },
    { name: 'temperature', type: FieldType.number, values: [1, 3, 5, 7] },
  ],
});

const seriesBWithMultipleFields = toDataFrame({
  refId: 'E',
  name: 'B',
  fields: [
    { name: 'time', type: FieldType.time, values: [1000, 3000, 5000, 7000] },
    { name: 'temperature', type: FieldType.number, values: [1, 3, 5, 7] },
    { name: 'humidity', type: FieldType.number, values: [11000.1, 11000.3, 11000.5, 11000.7] },
  ],
});

const seriesBWithAllNulls = toDataFrame({
  refId: 'F',
  name: 'B',
  fields: [
    { name: 'time', type: FieldType.time, values: [3000, 4000, 5000, 6000] },
    { name: 'temperature', type: FieldType.number, values: [null, null, null, null, null] },
  ],
});

describe('Reducer Transformer', () => {
  beforeAll(() => {
    mockTransformationsRegistry([reduceTransformer]);
  });

  it('reduces multiple data frames with many fields and dynamic refId', async () => {
    const cfg = {
      id: DataTransformerID.reduce,
      options: {
        reducers: [
          ReducerID.first,
          ReducerID.min,
          ReducerID.max,
          ReducerID.last,
          ReducerID.uniqueValues,
          ReducerID.count,
        ],
      },
    };

    await expect(transformDataFrame([cfg], [seriesAWithMultipleFields, seriesBWithMultipleFields])).toEmitValuesWith(
      (received) => {
        const processed = received[0];
        const expected: Field[] = [
          {
            name: 'Field',
            type: FieldType.string,
            values: ['A temperature', 'A humidity', 'B temperature', 'B humidity'],
            config: {},
          },
          {
            name: 'First',
            type: FieldType.number,
            values: [3, 10000.3, 1, 11000.1],
            config: {},
          },
          {
            name: 'Min',
            type: FieldType.number,
            values: [3, 10000.3, 1, 11000.1],
            config: {},
          },
          {
            name: 'Max',
            type: FieldType.number,
            values: [6, 10000.6, 7, 11000.7],
            config: {},
          },
          {
            name: 'Last',
            type: FieldType.number,
            values: [6, 10000.6, 7, 11000.7],
            config: {},
          },
          {
            // expect type other
            name: 'All unique values',
            type: FieldType.other,
            values: [
              [3, 4, 5, 6],
              [10000.3, 10000.4, 10000.5, 10000.6],
              [1, 3, 5, 7],
              [11000.1, 11000.3, 11000.5, 11000.7],
            ],
            config: {},
          },
          {
            // expect type number
            name: 'Count',
            type: FieldType.number,
            values: [5, 4, 4, 4],
            config: {},
          },
        ];

        expect(processed[0].refId).toBe('reduce-B-E');
        expect(processed.length).toEqual(1);
        expect(processed[0].length).toEqual(4);
        expect(processed[0].fields).toEqual(expected);
      }
    );
  });

  it('reduces multiple data frames with single field and static refId', async () => {
    const cfg = {
      id: DataTransformerID.reduce,
      options: {
        reducers: [ReducerID.first, ReducerID.min, ReducerID.max, ReducerID.last],
      },
      refId: 'test',
    };

    await expect(transformDataFrame([cfg], [seriesAWithSingleField, seriesBWithSingleField])).toEmitValuesWith(
      (received) => {
        const processed = received[0];
        const expected: Field[] = [
          {
            name: 'Field',
            type: FieldType.string,
            values: ['A temperature', 'B temperature'],
            config: {},
          },
          {
            name: 'First',
            type: FieldType.number,
            values: [3, 1],
            config: {},
          },
          {
            name: 'Min',
            type: FieldType.number,
            values: [3, 1],
            config: {},
          },
          {
            name: 'Max',
            type: FieldType.number,
            values: [6, 7],
            config: {},
          },
          {
            name: 'Last',
            type: FieldType.number,
            values: [6, 7],
            config: {},
          },
        ];

        expect(processed.length).toEqual(1);
        expect(processed[0].refId).toBe('test');
        expect(processed[0].length).toEqual(2);
        expect(processed[0].fields).toEqual(expected);
      }
    );
  });

  it('reduces multiple data frames, one having all null values', async () => {
    const cfg = {
      id: DataTransformerID.reduce,
      options: {
        reducers: [ReducerID.first, ReducerID.min, ReducerID.max, ReducerID.last],
      },
    };

    await expect(transformDataFrame([cfg], [seriesAWithAllNulls, seriesBWithSingleField])).toEmitValuesWith(
      (received) => {
        const processed = received[0];
        const expected: Field[] = [
          {
            name: 'Field',
            type: FieldType.string,
            values: ['A temperature', 'B temperature'],
            config: {},
          },
          {
            name: 'First',
            type: FieldType.number,
            values: [NaN, 1],
            config: {},
          },
          {
            name: 'Min',
            type: FieldType.number,
            values: [NaN, 1],
            config: {},
          },
          {
            name: 'Max',
            type: FieldType.number,
            values: [NaN, 7],
            config: {},
          },
          {
            name: 'Last',
            type: FieldType.number,
            values: [NaN, 7],
            config: {},
          },
        ];

        expect(processed.length).toEqual(1);
        expect(processed[0].length).toEqual(2);
        expect(processed[0].fields).toEqual(expected);
      }
    );

    await expect(transformDataFrame([cfg], [seriesAWithSingleField, seriesBWithAllNulls])).toEmitValuesWith(
      (received) => {
        const processed = received[0];
        const expected: Field[] = [
          {
            name: 'Field',
            type: FieldType.string,
            values: ['A temperature', 'B temperature'],
            config: {},
          },
          {
            name: 'First',
            type: FieldType.number,
            values: [3, NaN],
            config: {},
          },
          {
            name: 'Min',
            type: FieldType.number,
            values: [3, NaN],
            config: {},
          },
          {
            name: 'Max',
            type: FieldType.number,
            values: [6, NaN],
            config: {},
          },
          {
            name: 'Last',
            type: FieldType.number,
            values: [6, NaN],
            config: {},
          },
        ];

        expect(processed.length).toEqual(1);
        expect(processed[0].length).toEqual(2);
        expect(processed[0].fields).toEqual(expected);
      }
    );
  });

  it('keeps values on their own row when a series has another type or no rows', async () => {
    const cpu = toDataFrame({ name: 'A', fields: [{ name: 'cpu', type: FieldType.number, values: [1, 42] }] });
    const version = toDataFrame({ name: 'B', fields: [{ name: 'version', type: FieldType.string, values: ['v1.2'] }] });
    const memory = toDataFrame({ name: 'C', fields: [{ name: 'memory', type: FieldType.number, values: [] }] });
    const disk = toDataFrame({ name: 'D', fields: [{ name: 'disk', type: FieldType.number, values: [87] }] });
    const cfg = { id: DataTransformerID.reduce, options: { reducers: [ReducerID.last] } };

    await expect(transformDataFrame([cfg], [cpu, version, memory, disk])).toEmitValuesWith((received) => {
      const [field, last] = received[0][0].fields;
      const [cpuLast, versionLast, , diskLast] = last.values;

      expect(field.values).toEqual(['A cpu', 'B version', 'C memory', 'D disk']);
      expect([cpuLast, versionLast, diskLast]).toEqual([42, 'v1.2', 87]);
    });
  });

  it('keeps the values and type of later series when the first frame has no fields', async () => {
    const empty = toDataFrame({ refId: 'A', fields: [] });
    const disk = toDataFrame({ name: 'B', fields: [{ name: 'disk', type: FieldType.number, values: [87] }] });
    const cfg = { id: DataTransformerID.reduce, options: { reducers: [ReducerID.last] } };

    await expect(transformDataFrame([cfg], [empty, disk])).toEmitValuesWith((received) => {
      const [field, last] = received[0][0].fields;

      expect(field.values).toEqual(['B disk']);
      expect(last).toMatchObject({ type: FieldType.number, values: [87] });
    });
  });

  it.each([
    { name: 'numbers', values: [87], type: FieldType.number },
    { name: 'text that is displayed as a number', values: ['+42'], type: FieldType.number },
    { name: 'other text', values: ['v1.2'], type: FieldType.boolean },
    { name: 'only nulls', values: [null], type: FieldType.boolean },
  ])('uses a $type column for a boolean series followed by $name', async ({ values, type }) => {
    const up = toDataFrame({ name: 'A', fields: [{ name: 'up', type: FieldType.boolean, values: [false] }] });
    const disk = toDataFrame({ name: 'B', fields: [{ name: 'disk', type: FieldType.number, values }] });
    const cfg = { id: DataTransformerID.reduce, options: { reducers: [ReducerID.last] } };

    await expect(transformDataFrame([cfg], [up, disk])).toEmitValuesWith((received) => {
      expect(received[0][0].fields[1]).toMatchObject({ type, values: [false, values[0] ?? NaN] });
    });
  });

  it('reduces single data frame with many fields', async () => {
    const cfg = {
      id: DataTransformerID.reduce,
      options: {
        reducers: [ReducerID.first, ReducerID.min, ReducerID.max, ReducerID.last],
      },
    };

    await expect(transformDataFrame([cfg], [seriesAWithMultipleFields])).toEmitValuesWith((received) => {
      const processed = received[0];
      const expected: Field[] = [
        {
          name: 'Field',
          type: FieldType.string,
          values: ['temperature', 'humidity'],
          config: {},
        },
        {
          name: 'First',
          type: FieldType.number,
          values: [3, 10000.3],
          config: {},
        },
        {
          name: 'Min',
          type: FieldType.number,
          values: [3, 10000.3],
          config: {},
        },
        {
          name: 'Max',
          type: FieldType.number,
          values: [6, 10000.6],
          config: {},
        },
        {
          name: 'Last',
          type: FieldType.number,
          values: [6, 10000.6],
          config: {},
        },
      ];

      expect(processed.length).toEqual(1);
      expect(processed[0].length).toEqual(2);
      expect(processed[0].fields).toEqual(expected);
    });
  });

  it('reduces single data frame with single field', async () => {
    const cfg = {
      id: DataTransformerID.reduce,
      options: {
        reducers: [ReducerID.first, ReducerID.min, ReducerID.max, ReducerID.last],
      },
    };

    await expect(transformDataFrame([cfg], [seriesAWithSingleField])).toEmitValuesWith((received) => {
      const processed = received[0];
      const expected: Field[] = [
        {
          name: 'Field',
          type: FieldType.string,
          values: ['temperature'],
          config: {},
        },
        {
          name: 'First',
          type: FieldType.number,
          values: [3],
          config: {},
        },
        {
          name: 'Min',
          type: FieldType.number,
          values: [3],
          config: {},
        },
        {
          name: 'Max',
          type: FieldType.number,
          values: [6],
          config: {},
        },
        {
          name: 'Last',
          type: FieldType.number,
          values: [6],
          config: {},
        },
      ];

      expect(processed.length).toEqual(1);
      expect(processed[0].length).toEqual(1);
      expect(processed[0].fields).toEqual(expected);
    });
  });

  it('reduces fields with single calculator', () => {
    const frames = reduceFields(
      [seriesAWithSingleField, seriesAWithMultipleFields], // data
      notTimeFieldMatcher, // skip time fields
      [ReducerID.last] // only one
    );

    // Convert each frame to a structure with the same fields
    expect(frames.length).toEqual(2);
    expect(frames[0].length).toEqual(1);
    expect(frames[1].length).toEqual(1);

    const view0 = new DataFrameView(frames[0]);
    const view1 = new DataFrameView(frames[1]);
    expect({ ...view0.get(0) }).toMatchInlineSnapshot(`
      {
        "temperature": 6,
      }
    `);
    expect({ ...view1.get(0) }).toMatchInlineSnapshot(`
      {
        "humidity": 10000.6,
        "temperature": 6,
      }
    `);
  });

  it('reduces multiple data frames with decimal display name (https://github.com/grafana/grafana/issues/31580)', async () => {
    const cfg = {
      id: DataTransformerID.reduce,
      options: {
        reducers: [ReducerID.max],
      },
    };

    const seriesA = toDataFrame({
      name: 'a',
      fields: [
        { name: 'Time', type: FieldType.time, values: [3000, 4000, 5000, 6000] },
        { name: 'Value', type: FieldType.number, values: [3, 4, 5, 6] },
      ],
    });

    const seriesB = toDataFrame({
      name: '2021',
      fields: [
        { name: 'Time', type: FieldType.time, values: [3000, 4000, 5000, 6000] },
        { name: 'Value', type: FieldType.number, values: [7, 8, 9, 10] },
      ],
    });

    await expect(transformDataFrame([cfg], [seriesA, seriesB])).toEmitValuesWith((received) => {
      const processed = received[0];
      const expected: Field[] = [
        {
          name: 'Field',
          type: FieldType.string,
          values: ['a', '2021'],
          config: {},
        },
        {
          name: 'Max',
          type: FieldType.number,
          values: [6, 10],
          config: {},
        },
      ];

      expect(processed.length).toEqual(1);
      expect(processed[0].length).toEqual(2);
      expect(processed[0].fields).toEqual(expected);
    });
  });

  it('reduces multiple data frames with decimal fields name (https://github.com/grafana/grafana/issues/31580)', async () => {
    const cfg = {
      id: DataTransformerID.reduce,
      options: {
        reducers: [ReducerID.max],
      },
    };

    const seriesA = toDataFrame({
      fields: [
        { name: 'time', type: FieldType.time, values: [3000, 4000, 5000, 6000] },
        { name: 'a', type: FieldType.number, values: [3, 4, 5, 6] },
      ],
    });

    const seriesB = toDataFrame({
      fields: [
        { name: 'time', type: FieldType.time, values: [3000, 4000, 5000, 6000] },
        { name: '2021', type: FieldType.number, values: [7, 8, 9, 10] },
      ],
    });

    await expect(transformDataFrame([cfg], [seriesA, seriesB])).toEmitValuesWith((received) => {
      const processed = received[0];
      const expected: Field[] = [
        {
          name: 'Field',
          type: FieldType.string,
          values: ['a', '2021'],
          config: {},
        },
        {
          name: 'Max',
          type: FieldType.number,
          values: [6, 10],
          config: {},
        },
      ];

      expect(processed.length).toEqual(1);
      expect(processed[0].length).toEqual(2);
      expect(processed[0].fields).toEqual(expected);
    });
  });

  it('reduces keeping label field', async () => {
    const cfg: DataTransformerConfig<ReduceTransformerOptions> = {
      id: DataTransformerID.reduce,
      options: {
        reducers: [ReducerID.max],
        labelsToFields: true,
      },
    };

    const seriesA = toDataFrame({
      fields: [
        { name: 'time', type: FieldType.time, values: [3000, 4000, 5000, 6000] },
        { name: 'value', labels: { state: 'CA' }, type: FieldType.number, values: [3, 4, 5, 6] },
        { name: 'value', labels: { state: 'NY' }, type: FieldType.number, values: [3, 4, 5, 6] },
      ],
    });

    const seriesB = toDataFrame({
      fields: [
        { name: 'time', type: FieldType.time, values: [3000, 4000, 5000, 6000] },
        { name: 'value', labels: { state: 'CA', country: 'USA' }, type: FieldType.number, values: [3, 4, 5, 6] },
        { name: 'value', labels: { country: 'USA' }, type: FieldType.number, values: [3, 4, 5, 6] },
      ],
    });

    await expect(transformDataFrame([cfg], [seriesA, seriesB])).toEmitValuesWith((received) => {
      const processed = received[0];

      expect(processed.length).toEqual(1);
      expect(processed[0].fields).toMatchInlineSnapshot(`
        [
          {
            "config": {},
            "name": "Field",
            "type": "string",
            "values": [
              "value",
              "value",
              "value",
              "value",
            ],
          },
          {
            "config": {},
            "name": "state",
            "type": "string",
            "values": [
              "CA",
              "NY",
              "CA",
              ,
            ],
          },
          {
            "config": {},
            "name": "country",
            "type": "string",
            "values": [
              ,
              ,
              "USA",
              "USA",
            ],
          },
          {
            "config": {},
            "name": "Max",
            "type": "number",
            "values": [
              6,
              6,
              6,
              6,
            ],
          },
        ]
      `);
    });
  });

  it('reduce fields mode keeps distinct label values with multiple reducers', async () => {
    const cfg: DataTransformerConfig<ReduceTransformerOptions> = {
      id: DataTransformerID.reduce,
      options: {
        mode: ReduceTransformerMode.ReduceFields,
        reducers: [ReducerID.max, ReducerID.count],
        labelsToFields: false,
      },
    };

    const seriesA = toDataFrame({
      length: 3,
      fields: [{ name: 'value', config: {}, labels: { category: 'apple' }, type: FieldType.number, values: [3, 4, 5] }],
    });

    const seriesB = toDataFrame({
      fields: [
        { name: 'value', config: {}, labels: { category: 'orange' }, type: FieldType.number, values: [6, 7, 8] },
      ],
    });

    await expect(transformDataFrame([cfg], [seriesA, seriesB])).toEmitValuesWith((received) => {
      const processed = received[0];

      expect(processed.length).toEqual(2);
      expect(processed[0].fields).toMatchInlineSnapshot(`
        [
          {
            "config": {},
            "labels": {
              "category": "apple",
              "reducer": "Max",
            },
            "name": "value",
            "state": undefined,
            "type": "number",
            "values": [
              5,
            ],
          },
          {
            "config": {},
            "labels": {
              "category": "apple",
              "reducer": "Count",
            },
            "name": "value",
            "state": undefined,
            "type": "number",
            "values": [
              3,
            ],
          },
        ]
      `);
    });
  });

  describe('static refId', () => {
    it('ignores a static refId in reduce fields mode, where each frame keeps its own', async () => {
      // One frame in, one frame out. Renaming them all would make a single byRefId filter
      // downstream match every one of them.
      const cfg: DataTransformerConfig<ReduceTransformerOptions> = {
        id: DataTransformerID.reduce,
        options: { mode: ReduceTransformerMode.ReduceFields, reducers: [ReducerID.max] },
        refId: 'T-A',
      };

      await expect(transformDataFrame([cfg], [seriesAWithSingleField, seriesBWithSingleField])).toEmitValuesWith(
        (received) => {
          expect(received[0].map((frame) => frame.refId)).toEqual(['A', 'D']);
        }
      );
    });

    it('does not offer a refId editor in reduce fields mode', () => {
      expect(reduceTransformer.usesDynamicRefId).toBeInstanceOf(Function);

      const usesDynamicRefId = reduceTransformer.usesDynamicRefId;
      if (typeof usesDynamicRefId !== 'function') {
        throw new Error('expected usesDynamicRefId to be configuration-dependent');
      }

      expect(usesDynamicRefId({ reducers: [], mode: ReduceTransformerMode.ReduceFields })).toBe(false);
      expect(usesDynamicRefId({ reducers: [], mode: ReduceTransformerMode.SeriesToRows })).toBe(true);
      expect(usesDynamicRefId({ reducers: [] })).toBe(true);
    });

    it('keeps the static refId when no reducer is selected', async () => {
      const cfg: DataTransformerConfig<ReduceTransformerOptions> = {
        id: DataTransformerID.reduce,
        options: { reducers: [] },
        refId: 'T-A',
      };

      await expect(transformDataFrame([cfg], [seriesAWithSingleField])).toEmitValuesWith((received) => {
        expect(received[0]).toHaveLength(1);
        expect(received[0][0].refId).toBe('T-A');
      });
    });
  });
});
