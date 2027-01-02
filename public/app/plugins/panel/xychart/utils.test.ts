import {
  createDataFrame,
  createTheme,
  FieldColorModeId,
  FieldType,
  formattedValueToString,
  getDisplayProcessor,
  MappingType,
  ThresholdsMode,
  type DataFrame,
  type Field,
  type FieldConfigSource,
} from '@grafana/data';

import { PointShape, SeriesMapping, XYShowMode } from './panelcfg.gen';
import { fmt, getCommonPrefixSuffix, prepSeries } from './utils';

jest.mock('@grafana/runtime', () => ({
  ...jest.requireActual('@grafana/runtime'),
  config: {
    ...jest.requireActual('@grafana/runtime').config,
    theme2: createTheme(),
  },
}));

const theme = createTheme();

const fieldConfig: FieldConfigSource = { defaults: {}, overrides: [] };

const defaultCustom = {
  show: XYShowMode.Points,
  pointShape: PointShape.Circle,
  pointStrokeWidth: 1,
  fillOpacity: 50,
  lineWidth: 2,
  lineStyle: { fill: 'solid' },
  pointSize: { fixed: 5, min: 1, max: 10 },
};

const thresholds = {
  mode: ThresholdsMode.Absolute,
  steps: [
    { value: -Infinity, color: 'green' },
    { value: 4, color: 'blue' },
    { value: 7, color: 'red' },
  ],
};

interface FieldDef {
  name: string;
  type?: FieldType;
  values: unknown[];
  config?: Record<string, unknown>;
}

function makeFrame(fields: FieldDef[]): DataFrame {
  return createDataFrame({
    fields: fields.map(({ type = FieldType.number, config, ...rest }) => ({
      ...rest,
      type,
      config: {
        ...(config ?? {}),
        custom: { ...defaultCustom, ...((config?.custom as Record<string, unknown>) ?? {}) },
      },
    })),
  });
}

describe('fmt', () => {
  it('formats value using field.display when available', () => {
    const frame = createDataFrame({
      fields: [{ name: 'temp', type: FieldType.number, values: [42], config: { unit: 'celsius' } }],
    });
    const field = frame.fields[0];
    field.display = getDisplayProcessor({ field, theme });

    expect(fmt(field, 42)).toBe(formattedValueToString(field.display(42)));
  });

  it('falls back to string coercion when field.display is undefined', () => {
    const field: Field = {
      name: 'raw',
      type: FieldType.number,
      values: [42],
      config: {},
    };
    expect(fmt(field, 42)).toBe('42');
  });
});

describe('getCommonPrefixSuffix', () => {
  it('extracts common prefix and suffix tokens', () => {
    expect(getCommonPrefixSuffix(['cpu idle A', 'cpu idle B'])).toBe('cpu idle');
  });

  it('returns empty string when single-token names share the same token', () => {
    expect(getCommonPrefixSuffix(['cpu', 'cpu'])).toBe('');
  });

  it('returns empty string when no common parts', () => {
    expect(getCommonPrefixSuffix(['foo', 'bar'])).toBe('');
  });
});

