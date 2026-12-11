import { merge } from 'lodash';

import { toDataFrame } from '../dataframe/processDataFrame';
import { createTheme } from '../themes/createTheme';
import { ReducerID } from '../transformations/fieldReducer';
import { FieldType } from '../types/dataFrame';
import { type FieldConfigPropertyItem } from '../types/fieldOverrides';
import { ThresholdsMode } from '../types/thresholds';
import { MappingType, SpecialValueMatch, type ValueMapping } from '../types/valueMapping';

import { getDisplayProcessor } from './displayProcessor';
import {
  type FieldSparkline,
  fixCellTemplateExpressions,
  getFieldDisplayValues,
  type GetFieldDisplayValuesOptions,
  getSparklineHighlight,
} from './fieldDisplay';
import { standardFieldConfigEditorRegistry } from './standardFieldConfigEditorRegistry';

describe('FieldDisplay', () => {
  beforeAll(() => {
    // Since FieldConfigEditors belong to grafana-ui we need to mock those here
    // as grafana-ui code cannot be imported in grafana-data.
    // TODO: figure out a way to share standard editors between data/ui tests
    const mappings: FieldConfigPropertyItem = {
      id: 'mappings', // Match field properties
      process: (value) => value,
      shouldApply: () => true,
      override: jest.fn(),
      editor: jest.fn(),
      name: 'Value mappings',
      path: 'mappings',
    };

    standardFieldConfigEditorRegistry.setInit(() => {
      return [mappings];
    });
  });

  it('show first numeric values', () => {
    const options = createDisplayOptions({
      reduceOptions: {
        calcs: [ReducerID.first],
      },
      fieldConfig: {
        overrides: [],
        defaults: {
          displayName: '$__cell_0 * $__field_name * $__series_name',
        },
      },
    });
    const display = getFieldDisplayValues(options);
    expect(display.map((v) => v.display.text)).toEqual(['1', '2']);
  });

  it('show last numeric values', () => {
    const options = createDisplayOptions({
      reduceOptions: {
        calcs: [ReducerID.last],
      },
    });
    const display = getFieldDisplayValues(options);
    expect(display.map((v) => v.display.numeric)).toEqual([5, 6]);
  });

  it('show all numeric values', () => {
    const options = createDisplayOptions({
      reduceOptions: {
        values: true, //
        limit: 1000,
        calcs: [],
      },
    });
    const display = getFieldDisplayValues(options);
    expect(display.map((v) => v.display.numeric)).toEqual([1, 3, 5, 2, 4, 6]);
  });

  it('show 2 numeric values (limit)', () => {
    const options = createDisplayOptions({
      reduceOptions: {
        values: true, //
        limit: 2,
        calcs: [],
      },
    });
    const display = getFieldDisplayValues(options);
    expect(display.map((v) => v.display.numeric)).toEqual([1, 3]); // First 2 are from the first field
  });

  it('should not calculate min max automatically', () => {
    const options = createDisplayOptions({
      reduceOptions: {
        values: true, //
        limit: 1000,
        calcs: [],
      },
    });
    const display = getFieldDisplayValues(options);
    expect(display[0].field.min).toBeUndefined();
    expect(display[0].field.max).toBeUndefined();
  });

  it('scales displayed deltas and sums independently', () => {
    const options = createDisplayOptions({
      data: [
        toDataFrame({
          fields: [
            { name: 'A', values: [999000, 1000000] },
            { name: 'B', values: [998000, 1000000] },
          ],
        }),
      ],
      reduceOptions: { calcs: [ReducerID.delta, ReducerID.sum, ReducerID.last] },
    });

    const values = getFieldDisplayValues(options);
    expect(values.map(({ name, field, display }) => [name, field.min, field.max, display.numeric])).toEqual([
      [ReducerID.delta, 0, 2000, 1000],
      [ReducerID.sum, 0, 1999000, 1999000],
      [ReducerID.last, undefined, undefined, 1000000],
      [ReducerID.delta, 0, 2000, 2000],
      [ReducerID.sum, 0, 1999000, 1998000],
      [ReducerID.last, undefined, undefined, 1000000],
    ]);
  });

  it.each([
    [ReducerID.range, 20],
    [ReducerID.step, 20],
    [ReducerID.count, 2],
    [ReducerID.countAll, 2],
    [ReducerID.distinctCount, 2],
    [ReducerID.changeCount, 1],
    [ReducerID.diffperc, 20],
    [ReducerID.stdDev, 10],
    [ReducerID.variance, 100],
  ])('scales %s against its result', (calc, max) => {
    const options = createDisplayOptions({
      data: [toDataFrame({ fields: [{ name: 'value', values: [100, 120] }] })],
      reduceOptions: { calcs: [calc] },
    });

    const [value] = getFieldDisplayValues(options);
    expect(value.field).toMatchObject({ min: 0, max });
    expect(value.display.percent).toBe(1);
  });

  it('keeps a zero delta at the bottom of a nonzero automatic range', () => {
    const options = createDisplayOptions({
      data: [toDataFrame({ fields: [{ name: 'value', values: [100, 100] }] })],
      reduceOptions: { calcs: [ReducerID.delta] },
    });

    const [value] = getFieldDisplayValues(options);
    expect(value.field).toMatchObject({ min: 0, max: 100 });
    expect(value.display.percent).toBe(0);
  });

  it('excludes infinite percentage changes from the shared range', () => {
    const options = createDisplayOptions({
      data: [
        toDataFrame({
          fields: [
            { name: 'No baseline', values: [0, 10] },
            { name: 'With baseline', values: [100, 120] },
          ],
        }),
      ],
      reduceOptions: { calcs: [ReducerID.diffperc] },
    });

    const [first, second] = getFieldDisplayValues(options);
    expect(first.display.numeric).toBe(Infinity);
    expect(second.field).toMatchObject({ min: 0, max: 20 });
  });

  it('includes negative differences and respects explicit and per-field bounds', () => {
    const options = createDisplayOptions({
      data: [
        toDataFrame({
          fields: [
            { name: 'A', values: [100, 80] },
            { name: 'B', values: [100, 110], config: { min: -30 } },
            { name: 'C', values: [100, 105], config: { fieldMinMax: true } },
            { name: 'D', values: [100, 102], config: { min: -5, max: 5 } },
          ],
        }),
      ],
      reduceOptions: { calcs: [ReducerID.diff] },
    });

    const values = getFieldDisplayValues(options);
    expect(values.map(({ field, display }) => [field.min, field.max, display.percent])).toEqual([
      [-20, 10, 0],
      [-30, 10, 1],
      [0, 5, 1],
      [-5, 5, 0.7],
    ]);
  });

  it('uses reduced bounds for percentage threshold colors without changing the source field range', () => {
    const thresholds = {
      mode: ThresholdsMode.Percentage,
      steps: [
        { color: 'green', value: -Infinity },
        { color: 'red', value: 75 },
      ],
    };
    const frame = toDataFrame({
      fields: [
        { name: 'A', values: [999000, 1000000], config: { thresholds } },
        { name: 'B', values: [998000, 1000000], config: { thresholds } },
      ],
    });
    frame.fields[0].state = { range: { min: 998000, max: 1000000, delta: 2000 } };
    const options = createDisplayOptions({ data: [frame], reduceOptions: { calcs: [ReducerID.delta] } });

    const [first, second] = getFieldDisplayValues(options);
    const { getColorByName } = options.theme.visualization;
    expect([first.display.color, second.display.color]).toEqual([getColorByName('green'), getColorByName('red')]);
    expect(second.displayProcessor?.(1000).color).toBe(getColorByName('green'));
    expect(frame.fields[0].state.range).toEqual({ min: 998000, max: 1000000, delta: 2000 });
  });

  it('Should return field thresholds when there is no data', () => {
    const options = createEmptyDisplayOptions({
      fieldConfig: {
        defaults: {
          thresholds: { steps: [{ color: '#F2495C', value: 50 }] },
        },
      },
    });

    const display = getFieldDisplayValues(options);
    expect(display[0].field.thresholds!.steps!.length).toEqual(1);
    expect(display[0].display.numeric).toEqual(0);
  });

  it('Should return numeric min/max defaults when there is no data and the saved min/max defaults are strings', () => {
    const options = createEmptyDisplayOptions({
      fieldConfig: {
        defaults: { min: '0', max: '200' },
      },
    });

    const display = getFieldDisplayValues(options);
    expect(display[0].field.min).toBe(0);
    expect(display[0].field.max).toBe(200);
  });

  it('Should return field with default text when no mapping or data available', () => {
    const options = createEmptyDisplayOptions();
    const display = getFieldDisplayValues(options);
    expect(display[0].display.text).toEqual('No data');
    expect(display[0].display.numeric).toEqual(0);
  });

  it('Should return field mapped value when there is no data', () => {
    const mapEmptyToText = '0';
    const options = createEmptyDisplayOptions({
      fieldConfig: {
        defaults: {
          mappings: [
            {
              type: MappingType.SpecialValue,
              options: {
                match: SpecialValueMatch.Null,
                result: { text: mapEmptyToText },
              },
            },
          ],
        },
      },
    });

    const display = getFieldDisplayValues(options);
    expect(display[0].display.text).toEqual(mapEmptyToText);
    expect(display[0].display.numeric).toEqual(0);
  });

  it('Should always return display numeric 0 when there is no data', () => {
    const mapEmptyToText = '0';
    const options = createEmptyDisplayOptions({
      fieldConfig: {
        overrides: {
          mappings: [
            {
              type: MappingType.SpecialValue,
              options: {
                match: SpecialValueMatch.Null,
                result: { text: mapEmptyToText },
              },
            },
          ],
        },
      },
    });

    const display = getFieldDisplayValues(options);
    expect(display[0].display.numeric).toEqual(0);
  });

  it('Should always return defaults with min/max 0 when there is no data', () => {
    const options = createEmptyDisplayOptions({
      fieldConfig: {
        defaults: {},
      },
    });

    const display = getFieldDisplayValues(options);
    expect(display[0].field.min).toEqual(0);
    expect(display[0].field.max).toEqual(0);
  });

  describe('Value mapping', () => {
    it('should apply value mapping', () => {
      const mappingConfig: ValueMapping[] = [
        {
          type: MappingType.ValueToText,
          options: {
            '1': { text: 'Value mapped to text' },
          },
        },
      ];
      const options = createDisplayOptions({
        reduceOptions: {
          calcs: [ReducerID.first],
        },
      });

      options.data![0].fields[1]!.config = { mappings: mappingConfig };
      options.data![0].fields[2]!.config = { mappings: mappingConfig };

      const result = getFieldDisplayValues(options);
      expect(result[0].display.text).toEqual('Value mapped to text');
    });

    it('should apply range value mapping', () => {
      const mappedValue = 'Range mapped to text';
      const mappingConfig: ValueMapping[] = [
        {
          type: MappingType.RangeToText,
          options: {
            from: 1,
            to: 3,
            result: { text: mappedValue },
          },
        },
      ];
      const options = createDisplayOptions({
        reduceOptions: {
          calcs: [ReducerID.first],
          values: true,
        },
      });

      options.data![0].fields[1]!.config = { mappings: mappingConfig };
      options.data![0].fields[2]!.config = { mappings: mappingConfig };

      const result = getFieldDisplayValues(options);

      expect(result[0].display.text).toEqual(mappedValue);
      expect(result[2].display.text).toEqual('5');
      expect(result[3].display.text).toEqual(mappedValue);
    });
  });

  describe('auto option', () => {
    it('No string fields, single value', () => {
      const options = createDisplayOptions({
        reduceOptions: {
          values: true,
          calcs: [],
        },
        data: [
          toDataFrame({
            name: 'Series Name',
            fields: [{ name: 'A', values: [10] }],
          }),
        ],
      });

      const result = getFieldDisplayValues(options);
      expect(result[0].display.title).toEqual('A');
      expect(result[0].display.text).toEqual('10');
    });

    it('Single other string field', () => {
      const options = createDisplayOptions({
        reduceOptions: {
          values: true,
          calcs: [],
        },
        data: [
          toDataFrame({
            fields: [
              { name: 'Name', values: ['A', 'B'] },
              { name: 'Value', values: [10, 20] },
            ],
          }),
        ],
      });

      const result = getFieldDisplayValues(options);
      expect(result[0].display.title).toEqual('A');
      expect(result[0].display.text).toEqual('10');
      expect(result[1].display.title).toEqual('B');
      expect(result[1].display.text).toEqual('20');
    });

    it('Single other string field with value mappings', () => {
      const options = createDisplayOptions({
        reduceOptions: {
          values: true,
          calcs: [],
        },
        data: [
          toDataFrame({
            fields: [
              {
                name: 'Name',
                values: ['A', 'B'],
                config: {
                  mappings: [
                    {
                      type: MappingType.ValueToText,
                      options: {
                        A: { text: 'Yay' },
                        B: { text: 'Cool' },
                      },
                    },
                  ],
                },
              },
              { name: 'Value', values: [10, 20] },
            ],
          }),
        ],
      });

      options.data![0].fields[0].display = getDisplayProcessor({
        field: options.data![0].fields[0],
        theme: createTheme(),
      });

      const result = getFieldDisplayValues(options);
      expect(result[0].display.title).toEqual('Yay');
      expect(result[0].display.text).toEqual('10');
      expect(result[1].display.title).toEqual('Cool');
      expect(result[1].display.text).toEqual('20');
    });

    it('With cached display processor', () => {
      const options = createDisplayOptions({
        reduceOptions: {
          values: true,
          calcs: [],
        },
        data: [
          toDataFrame({
            fields: [
              { name: 'Name', values: ['A', 'B'] },
              { name: 'Value', values: [10, 10] },
            ],
          }),
        ],
      });

      const cache = { numeric: 10, text: 'Value' };
      options.data![0].fields[1].display = () => {
        return cache;
      };

      const result = getFieldDisplayValues(options);
      expect(result[0].display.title).toEqual('A');
      expect(result[1].display.title).toEqual('B');
    });

    it('Single string field multiple value fields', () => {
      const options = createDisplayOptions({
        reduceOptions: {
          values: true,
          calcs: [],
        },
        data: [
          toDataFrame({
            fields: [
              { name: 'Name', values: ['A', 'B'] },
              { name: 'SensorA', values: [10, 20] },
              { name: 'SensorB', values: [10, 20] },
            ],
          }),
        ],
      });

      const result = getFieldDisplayValues(options);
      expect(result[0].display.title).toEqual('A SensorA');
      expect(result[0].display.text).toEqual('10');
      expect(result[1].display.title).toEqual('B SensorA');
      expect(result[1].display.text).toEqual('20');
      expect(result[2].display.title).toEqual('A SensorB');
      expect(result[3].display.title).toEqual('B SensorB');
    });

    it('When showing all values set seriesIndex in a way so that values get unique color', () => {
      const options = createDisplayOptions({
        reduceOptions: {
          values: true,
          calcs: [],
        },
        data: [
          toDataFrame({
            fields: [
              {
                name: 'Name',
                values: ['A', 'B'],
              },
              {
                name: 'SensorA',
                values: [10, 20],
                config: {
                  color: { mode: 'palette-classic' },
                },
              },
            ],
          }),
        ],
      });

      const result = getFieldDisplayValues(options);
      expect(result[0].display.color).toEqual('#73BF69');
      expect(result[1].display.color).toEqual('#F2CC0C');
    });

    it('When showing all values lookup color via an override', () => {
      const options = createDisplayOptions({
        reduceOptions: {
          values: true,
          calcs: [],
        },
        fieldConfig: {
          overrides: [
            {
              matcher: { id: 'byName', options: 'A' },
              properties: [
                {
                  id: 'color',
                  value: {
                    mode: 'fixed',
                    fixedColor: '#AAA',
                  },
                },
              ],
            },
          ],
          defaults: {},
        },
        data: [
          toDataFrame({
            fields: [
              {
                name: 'Name',
                values: ['A', 'B'],
              },
              {
                name: 'SensorA',
                values: [10, 20],
                config: {
                  color: { mode: 'palette-classic' },
                },
              },
            ],
          }),
        ],
      });

      const result = getFieldDisplayValues(options);
      expect(result[0].display.color).toEqual('#AAA');
      expect(result[1].display.color).toEqual('#F2CC0C');
    });

    it('Multiple other string fields', () => {
      const options = createDisplayOptions({
        reduceOptions: {
          values: true,
          calcs: [],
        },
        data: [
          toDataFrame({
            fields: [
              { name: 'Country', values: ['Sweden', 'Norway'] },
              { name: 'City', values: ['Stockholm', 'Oslo'] },
              { name: 'Value', values: [10, 20] },
            ],
          }),
        ],
      });

      const result = getFieldDisplayValues(options);
      expect(result[0].display.title).toEqual('Sweden Stockholm');
      expect(result[0].display.text).toEqual('10');
      expect(result[1].display.title).toEqual('Norway Oslo');
      expect(result[1].display.text).toEqual('20');
    });

    it('When showing all values for field with displayNameFromDS', () => {
      const options = createDisplayOptions({
        reduceOptions: {
          values: true,
          calcs: [],
        },
        fieldConfig: { overrides: [], defaults: {} },
        data: [
          toDataFrame({
            fields: [
              {
                name: 'Time',
                values: [1],
              },
              {
                name: 'Value',
                values: [10],
                config: {
                  displayNameFromDS: 'NewName',
                },
              },
            ],
          }),
        ],
      });

      const result = getFieldDisplayValues(options);
      expect(result[0].display.title).toEqual('NewName');
    });
  });

  describe('sparkline', () => {
    it('should return sparkline when data has multiple values', () => {
      const options = createDisplayOptions({
        sparkline: true,
        reduceOptions: { calcs: [ReducerID.last] },
        data: [
          toDataFrame({
            fields: [
              { name: 'Time', type: FieldType.time, values: [1, 2, 3] },
              { name: 'Value', type: FieldType.number, values: [10, 20, 30] },
            ],
          }),
        ],
      });

      const result = getFieldDisplayValues(options);
      expect(result).toHaveLength(1);
      expect(result[0].sparkline?.x?.name).toBe('Time');
      expect(result[0].sparkline?.y.name).toBe('Value');
      expect(result[0].sparkline?.highlightIndex).toBe(2);
    });

    it('should not return sparkline when data has less than 2 values', () => {
      const options = createDisplayOptions({
        sparkline: true,
        reduceOptions: { calcs: [ReducerID.last] },
        data: [
          toDataFrame({
            fields: [
              { name: 'Time', type: FieldType.time, values: [1] },
              { name: 'Value', type: FieldType.number, values: [10] },
            ],
          }),
        ],
      });

      const result = getFieldDisplayValues(options);
      expect(result).toHaveLength(1);
      expect(result[0].sparkline).toBe(undefined);
    });
  });
});

function createEmptyDisplayOptions(extend = {}): GetFieldDisplayValuesOptions {
  const options = createDisplayOptions(extend);

  return Object.assign(options, {
    data: [
      {
        name: 'No data',
        fields: [],
        length: 0,
      },
    ],
  });
}

function createDisplayOptions(extend: Partial<GetFieldDisplayValuesOptions> = {}): GetFieldDisplayValuesOptions {
  const options = merge(
    {
      replaceVariables: (value: string) => {
        return value;
      },
      reduceOptions: {
        calcs: [],
      },
      fieldConfig: {
        overrides: [],
        defaults: {},
      },
      theme: createTheme(),
    },
    extend
  );

  if (!options.data?.length) {
    options.data = [
      toDataFrame({
        name: 'Series Name',
        fields: [
          { name: 'Field 1', values: ['a', 'b', 'c'] },
          { name: 'Field 2', values: [1, 3, 5] },
          { name: 'Field 3', values: [2, 4, 6] },
        ],
      }),
    ];
  }
  return options;
}

describe('fixCellTemplateExpressions', () => {
  it('Should replace __cell_x correctly', () => {
    expect(fixCellTemplateExpressions('$__cell_10 asd ${__cell_15} asd [[__cell_20]]')).toEqual(
      '${__data.fields[10]} asd ${__data.fields[15]} asd ${__data.fields[20]}'
    );
  });

  it('Should handle date formatting', () => {
    expect(
      fixCellTemplateExpressions('$__cell_10:date:iso asd ${__cell_15:date:seconds} asd [[__cell_20:date:YYYY-MM]]')
    ).toEqual(
      '${__data.fields[10]:date:iso} asd ${__data.fields[15]:date:seconds} asd ${__data.fields[20]:date:YYYY-MM}'
    );
  });
});