describe('prepSeries', () => {
  it('returns empty array when no frames provided', () => {
    const result = prepSeries(SeriesMapping.Auto, [], [], fieldConfig);
    expect(result).toEqual([]);
  });

  it('creates series from auto-mapped number fields', () => {
    const frame = makeFrame([
      { name: 'x', values: [1, 2, 3] },
      { name: 'y1', values: [10, 20, 30] },
      { name: 'y2', values: [40, 50, 60] },
    ]);

    const result = prepSeries(SeriesMapping.Auto, [], [frame], fieldConfig);

    expect(result).toHaveLength(2);
    expect(result[0].x.field.name).toBe('x');
    expect(result[0].y.field.name).toBe('y1');
    expect(result[1].x.field.name).toBe('x');
    expect(result[1].y.field.name).toBe('y2');
  });

  describe('field filtering', () => {
    it('skips fields already used as color or size in auto mode', () => {
      const frame = makeFrame([
        { name: 'x', values: [1, 2, 3] },
        { name: 'y', values: [10, 20, 30] },
        { name: 'colorField', values: [0.1, 0.5, 0.9] },
        { name: 'sizeField', values: [5, 10, 15] },
      ]);

      const result = prepSeries(
        SeriesMapping.Auto,
        [
          {
            color: { matcher: { id: 'byName', options: 'colorField' } },
            size: { matcher: { id: 'byName', options: 'sizeField' } },
          },
        ],
        [frame],
        fieldConfig
      );

      expect(result).toHaveLength(1);
      expect(result[0].y.field.name).toBe('y');
    });

    it('returns empty in manual mode when matchers are missing', () => {
      const frame = makeFrame([
        { name: 'x', values: [1, 2] },
        { name: 'y', values: [10, 20] },
      ]);

      const result = prepSeries(SeriesMapping.Manual, [{}], [frame], fieldConfig);

      expect(result).toEqual([]);
    });
  });

  describe('color assignment', () => {
    it('assigns a color when no color field or explicit config', () => {
      const frame = makeFrame([
        { name: 'x', values: [1, 2] },
        { name: 'y', values: [10, 20] },
      ]);

      const result = prepSeries(SeriesMapping.Auto, [], [frame], fieldConfig);

      expect(result).toHaveLength(1);
      const expectedColor = theme.visualization.getColorByName(theme.visualization.palette[0]);
      expect(result[0].color.fixed).toBe(expectedColor);
    });

    it('assigns fixed color from field config', () => {
      const frame = makeFrame([
        { name: 'x', values: [1, 2] },
        {
          name: 'y',
          values: [10, 20],
          config: {
            color: { mode: FieldColorModeId.Fixed, fixedColor: 'red' },
          },
        },
      ]);

      const result = prepSeries(SeriesMapping.Auto, [], [frame], fieldConfig);

      expect(result).toHaveLength(1);
      const expectedColor = theme.visualization.getColorByName('red');
      expect(result[0].color.fixed).toBe(expectedColor);
    });

    it.each([
      {
        desc: 'shades, starting with the picked color',
        config: { color: { mode: FieldColorModeId.Shades, fixedColor: 'green' } },
        expected: ['#73BF69', '#80ce78'],
      },
      {
        desc: 'a palette color by series name',
        config: { color: { mode: FieldColorModeId.PaletteClassicByName } },
        expected: ['#82B5D8', '#629E51'],
      },
      {
        desc: 'the threshold color of the last value',
        config: { color: { mode: FieldColorModeId.Thresholds }, thresholds },
        expected: ['#5794F2', '#F2495C'],
      },
      {
        desc: 'the gradient color of the last value as hex',
        config: { color: { mode: FieldColorModeId.ContinuousGrYlRd } },
        expected: ['#f2495c', '#f2495c'],
      },
    ])('assigns $desc', ({ config, expected }) => {
      const frame = makeFrame([
        { name: 'x', values: [1, 3, 5] },
        { name: 'y', values: [2, 4, 6], config },
        { name: 'z', values: [3, 5, 7], config },
      ]);

      const result = prepSeries(SeriesMapping.Auto, [], [frame], fieldConfig);

      expect(result.map((s) => s.color.fixed)).toEqual(expected);
    });

    it('picks shades by series position without changing the series index of the panel data', () => {
      const frame = makeFrame([
        { name: 'x', values: [1, 2] },
        { name: 'y', values: [10, 20], config: { color: { mode: FieldColorModeId.Shades, fixedColor: 'green' } } },
      ]);
      // the panel data counts the x field too
      frame.fields[1].state = { seriesIndex: 1 };

      const result = prepSeries(SeriesMapping.Auto, [], [frame], fieldConfig);

      expect(result[0].color.fixed).toBe('#73BF69');
      expect(frame.fields[1].state.seriesIndex).toBe(1);
    });

    it('starts the classic palette with its first color after a series with another color mode', () => {
      const frame = makeFrame([
        { name: 'x', values: [1, 2] },
        { name: 'y', values: [10, 20], config: { color: { mode: FieldColorModeId.Shades, fixedColor: 'red' } } },
        { name: 'z', values: [30, 40] },
      ]);

      const result = prepSeries(SeriesMapping.Auto, [], [frame], fieldConfig);

      expect(result.map((s) => s.color.fixed)).toEqual(['#F2495C', '#73BF69']);
    });

    describe('with a color field', () => {
      function prepSeriesWithColorField(config: Record<string, unknown>) {
        const frame = makeFrame([
          { name: 'x', values: [1, 2] },
          { name: 'y', values: [10, 20], config: { color: { mode: FieldColorModeId.Fixed, fixedColor: 'red' } } },
          { name: 'z', values: [30, 40], config },
        ]);
        const color = { matcher: { id: 'byName', options: 'z' } };

        return {
          colorField: frame.fields[2],
          result: prepSeries(SeriesMapping.Auto, [{ color }], [frame], fieldConfig),
        };
      }

      it.each([FieldColorModeId.Fixed, FieldColorModeId.Shades])(
        'keeps the series color when the color field has the %s mode',
        (mode) => {
          const { colorField, result } = prepSeriesWithColorField({ color: { mode, fixedColor: 'green' } });

          expect(result).toHaveLength(1);
          expect(result[0].color).toEqual({ fixed: '#F2495C' });
          expect(result[0]._rest).toEqual([colorField]);
        }
      );

      it.each([
        { desc: 'has a by value mode', config: { color: { mode: FieldColorModeId.Thresholds }, thresholds } },
        { desc: 'has a palette', config: { color: { mode: FieldColorModeId.PaletteClassic } } },
        {
          desc: 'has value mappings',
          config: {
            color: { mode: FieldColorModeId.Fixed, fixedColor: 'green' },
            mappings: [{ type: MappingType.ValueToText, options: { '30': { color: 'blue' } } }],
          },
        },
      ])('colors by field when the color field $desc', ({ config }) => {
        const { colorField, result } = prepSeriesWithColorField(config);

        expect(result).toHaveLength(1);
        expect(result[0].color).toEqual({ field: colorField });
      });
    });
  });

  describe('size assignment', () => {
    it('assigns size from mapped size field with min/max', () => {
      const frame = makeFrame([
        { name: 'x', values: [1, 2] },
        { name: 'y', values: [10, 20] },
        {
          name: 'sizeField',
          values: [5, 15],
          config: {
            custom: { pointSize: { fixed: 5, min: 2, max: 50 } },
          },
        },
      ]);

      const result = prepSeries(
        SeriesMapping.Auto,
        [{ size: { matcher: { id: 'byName', options: 'sizeField' } } }],
        [frame],
        fieldConfig
      );

      expect(result).toHaveLength(1);
      expect(result[0].size.field!.name).toBe('sizeField');
      expect(result[0].size.min).toBe(2);
      expect(result[0].size.max).toBe(50);
    });

    it('assigns fixed size from field config when no size field', () => {
      const frame = makeFrame([
        { name: 'x', values: [1, 2] },
        {
          name: 'y',
          values: [10, 20],
          config: {
            custom: { pointSize: { fixed: 8, min: 1, max: 10 } },
          },
        },
      ]);

      const result = prepSeries(SeriesMapping.Auto, [], [frame], fieldConfig);

      expect(result).toHaveLength(1);
      expect(result[0].size.field).toBeUndefined();
      expect(result[0].size.fixed).toBe(8);
    });
  });

  it('includes non-number fields in _rest', () => {
    const frame = makeFrame([
      { name: 'x', values: [1, 2] },
      { name: 'y', values: [10, 20] },
      { name: 'host', type: FieldType.string, values: ['serverA', 'serverB'] },
    ]);

    const result = prepSeries(SeriesMapping.Auto, [], [frame], fieldConfig);

    expect(result).toHaveLength(1);
    expect(result[0]._rest.some((f) => f.name === 'host')).toBe(true);
  });

  it('strips common prefix/suffix from series names', () => {
    const frame = makeFrame([
      { name: 'x', values: [1, 2] },
      { name: 'server cpu', values: [10, 20] },
      { name: 'server mem', values: [30, 40] },
    ]);

    const result = prepSeries(SeriesMapping.Auto, [], [frame], fieldConfig);

    expect(result).toHaveLength(2);
    expect(result[0].name.value).toBe('cpu');
    expect(result[1].name.value).toBe('mem');
  });

  describe('non-string series names', () => {
    it('coerces a numeric fixed series name to a string', () => {
      const frame = makeFrame([
        { name: 'x', values: [1, 2] },
        { name: 'y', values: [10, 20] },
      ]);
      // saved panel JSON is not type-checked, so a number can end up here
      const seriesCfg = [{ name: { fixed: 2024 as unknown as string } }];

      const result = prepSeries(SeriesMapping.Auto, seriesCfg, [frame], fieldConfig);

      expect(result).toHaveLength(1);
      expect(result[0].name.value).toBe('2024');
    });

    it('coerces numeric fixed names in manual mode with multiple series', () => {
      const frame = makeFrame([
        { name: 'x', values: [1, 2] },
        { name: 'a', values: [10, 20] },
        { name: 'b', values: [30, 40] },
      ]);
      const seriesFor = (yName: string, fixed: number) => ({
        frame: { matcher: { id: 'byIndex', options: 0 } },
        x: { matcher: { id: 'byName', options: 'x' } },
        y: { matcher: { id: 'byName', options: yName } },
        name: { fixed: fixed as unknown as string },
      });

      const result = prepSeries(SeriesMapping.Manual, [seriesFor('a', 1), seriesFor('b', 2)], [frame], fieldConfig);

      expect(result.map((s) => s.name.value)).toEqual(['1', '2']);
    });
  });
});