describe('getSparklineHighlight', () => {
  const sparkline: FieldSparkline = {
    y: { name: 'A', type: FieldType.number, values: [null, 2, 3, 4, 10, 8, 8, 8, 9, null], config: {} },
  };

  it.each([
    {
      calc: ReducerID.last,
      expected: {
        type: 'point',
        xIdx: 9,
      },
    },
    {
      calc: ReducerID.max,
      expected: {
        type: 'point',
        xIdx: 4,
      },
    },
    {
      calc: ReducerID.min,
      expected: {
        type: 'point',
        xIdx: 1,
      },
    },
    {
      calc: ReducerID.first,
      expected: {
        type: 'point',
        xIdx: 0,
      },
    },
    {
      calc: ReducerID.firstNotNull,
      expected: {
        type: 'point',
        xIdx: 1,
      },
    },
    {
      calc: ReducerID.lastNotNull,
      expected: {
        type: 'point',
        xIdx: 8,
      },
    },
    {
      calc: ReducerID.mean,
      expected: {
        type: 'line',
        y: 6.5,
      },
    },
    {
      calc: ReducerID.median,
      expected: {
        type: 'line',
        y: 8,
      },
    },
  ])('it calculates the correct highlight for the $calc', ({ calc, expected }) => {
    const result = getSparklineHighlight(sparkline, calc);
    expect(result).toEqual(expected);
  });
});
