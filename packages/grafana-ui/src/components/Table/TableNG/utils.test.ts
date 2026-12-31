import { Point } from 'ol/geom';
import { type uWrap } from 'uwrap';

import {
  createDataFrame,
  createTheme,
  type DataFrame,
  type DataFrameWithValue,
  type DataLink,
  type DisplayValue,
  type Field,
  FieldType,
  getRawDisplayProcessor,
  type GrafanaTheme2,
  type LinkModel,
  NullValueMode,
  type ValueLinkConfig,
} from '@grafana/data';
import { getPillElements } from '@grafana/data/internal';
import { type SortColumn } from '@grafana/react-data-grid';
import { BarGaugeDisplayMode, TableCellBackgroundDisplayMode, TableCellHeight } from '@grafana/schema';

import { TableCellInspectorMode } from '../TableCellInspector';
import { prepareSparklineValue } from '../TableCellInspectorFormatters';
import { TableCellDisplayMode, type TableCellOptions } from '../types';

import { COLUMN, FIRST_COLUMN_CLASS, LAST_COLUMN_CLASS, NESTED_ROW_CLASS, STRIPED_ROW_CLASS, TABLE } from './constants';
import { getJustifyContent } from './styles';
import { type GetActionsFunctionLocal, type MeasureCellHeightEntry, type TableColumn, type TableRow } from './types';
import {
  applySort,
  buildHeaderHeightMeasurers,
  buildInspectValue,
  buildNestedColumnWidthsMap,
  calculateFooterHeight,
  compileFrameToRecords,
  computeColWidths,
  computeContentAwareColWidths,
  createFitWidthMeasurer,
  createTypographyContext,
  __resetTypographyContextCacheForTests,
  displayJsonValue,
  extractPixelValue,
  getAlignment,
  getAlignmentFactor,
  getApplyToRowBgFn,
  getCellColorInlineStylesFactory,
  getCellLinks,
  getCellOptions,
  getColumnTypes,
  getComparator,
  getDataLinksHeightMeasurer,
  getDefaultRowHeight,
  getDisplayName,
  getHeaderAffordanceWidth,
  getPillCellHeightMeasurer,
  getRowHeight,
  getSparklineColumnRange,
  getSparklineRangeForScope,
  getTextHeightEstimator,
  getTextHeightMeasurerFromUwrapCount,
  getTypographyContext,
  inferPills,
  isShiftTabToHeader,
  makeStripedRowClass,
  markEdgeColumns,
  filterFieldsByHiddenColumns,
  migrateTableDisplayModeToCellOptions,
  orderFieldsByDisplayNames,
  parseStyleJson,
  predicateByName,
  rendersAsJson,
  shouldTextOverflow,
  SINGLE_LINE_ESTIMATE_THRESHOLD,
} from './utils';

describe('TableNG utils', () => {
  it.each([true, false])('uses supplied menu availability for width (hasColumnOptions=%s)', (hasColumnOptions) => {
    const field: Field = {
      name: 'A',
      type: FieldType.string,
      values: [],
      config: { custom: { sortable: false, filterable: true, hideable: true } },
    };
    expect(
      getHeaderAffordanceWidth(field, {
        showTypeIcons: false,
        tableRefreshEnabled: true,
        isFiltered: false,
        hasColumnOptions,
      })
    ).toBe(hasColumnOptions ? 22 : 0);
  });
  it.each([
    [true, false, 22],
    [true, true, 22],
    [false, false, 0],
  ])('reserves Assistant menu space once (refresh=%s filterable=%s)', (tableRefreshEnabled, filterable, expected) => {
    const frame = createDataFrame({
      fields: [
        { name: 'value', type: FieldType.string, values: [], config: { custom: { sortable: false, filterable } } },
      ],
    });
    expect(
      getHeaderAffordanceWidth(frame.fields[0], {
        showTypeIcons: false,
        tableRefreshEnabled,
        isFiltered: false,
        hasColumnOptions: true,
      })
    ).toBe(expected);
  });

  describe('inferPills', () => {
    it('returns an empty array for empty/nullish values', () => {
      expect(inferPills('')).toEqual([]);
      expect(inferPills(null)).toEqual([]);
      expect(inferPills(undefined)).toEqual([]);
    });

    it('trims entries and drops nullish items from an array value', () => {
      expect(inferPills([' a ', 'b', null, 'c '])).toEqual(['a', 'b', 'c']);
    });

    it('parses a JSON-array string', () => {
      expect(inferPills('["a","b","c"]')).toEqual(['a', 'b', 'c']);
    });

    it('splits a comma-separated string, tolerating surrounding whitespace', () => {
      expect(inferPills('a, b ,c')).toEqual(['a', 'b', 'c']);
    });

    it('falls back to comma-splitting when a bracketed value is not valid JSON', () => {
      expect(inferPills('[a, b')).toEqual(['[a', 'b']);
    });

    it('comma-splits when whitespace precedes the opening bracket', () => {
      // The '[' check runs on the untrimmed string; filtering shares this
      // implementation so filter options agree with the pills.
      expect(inferPills(' ["a", "b"]')).toEqual(['["a"', '"b"]']);
    });

    it('memoizes by input so repeated calls (per resize tick) reuse the same array', () => {
      // string inputs compare by value
      expect(inferPills('a,b,c')).toBe(inferPills('a,b,c'));
      // array inputs compare by reference — the stable field.values[i] ref hits the cache
      const arr = ['x', 'y'];
      expect(inferPills(arr)).toBe(inferPills(arr));
    });

    it('returns the same cached array as the shared filtering helper', () => {
      expect(inferPills('p,q')).toBe(getPillElements('p,q'));
    });
  });

  describe('alignment', () => {
    it.each(['left', 'center', 'right'] as const)('should return "%s" when configured', (align) => {
      expect(getAlignment({ name: 'Value', type: FieldType.string, values: [], config: { custom: { align } } })).toBe(
        align
      );
    });

    it.each([
      { type: FieldType.string, align: 'left' },
      { type: FieldType.number, align: 'right' },
      { type: FieldType.boolean, align: 'left' },
      { type: FieldType.time, align: 'left' },
    ])('should return "$align" for field type $type by default', ({ type, align }) => {
      expect(getAlignment({ name: 'Test', type, values: [], config: { custom: {} } })).toBe(align);
    });

    it.each([
      { cellType: undefined, align: 'right' },
      { cellType: TableCellDisplayMode.Auto, align: 'right' },
      { cellType: TableCellDisplayMode.ColorText, align: 'right' },
      { cellType: TableCellDisplayMode.ColorBackground, align: 'right' },
      { cellType: TableCellDisplayMode.Gauge, align: 'left' },
      { cellType: TableCellDisplayMode.JSONView, align: 'left' },
      { cellType: TableCellDisplayMode.DataLinks, align: 'left' },
    ])('numeric field should return "$align" for cell type "$cellType"', ({ align, cellType }) => {
      expect(
        getAlignment({
          name: 'Test',
          type: FieldType.number,
          values: [],
          config: { custom: { ...(cellType !== undefined ? { cellOptions: { type: cellType } } : {}) } },
        })
      ).toBe(align);
    });

    describe('mapping to getJustifyContent', () => {
      it.each([
        { align: 'left', expected: 'flex-start' },
        { align: 'center', expected: 'center' },
        { align: 'right', expected: 'flex-end' },
      ] as const)(`should map align "$align" to justifyContent "$expected"`, ({ align, expected }) => {
        expect(getJustifyContent(align)).toBe(expected);
      });
    });
  });

  describe('cell display mode', () => {
    const theme = {
      colors: {
        isDark: true,
        mode: 'dark',
        primary: { text: '#FFFFFF', main: '#FF0000' },
        background: { canvas: '#000000', primary: '#111111' },
        text: { primary: '#FFFFFF' },
        action: { hover: '#FF0000' },
      },
    } as unknown as GrafanaTheme2;

    it('should handle color text cell type', () => {
      const cellOptions = {
        type: TableCellDisplayMode.ColorText as const,
      };

      const displayValue = { text: '100', numeric: 100, color: '#ff0000' };

      const getCellColorInlineStyles = getCellColorInlineStylesFactory(theme);
      const colors = getCellColorInlineStyles(cellOptions, displayValue, false);
      expect(colors.color).toBe('#ff0000');
      expect(colors).not.toHaveProperty('background');
    });

    it('should pass thru color background cell type in basic mode', () => {
      const cellOptions = {
        type: TableCellDisplayMode.ColorBackground as const,
        mode: TableCellBackgroundDisplayMode.Basic,
      };

      const displayValue = { text: '100', numeric: 100, color: '#ff0000' };

      const getCellColorInlineStyles = getCellColorInlineStylesFactory(theme);
      const colors = getCellColorInlineStyles(cellOptions, displayValue, false);
      expect(colors.background).toBe('#ff0000');
      expect(colors.color).toBe('rgb(247, 248, 250)');
    });

    it('should handle color background cell type in gradient mode', () => {
      const cellOptions = {
        type: TableCellDisplayMode.ColorBackground as const,
        mode: TableCellBackgroundDisplayMode.Gradient,
      };

      const displayValue = { text: '100', numeric: 100, color: '#ff0000' };

      const getCellColorInlineStyles = getCellColorInlineStylesFactory(theme);
      const colors = getCellColorInlineStyles(cellOptions, displayValue, false);
      expect(colors.background).toBe('linear-gradient(120deg, rgb(255, 54, 36), #ff0000)');
      expect(colors.color).toBe('rgb(247, 248, 250)');
    });

    it('does not set CSSProperties for un-mapped cell types', () => {
      const cellOptions = { type: TableCellDisplayMode.JSONView as const };

      const displayValue = { text: '100', numeric: 100, color: '#ff0000' };

      const getCellColorInlineStyles = getCellColorInlineStylesFactory(theme);
      const colors = getCellColorInlineStyles(cellOptions, displayValue, false);

      expect(colors).toEqual({});
    });

    describe('applyToRow', () => {
      it.each([
        ['hex', '#ffffff00'],
        ['rgba', 'rgba(255,255,255,0)'],
        ['hsla', 'hsla(0,100%,100%,0)'],
      ])(
        'should not apply background color if the display value is transparent (%s) and applyToRow is on',
        (_format, colorDisplayValue) => {
          const cellOptions = {
            type: TableCellDisplayMode.ColorBackground as const,
            mode: TableCellBackgroundDisplayMode.Basic,
          };

          const displayValue = { text: '100', numeric: 100, color: colorDisplayValue };

          const getCellColorInlineStyles = getCellColorInlineStylesFactory(theme);
          const colors = getCellColorInlineStyles(cellOptions, displayValue, true);

          expect(colors).toEqual({});
        }
      );

      it.each([
        ['hex', '#ffffff00'],
        ['rgba', 'rgba(255,255,255,0)'],
        ['hsla', 'hsla(0,100%,100%,0)'],
      ])(
        'should apply background color if the display value is transparent (%s) and applyToRow is off',
        (_format, colorDisplayValue) => {
          const cellOptions = {
            type: TableCellDisplayMode.ColorBackground as const,
            mode: TableCellBackgroundDisplayMode.Basic,
          };

          const displayValue = { text: '100', numeric: 100, color: colorDisplayValue };

          const getCellColorInlineStyles = getCellColorInlineStylesFactory(theme);
          const colors = getCellColorInlineStyles(cellOptions, displayValue, false);

          expect(colors).toEqual({
            background: colorDisplayValue,
            color: 'rgb(32, 34, 38)',
          });
        }
      );
    });
  });

  describe('getApplyToRowBgFn', () => {
    const theme = createTheme();

    const makeColorBackgroundField = (color: string, applyToRow: boolean): Field => ({
      name: color,
      type: FieldType.number,
      values: [1],
      config: {
        custom: {
          cellOptions: {
            type: TableCellDisplayMode.ColorBackground,
            mode: TableCellBackgroundDisplayMode.Basic,
            applyToRow,
          },
        },
      },
      display: () => ({ text: '1', numeric: 1, color }),
    });

    it('returns undefined when no field has applyToRow enabled', () => {
      const fields = [makeColorBackgroundField('#ff0000', false), makeColorBackgroundField('#0000ff', false)];
      const getCellColorInlineStyles = getCellColorInlineStylesFactory(theme);
      expect(getApplyToRowBgFn(fields, getCellColorInlineStyles)).toBeUndefined();
    });

    it('uses the color of the first (leftmost) field with applyToRow enabled', () => {
      const fields = [makeColorBackgroundField('#ff0000', true), makeColorBackgroundField('#0000ff', true)];
      const getCellColorInlineStyles = getCellColorInlineStylesFactory(theme);
      const rowBgFn = getApplyToRowBgFn(fields, getCellColorInlineStyles);
      expect(rowBgFn?.(0).background).toBe('#ff0000');
    });

    it('skips fields without applyToRow when picking the winning field', () => {
      const fields = [makeColorBackgroundField('#ff0000', false), makeColorBackgroundField('#0000ff', true)];
      const getCellColorInlineStyles = getCellColorInlineStylesFactory(theme);
      const rowBgFn = getApplyToRowBgFn(fields, getCellColorInlineStyles);
      expect(rowBgFn?.(0).background).toBe('#0000ff');
    });
  });

  describe('frame to records conversion', () => {
    it('should convert DataFrame to TableRows', () => {
      const frame = createDataFrame({
        fields: [
          { name: 'time', values: [1, 2] },
          { name: 'value', values: [10, 20] },
        ],
      });

      const frameToRecords = compileFrameToRecords(frame.fields.map(getDisplayName));
      const records = frameToRecords(frame);
      expect(records).toHaveLength(2);
      // Columns are exposed via prototype getters, not own properties, so assert with
      // toMatchObject (walks the prototype chain) rather than toEqual (own-props only).
      expect(records[0]).toMatchObject({ __depth: 0, __index: 0, time: 1, value: 10 });
    });

    it('should handle nested frames', () => {
      const childFrame1 = createDataFrame({
        fields: [
          { name: 'time', values: [1, 2] },
          { name: 'value', values: [10, 20] },
        ],
      });
      const childFrame2 = createDataFrame({
        fields: [
          { name: 'time', values: [3, 4] },
          { name: 'value', values: [30, 40] },
        ],
      });
      const parentFrame = createDataFrame({
        fields: [
          { name: 'id', values: [100, 200] },
          { name: 'nested', values: [[childFrame1], [childFrame2]], type: FieldType.nestedFrames },
        ],
      });

      const frameToRecords = compileFrameToRecords(parentFrame.fields.map(getDisplayName), 'nested');
      const records = frameToRecords(parentFrame);
      expect(records).toHaveLength(4);
      expect(records[0]).toMatchObject({ __depth: 0, __index: 0, id: 100 });
      expect(records[1]).toEqual({ __depth: 1, __index: 0 });
      expect(records[2]).toMatchObject({ __depth: 0, __index: 1, id: 200 });
      expect(records[3]).toEqual({ __depth: 1, __index: 1 });
    });

    it('should render a nested row correctly', () => {
      const frame = createDataFrame({
        fields: [
          { name: 'time', values: [1, 2] },
          { name: 'value', values: [10, 20] },
        ],
      });

      const frameToRecords = compileFrameToRecords(frame.fields.map(getDisplayName));
      const records = frameToRecords(frame, 3);

      expect(records).toHaveLength(2);
      expect(records[0]).toMatchObject({ __depth: 0, __index: 0, __parentIndex: 3, time: 1, value: 10 });
      expect(records[1]).toMatchObject({ __depth: 0, __index: 1, __parentIndex: 3, time: 2, value: 20 });
    });

    it('should infer length from field values when frame.length is not set', () => {
      const frame: DataFrame = {
        fields: [
          { name: 'time', type: FieldType.time, values: [1, 2, 3], config: {} },
          { name: 'value', type: FieldType.number, values: [10, 20, 30], config: {} },
        ],
      } as unknown as DataFrame;

      const frameToRecords = compileFrameToRecords(frame.fields.map(getDisplayName));
      const records = frameToRecords(frame);

      expect(records).toHaveLength(3);
      expect(records[0]).toMatchObject({ __depth: 0, __index: 0, time: 1, value: 10 });
      expect(records[1]).toMatchObject({ __depth: 0, __index: 1, time: 2, value: 20 });
      expect(records[2]).toMatchObject({ __depth: 0, __index: 2, time: 3, value: 30 });
    });

    it('should produce no rows when frame.length is not set and the nested frame has no fields', () => {
      const frame: DataFrame = {
        fields: [],
      } as unknown as DataFrame;

      const frameToRecords = compileFrameToRecords(frame.fields.map(getDisplayName));
      const records = frameToRecords(frame, 3);

      expect(records).toHaveLength(0);
    });
  });

  describe('getAlignmentFactor', () => {
    it('measures unreduced sparkline frames as null', () => {
      const frame = createDataFrame({
        fields: [{ name: 'value', type: FieldType.number, values: [12345] }],
      });
      const field: Field = {
        name: 'sparkline',
        type: FieldType.frame,
        config: { custom: { cellOptions: { type: TableCellDisplayMode.Sparkline } } },
        values: [{ ...frame, value: 1 }, frame],
        display: (value) => ({ text: value === null ? 'N/A' : String(value), numeric: Number(value) }),
      };

      expect(getAlignmentFactor(field, { text: '1', numeric: 1 }, 0)).toEqual({
        text: 'N/A',
        numeric: 0,
      });
    });

    it('measures reduced sparkline values instead of data frame objects', () => {
      const field: Field = {
        name: 'sparkline',
        type: FieldType.frame,
        config: { custom: { cellOptions: { type: TableCellDisplayMode.Sparkline } } },
        values: [1, 8.88, 9].map((value) => ({
          ...createDataFrame({ fields: [{ name: 'value', type: FieldType.number, values: [value] }] }),
          value,
        })),
        display: (value) => ({ text: String(value), numeric: Number(value), suffix: ' ms' }),
      };

      expect(getAlignmentFactor(field, { text: '1', numeric: 1, suffix: ' ms' }, 0)).toEqual({
        text: '8.88',
        numeric: 8.88,
        suffix: ' ms',
      });
    });

    it('should create a new alignment factor when none exists', () => {
      // Create a field with no existing alignment factor
      const field: Field = {
        name: 'test',
        type: FieldType.number,
        config: {},
        values: [1, 22, 333, 4444],
        // No state property initially
        display: (value: unknown) => ({ text: String(value), numeric: Number(value) }),
      };

      // Create a display value
      const displayValue: DisplayValue = { text: '1', numeric: 1 };

      // Call getAlignmentFactor with the first row
      const result = getAlignmentFactor(field, displayValue, 0);

      // The factor is the longest value of the rows that follow, not the first row's own text
      expect(result).toEqual(expect.objectContaining({ text: '4444' }));

      // Verify that field.state was created and contains the alignment factor
      expect(field.state).toBeDefined();
      expect(field.state?.alignmentFactors).toBeDefined();
      expect(field.state?.alignmentFactors).toEqual(expect.objectContaining({ text: '4444' }));
    });

    it('should keep the longest formatted value, with its prefix and suffix, of the next rows', () => {
      // Values of the same magnitude in a mixed order, as in a sorted gauge column: the widest
      // formatted text, not the first one, decides how much room every cell reserves
      const field: Field = {
        name: 'test',
        type: FieldType.number,
        config: {},
        values: [1, 8.88, 9, 9.22],
        display: (value: unknown) => ({ text: String(value), numeric: Number(value), suffix: ' ms' }),
      };

      const result = getAlignmentFactor(field, { text: '1', numeric: 1, suffix: ' ms' }, 0);

      expect(result).toEqual({ text: '8.88', numeric: 8.88, suffix: ' ms' });
      // Shorter rows after the longest one do not shrink it
      expect(field.state?.alignmentFactors).toEqual({ text: '8.88', numeric: 8.88, suffix: ' ms' });
    });

    it('should store a copy of the longest value, displaying each row once', () => {
      const shown: DisplayValue[] = [];
      const display = jest.fn((value: unknown) => {
        const dv: DisplayValue = { text: String(value), numeric: Number(value) };
        shown.push(dv);
        return dv;
      });
      const field: Field = { name: 'test', type: FieldType.number, config: {}, values: [1, 22, 4444, 333], display };

      const result = getAlignmentFactor(field, { text: '1', numeric: 1 }, 0);

      expect(display).toHaveBeenCalledTimes(3);
      expect(result).toEqual({ text: '4444', numeric: 4444 });
      // The factor kept in the field state is its own object, not the row's display value
      expect(result).not.toBe(shown[1]);
      expect(field.state?.alignmentFactors).toBe(result);
    });

    it('should update alignment factor when a longer value is found', () => {
      // Create a field with an existing alignment factor
      const field: Field = {
        name: 'test',
        type: FieldType.number,
        config: {},
        values: [1, 22, 333, 4444],
        state: { alignmentFactors: { text: '1' } },
        display: (value: unknown) => ({ text: String(value), numeric: Number(value) }),
      };

      // Create a display value that is longer than the existing alignment factor
      const displayValue: DisplayValue = { text: '4444', numeric: 4444 };

      // Call getAlignmentFactor
      const result = getAlignmentFactor(field, displayValue, 3);

      // Verify the result is updated to the longer value
      expect(result).toEqual(expect.objectContaining({ text: '4444' }));

      // Verify that field.state.alignmentFactors was updated
      expect(field.state?.alignmentFactors).toEqual(expect.objectContaining({ text: '4444' }));
    });

    it('should not update alignment factor when a shorter value is found', () => {
      // Create a field with an existing alignment factor for a long value
      const field: Field = {
        name: 'test',
        type: FieldType.number,
        config: {},
        values: [1, 22, 333, 4444],
        state: { alignmentFactors: { text: '4444' } },
        display: (value: unknown) => ({ text: String(value), numeric: Number(value) }),
      };

      // Create a display value that is shorter than the existing alignment factor
      const displayValue: DisplayValue = { text: '1', numeric: 1 };

      // Call getAlignmentFactor
      const result = getAlignmentFactor(field, displayValue, 0);

      // Verify the result is still the longer value
      expect(result).toEqual(expect.objectContaining({ text: '4444' }));

      // Verify that field.state.alignmentFactors was not changed
      expect(field.state?.alignmentFactors).toEqual(expect.objectContaining({ text: '4444' }));
    });

    it('should add alignment factor to existing field state', () => {
      // Create a field with existing state but no alignment factors yet
      const field: Field = {
        name: 'test',
        type: FieldType.number,
        config: {},
        values: [1, 22, 333, 4444],
        // Field has state but no alignmentFactors
        state: {
          // Use a valid property for FieldState
          // For example, if calcs is a valid property:
          calcs: { sum: 4460 },
          // Or if noValue is a valid property:
          // noValue: true
        },
        display: (value: unknown) => ({ text: String(value), numeric: Number(value) }),
      };

      // Create a display value
      const displayValue: DisplayValue = { text: '1', numeric: 1 };

      // Call getAlignmentFactor with the first row
      const result = getAlignmentFactor(field, displayValue, 0);

      // Verify the result is the longest of the following rows
      expect(result).toEqual(expect.objectContaining({ text: '4444' }));

      // Verify that field.state was preserved and alignment factor was added
      expect(field.state).toBeDefined();
      // Check for the valid property we used
      expect(field.state?.calcs).toBeDefined();
      expect(field.state?.alignmentFactors).toBeDefined();
      expect(field.state?.alignmentFactors).toEqual(expect.objectContaining({ text: '4444' }));
    });
  });

  describe('getColumnTypes', () => {
    it('builds the expected record with column types', () => {
      const fields: Field[] = [
        {
          name: 'name',
          type: FieldType.string,
          display: (v) => ({ text: v as string, numeric: NaN }),
          config: {},
          values: [],
        },
        {
          name: 'age',
          type: FieldType.number,
          display: (v) => ({ text: (v as number).toString(), numeric: v as number }),
          config: {},
          values: [],
        },
        {
          name: 'active',
          type: FieldType.boolean,
          display: (v) => ({ text: (v as boolean).toString(), numeric: NaN }),
          config: {},
          values: [],
        },
      ];
      const result = getColumnTypes(fields);

      expect(result).toEqual({ name: FieldType.string, age: FieldType.number, active: FieldType.boolean });
    });

    it('should recursively build column types when nested fields are present', () => {
      const frame: DataFrame = {
        fields: [
          { type: FieldType.string, name: 'stringCol', config: {}, values: [] },
          {
            type: FieldType.nestedFrames,
            name: 'nestedCol',
            config: {},
            values: [
              [
                createDataFrame({
                  fields: [
                    { name: 'time', values: [1, 2] },
                    { name: 'value', values: [10, 20] },
                  ],
                }),
              ],
              [
                createDataFrame({
                  fields: [
                    { name: 'time', values: [3, 4] },
                    { name: 'value', values: [30, 40] },
                  ],
                }),
              ],
            ],
          },
        ],
        length: 0,
        name: 'test',
      };

      expect(getColumnTypes(frame.fields)).toEqual({
        stringCol: FieldType.string,
        time: FieldType.time,
        value: FieldType.number,
      });
    });

    it('does not throw if nestedFrames has no values', () => {
      const frame: DataFrame = {
        fields: [
          { type: FieldType.string, name: 'stringCol', config: {}, values: [] },
          { type: FieldType.nestedFrames, name: 'nestedCol', config: {}, values: [] },
        ],
        length: 0,
        name: 'test',
      };

      expect(getColumnTypes(frame.fields)).toEqual({ stringCol: FieldType.string });
    });
  });

  describe('getComparator', () => {
    it('should compare numbers correctly', () => {
      const comparator = getComparator(FieldType.number);
      expect(comparator(1, 2)).toBeLessThan(0);
      expect(comparator(2, 1)).toBeGreaterThan(0);
      expect(comparator(1, 1)).toBe(0);
    });

    it('should handle undefined values', () => {
      const comparator = getComparator(FieldType.number);
      expect(comparator(undefined, 1)).toBeLessThan(0);
      expect(comparator(1, undefined)).toBeGreaterThan(0);
      expect(comparator(undefined, undefined)).toBe(0);
    });

    it('should compare strings case-insensitively', () => {
      const comparator = getComparator(FieldType.string);
      expect(comparator('a', 'B')).toBeLessThan(0);
      expect(comparator('B', 'a')).toBeGreaterThan(0);
      expect(comparator('a', 'a')).toBe(0);
    });

    it('should handle time values', () => {
      const comparator = getComparator(FieldType.time);
      const t1 = 1672531200000; // 2023-01-01
      const t2 = 1672617600000; // 2023-01-02

      expect(comparator(t1, t2)).toBeLessThan(0);
      expect(comparator(t2, t1)).toBeGreaterThan(0);
      expect(comparator(t1, t1)).toBe(0);
    });

    it('should handle boolean values', () => {
      const comparator = getComparator(FieldType.boolean);
      expect(comparator(false, true)).toBeLessThan(0);
      expect(comparator(true, false)).toBeGreaterThan(0);
      expect(comparator(true, true)).toBe(0);
    });

    it('should compare frame values', () => {
      const comparator = getComparator(FieldType.frame);

      // simulate using `first`.
      const frame1: DataFrameWithValue = {
        value: 1,
        ...createDataFrame({ fields: [{ name: 'a', values: [1, 2, 3, 4] }] }),
      };
      const frame2: DataFrameWithValue = {
        value: 4,
        ...createDataFrame({ fields: [{ name: 'a', values: [4, 3, 2, 1] }] }),
      };
      const frame3: DataFrameWithValue = {
        value: 4,
        ...createDataFrame({ fields: [{ name: 'a', values: [4, 5, 6, 7] }] }),
      };

      expect(comparator(frame1, frame2)).toBeLessThan(0);
      expect(comparator(frame2, frame1)).toBeGreaterThan(0);
      expect(comparator(frame2, frame2)).toBe(0);
      expect(comparator(frame2, frame3)).toBe(0); // equivalent start values
    });
  });

  describe('migrateTableDisplayModeToCellOptions', () => {
    it('should migrate basic to gauge mode', () => {
      const result = migrateTableDisplayModeToCellOptions(TableCellDisplayMode.BasicGauge);
      expect(result).toEqual({ type: TableCellDisplayMode.Gauge, mode: BarGaugeDisplayMode.Basic });
    });

    it('should migrate gradient-gauge to gauge mode with gradient', () => {
      const result = migrateTableDisplayModeToCellOptions(TableCellDisplayMode.GradientGauge);
      expect(result).toEqual({ type: TableCellDisplayMode.Gauge, mode: BarGaugeDisplayMode.Gradient });
    });

    it('should migrate color-background to color background with gradient', () => {
      const result = migrateTableDisplayModeToCellOptions(TableCellDisplayMode.ColorBackground);
      expect(result).toEqual({
        type: TableCellDisplayMode.ColorBackground,
        mode: TableCellBackgroundDisplayMode.Gradient,
      });
    });

    it('should handle other display modes', () => {
      const result = migrateTableDisplayModeToCellOptions(TableCellDisplayMode.ColorText);
      expect(result).toEqual({ type: TableCellDisplayMode.ColorText });
    });
  });

  describe('rendersAsJson', () => {
    const field = (type: FieldType, cellOptions?: TableCellOptions, custom?: Record<string, unknown>): Field => ({
      name: 'f',
      type,
      values: [],
      config: { custom: { ...(cellOptions ? { cellOptions } : {}), ...custom } },
    });

    it('is true for an explicit JSONView cell, whatever the field type', () => {
      expect(rendersAsJson(field(FieldType.string, { type: TableCellDisplayMode.JSONView }))).toBe(true);
      expect(rendersAsJson(field(FieldType.other, { type: TableCellDisplayMode.JSONView }))).toBe(true);
    });

    it('is true for an `other` field left on the default cell type', () => {
      expect(rendersAsJson(field(FieldType.other))).toBe(true);
      expect(rendersAsJson(field(FieldType.other, { type: TableCellDisplayMode.Auto }))).toBe(true);
    });

    it('is true for an `other` field whose cellOptions carry no type', () => {
      expect(rendersAsJson(field(FieldType.other, {} as TableCellOptions))).toBe(true);
    });

    it('is false for an `other` field with an explicit non-JSON cell type', () => {
      // the chosen renderer ignores the JSON display processor, so attaching it would clobber the
      // field's own formatting for nothing.
      expect(rendersAsJson(field(FieldType.other, { type: TableCellDisplayMode.Pill }))).toBe(false);
      expect(rendersAsJson(field(FieldType.other, { type: TableCellDisplayMode.Markdown }))).toBe(false);
    });

    it('is false for ordinary scalar fields', () => {
      expect(rendersAsJson(field(FieldType.string))).toBe(false);
      expect(rendersAsJson(field(FieldType.number))).toBe(false);
      expect(rendersAsJson(field(FieldType.time))).toBe(false);
    });

    it('honors an explicitly passed cell type over the field config', () => {
      const jsonByConfig = field(FieldType.other, { type: TableCellDisplayMode.JSONView });
      expect(rendersAsJson(jsonByConfig, TableCellDisplayMode.Pill)).toBe(false);
    });
  });

  describe('shouldTextOverflow', () => {
    const field = (type: FieldType, cellOptions?: TableCellOptions, custom?: Record<string, unknown>): Field => ({
      name: 'f',
      type,
      values: [],
      config: { custom: { ...(cellOptions ? { cellOptions } : {}), ...custom } },
    });

    it('is true for a plain string cell but not an image one', () => {
      expect(shouldTextOverflow(field(FieldType.string))).toBe(true);
      expect(shouldTextOverflow(field(FieldType.string, { type: TableCellDisplayMode.Image }))).toBe(false);
    });

    it('is true for JSON cells, whose collapsed block is otherwise unreadable', () => {
      expect(shouldTextOverflow(field(FieldType.other))).toBe(true);
      expect(shouldTextOverflow(field(FieldType.string, { type: TableCellDisplayMode.JSONView }))).toBe(true);
    });

    it('is false for a wrapped JSON cell, which already shows the whole value', () => {
      expect(shouldTextOverflow(field(FieldType.other, undefined, { wrapText: true }))).toBe(false);
    });

    it('is false for a JSON cell with inspect enabled, matching string cells', () => {
      expect(shouldTextOverflow(field(FieldType.other, undefined, { inspect: true }))).toBe(false);
    });

    it('is false for an `other` field explicitly rendered as something else', () => {
      expect(shouldTextOverflow(field(FieldType.other, { type: TableCellDisplayMode.Pill }))).toBe(false);
    });
  });

  describe('getCellOptions', () => {
    it('should return default options when no custom config is provided', () => {
      const field: Field = { name: 'test', type: FieldType.string, config: {}, values: [] };

      const options = getCellOptions(field);

      // Check that default options are returned
      expect(options).toEqual({ type: TableCellDisplayMode.Auto });
    });

    it('should extract cell options from field config', () => {
      const field: Field = {
        name: 'test',
        type: FieldType.string,
        config: {
          custom: { cellOptions: { type: TableCellDisplayMode.ColorText, inspectEnabled: false } },
        },
        values: [],
      };

      const options = getCellOptions(field);

      expect(options).toEqual({ type: TableCellDisplayMode.ColorText, inspectEnabled: false });
    });

    it('should handle legacy displayMode property', () => {
      const field: Field = {
        name: 'test',
        type: FieldType.string,
        config: { custom: { displayMode: 'color-background' } },
        values: [],
      };

      const options = getCellOptions(field);

      // The legacy displayMode should be converted to the new format
      expect(options.type).toBe(TableCellDisplayMode.ColorBackground);
    });

    it('should prioritize cellOptions over legacy displayMode', () => {
      const field: Field = {
        name: 'test',
        type: FieldType.string,
        config: { custom: { displayMode: 'color-background', cellOptions: { type: TableCellDisplayMode.ColorText } } },
        values: [],
      };

      const options = getCellOptions(field);

      expect(options.type).toBe(TableCellDisplayMode.ColorBackground);
    });

    it('should handle image display mode', () => {
      const field: Field = {
        name: 'test',
        type: FieldType.string,
        config: {
          custom: {
            cellOptions: {
              type: TableCellDisplayMode.Image,
              // Add image-specific options if they exist
            },
          },
        },
        values: [],
      };

      const options = getCellOptions(field);

      expect(options.type).toBe(TableCellDisplayMode.Image);
    });

    it('should handle JSON display mode', () => {
      const field: Field = {
        name: 'test',
        type: FieldType.string,
        config: { custom: { cellOptions: { type: TableCellDisplayMode.JSONView } } },
        values: [],
      };

      const options = getCellOptions(field);

      expect(options.type).toBe(TableCellDisplayMode.JSONView);
    });
  });

  describe('getCellLinks', () => {
    it('should return undefined when field has no getLinks function', () => {
      const field: Field = { name: 'test', type: FieldType.string, config: {}, values: ['value'] };

      const links = getCellLinks(field, 0);
      expect(links).toEqual(undefined);
    });

    it('should return links from field getLinks function', () => {
      const mockLinks: LinkModel[] = [
        { title: 'Link 1', href: 'http://example.com/1', target: '_blank', origin: { datasourceUid: 'test' } },
        { title: 'Link 2', href: 'http://example.com/2', target: '_self', origin: { datasourceUid: 'test' } },
      ];

      const field: Field = {
        name: 'test',
        type: FieldType.string,
        config: {},
        values: ['value1', 'value2'],
        getLinks: (config: ValueLinkConfig) => {
          return config.valueRowIndex === 0 ? mockLinks : [];
        },
      };

      const links = getCellLinks(field, 0);
      expect(links).toEqual(mockLinks);
    });

    it('should return empty array for out of bounds index', () => {
      const mockLinks: LinkModel[] = [
        { title: 'Link 1', href: 'http://example.com/1', target: '_blank', origin: { datasourceUid: 'test' } },
      ];

      const field: Field = {
        name: 'test',
        type: FieldType.string,
        config: {},
        values: ['value1'],
        getLinks: (config: ValueLinkConfig) => {
          return config.valueRowIndex === 0 ? mockLinks : [];
        },
      };

      // Index out of bounds
      const links = getCellLinks(field, 1);
      expect(links).toEqual([]);
    });

    it('should handle getLinks returning undefined', () => {
      const field: Field = {
        name: 'test',
        type: FieldType.string,
        config: {},
        values: ['value1'],
        getLinks: (config: ValueLinkConfig) => {
          return [];
        },
      };

      const links = getCellLinks(field, 0);
      expect(links).toEqual([]);
    });

    it('should handle different link configurations', () => {
      // Create links with different valid configurations
      const mockLinks: LinkModel[] = [
        // Standard link with href
        {
          title: 'External Link',
          href: 'http://example.com/full',
          target: '_blank',
          origin: { datasourceUid: 'test' },
        },
        // Internal link with onClick handler
        {
          title: 'Internal Link',
          href: '', // Empty href for internal links
          onClick: jest.fn(),
          target: '_self',
          origin: { datasourceUid: 'test' },
        },
      ];

      const field: Field = {
        name: 'test',
        type: FieldType.string,
        config: {},
        values: ['value1'],
        getLinks: () => mockLinks,
      };

      const links = getCellLinks(field, 0);

      // Verify links are returned unmodified
      expect(links).toEqual(mockLinks);

      // Verify we have both types of links
      expect(links?.find((link) => link.onClick !== undefined)).toBeDefined();
      expect(links?.find((link) => link.href === 'http://example.com/full')).toBeDefined();
    });

    it('should bind the onClick handlers', () => {
      const onClickHandler = jest.fn();
      // Create links with different valid configurations
      const mockLinks: LinkModel[] = [
        // Internal link with onClick handler
        {
          title: 'Internal Link',
          href: '', // Empty href for internal links
          onClick: onClickHandler,
          target: '_self',
          origin: { datasourceUid: 'test' },
        },
      ];

      const field: Field = {
        name: 'test',
        type: FieldType.string,
        config: {},
        values: ['value1'],
        getLinks: () => mockLinks,
      };

      const links = getCellLinks(field, 0);

      const link = links?.[0];
      const event = new MouseEvent('click', { bubbles: true });
      jest.spyOn(event, 'preventDefault');

      link?.onClick?.(event);

      expect(event.preventDefault).toHaveBeenCalled();
      expect(onClickHandler).toHaveBeenCalledWith(event, { field, rowIndex: 0 });
    });

    it.each([
      { keyName: 'metaKey', eventOverride: { metaKey: true } },
      { keyName: 'ctrlKey', eventOverride: { ctrlKey: true } },
      { keyName: 'shiftKey', eventOverride: { shiftKey: true } },
    ])(
      'should allow open a link in a new tab when $keyName clicked instead of using the handler',
      ({ eventOverride }) => {
        const onClickHandler = jest.fn();
        // Create links with different valid configurations
        const mockLinks: LinkModel[] = [
          // Internal link with onClick handler
          {
            title: 'Internal Link',
            href: '', // Empty href for internal links
            onClick: onClickHandler,
            target: '_self',
            origin: { datasourceUid: 'test' },
          },
        ];

        const field: Field = {
          name: 'test',
          type: FieldType.string,
          config: {},
          values: ['value1'],
          getLinks: () => mockLinks,
        };

        const links = getCellLinks(field, 0);

        const link = links?.[0];
        const event = new MouseEvent('click', { bubbles: true, ...eventOverride });
        jest.spyOn(event, 'preventDefault');

        link?.onClick?.(event);

        expect(event.preventDefault).not.toHaveBeenCalled();
        expect(onClickHandler).not.toHaveBeenCalled();
      }
    );

    it('should filter out links which contain neither href nor onClick', () => {
      const field: Field = {
        name: 'test',
        type: FieldType.string,
        config: {},
        values: ['value1'],
        getLinks: (): LinkModel[] => [
          { title: 'Invalid Link', target: '_blank', origin: { datasourceUid: 'test' } } as LinkModel, // No href or onClick
        ],
      };

      const links = getCellLinks(field, 0);
      expect(links).toEqual([]);
    });
  });

  describe('extractPixelValue', () => {
    it('should extract numeric value from pixel string', () => {
      expect(extractPixelValue('100px')).toBe(100);
      expect(extractPixelValue('42px')).toBe(42);
      expect(extractPixelValue('0px')).toBe(0);
    });

    it('should handle numeric input', () => {
      expect(extractPixelValue(100)).toBe(100);
      expect(extractPixelValue(42)).toBe(42);
      expect(extractPixelValue(0)).toBe(0);
    });

    it('should handle string numbers without units', () => {
      expect(extractPixelValue('100')).toBe(100);
      expect(extractPixelValue('42')).toBe(42);
      expect(extractPixelValue('0')).toBe(0);
    });

    it('should handle decimal values', () => {
      expect(extractPixelValue('100.5px')).toBe(100.5);
      expect(extractPixelValue('42.75px')).toBe(42.75);
      expect(extractPixelValue(100.5)).toBe(100.5);
    });

    it('should handle negative values', () => {
      expect(extractPixelValue('-100px')).toBe(-100);
      expect(extractPixelValue('-42px')).toBe(-42);
      expect(extractPixelValue(-100)).toBe(-100);
    });

    it('should handle other CSS units by removing them', () => {
      expect(extractPixelValue('100em')).toBe(100);
      expect(extractPixelValue('42rem')).toBe(42);
      expect(extractPixelValue('10vh')).toBe(10);
      expect(extractPixelValue('20vw')).toBe(20);
    });

    it('should handle whitespace', () => {
      expect(extractPixelValue(' 100px ')).toBe(100);
      expect(extractPixelValue(' 42 px ')).toBe(42);
    });

    it('should return 0 for invalid input when no default is provided', () => {
      expect(extractPixelValue('not-a-number')).toBe(0);
      expect(extractPixelValue('px')).toBe(0);
      expect(extractPixelValue('')).toBe(0);
    });
  });

  describe('getDefaultRowHeight', () => {
    const theme = createTheme();

    it.each([
      { input: TableCellHeight.Sm, expected: 36 },
      { input: TableCellHeight.Md, expected: 42 },
      { input: TableCellHeight.Lg, expected: TABLE.MAX_CELL_HEIGHT },
    ])('returns "$expected" for "$input"', ({ input, expected }) => {
      const result = getDefaultRowHeight(theme, [], input);
      expect(result).toBe(expected);
    });

    it('returns "min-content" if a field is present with the dynamicHeight=true cellOption', () => {
      expect(
        getDefaultRowHeight(
          theme,
          [
            {
              name: 'test1',
              type: FieldType.string,
              config: {},
              values: ['value1'],
            },
            {
              name: 'test2',
              type: FieldType.string,
              config: { custom: { cellOptions: { type: TableCellDisplayMode.Markdown, dynamicHeight: true } } },
              values: ['value1'],
            },
            {
              name: 'test3',
              type: FieldType.number,
              config: { custom: { cellOptions: { type: TableCellDisplayMode.JSONView } } },
              values: [3],
            },
          ],
          TableCellHeight.Sm
        )
      ).toBe('min-content');
    });

    it('calculates height based on theme when cellHeight is undefined', () => {
      const result = getDefaultRowHeight(theme, []);

      // default theme: CELL_PADDING*2 (12) + fontSize 14 * body.lineHeight ≈ 34
      expect(result).toBe(34);
    });
  });

  describe('createTypographyCtx', () => {
    // we can't test the effectiveness of this typography context in unit tests, only that it
    // actually executed the JS correctly. If you called `count` with a sensible value and width,
    // it wouldn't give you a very reasonable answer in Jest's DOM environment for some reason.
    it('creates the context using uwrap', () => {
      const field: Field = { name: 'test', type: FieldType.string, config: {}, values: ['foo', 'bar', 'baz'] };
      const ctx = createTypographyContext(14, 'sans-serif', 0.15);

      expect(ctx).toEqual(
        expect.objectContaining({
          ctx: expect.any(CanvasRenderingContext2D),
          fontFamily: 'sans-serif',
          letterSpacing: 0.15,
          measureHeight: expect.any(Function),
          estimateHeight: expect.any(Function),
          avgCharWidth: expect.any(Number),
          numericCharWidth: expect.any(Number),
          monoCharWidth: expect.any(Number),
        })
      );
      expect(ctx.measureHeight('the quick brown fox jumps over the lazy dog', 100, field, 0, 20)).toEqual(
        expect.any(Number)
      );
      expect(ctx.estimateHeight('the quick brown fox jumps over the lazy dog', 100, field, 0, 20)).toEqual(
        expect.any(Number)
      );
    });
  });

  describe('getTypographyContext', () => {
    const settings = { fontSize: 14, fontFamily: 'sans-serif', letterSpacing: 0.15 };

    function mockDocumentFonts(initialStatus: 'loaded' | 'loading') {
      const fonts = document.fonts;
      const originalStatus = Object.getOwnPropertyDescriptor(fonts, 'status');
      const originalAddEventListener = Object.getOwnPropertyDescriptor(fonts, 'addEventListener');
      const originalRemoveEventListener = Object.getOwnPropertyDescriptor(fonts, 'removeEventListener');
      let loadingDoneListener: EventListener | undefined;
      const setStatus = (status: 'loaded' | 'loading') => {
        Object.defineProperty(fonts, 'status', { configurable: true, writable: true, value: status });
      };
      const addEventListener = jest.fn((type: string, listener: EventListener) => {
        if (type === 'loadingdone') {
          loadingDoneListener = listener;
        }
      });
      const removeEventListener = jest.fn((type: string, listener: EventListener) => {
        if (type === 'loadingdone' && loadingDoneListener === listener) {
          loadingDoneListener = undefined;
        }
      });

      setStatus(initialStatus);
      Object.defineProperty(fonts, 'addEventListener', { configurable: true, writable: true, value: addEventListener });
      Object.defineProperty(fonts, 'removeEventListener', {
        configurable: true,
        writable: true,
        value: removeEventListener,
      });

      return {
        finishLoading: () => {
          setStatus('loaded');
          loadingDoneListener?.(new Event('loadingdone'));
        },
        restore: () => {
          if (originalStatus) {
            Object.defineProperty(fonts, 'status', originalStatus);
          } else {
            Reflect.deleteProperty(fonts, 'status');
          }
          if (originalAddEventListener) {
            Object.defineProperty(fonts, 'addEventListener', originalAddEventListener);
          } else {
            Reflect.deleteProperty(fonts, 'addEventListener');
          }
          if (originalRemoveEventListener) {
            Object.defineProperty(fonts, 'removeEventListener', originalRemoveEventListener);
          } else {
            Reflect.deleteProperty(fonts, 'removeEventListener');
          }
          __resetTypographyContextCacheForTests();
        },
      };
    }

    it('reuses one context for the same theme and typography settings', () => {
      const theme = createTheme();
      const first = getTypographyContext(theme, settings);
      const second = getTypographyContext(theme, settings);

      expect(second).toBe(first);
    });

    it('creates a context only when a setting is first requested', () => {
      const theme = createTheme();
      const createElement = jest.spyOn(document, 'createElement');

      try {
        getTypographyContext(theme, settings);
        getTypographyContext(theme, settings);

        expect(createElement.mock.calls.filter(([tagName]) => tagName === 'canvas')).toHaveLength(1);
      } finally {
        createElement.mockRestore();
      }
    });

    it('does not share contexts across different typography settings', () => {
      const theme = createTheme();
      const body = getTypographyContext(theme, settings);
      const larger = getTypographyContext(theme, { ...settings, fontSize: 16 });
      const differentFamily = getTypographyContext(theme, { ...settings, fontFamily: 'Arial' });
      const widerSpacing = getTypographyContext(theme, { ...settings, letterSpacing: 0.3 });
      const medium = getTypographyContext(theme, { ...settings, fontWeight: 500 });

      expect(new Set([body, larger, differentFamily, widerSpacing, medium]).size).toBe(5);
      expect(body.ctx.font).toBe('14px sans-serif');
      expect(larger.ctx.font).toBe('16px sans-serif');
      expect(differentFamily.ctx.font).toBe('14px Arial');
      expect(widerSpacing.ctx.letterSpacing).toBe('0.3px');
      expect(medium.ctx.font).toBe('500 14px sans-serif');
    });

    it('creates new contexts for a new theme object', () => {
      const firstTheme = createTheme();
      const secondTheme = createTheme();

      expect(getTypographyContext(secondTheme, settings)).not.toBe(getTypographyContext(firstTheme, settings));
    });

    it('does not cache measurements while web fonts are loading', () => {
      const theme = createTheme();
      const fontMock = mockDocumentFonts('loading');

      try {
        const first = getTypographyContext(theme, settings);
        fontMock.finishLoading();
        const second = getTypographyContext(theme, settings);

        expect(second).not.toBe(first);
      } finally {
        fontMock.restore();
      }
    });

    it('drops cached measurements when web fonts finish loading', () => {
      const theme = createTheme();
      const fontMock = mockDocumentFonts('loaded');

      try {
        const first = getTypographyContext(theme, settings);
        fontMock.finishLoading();
        const second = getTypographyContext(theme, settings);

        expect(second).not.toBe(first);
      } finally {
        fontMock.restore();
      }
    });

    it('recomputes cached measurements after the test cache is reset', () => {
      const theme = createTheme();
      const first = getTypographyContext(theme, settings);
      const measureText = jest.spyOn(CanvasRenderingContext2D.prototype, 'measureText').mockImplementation(
        // eslint-disable-next-line @typescript-eslint/consistent-type-assertions
        ((text: string) => ({
          width: String(text).length * 8,
        })) as typeof CanvasRenderingContext2D.prototype.measureText
      );

      try {
        __resetTypographyContextCacheForTests();
        const second = getTypographyContext(theme, settings);

        expect(second).not.toBe(first);
        expect(second.avgCharWidth).toBeCloseTo(8 + settings.letterSpacing);
      } finally {
        measureText.mockRestore();
        __resetTypographyContextCacheForTests();
      }
    });

    it('leaves the shared canvas context configured for its typography after measurement', () => {
      const theme = createTheme();
      const ctx = getTypographyContext(theme, settings);
      const font = ctx.ctx.font;
      const letterSpacing = ctx.ctx.letterSpacing;
      const field: Field = { name: 'test', type: FieldType.string, config: {}, values: [] };

      ctx.measureWidth('some text');
      ctx.measureHeight('some text', 100, field, 0, 20);

      expect(ctx.ctx.font).toBe(font);
      expect(ctx.ctx.letterSpacing).toBe(letterSpacing);
    });
  });

  describe('createFitWidthMeasurer', () => {
    // Widths that behave like a real canvas: a whole string measures narrower than its characters do
    // in isolation, because it is kerned end to end.
    const CHAR_W = 8;
    // eslint-disable-next-line @typescript-eslint/consistent-type-assertions
    const ctx = {
      measureText: (text: string) => ({ width: text.length * CHAR_W - (text.length > 1 ? 2 : 0) }),
    } as CanvasRenderingContext2D;
    // Stands in for uwrap, which wraps off those per-character widths rather than the kerned string.
    // (The real uwrap is ESM-only and Jest substitutes an inert stub for it — see `__mocks__/uwrap.ts`.)
    const lineCounter = (test: uWrap['test']): uWrap => ({ test, count: () => 1, each: () => {}, split: () => [] });
    const perCharWidths = lineCounter((text, width) => text.length * CHAR_W > width);

    it('caps the total text passed to canvas and uwrap before splitting lines', () => {
      const test = jest.fn(() => false);
      const measureWidth = createFitWidthMeasurer(ctx, lineCounter(test));

      expect(measureWidth('a'.repeat(10_000) + '\n' + 'b'.repeat(20_000))).toBe(79_998);
      expect(test).toHaveBeenCalledTimes(1);
      expect(test).toHaveBeenCalledWith('a'.repeat(10_000), 79_998);
    });

    it('returns a width the line counter agrees keeps the text on one line', () => {
      const measureWidth = createFitWidthMeasurer(ctx, perCharWidths);

      // kerned "Name" is 30px, but the counter wants all four characters' own widths: 32px
      expect(ctx.measureText('Name').width).toBe(4 * CHAR_W - 2);
      expect(measureWidth('Name')).toBe(4 * CHAR_W);
      expect(perCharWidths.test('Name', measureWidth('Name'))).toBe(false);
    });

    it('measures each hard-broken line rather than nudging at a newline forever', () => {
      // uwrap implements `pre-line`, where a newline breaks unconditionally: it reports *any* width as
      // wrapped for a multi-line label, so nudging up would never terminate. Each of those segments is
      // a line whatever the width, so the label needs the width of its widest one.
      const hardBreaks = lineCounter((text, width) => text.includes('\n') || text.length * CHAR_W > width);
      const measureWidth = createFitWidthMeasurer(ctx, hardBreaks);

      expect(measureWidth('Name\nLonger')).toBe('Longer'.length * CHAR_W);
    });

    it('keeps the kerned width where the line counter already agrees with it', () => {
      // e.g. a single-word label: uwrap breaks only at whitespace and hyphens, so it never wraps
      const measureWidth = createFitWidthMeasurer(
        ctx,
        lineCounter(() => false)
      );
      expect(measureWidth('Name')).toBe(4 * CHAR_W - 2);
    });
  });

  describe('getTextHeightMeasurerFromUwrapCount', () => {
    const field: Field = { name: 'test', type: FieldType.string, config: {}, values: ['foo', 'bar', 'baz'] };

    it.each([9_999, 10_000, 10_001, 28_000])('bounds a %i-character input before counting lines', (length) => {
      const count = jest.fn(() => 2);
      const measureHeight = getTextHeightMeasurerFromUwrapCount(count);

      expect(measureHeight('a'.repeat(length), 100, field, 0, 20)).toBe(40);
      expect(count).toHaveBeenCalledWith('a'.repeat(Math.min(length, 10_000)), 100);
    });

    it('wraps the uwrap count function', () => {
      const measureHeight = getTextHeightMeasurerFromUwrapCount(jest.fn(() => 2));
      expect(measureHeight('test string', 100, field, 0, 20)).toBe(40);
    });

    it("returns a single line's height for null or undefined values", () => {
      const measureHeight = getTextHeightMeasurerFromUwrapCount(jest.fn(() => 2));
      expect(measureHeight(null, 100, field, 0, 20)).toBe(20);
      expect(measureHeight(undefined, 100, field, 0, 20)).toBe(20);
    });
  });

  describe('getTextHeightEstimator', () => {
    const estimator = getTextHeightEstimator(10);
    const field: Field = { name: 'test', type: FieldType.string, config: {}, values: ['foo', 'bar', 'baz'] };

    it('returns -1 if there are no strings or dashes within the string', () => {
      expect(estimator('asdfasdfasdfasdfasdfasdfasdfasdfasdfasdfasdf', 5, field, 0, 22)).toBe(-1);
    });

    it('calculates an approximate rendered height for the text based on the width and avgCharWidth', () => {
      expect(estimator('asdfas dfasdfasdf asdfasdfasdfa sdfasdfasdfasdf 23', 200, field, 0, 20)).toBe(60);
    });

    it('counts embedded newlines as forced line breaks rather than folding them into the total length', () => {
      // Each short line is far under charsPerLine (200/10 = 20), so length-based estimation across
      // the whole string would collapse them into far fewer wrapped lines than the value actually
      // renders as. A pretty-printed JSON value looks like this: many short, newline-delimited lines.
      const json = '{\n  "a": 1,\n  "b": 2,\n  "c": 3\n}';
      expect(estimator(json, 200, field, 0, 20)).toBe(5 * 20);
    });
  });

  describe('getDataLinksHeightMeasurer', () => {
    it('counts number of valid links using getCellLinks', () => {
      const field: Field = {
        name: 'test',
        type: FieldType.string,
        config: {
          links: [
            { title: 'Link 1', url: 'http://example.com/1' },
            { title: 'Invalid Link' } as DataLink, // No href or onClick
            {
              title: 'Link w',
              url: 'asdf',
              onClick: jest.fn(() => {}),
            },
          ],
        },
        values: ['value1'],
      };

      const measurer = getDataLinksHeightMeasurer();
      expect(measurer('my value', 100, field, 0, 20)).toBe(40);
    });
  });

  describe('getPillCellHeightMeasurer', () => {
    // horizontal chrome of a legacy pill: 6px of padding on each side.
    const PILL_SPACING = 12;
    // a refreshed pill is a Tag, with theme.spacing.x1 of padding on each side.
    const REFRESHED_PILL_SPACING = 16;
    const PILL_GAP = 4;

    it('counts up the number of lines using the pill measuring method', () => {
      const measurer = getPillCellHeightMeasurer(
        jest.fn((str) => str.length * 5),
        PILL_SPACING,
        PILL_GAP,
        20
      );
      expect(measurer('tag1,tag2', 100, {} as Field, 0, 20)).toBe(20);
      expect(measurer('tag1,tag2,tag3,tag4,tag5,tag6', 100, {} as Field, 0, 20)).toBe(68);
    });

    it('returns 0 if value is null', () => {
      const measurer = getPillCellHeightMeasurer(
        jest.fn((str) => str.length * 5),
        PILL_SPACING,
        PILL_GAP,
        20
      );
      expect(measurer(null, 100, {} as Field, 0, 20)).toBe(0);
    });

    it('returns 0 if no pills are inferred', () => {
      const measurer = getPillCellHeightMeasurer(
        jest.fn((str) => str.length * 5),
        PILL_SPACING,
        PILL_GAP,
        20
      );
      expect(measurer('', 100, {} as Field, 0, 20)).toBe(0);
    });

    it.each(['constructor', 'toString', '__proto__'])('measures and caches the width of "%s"', (label) => {
      const measureWidth = jest.fn((str: string) => str.length * 5);
      const measurer = getPillCellHeightMeasurer(measureWidth, PILL_SPACING, PILL_GAP, 20);

      expect(measurer(label, 100, {} as Field, 0, 20)).toBe(20);
      expect(measureWidth).toHaveBeenCalledWith(label);

      const repeatedValue = `${label},${label}`;
      expect(measurer(repeatedValue, 200, {} as Field, 1, 20)).toBe(20);
      expect(measurer(repeatedValue, 100, {} as Field, 1, 20)).toBe(44);
      expect(measureWidth).toHaveBeenCalledTimes(1);
    });

    it('caches the width measurement for the same value', () => {
      const widthMeasurement = jest.fn((str) => str.length * 5);
      const measurer = getPillCellHeightMeasurer(widthMeasurement, PILL_SPACING, PILL_GAP, 20);
      measurer('tag1,tag2,tag3,tag4,tag5,tag6', 100, {} as Field, 0, 20);
      measurer('tag1,tag2', 100, {} as Field, 0, 20);
      measurer('tag2', 200, {} as Field, 0, 20);
      measurer('tag2,tag3,tag2,tag4,tag4,tag2,tag5', 300, {} as Field, 0, 20);
      expect(widthMeasurement).toHaveBeenCalledTimes(6); // Should only call for unique values
    });

    it('does not re-measure pill text when only the column width changes (resize)', () => {
      const widthMeasurement = jest.fn((str) => str.length * 5);
      const measurer = getPillCellHeightMeasurer(widthMeasurement, PILL_SPACING, PILL_GAP, 20);
      const value = 'aaaa,bbbb,cccc';
      measurer(value, 100, {} as Field, 0, 20);
      expect(widthMeasurement).toHaveBeenCalledTimes(3); // one per unique pill
      // resizing re-runs only the wrap arithmetic; pill text is not measured again
      measurer(value, 60, {} as Field, 0, 20);
      measurer(value, 300, {} as Field, 0, 20);
      expect(widthMeasurement).toHaveBeenCalledTimes(3);
    });

    it('returns a consistent height when the same value and width are measured repeatedly', () => {
      const measurer = getPillCellHeightMeasurer(
        jest.fn((str) => str.length * 5),
        PILL_SPACING,
        PILL_GAP,
        20
      );
      const first = measurer('tag1,tag2,tag3,tag4,tag5,tag6', 100, {} as Field, 0, 20);
      // react-data-grid re-measures every row on each layout pass; repeats must be stable
      expect(measurer('tag1,tag2,tag3,tag4,tag5,tag6', 100, {} as Field, 0, 20)).toBe(first);
    });

    it('wraps to more lines as the column narrows', () => {
      const measurer = getPillCellHeightMeasurer(
        jest.fn((str) => str.length * 5),
        PILL_SPACING,
        PILL_GAP,
        20
      );
      const wide = measurer('tag1,tag2,tag3,tag4,tag5,tag6', 400, {} as Field, 0, 20);
      const narrow = measurer('tag1,tag2,tag3,tag4,tag5,tag6', 100, {} as Field, 0, 20);
      expect(narrow).toBeGreaterThan(wide);
    });

    it('wraps sooner when the pills carry the wider refreshed chrome', () => {
      const measureWidth = jest.fn((str: string) => str.length * 5);
      const value = 'tag1,tag2,tag3';
      // 3 pills of 20px text: 3*(20+12) + 2*4 = 104, so all three fit one 110px line.
      expect(getPillCellHeightMeasurer(measureWidth, PILL_SPACING, PILL_GAP, 20)(value, 110, {} as Field, 0, 20)).toBe(
        20
      );
      // the same pills at 16px chrome need 3*(20+16) + 2*4 = 116, so one wraps to a second line.
      expect(
        getPillCellHeightMeasurer(measureWidth, REFRESHED_PILL_SPACING, PILL_GAP, 20)(value, 110, {} as Field, 0, 20)
      ).toBe(44);
    });

    it('uses the pill height regardless of the caller line height', () => {
      const measurer = getPillCellHeightMeasurer(
        jest.fn((str) => str.length * 5),
        PILL_SPACING,
        PILL_GAP,
        20
      );
      const value = 'tag1,tag2,tag3,tag4,tag5,tag6';
      // this value wraps to 3 lines at width 100: 3*20 + 2*4 = 68.
      expect(measurer(value, 100, {} as Field, 0, 20)).toBe(68);
      // The cell text line height does not affect pill height.
      expect(measurer(value, 100, {} as Field, 0, 30)).toBe(68);
    });

    it('measures the rendered display labels, not the raw pill tokens', () => {
      const field: Field = {
        name: 'Service',
        type: FieldType.string,
        values: ['a,b,c'],
        config: {},
        display: (value) => ({
          text: value === 'a' ? 'Production API service' : String(value),
          numeric: NaN,
          color: undefined,
          title: undefined,
        }),
      };
      const measurer = getPillCellHeightMeasurer(
        jest.fn((str) => str.length * 5),
        PILL_SPACING,
        PILL_GAP,
        20
      );
      expect(measurer('a,b,c', 100, {} as Field, 0, 20)).toBe(20);
      // 'a' maps to 'Production API service', so the row wraps.
      expect(measurer('a,b,c', 100, field, 0, 20)).toBe(44);
    });

    it('does not share mapped widths between fields with different mappings', () => {
      const mappedField: Field = {
        name: 'Service',
        type: FieldType.string,
        values: ['a,b,c'],
        config: {},
        display: (value) => ({
          text: value === 'a' ? 'Production API service' : String(value),
          numeric: NaN,
          color: undefined,
          title: undefined,
        }),
      };
      const plainField: Field = {
        name: 'Service',
        type: FieldType.string,
        values: ['a,b,c'],
        config: {},
      };
      const measurer = getPillCellHeightMeasurer(
        jest.fn((str) => str.length * 5),
        PILL_SPACING,
        PILL_GAP,
        20
      );
      expect(measurer('a,b,c', 100, mappedField, 0, 20)).toBe(44);
      expect(measurer('a,b,c', 100, plainField, 0, 20)).toBe(20);
      expect(measurer('a,b,c', 100, mappedField, 0, 20)).toBe(44);
    });

    it('does not share cached widths between different values at the same rowIdx', () => {
      // Nested tables can repeat a rowIdx on the same field with a different value.
      const field = {} as Field;
      const measurer = getPillCellHeightMeasurer(
        jest.fn((str) => str.length * 5),
        PILL_SPACING,
        PILL_GAP,
        20
      );
      expect(measurer('a,b,c', 100, field, 0, 20)).toBe(20);
      expect(measurer('tag1,tag2,tag3,tag4,tag5,tag6', 100, field, 0, 20)).toBe(68);
      expect(measurer('a,b,c', 100, field, 0, 20)).toBe(20);
      // 'a,b' and ['a,b'] are distinct cache keys: one pill vs two.
      expect(measurer(['a,b'], 30, field, 0, 20)).toBe(20);
      expect(measurer('a,b', 30, field, 0, 20)).toBe(44);
    });

    it('keeps array elements containing commas as single pills', () => {
      // ['a,b', 'c'] is two pills, not three.
      const display = jest.fn((value: unknown) => ({
        text: String(value),
        numeric: NaN,
        color: undefined,
        title: undefined,
      }));
      const field: Field = {
        name: 'Tags',
        type: FieldType.other,
        values: [['a,b', 'c'], 'a,b,c'],
        config: {},
        display,
      };
      const measurer = getPillCellHeightMeasurer(
        jest.fn((str) => str.length * 5),
        PILL_SPACING,
        PILL_GAP,
        20
      );
      // Two pills: ('a,b' 15px + 12) + 4 gap + ('c' 5px + 12) = 48, fitting one 50px line.
      expect(measurer(['a,b', 'c'], 50, field, 0, 20)).toBe(20);
      expect(display).toHaveBeenCalledWith('a,b');
      // The string form is three pills and wraps at the same width.
      expect(measurer('a,b,c', 50, field, 1, 20)).toBe(44);
    });

    it('renders non-finite array elements as pills and drops null', () => {
      const field = {} as Field;
      const measurer = getPillCellHeightMeasurer(
        jest.fn((str) => str.length * 5),
        PILL_SPACING,
        PILL_GAP,
        20
      );
      expect(measurer([null], 100, field, 0, 20)).toBe(0);
      expect(measurer([NaN], 100, field, 1, 20)).toBe(20);
      expect(measurer([Infinity], 100, field, 2, 20)).toBe(20);
      expect(measurer([null], 100, field, 0, 20)).toBe(0);
    });
  });

  describe('buildHeaderHeightMeasurers', () => {
    const ctx = {
      fontFamily: 'sans-serif',
      letterSpacing: 0.15,
      ctx: {} as CanvasRenderingContext2D,
      count: jest.fn(() => 2),
      avgCharWidth: 7,
      numericCharWidth: 7,
      monoCharWidth: 7,
      measureHeight: jest.fn(() => 2),
      estimateHeight: jest.fn(() => 2),
      measureWidth: (text: string) => text.length * 8,
    };

    it('returns an array of measurers for each column', () => {
      const fields: Field[] = [
        { name: 'Name', type: FieldType.string, values: [], config: { custom: { wrapHeaderText: true } } },
        { name: 'Age', type: FieldType.number, values: [], config: { custom: { wrapHeaderText: true } } },
      ];
      const measurers = buildHeaderHeightMeasurers(fields, ctx);
      expect(measurers![0].measure).toEqual(expect.any(Function));
      expect(measurers![0].fieldIdxs).toEqual([0, 1]);
    });

    it('does not return the index of columns which are not wrapped', () => {
      const fields: Field[] = [
        { name: 'Name', type: FieldType.string, values: [], config: { custom: {} } },
        { name: 'Age', type: FieldType.number, values: [], config: { custom: { wrapHeaderText: true } } },
      ];

      const measurers = buildHeaderHeightMeasurers(fields, ctx);
      expect(measurers![0].fieldIdxs).toEqual([1]);
    });

    it('returns undefined if no columns are wrapped', () => {
      const fields: Field[] = [
        { name: 'Name', type: FieldType.string, values: [], config: { custom: {} } },
        { name: 'Age', type: FieldType.number, values: [], config: { custom: {} } },
      ];

      const measurers = buildHeaderHeightMeasurers(fields, ctx);
      expect(measurers).toBeUndefined();
    });
  });

  describe('getRowHeight', () => {
    let fields: Field[];
    let rows: TableRow[];
    let measurers: MeasureCellHeightEntry[];

    beforeEach(() => {
      fields = [
        {
          name: 'Name',
          type: FieldType.string,
          values: ['foo', 'bar', 'baz', 'longer one here', 'shorter'],
          config: { custom: { wrapText: true } },
        },
        {
          name: 'Age',
          type: FieldType.number,
          values: [1, 2, 3, 123456, 789122349932],
          config: { custom: { wrapText: true } },
        },
      ];
      const frame = createDataFrame({ fields });
      const frameToRecords = compileFrameToRecords(frame.fields.map(getDisplayName));
      rows = frameToRecords(frame);
      measurers = [
        {
          measure: jest.fn(
            (value, _length, _field, _rowIdx, lineHeight) => String(value).split(' ').length * lineHeight
          ),
          fieldIdxs: [0],
        }, // Mocked to count words as lines
        {
          measure: jest.fn(
            (value, _length, _field, _rowIdx, lineHeight) => Math.ceil(String(value).length / 3) * lineHeight
          ),
          fieldIdxs: [1],
        }, // Mocked to return a line for every 3 digits of a number
      ];
    });

    it('should use the default height for single-line rows', () => {
      // 1 line @ 20px, 10px vertical padding = 30, minimum is 36
      expect(getRowHeight(fields, { __index: 0, __depth: 0 }, [30, 30], 36, measurers, 20, 10)).toBe(36);
    });

    it('should use the default height for multi-line rows which are shorter than the default height', () => {
      // 3 lines @ 5px, 5px vertical padding = 20, minimum is 36
      expect(getRowHeight(fields, { __index: 3, __depth: 0 }, [30, 30], 36, measurers, 5, 5)).toBe(36);
    });

    it('should return the row height using line measurers for multi-line', () => {
      // 3 lines @ 20px ('longer', 'one', 'here'), 10px vertical padding
      expect(getRowHeight(fields, rows[3], [30, 30], 36, measurers, 20, 10)).toBe(70);

      // 4 lines @ 15px (789 122 349 932), 15px vertical padding
      expect(getRowHeight(fields, rows[4], [30, 30], 36, measurers, 15, 15)).toBe(75);
    });

    it('should take colWidths into account when calculating max wrap cell', () => {
      getRowHeight(fields, rows[3], [50, 60], 36, measurers, 20, 10);
      expect(measurers[0].measure).toHaveBeenCalledWith('longer one here', 50, fields[0], 3, 20);
      expect(measurers[1].measure).toHaveBeenCalledWith(123456, 60, fields[1], 3, 20);
    });

    // this is used to calc wrapped header height
    it('should use the display name if the rowIdx is -1', () => {
      getRowHeight(fields, { __index: -1, __depth: 0 }, [50, 60], 36, measurers, 20, 10);
      expect(measurers[0].measure).toHaveBeenCalledWith('Name', 50, fields[0], -1, 20);
      expect(measurers[1].measure).toHaveBeenCalledWith('Age', 60, fields[1], -1, 20);
    });

    it('should ignore columns which do not have measurers', () => {
      const height = getRowHeight(fields, rows[3], [30, 30], 36, [measurers[1]], 20, 10);
      // 2 lines @ 20px, 10px vertical padding (not 3 lines, since we don't line count Name)
      expect(height).toBe(50);
    });

    it('should return the default height if there are no measurers to apply', () => {
      const height = getRowHeight(fields, rows[3], [30, 30], 36, [], 20, 10);
      expect(height).toBe(36);
    });

    describe('estimations vs. precise counts', () => {
      beforeEach(() => {
        measurers = [
          {
            measure: jest.fn(
              (value, _length, _field, _rowIdx, lineHeight) => String(value).split(' ').length * lineHeight
            ),
            fieldIdxs: [0],
          }, // Mocked to count words as lines
          {
            measure: jest.fn(
              (value, _length, _field, _rowIdx, lineHeight) => Math.ceil(String(value).length / 3) * lineHeight
            ),
            estimate: jest.fn((value, _length, _field, _rowIdx, lineHeight) => String(value).length * lineHeight), // Mocked to return a line for every digits of a number
            fieldIdxs: [1],
          }, // Mocked to return a line for every 3 digits of a number
        ];
      });

      // the `estimate` function picks `123456` as the tallest (6 lines), then the `measure` function is
      // used to calculate its true height (2 lines). measurers[0] is forced to a single short line so it
      // doesn't set the row-height floor — this test is only about the estimate-then-remeasure selection.
      // 2 lines @ 20px (123,456) + 10px vertical padding = 50.
      it('uses the estimate value rather than the precise value to select the row height', () => {
        jest.mocked(measurers[0].measure).mockReturnValue(20);
        expect(getRowHeight(fields, rows[3], [30, 30], 36, measurers, 20, 10)).toBe(50);
      });

      it('returns doesnt bother getting the precise count if the estimates are all below the threshold', () => {
        jest.mocked(measurers[0].measure).mockReturnValue(SINGLE_LINE_ESTIMATE_THRESHOLD - 0.3);
        jest.mocked(measurers[1].estimate!).mockReturnValue(SINGLE_LINE_ESTIMATE_THRESHOLD - 0.1);

        expect(getRowHeight(fields, rows[3], [30, 30], 36, measurers, 20, 10)).toBe(36);

        // this is what we really care about - we want to save on performance by not calling the measure in this case.
        expect(measurers[1].measure).not.toHaveBeenCalled();
      });

      it('uses the precise count if the estimate is above the threshold, even if its below 1', () => {
        // NOTE: if this fails, just change the test to use a different value besides 1
        const thresholdOffset = 1;
        expect(SINGLE_LINE_ESTIMATE_THRESHOLD + thresholdOffset).toBeLessThan(TABLE.LINE_HEIGHT);

        jest.mocked(measurers[0].measure).mockReturnValue(SINGLE_LINE_ESTIMATE_THRESHOLD - thresholdOffset);
        jest.mocked(measurers[1].estimate!).mockReturnValue(SINGLE_LINE_ESTIMATE_THRESHOLD + thresholdOffset);

        expect(getRowHeight(fields, rows[3], [30, 30], 36, measurers, 20, 10)).toBe(50);
      });

      // measurers[0] has no estimate, so it runs precisely in the first pass (like a pill column).
      // measurers[1] over-estimates and wins the pass, but its precise remeasure comes back shorter
      // than measurers[0]'s precise height. The row must stay tall enough for measurers[0] rather
      // than adopting the shrunken winner height and clipping that column.
      it('does not discard a precise measurer height when the estimated winner remeasures shorter', () => {
        jest.mocked(measurers[0].measure).mockReturnValue(60); // precise height of the non-estimating column
        jest.mocked(measurers[1].estimate!).mockReturnValue(100); // over-estimate wins the first pass
        jest.mocked(measurers[1].measure).mockReturnValue(30); // true height of the winner is short

        // max(remeasured winner 30, precise 60) = 60, + 10px vertical padding = 70
        expect(getRowHeight(fields, rows[3], [30, 30], 36, measurers, 20, 10)).toBe(70);
      });
    });

    describe('non-string fields with display processor', () => {
      it('measures the display-formatted string for Time fields, not the raw epoch number', () => {
        const FORMATTED_TIME = '2024-03-26 14:30:00';
        const EPOCH_MS = 1711462200000;

        const timeFields: Field[] = [
          {
            name: 'Time',
            type: FieldType.time,
            values: [EPOCH_MS],
            config: { custom: { wrapText: true } },
            display: jest.fn(() => ({ text: FORMATTED_TIME, numeric: EPOCH_MS, color: undefined, title: undefined })),
          },
        ];
        const frame = createDataFrame({ fields: timeFields });
        const frameToRecords = compileFrameToRecords(frame.fields.map(getDisplayName));
        const timeRows = frameToRecords(frame);

        const timeMeasurer = {
          measure: jest.fn((_value, _width, _field, _rowIdx, lineHeight) => lineHeight),
          fieldIdxs: [0],
        };

        getRowHeight(timeFields, timeRows[0], [100], 36, [timeMeasurer], 20, 10);

        // Must be called with the formatted string, not the raw epoch number
        expect(timeMeasurer.measure).toHaveBeenCalledWith(FORMATTED_TIME, 100, timeFields[0], 0, 20);
        expect(timeMeasurer.measure).not.toHaveBeenCalledWith(EPOCH_MS, 100, timeFields[0], 0, 20);
      });

      it('still passes the raw value for string fields (no display transformation)', () => {
        const stringFields: Field[] = [
          {
            name: 'Name',
            type: FieldType.string,
            values: ['hello world'],
            config: { custom: { wrapText: true } },
            display: jest.fn(() => ({ text: 'SHOULD NOT BE USED', numeric: NaN, color: undefined, title: undefined })),
          },
        ];
        const frame = createDataFrame({ fields: stringFields });
        const frameToRecords = compileFrameToRecords(frame.fields.map(getDisplayName));
        const stringRows = frameToRecords(frame);

        const stringMeasurer = {
          measure: jest.fn((_value, _width, _field, _rowIdx, lineHeight) => lineHeight),
          fieldIdxs: [0],
        };

        getRowHeight(stringFields, stringRows[0], [100], 36, [stringMeasurer], 20, 10);

        // String fields pass through the raw value, not the display-formatted value
        expect(stringMeasurer.measure).toHaveBeenCalledWith('hello world', 100, stringFields[0], 0, 20);
      });

      it('uses the display name for header rows (rowIdx === -1) regardless of field type', () => {
        const EPOCH_MS = 1711462200000;

        const timeFields: Field[] = [
          {
            name: 'Time',
            type: FieldType.time,
            values: [EPOCH_MS],
            config: { custom: { wrapText: true } },
            display: jest.fn(() => ({
              text: '2024-03-26 14:30:00',
              numeric: EPOCH_MS,
              color: undefined,
              title: undefined,
            })),
          },
        ];

        const timeMeasurer = {
          measure: jest.fn((_value, _width, _field, _rowIdx, lineHeight) => lineHeight),
          fieldIdxs: [0],
        };

        // rowIdx -1 = header row; value should be the field display name
        getRowHeight(timeFields, { __index: -1, __depth: 0 }, [100], 36, [timeMeasurer], 20, 10);

        expect(timeMeasurer.measure).toHaveBeenCalledWith('Time', 100, timeFields[0], -1, 20);
        // display() should not have been called for header rows
        expect(timeFields[0].display).not.toHaveBeenCalled();
      });

      it('passes raw arrays to pill measurers on other fields instead of formatting the whole value', () => {
        const display = jest.fn((value: unknown) => ({
          text: String(value),
          numeric: NaN,
          color: undefined,
          title: undefined,
        }));
        const value = ['a,b', 'c'];
        const fields: Field[] = [
          {
            name: 'Tags',
            type: FieldType.other,
            values: [value],
            config: { custom: { wrapText: true, cellOptions: { type: TableCellDisplayMode.Pill } } },
            display,
          },
        ];
        const pillMeasurer = {
          measure: getPillCellHeightMeasurer((str) => str.length * 5, 12, 4, 20),
          fieldIdxs: [0],
          rawValue: true,
        };

        // TableCellValue omits arrays, but rows carry the raw array values of `other` fields.
        const row = { __index: 0, __depth: 0, Tags: value } as unknown as TableRow;

        // Two pills: ('a,b' 15px + 12) + 4 gap + ('c' 5px + 12) = 48, fitting one 50px line.
        // Formatting the whole array first would give 'a,b,c', three pills that wrap to 54.
        const height = getRowHeight(fields, row, [50], 36, [pillMeasurer], 20, 10);

        expect(height).toBe(36);
        expect(display).not.toHaveBeenCalledWith(value);
        expect(display).toHaveBeenCalledWith('a,b');
        expect(display).toHaveBeenCalledWith('c');
      });

      it('formats the whole value once for a Pill option on a field that falls back to AutoCell', () => {
        // A Pill option on a number field renders via AutoCell, formatting the whole value.
        const display = jest.fn((value: unknown) => ({
          text: value === 1 ? 'short' : `second formatting of ${String(value)}`,
          numeric: NaN,
          color: undefined,
          title: undefined,
        }));
        const fields: Field[] = [
          {
            name: 'Level',
            type: FieldType.number,
            values: [1],
            config: { custom: { wrapText: true, cellOptions: { type: TableCellDisplayMode.Pill } } },
            display,
          },
        ];
        const textMeasurer = {
          measure: jest.fn((_value, _width, _field, _rowIdx, lineHeight) => lineHeight * 2),
          fieldIdxs: [0],
        };

        const height = getRowHeight(fields, { __index: 0, __depth: 0, Level: 1 }, [100], 36, [textMeasurer], 20, 10);

        expect(height).toBe(50);
        expect(display).toHaveBeenCalledTimes(1);
        expect(display).toHaveBeenCalledWith(1);
        expect(textMeasurer.measure).toHaveBeenCalledWith('short', 100, fields[0], 0, 20);
      });
    });
  });

  describe('computeColWidths', () => {
    it('returns the configured widths if all columns set them', () => {
      expect(
        computeColWidths(
          [
            { name: 'A', type: FieldType.string, values: [], config: { custom: { width: 100 } } },
            { name: 'B', type: FieldType.string, values: [], config: { custom: { width: 200 } } },
          ],
          500
        )
      ).toEqual([100, 200]);
    });

    it('fills the available space if a column has no width set', () => {
      expect(
        computeColWidths(
          [
            { name: 'A', type: FieldType.string, values: [], config: {} },
            { name: 'B', type: FieldType.string, values: [], config: { custom: { width: 200 } } },
          ],
          500
        )
      ).toEqual([300, 200]);
    });

    it('applies minimum width when auto width would dip below it', () => {
      expect(
        computeColWidths(
          [
            { name: 'A', type: FieldType.string, values: [], config: { custom: { minWidth: 100 } } },
            { name: 'B', type: FieldType.string, values: [], config: { custom: { minWidth: 100 } } },
          ],
          100
        )
      ).toEqual([100, 100]);
    });

    it('should use the global column default width when nothing is set', () => {
      expect(
        computeColWidths(
          [
            { name: 'A', type: FieldType.string, values: [], config: {} },
            { name: 'B', type: FieldType.string, values: [], config: {} },
          ],
          // we have two columns but have set the table to the width of one default column.
          COLUMN.DEFAULT_WIDTH
        )
      ).toEqual([COLUMN.DEFAULT_WIDTH, COLUMN.DEFAULT_WIDTH]);
    });
  });

  describe('computeContentAwareColWidths', () => {
    // Deterministic text measurement: every glyph is CHAR_W px wide, so a string of length L is
    // CHAR_W * L. Header widths are canvas-measured, so we mock measureText; body/pill content is
    // estimated from avgCharWidth, so we pin that to CHAR_W too (jsdom's real measureText returns
    // 0, which would otherwise make both meaningless). CELL_CHROME = 2 * CELL_PADDING + BORDER_RIGHT = 13.
    const CHAR_W = 8;
    const CELL_CHROME = 2 * TABLE.CELL_PADDING + TABLE.BORDER_RIGHT;
    const theme = createTheme();

    const makeTypographyCtx = () => {
      const typographyCtx = createTypographyContext(14, 'sans-serif', 0.15);
      jest
        .spyOn(typographyCtx.ctx, 'measureText')
        // eslint-disable-next-line @typescript-eslint/consistent-type-assertions
        .mockImplementation(((text: string) => ({
          width: String(text).length * CHAR_W,
        })) as typeof typographyCtx.ctx.measureText);
      typographyCtx.avgCharWidth = CHAR_W;
      // numeric/date columns use numericCharWidth and JSON uses monoCharWidth; pin them to CHAR_W too
      // so the existing char-count math stays deterministic (tests that exercise the difference set
      // these explicitly).
      typographyCtx.numericCharWidth = CHAR_W;
      typographyCtx.monoCharWidth = CHAR_W;
      return typographyCtx;
    };

    const compute = (fields: Field[], availWidth: number, showTypeIcons = false, preventHorizontalOverflow = false) =>
      computeContentAwareColWidths(fields, availWidth, {
        typographyCtx: makeTypographyCtx(),
        headerTypographyCtx: makeTypographyCtx(),
        theme,
        showTypeIcons,
        preventHorizontalOverflow,
      });

    afterEach(() => jest.restoreAllMocks());

    it('sizes a header through measureWidth, not through the kerned whole-string width', () => {
      // The regression this guards: a column sized with `measureText` on the whole string, which is
      // kerned end to end, while the line counter accumulates its own per-character widths and reads
      // the same string wider. The column then sits a fraction inside the wrap boundary and the header
      // reserves a phantom second line for text the browser draws on one. `measureWidth` is the width
      // the counter will demand (see `createFitWidthMeasurer`), so the header has to be sized with it.
      const typographyCtx = makeTypographyCtx();
      typographyCtx.measureWidth = () => 100;
      const field: Field = { name: 'Name', type: FieldType.string, values: ['x'], config: {} };

      expect(
        computeContentAwareColWidths([field], 0, {
          typographyCtx,
          headerTypographyCtx: typographyCtx,
        })
        // 100 + chrome + the sort arrow reserved on every sortable column; the kerned 4 * 8 is unused
      ).toEqual([100 + CELL_CHROME + 22]);
    });

    it('sizes a numeric column to its content, well under the 150px even-split default (#634)', () => {
      // header "Value" (5) => 5*8 + sort arrow 22 + 13 = 75; content "999" (3) => 3*8+13 = 37; so 75 wins.
      // availWidth == content total, so there is no leftover to grow into.
      const fields: Field[] = [{ name: 'Value', type: FieldType.number, values: [1, 42, 999], config: {} }];

      const [width] = compute(fields, 75);

      expect(width).toBe(75);
      expect(width).toBeLessThan(COLUMN.DEFAULT_WIDTH);
    });

    it.each([false, true])(
      'sizes numeric columns by tabular digit width with table.refresh=%s',
      (tableRefreshEnabled) => {
        const theme = createTheme();
        const numberField: Field = { name: 'N', type: FieldType.number, values: [12345], config: {} };
        const widthWith = (numericCharWidth: number) => {
          const typographyCtx = makeTypographyCtx(); // avgCharWidth pinned to CHAR_W
          typographyCtx.numericCharWidth = numericCharWidth;
          // availWidth 1 => no leftover, so the column is sized purely to its content.
          return computeContentAwareColWidths([numberField], 1, {
            typographyCtx,
            headerTypographyCtx: makeTypographyCtx(),
            showTypeIcons: false,
            tableRefreshEnabled,
            theme: { ...theme, flags: { ...theme.flags, tabularNums: true } },
          })[0];
        };
        // A wider tabular digit advance must widen the column; the (equal) avgCharWidth is not used.
        expect(widthWith(2 * CHAR_W)).toBeGreaterThan(widthWith(CHAR_W));
      }
    );

    it.each([false, true])(
      'uses proportional digit widths when tabularNums is off and table.refresh=%s',
      (tableRefreshEnabled) => {
        const theme = createTheme();
        const numberField: Field = { name: 'N', type: FieldType.number, values: [12345], config: {} };
        const widthWith = (numericCharWidth: number) => {
          const typographyCtx = makeTypographyCtx(); // avgCharWidth pinned to CHAR_W
          typographyCtx.numericCharWidth = numericCharWidth;
          // With tabular-nums off, numeric columns fall back to avgCharWidth.
          return computeContentAwareColWidths([numberField], 1, {
            typographyCtx,
            headerTypographyCtx: makeTypographyCtx(),
            showTypeIcons: false,
            tableRefreshEnabled,
            theme: { ...theme, flags: { ...theme.flags, tabularNums: false } },
          })[0];
        };
        // Widening the (unused) tabular advance must not change the width when the toggle is off.
        expect(widthWith(2 * CHAR_W)).toBe(widthWith(CHAR_W));
      }
    );

    it('sizes a JSON column by monoCharWidth (its monospace font), not avgCharWidth', () => {
      const jsonField: Field = {
        name: 'J',
        type: FieldType.other,
        values: [{ hello: 'world' }],
        config: { custom: { cellOptions: { type: TableCellDisplayMode.JSONView } } },
      };
      const widthWith = (monoCharWidth: number) => {
        const typographyCtx = makeTypographyCtx();
        typographyCtx.monoCharWidth = monoCharWidth;
        return computeContentAwareColWidths([jsonField], 1, {
          typographyCtx,
          headerTypographyCtx: makeTypographyCtx(),
          showTypeIcons: false,
        })[0];
      };
      expect(widthWith(2 * CHAR_W)).toBeGreaterThan(widthWith(CHAR_W));
    });

    it('keeps a configured width verbatim and grows the auto column into the leftover space', () => {
      const fields: Field[] = [
        { name: 'A', type: FieldType.string, values: ['x'], config: { custom: { width: 100 } } },
        { name: 'B', type: FieldType.string, values: ['hi'], config: {} },
      ];
      // B content "hi" (2) => 29, header "B" (1) => 21 => floored to MIN_WIDTH 50.
      // leftover = 300 - 100 - 50 = 150, one auto column, so it absorbs all of it: 50 + 150 = 200.
      expect(compute(fields, 300)).toEqual([100, 200]);
    });

    it('grows text columns far more than numeric columns, but still lets numeric grow a little', () => {
      const fields: Field[] = [
        { name: 'N', type: FieldType.number, values: [999], config: {} }, // 37 => floor 50 (no text wiggle)
        { name: 'AAAA', type: FieldType.string, values: ['hello world'], config: {} }, // 11*8+13+6 = 107
        { name: 'B', type: FieldType.string, values: ['x'], config: {} }, // 27 => floor 50
      ];
      // content widths [50, 107, 50] total 207; availWidth 401 => leftover 194 split by growth share
      // growthWeight × √(content) (numeric 0.35, string 1): N 0.35√50=2.47, AAAA √107=10.34,
      // B √50=7.07 => total 19.89.
      //   N: 50 + 194*(2.47/19.89) = 74; AAAA: 107 + 194*(10.34/19.89) = 208; B: 50 + 194*(7.07/19.89) = 119.
      const result = compute(fields, 401);

      expect(result).toEqual([74, 208, 119]);
      // numeric grew, but much less than either text column; and the wider text column (AAAA) grew
      // more than the narrower one (B) since growth scales with √(content width).
      expect(result[0] - 50).toBeGreaterThan(0);
      expect(result[1] - 107).toBeGreaterThan(result[0] - 50);
      expect(result[1] - 107).toBeGreaterThan(result[2] - 50);
    });

    it('grows numeric and boolean columns only modestly while a string column takes most of the leftover', () => {
      const fields: Field[] = [
        { name: 'N', type: FieldType.number, values: [1], config: {} }, // floor 50
        { name: 'B', type: FieldType.boolean, values: [true], config: {} }, // floor 50
        { name: 'S', type: FieldType.string, values: ['x'], config: {} }, // floor 50
      ];
      // All three have content width 50, so √(content) is shared and only the weight differs
      // (N/B 0.35, S 1 => total 1.7): N/B 50 + 200*(0.35/1.7) = 91; S 50 + 200*(1/1.7) = 168.
      expect(compute(fields, 350)).toEqual([91, 91, 168]);
    });

    it('grows every auto column equally when they share a type (all-numeric table still fills the panel)', () => {
      const fields: Field[] = [
        { name: 'A', type: FieldType.number, values: [1], config: {} }, // floor 50
        { name: 'B', type: FieldType.number, values: [2], config: {} }, // floor 50
      ];
      // The shared weight cancels out, so both numeric columns split the leftover equally: 150 each.
      expect(compute(fields, 300)).toEqual([150, 150]);
    });

    it('honors a configured minWidth as the floor for an auto column', () => {
      const fields: Field[] = [
        { name: 'x', type: FieldType.string, values: ['a'], config: { custom: { minWidth: 120 } } },
      ];
      // content is tiny but minWidth floors it; availWidth == floor so no growth.
      expect(compute(fields, 120)).toEqual([120]);
    });

    it('caps a very long value at MAX_AUTO_WIDTH and keeps it (grid scrolls) when it overflows', () => {
      const longValue = 'x'.repeat(100); // 100*8+13 = 813, well over the 400 cap
      const fields: Field[] = [{ name: 's', type: FieldType.string, values: [longValue], config: {} }];
      // availWidth < cap, so leftover is negative: width stays at the cap and the grid scrolls.
      expect(compute(fields, 100)).toEqual([COLUMN.MAX_AUTO_WIDTH]);
    });

    it('levels a wrapped column down to fit the panel rather than overflowing it', () => {
      const cols = (wrap: boolean): Field[] => [
        // 100*8+13+6 = 819, well over the 400 cap.
        { name: 'S', type: FieldType.string, values: ['x'.repeat(100)], config: { custom: { wrapText: wrap } } },
        { name: 'N', type: FieldType.number, values: [999], config: {} }, // 37 => floored to 50
      ];

      // Content totals 400 + 50 = 450 against a 300px panel. The wrapped column can trade the 150px
      // of overflow for extra row height, so it gives all of it back and the table fits exactly.
      expect(compute(cols(true), 300)).toEqual([250, 50]);
      // Unwrapped, the same content would be clipped rather than reflowed, so it keeps its width and
      // the grid scrolls instead.
      expect(compute(cols(false), 300)).toEqual([COLUMN.MAX_AUTO_WIDTH, 50]);
    });

    it('takes the overflow from the widest wrapped column first, then levels them together', () => {
      const fields: Field[] = [
        // 40*8+13+6 = 339
        { name: 'A', type: FieldType.string, values: ['x'.repeat(40)], config: { custom: { wrapText: true } } },
        // 20*8+13+6 = 179
        { name: 'B', type: FieldType.string, values: ['x'.repeat(20)], config: { custom: { wrapText: true } } },
      ];

      // Content totals 518. A 40px deficit comes entirely out of A, which is 160px wider than B:
      // the narrower column gives up nothing while a wider one still has slack.
      expect(compute(fields, 478)).toEqual([299, 179]);
      // A 200px deficit first levels A down to B (160px), then splits the remaining 40px between
      // them (20px each), so they land on a common width instead of A collapsing on its own.
      expect(compute(fields, 318)).toEqual([159, 159]);
    });

    it('never levels a wrapped column below its header label, keeping the residual overflow', () => {
      const fields: Field[] = [
        {
          name: 'A'.repeat(30), // header 30*8 + sort arrow 22 + 13 = 275
          type: FieldType.string,
          values: ['x'.repeat(60)], // 499 => capped to 400
          config: { custom: { wrapText: true } },
        },
        { name: 'N', type: FieldType.number, values: [999], config: {} }, // 50
      ];

      // The 250px deficit against a 200px panel is more than the wrapped column can give: the header
      // label doesn't reflow, so it stops at 275 and the grid still scrolls, just 125px less far.
      expect(compute(fields, 200)).toEqual([275, 50]);
    });

    it('never levels a wrapped column below its configured minWidth', () => {
      const fields: Field[] = [
        {
          name: 'S',
          type: FieldType.string,
          values: ['x'.repeat(100)], // 819 => capped to 400
          config: { custom: { wrapText: true, minWidth: 300 } },
        },
      ];

      expect(compute(fields, 100)).toEqual([300]);
    });

    it('leaves a graphical column at its measured width even when wrapText is set on it', () => {
      const fields: Field[] = [
        { name: 'S', type: FieldType.string, values: ['x'.repeat(100)], config: { custom: { wrapText: true } } }, // capped to 400
        {
          name: 'g',
          type: FieldType.number,
          values: [1],
          // wrapText has no effect on a sparkline's rendering, but a default applied to every column
          // shouldn't make this one eligible for the level-down either — there's nothing to reflow.
          config: { custom: { wrapText: true, cellOptions: { type: TableCellDisplayMode.Sparkline } } }, // 150
        },
      ];

      // Same 300px deficit as the preventHorizontalOverflow case below: S gives back everything a
      // wrapped column can (down to its header), the sparkline stays untouched.
      expect(compute(fields, 250)).toEqual([100, COLUMN.DEFAULT_WIDTH]);
    });

    describe('preventHorizontalOverflow', () => {
      it('levels an unwrapped column down to fit, truncating its content instead of scrolling', () => {
        const fields: Field[] = [
          // 100*8+13+6 = 819, well over the 400 cap; no wrapText, so the content ellipsizes.
          { name: 'S', type: FieldType.string, values: ['x'.repeat(100)], config: {} },
          { name: 'N', type: FieldType.number, values: [999], config: {} }, // 37 => floored to 50
        ];

        // Content totals 450 against a 300px panel. With the option the 150px of overflow comes out
        // of the text column, which then shows an ellipsis rather than hiding N behind a scrollbar.
        expect(compute(fields, 300, false, true)).toEqual([250, 50]);
        // Without it, an unwrapped column keeps its content width and the grid scrolls (the default).
        expect(compute(fields, 300)).toEqual([COLUMN.MAX_AUTO_WIDTH, 50]);
      });

      it('still takes the overflow from the widest column first, then levels them together', () => {
        const fields: Field[] = [
          { name: 'A', type: FieldType.string, values: ['x'.repeat(40)], config: {} }, // 339
          { name: 'B', type: FieldType.string, values: ['x'.repeat(20)], config: {} }, // 179
        ];

        // Same widest-first levelling wrapped columns get: a 40px deficit comes entirely out of A,
        // which is 160px wider than B...
        expect(compute(fields, 478, false, true)).toEqual([299, 179]);
        // ...while a 200px deficit levels A down to B and then splits the last 40px between them.
        expect(compute(fields, 318, false, true)).toEqual([159, 159]);
      });

      it('leaves graphical columns at their measured width — there is nothing in them to truncate', () => {
        const fields: Field[] = [
          { name: 'S', type: FieldType.string, values: ['x'.repeat(100)], config: {} }, // capped to 400
          {
            name: 'g',
            type: FieldType.number,
            values: [1],
            config: { custom: { cellOptions: { type: TableCellDisplayMode.Sparkline } } }, // 150
          },
        ];

        // The 300px deficit is more than levelling S down to the sparkline's width would cover, so a
        // shrinkable sparkline would have been dragged down with it ([125, 125]). Squeezing a
        // sparkline clips the graphic instead of ellipsizing text, so S absorbs the whole deficit.
        expect(compute(fields, 250, false, true)).toEqual([100, COLUMN.DEFAULT_WIDTH]);
      });

      it('still stops at the header label, keeping the residual overflow', () => {
        const fields: Field[] = [
          {
            name: 'A'.repeat(30), // header 30*8 + sort arrow 22 + 13 = 275
            type: FieldType.string,
            values: ['x'.repeat(60)], // 499 => capped to 400
            config: {},
          },
          { name: 'N', type: FieldType.number, values: [999], config: {} }, // 50
        ];

        // Truncating the values is fine; truncating the column's own title isn't. The option gets as
        // close to fitting as the header allows and the grid scrolls the rest.
        expect(compute(fields, 200, false, true)).toEqual([275, 50]);
      });
    });

    it('measures the display-formatted string, not the raw value', () => {
      const fields: Field[] = [
        {
          name: 'S',
          type: FieldType.number,
          values: [1],
          config: {},
          // formats 1 -> "1 MiB" (length 5); the raw "1" would only be length 1.
          display: (v) => ({ text: `${v} MiB`, numeric: Number(v) }),
        },
      ];
      // "1 MiB" (5) => 5*8+13 = 53, which beats header "S" (1) => 21. availWidth < content so the
      // column can't grow to fill it (which would mask the difference): the raw "1" would size to
      // 50 (floored), so landing on 53 proves we measured the display string.
      expect(compute(fields, 40)).toEqual([53]);
    });

    it('measures a string field through its display processor, not the raw value', () => {
      const fields: Field[] = [
        {
          name: 'S',
          type: FieldType.string,
          values: ['fast'],
          config: {},
          // string fields can still carry units/value mappings; here "fast" renders as
          // "fast response time" (length 18) — AutoCell would show that, so we measure it.
          display: (v) => ({ text: `${v} response time`, numeric: NaN }),
        },
      ];
      // "fast response time" (18) => 18*8+13 + 6 text wiggle = 163, beating header "S" (1) => 21.
      // availWidth 100 is below the content width, so the column overflows and keeps 163 (grid
      // scrolls). The raw "fast" (4 => floored to 50) would instead grow to fill 100, so 163 proves
      // we used the display processor.
      expect(compute(fields, 100)).toEqual([163]);
    });

    it('uses a fixed default width for graphical (non-text) cells regardless of content', () => {
      const fields: Field[] = [
        {
          name: 'spark',
          type: FieldType.number,
          values: [999999999999],
          config: { custom: { cellOptions: { type: TableCellDisplayMode.Sparkline } } },
        },
      ];
      expect(compute(fields, COLUMN.DEFAULT_WIDTH)).toEqual([COLUMN.DEFAULT_WIDTH]);
    });

    it('uses a small fixed width for image columns rather than the graphical default', () => {
      const fields: Field[] = [
        {
          name: 'img',
          type: FieldType.string,
          values: ['http://example.com/a-very-long-image-url-that-should-not-widen-the-column.png'],
          config: { custom: { cellOptions: { type: TableCellDisplayMode.Image } } },
        },
      ];
      // Images take IMAGE_WIDTH regardless of the URL length; availWidth == it, so no growth.
      expect(compute(fields, COLUMN.IMAGE_WIDTH)).toEqual([COLUMN.IMAGE_WIDTH]);
    });

    it('sizes a markdown column to its header, not its (wrapping) source string', () => {
      const fields: Field[] = [
        {
          name: 'md',
          type: FieldType.string,
          values: ['# A long heading with [a link](http://example.com/really/long/url) and **bold** text'],
          config: { custom: { cellOptions: { type: TableCellDisplayMode.Markdown } } },
        },
      ];
      // Markdown always wraps and renders formatted, so it contributes no content width: header "md"
      // (2*8 + sort arrow 22 + 13 = 51) wins. The long source would otherwise stretch it to the cap.
      expect(compute(fields, 51)).toEqual([51]);
    });

    // render-hooks attaches displayJsonValue to JSONView / `other` fields, so the value renders as
    // pretty-printed JSON. How it's measured depends on wrapping (see measureJsonColWidth).
    const jsonField = (value: unknown, wrap: boolean): Field => {
      const field: Field = {
        name: 'j',
        type: FieldType.other,
        values: [value],
        config: { custom: { ...(wrap ? { wrapText: true } : {}) } },
        display: (v) => ({ text: String(v), numeric: NaN }),
      };
      field.display = displayJsonValue(field);
      return field;
    };

    it('sizes a wrapped JSON column to its widest line, not the whole pretty-printed blob', () => {
      // With wrapText on the JSON renders as `pre`, one visible line per JSON line, so the column is
      // sized to its widest line. Measuring total length here would pin it to MAX_AUTO_WIDTH.
      const value = { name: 'x', nested: { alpha: 1, beta: 2 } };
      const pretty = JSON.stringify(value, null, ' ');
      const longestLine = Math.max(...pretty.split('\n').map((line) => line.length));
      const expected = longestLine * CHAR_W + CELL_CHROME;

      // availWidth exactly at the content width, so the column neither grows to fill (which would
      // mask the difference) nor levels down to fit (wrapped columns give width back on overflow).
      expect(compute([jsonField(value, true)], expected)).toEqual([expected]);
      // the widest line is far narrower than the whole blob, which would hit the cap.
      expect(expected).toBeLessThan(COLUMN.MAX_AUTO_WIDTH);
      expect(pretty.length * CHAR_W + CELL_CHROME).toBeGreaterThan(COLUMN.MAX_AUTO_WIDTH);
    });

    it('sizes an unwrapped JSON column to the whole collapsed value, not just its widest line', () => {
      // Without wrapText the newlines collapse and the JSON renders on a single line, so sizing to
      // the widest line would under-measure and clip it. Size to the whole value (bounded by the cap).
      const value = { a: 1, b: 2 };
      const pretty = JSON.stringify(value, null, ' ');
      const longestLine = Math.max(...pretty.split('\n').map((line) => line.length));
      const expected = pretty.length * CHAR_W + CELL_CHROME;

      expect(compute([jsonField(value, false)], 40)).toEqual([expected]);
      // small enough to stay under the cap, and wider than the widest-line sizing would give.
      expect(expected).toBeLessThan(COLUMN.MAX_AUTO_WIDTH);
      expect(expected).toBeGreaterThan(longestLine * CHAR_W + CELL_CHROME);
    });

    it('sizes an actions column to fit its buttons via getActions (fuzzy width)', () => {
      const fields: Field[] = [
        {
          name: 'act',
          type: FieldType.other,
          values: [0],
          config: { custom: { cellOptions: { type: TableCellDisplayMode.Actions } } },
        },
      ];
      // eslint-disable-next-line @typescript-eslint/consistent-type-assertions
      const getActions = (() => [{ title: 'Edit' }, { title: 'Delete' }]) as unknown as GetActionsFunctionLocal;
      // "Edit" (4*8+20=52) + gap 6 + "Delete" (6*8+20=68) => rowTotal 126; +CELL_CHROME 13 = 139.
      const widths = computeContentAwareColWidths(fields, 139, {
        typographyCtx: makeTypographyCtx(),
        headerTypographyCtx: makeTypographyCtx(),
        getActions,
      });
      expect(widths).toEqual([139]);
    });

    it('falls back to header/floor width for an actions column when getActions is not wired', () => {
      const fields: Field[] = [
        {
          name: 'act',
          type: FieldType.other,
          values: [0],
          config: { custom: { cellOptions: { type: TableCellDisplayMode.Actions } } },
        },
      ];
      // No getActions => measurer returns 0, so the column falls back to its header width
      // ("act" 3*8 + sort arrow 22 + 13 = 59).
      expect(
        computeContentAwareColWidths(fields, 59, {
          typographyCtx: makeTypographyCtx(),
          headerTypographyCtx: makeTypographyCtx(),
        })
      ).toEqual([59]);
    });

    it('sizes a data links column to fit its links via getCellLinks (fuzzy width)', () => {
      const mockLinks: LinkModel[] = [
        { title: 'Open dashboard', href: 'http://x/1', target: '_blank', origin: { datasourceUid: 'test' } },
      ];
      const fields: Field[] = [
        {
          name: 'lnk',
          type: FieldType.string,
          values: ['x'],
          config: { custom: { cellOptions: { type: TableCellDisplayMode.DataLinks } } },
          getLinks: () => mockLinks,
        },
      ];
      // "Open dashboard" (14*8+8=120); one link => rowTotal 120; +CELL_CHROME 13 = 133.
      expect(
        computeContentAwareColWidths(fields, 133, {
          typographyCtx: makeTypographyCtx(),
          headerTypographyCtx: makeTypographyCtx(),
        })
      ).toEqual([133]);
    });

    it('sizes a wrapped data links column to the widest single link, not the summed run', () => {
      const mockLinks: LinkModel[] = [
        { title: 'Open dashboard', href: 'http://x/1', target: '_blank', origin: { datasourceUid: 'test' } },
        { title: 'Docs', href: 'http://x/2', target: '_blank', origin: { datasourceUid: 'test' } },
      ];
      const field = (wrap: boolean): Field => ({
        name: 'lnk',
        type: FieldType.string,
        values: ['x'],
        config: {
          custom: { cellOptions: { type: TableCellDisplayMode.DataLinks }, ...(wrap ? { wrapText: true } : {}) },
        },
        getLinks: () => mockLinks,
      });
      // Wrapped links stack vertically, so the column follows the widest link ("Open dashboard",
      // 14*8+8=120; +CELL_CHROME 13 = 133) rather than the summed inline run of both links.
      // availWidth is the wrapped content width, so neither column grows and the wrapped one has no
      // overflow to level down into.
      const wrapped = computeContentAwareColWidths([field(true)], 133, {
        typographyCtx: makeTypographyCtx(),
        headerTypographyCtx: makeTypographyCtx(),
      });
      const inline = computeContentAwareColWidths([field(false)], 133, {
        typographyCtx: makeTypographyCtx(),
        headerTypographyCtx: makeTypographyCtx(),
      });
      expect(wrapped).toEqual([133]);
      expect(inline[0]).toBeGreaterThan(wrapped[0]);
    });

    it('sizes an auto column wide enough for its footer reducer value', () => {
      const withFooter: Field = {
        name: 'N',
        type: FieldType.number,
        values: [100000, 200000, 300000],
        config: { custom: { footer: { reducers: ['sum'] } } },
      };
      const noFooter: Field = { ...withFooter, config: {} };
      // The footer sum (600000) plus its reducer label is wider than the body values, so the column
      // with a footer is sized wider than the same column without one (which just hugs its cells).
      const [withW] = compute([withFooter], 60);
      const [withoutW] = compute([noFooter], 60);
      expect(withW).toBeGreaterThan(withoutW);
    });

    it('canvas-measures the footer with the medium-weight (header) context, matching how it renders', () => {
      // SummaryCell renders the footer value at fontWeightMedium, so it's measured exactly with the
      // header (medium-weight) context, not estimated from the body avgCharWidth — otherwise the
      // value ellipsizes. A header context that measures wider must therefore widen a footer column.
      const field: Field = {
        name: 'N',
        type: FieldType.number,
        values: [100000, 200000, 300000],
        config: { custom: { footer: { reducers: ['sum'] } } },
      };
      const wideHeaderCtx = makeTypographyCtx();
      jest
        .spyOn(wideHeaderCtx.ctx, 'measureText')
        // eslint-disable-next-line @typescript-eslint/consistent-type-assertions
        .mockImplementation(((t: string) => ({
          width: String(t).length * CHAR_W * 2,
        })) as typeof wideHeaderCtx.ctx.measureText);

      const [baseline] = computeContentAwareColWidths([field], 40, {
        typographyCtx: makeTypographyCtx(),
        headerTypographyCtx: makeTypographyCtx(),
      });
      const [wideHeader] = computeContentAwareColWidths([field], 40, {
        typographyCtx: makeTypographyCtx(),
        headerTypographyCtx: wideHeaderCtx,
      });

      // the footer ("SUM" + "600000") drives the width, so the wider header context widens the column.
      expect(wideHeader).toBeGreaterThan(baseline);
    });

    it('ignores the header label when the header row is hidden', () => {
      // header "A really long header" (20) => 20*8 + arrow 22 + 13 = 195; content "hi" (2) => 29,
      // floored to MIN_WIDTH 50. availWidth leaves no leftover in either case, so the only
      // difference is whether the (hidden) header still bounds the column.
      const fields: Field[] = [{ name: 'A really long header', type: FieldType.string, values: ['hi'], config: {} }];

      expect(compute(fields, 50)).toEqual([195]);
      expect(
        computeContentAwareColWidths(fields, 50, {
          typographyCtx: makeTypographyCtx(),
          headerTypographyCtx: makeTypographyCtx(),
          hasHeader: false,
        })
      ).toEqual([COLUMN.MIN_WIDTH]);
    });

    it('still sizes to the footer when the header row is hidden', () => {
      // The footer renders regardless of the header, so it keeps bounding the column.
      const values = [100000, 200000, 300000];
      const headless = (field: Field) =>
        computeContentAwareColWidths([field], 50, {
          typographyCtx: makeTypographyCtx(),
          headerTypographyCtx: makeTypographyCtx(),
          hasHeader: false,
        })[0];

      const withFooter = headless({
        name: 'N',
        type: FieldType.number,
        values,
        config: { custom: { footer: { reducers: ['sum'] } } },
      });
      const withoutFooter = headless({ name: 'N', type: FieldType.number, values, config: {} });

      // content "100000" (6) => 6*8 + 13 = 61, so the footer ("SUM" + the sum) is what widens it.
      expect(withoutFooter).toBe(61);
      expect(withFooter).toBeGreaterThan(withoutFooter);
    });

    it('does not mutate the shared field state.calcs while measuring a footer', () => {
      const field: Field = {
        name: 'N',
        type: FieldType.number,
        values: [1, 2, 3],
        config: { custom: { footer: { reducers: ['sum'] } } },
      };
      compute([field], 200);
      // reduceField caches into field.state.calcs and the footer reuses it; the width calc must not
      // poison that cache with whole-dataset stats.
      expect(field.state?.calcs).toBeUndefined();
    });

    it('resolves an auto cell to its graphical default (geo) instead of measuring it as text', () => {
      // No explicit cellOptions, so the cell type is Auto; getAutoRendererDisplayMode maps a geo
      // field to Geo, which is graphical. availWidth < the default leaves no room to grow, so text
      // measurement (which would floor to MIN_WIDTH) is distinguishable from the graphical default.
      const fields: Field[] = [{ name: 'g', type: FieldType.geo, values: [new Point([0, -74.1])], config: {} }];

      expect(compute(fields, 40)).toEqual([COLUMN.DEFAULT_WIDTH]);
    });

    it('sizes a wrapped column to its content (capped) so content-heavy columns stay wider', () => {
      const fields: Field[] = [
        {
          name: 'S',
          type: FieldType.string,
          values: ['x'],
          config: { custom: { wrapText: true } },
        },
        {
          name: 'Desc',
          type: FieldType.string,
          values: ['a very long value that would wrap across multiple lines'], // 54 chars
          config: { custom: { wrapText: true } },
        },
      ];
      // Wrapped columns are still measured by content: the sparse "S" floors to MIN_WIDTH 50, while
      // the long "Desc" value (54*8+13 = 445) is capped at MAX_AUTO_WIDTH. availWidth == their sum,
      // so no growth — the content-heavy wrapped column is much wider than the sparse one.
      expect(compute(fields, 50 + COLUMN.MAX_AUTO_WIDTH)).toEqual([50, COLUMN.MAX_AUTO_WIDTH]);
    });

    it('reserves header icon space so the label is not truncated by the type icon', () => {
      const fields: Field[] = [{ name: 'Name', type: FieldType.string, values: ['a'], config: {} }];
      // header "Name" (4) => 4*8 = 32, + type-icon space 22 + sort-arrow space 22 + chrome 13 = 89.
      expect(compute(fields, 89, /* showTypeIcons */ true)).toEqual([89]);
    });

    it('reserves header space for the sort arrow on every sortable column, sorted or not', () => {
      // Reserving it up front (rather than when the column becomes sorted) is what keeps auto widths
      // from changing when the user clicks a header to sort.
      const fields: Field[] = [{ name: 'Name', type: FieldType.string, values: ['a'], config: {} }];
      // header "Name" (4) => 4*8 = 32, + sort-arrow space 22 + chrome 13 = 67; content "a" is tiny.
      expect(compute(fields, 67)).toEqual([67]);
    });

    it('reserves no sort-arrow space on a column with sorting disabled', () => {
      const fields: Field[] = [
        { name: 'Name', type: FieldType.string, values: ['a'], config: { custom: { sortable: false } } },
      ];
      // header "Name" (4) => 32 + chrome 13 = 45, so the column floors to MIN_WIDTH 50 instead of 67.
      expect(compute(fields, 50)).toEqual([50]);
    });

    it('reserves header space for the drag handle on a reorderable column', () => {
      const fields: Field[] = [{ name: 'Name', type: FieldType.string, values: ['a'], config: {} }];
      // 32px label + 22px sort + 20px drag handle + 13px chrome.
      const widths = computeContentAwareColWidths(fields, 80, {
        reorderable: true,
        typographyCtx: makeTypographyCtx(),
        headerTypographyCtx: makeTypographyCtx(),
      });
      expect(widths).toEqual([87]);
      const notReorderable: Field[] = [{ name: 'Name', type: FieldType.string, values: ['a'], config: {} }];
      expect(compute(notReorderable, 60)).toEqual([67]);
    });

    it('reserves the first column’s extra padding when the panel has none of its own', () => {
      const fields: Field[] = [
        { name: 'Name', type: FieldType.string, values: ['a'], config: {} },
        { name: 'Other', type: FieldType.string, values: ['a'], config: {} },
      ];
      // "Name" sizes to its header (4*8 + sort arrow 22 + chrome 13 = 67), "Other" to its own
      // (5*8 + 22 + 13 = 75). Only the first column carries the 6px of extra inline-start padding
      // that lines it up with the panel title.
      expect(
        computeContentAwareColWidths(fields, 148, {
          typographyCtx: makeTypographyCtx(),
          headerTypographyCtx: makeTypographyCtx(),
          noPanelPadding: true,
        })
      ).toEqual([73, 75]);
      expect(compute(fields, 142)).toEqual([67, 75]);
    });

    // availWidth is pinned *below* what the header needs in these two, so there is no leftover for
    // the single auto column to grow into: the returned width is the reservation itself rather than
    // whatever room the panel happened to have.
    it('reserves header space for the info button on a column with a headerTooltip', () => {
      const withTooltip: Field[] = [
        { name: 'Name', type: FieldType.string, values: ['a'], config: { custom: { headerTooltip: 'why' } } },
      ];
      // header "Name" (4) => 4*8 = 32, + sort arrow 22 + tooltip button 22 + chrome 13 = 89.
      expect(compute(withTooltip, 80)).toEqual([89]);

      // the same column without the tooltip needs only 67, so it grows into the full 80 on offer.
      const plain: Field[] = [{ name: 'Name', type: FieldType.string, values: ['a'], config: {} }];
      expect(compute(plain, 80)).toEqual([80]);
    });

    it('reserves the tooltip button in the refreshed header too, alongside the column menu', () => {
      const fields: Field[] = [
        {
          name: 'Name',
          type: FieldType.string,
          values: ['a'],
          config: { custom: { filterable: true, headerTooltip: 'why' } },
        },
      ];
      // header "Name" (4) => 32, + sort arrow 22 + tooltip 22 + menu 22 + chrome 13 = 111. Without
      // the tooltip reservation this column would need only 89 and grow into the 100 on offer.
      expect(
        computeContentAwareColWidths(fields, 100, {
          typographyCtx: makeTypographyCtx(),
          headerTypographyCtx: makeTypographyCtx(),
          tableRefreshEnabled: true,
        })
      ).toEqual([111]);
    });

    it('reserves the wider column menu instead of the filter icon when table.refresh is on', () => {
      const fields: Field[] = [
        { name: 'Name', type: FieldType.string, values: ['a'], config: { custom: { filterable: true } } },
      ];
      // header "Name" (4) => 32, + sort arrow 22 + chrome 13 = 67, plus the reserved affordance:
      // filter icon (22) => 89 with the flag off, column menu (22) => 89 with it on. The two happen
      // to tie today, so assert the flag doesn't double-reserve rather than that it widens.
      expect(compute(fields, 80)).toEqual([89]);
      expect(
        computeContentAwareColWidths(fields, 80, {
          typographyCtx: makeTypographyCtx(),
          headerTypographyCtx: makeTypographyCtx(),
          tableRefreshEnabled: true,
        })
      ).toEqual([89]);
    });

    it('reserves no column menu space for a non-filterable column when table.refresh is on', () => {
      const fields: Field[] = [{ name: 'Name', type: FieldType.string, values: ['a'], config: {} }];
      expect(
        computeContentAwareColWidths(fields, 60, {
          typographyCtx: makeTypographyCtx(),
          headerTypographyCtx: makeTypographyCtx(),
          tableRefreshEnabled: true,
        })
      ).toEqual([67]);
    });

    it('reserves column menu space for a non-filterable column when hide/pin are available', () => {
      const fields: Field[] = [{ name: 'Name', type: FieldType.string, values: ['a'], config: {} }];
      expect(
        computeContentAwareColWidths(fields, 80, {
          typographyCtx: makeTypographyCtx(),
          headerTypographyCtx: makeTypographyCtx(),
          tableRefreshEnabled: true,
          hasColumnSidebar: true,
        })
      ).toEqual([89]);
    });

    it('reserves both the drag handle and the menu on a reorderable column with a sidebar', () => {
      const fields: Field[] = [{ name: 'Name', type: FieldType.string, values: ['a'], config: {} }];
      expect(
        computeContentAwareColWidths(fields, 100, {
          typographyCtx: makeTypographyCtx(),
          headerTypographyCtx: makeTypographyCtx(),
          tableRefreshEnabled: true,
          reorderable: true,
          hasColumnSidebar: true,
        })
      ).toEqual([109]);
    });

    it('reserves header space for the filter icon on a filtered column when table.refresh is on', () => {
      const fields: Field[] = [
        { name: 'Name', type: FieldType.string, values: ['a'], config: { custom: { filterable: true } } },
      ];
      // header "Name" (4) => 32, + sort arrow 22 + menu 22 + chrome 13 = 89 unfiltered; the filter
      // icon adds 22 => 111.
      expect(
        computeContentAwareColWidths(fields, 100, {
          typographyCtx: makeTypographyCtx(),
          headerTypographyCtx: makeTypographyCtx(),
          tableRefreshEnabled: true,
          isFiltered: () => true,
        })
      ).toEqual([111]);
      // without the active filter the same column stops at 89 (availWidth pinned below that, so the
      // result is the header's own demand rather than the room on offer).
      expect(
        computeContentAwareColWidths(fields, 80, {
          typographyCtx: makeTypographyCtx(),
          headerTypographyCtx: makeTypographyCtx(),
          tableRefreshEnabled: true,
        })
      ).toEqual([89]);
    });

    it('ignores a filter whose values were cleared', () => {
      const fields: Field[] = [
        { name: 'Name', type: FieldType.string, values: ['a'], config: { custom: { filterable: true } } },
      ];
      // Inactive field reserves no extra icon space.
      expect(
        computeContentAwareColWidths(fields, 80, {
          typographyCtx: makeTypographyCtx(),
          headerTypographyCtx: makeTypographyCtx(),
          tableRefreshEnabled: true,
          isFiltered: () => false,
        })
      ).toEqual([89]);
    });

    it('measures header labels with the medium-weight header context when provided', () => {
      // Header labels render bolder than the body, so a wider (medium-weight) context is passed for
      // them. This mock context measures every glyph 2px wider than the body's CHAR_W.
      const headerCtx = createTypographyContext(14, 'sans-serif', 0.15);
      jest
        .spyOn(headerCtx.ctx, 'measureText')
        // eslint-disable-next-line @typescript-eslint/consistent-type-assertions
        .mockImplementation(((text: string) => ({ width: String(text).length * (CHAR_W + 2) })) as never);

      const fields: Field[] = [{ name: 'Value', type: FieldType.number, values: [9], config: {} }];
      // body content "9" floors to MIN_WIDTH 50; header "Value" (5) at the header font
      // => 5*10 + sort arrow 22 + 13 = 85 wins. Regular-weight measurement would give 5*8+22+13 = 75,
      // so landing on 85 proves the header context was used. availWidth == 85 leaves no room to grow.
      const widths = computeContentAwareColWidths(fields, 85, {
        typographyCtx: makeTypographyCtx(),
        headerTypographyCtx: headerCtx,
      });

      expect(widths).toEqual([85]);
    });

    it('rounds a header-bound column up rather than truncating it via cumulative rounding on overflow', () => {
      // Real canvas measurement returns fractional widths, unlike this suite's integer CHAR_W mock.
      // With no leftover to distribute (the auto columns already overflow availWidth), the second
      // column's cumulative running sum can cross a whole-pixel boundary the "wrong" way and shave
      // its own fractional need down — even though it has zero slack to give up, being sized to its
      // header's exact minimum. Ceiling each column independently in that branch avoids that.
      const headerCtx = createTypographyContext(14, 'sans-serif', 0.15);
      const headerWidths: Record<string, number> = { A: 37.5, B: 47.4 };
      jest
        .spyOn(headerCtx.ctx, 'measureText')
        // eslint-disable-next-line @typescript-eslint/consistent-type-assertions
        .mockImplementation(((text: string) => ({ width: headerWidths[String(text)] })) as never);

      const fields: Field[] = [
        { name: 'A', type: FieldType.string, values: ['x'], config: {} },
        { name: 'B', type: FieldType.string, values: ['x'], config: {} },
      ];
      // header "A" => 37.5 + sort arrow 22 + chrome 13 = 72.5; header "B" => 47.4 + 22 + 13 = 82.4.
      // Content "x" is tiny, so the header drives both. availWidth 154 < their 154.9 total, so the
      // columns overflow and there is no leftover to distribute.
      const widths = computeContentAwareColWidths(fields, 154, {
        typographyCtx: makeTypographyCtx(),
        headerTypographyCtx: headerCtx,
      });

      // Without the fix this comes back [73, 82] — B truncated below its own 82.4 need.
      expect(widths).toEqual([73, 83]);
    });

    it('samples a bounded number of rows (spread across the field) rather than scanning every value', () => {
      const display = jest.fn((v) => ({ text: String(v), numeric: Number(v) }));
      const fields: Field[] = [
        {
          name: 'big',
          type: FieldType.number,
          values: Array.from({ length: 100_000 }, (_, i) => i),
          config: {},
          display,
        },
      ];

      compute(fields, 1000);

      // one auto column => sample size clamps to the MAX_SAMPLE of 100, spread over the 100k rows.
      expect(display).toHaveBeenCalledTimes(100);
    });

    it('spreads the sample across the field so a sorted column is sized beyond its first rows', () => {
      // Ascending-style layout: many short values, then one long value in the last row. A
      // front-biased sample would miss the long tail; the evenly-spaced sample includes the last row.
      const values = [...new Array(50).fill('x'), 'X'.repeat(30)]; // 51 rows, long value at index 50
      const fields: Field[] = [{ name: 'c', type: FieldType.string, values, config: {} }];
      // sampleSize 5 => indices [0, 13, 25, 38, 50]; index 50 (30 chars) drives width:
      // 30*8+13 + 6 text wiggle = 259.
      const widths = computeContentAwareColWidths(fields, 259, {
        typographyCtx: makeTypographyCtx(),
        headerTypographyCtx: makeTypographyCtx(),
        sampleSize: 5,
      });
      expect(widths).toEqual([259]);
    });

    describe('pill columns', () => {
      beforeEach(() => {
        jest.spyOn(CanvasRenderingContext2D.prototype, 'measureText').mockImplementation(
          // eslint-disable-next-line @typescript-eslint/consistent-type-assertions
          ((text: string) => ({
            width: text.length * (CHAR_W - 0.15),
          })) as typeof CanvasRenderingContext2D.prototype.measureText
        );
      });
      const pillField = (name: string, values: unknown[]): Field => ({
        name,
        type: FieldType.other,
        values,
        config: { custom: { cellOptions: { type: TableCellDisplayMode.Pill } } },
      });

      const computeWithPills = (fields: Field[], availWidth: number, pillTheme = theme) =>
        computeContentAwareColWidths(fields, availWidth, {
          typographyCtx: makeTypographyCtx(),
          headerTypographyCtx: makeTypographyCtx(),
          theme: pillTheme,
        });

      it('sizes to fit an average row of pills across a couple of entries, not the longest value', () => {
        // one row: "AB" (2*8+12=28) + gap 4 + "CDE" (3*8+12=36) => rowTotal 68; +CELL_CHROME 13 = 81.
        const [width] = computeWithPills([pillField('a', [['AB', 'CDE']])], 81);
        expect(width).toBe(81);
      });

      it.each([false, true])('uses pill font metrics instead of table metrics with refresh %s', (refresh) => {
        const pillTheme = createTheme();
        pillTheme.flags.visualDesignRefresh = refresh;
        jest.spyOn(CanvasRenderingContext2D.prototype, 'measureText').mockImplementation(function (
          this: CanvasRenderingContext2D,
          text: string
        ) {
          // eslint-disable-next-line @typescript-eslint/consistent-type-assertions
          return { width: text.length * (this.font.startsWith('12px ') ? 5.85 : 9.85) } as TextMetrics;
        });
        const typographyCtx = makeTypographyCtx();
        typographyCtx.avgCharWidth = 20;
        expect(
          computeContentAwareColWidths([pillField('a', [['abcdefghij']])], 0, {
            typographyCtx,
            headerTypographyCtx: typographyCtx,
            theme: pillTheme,
          })
        ).toEqual([refresh ? 89 : 85]);
      });

      it('uses the active theme to measure pill padding', () => {
        const refreshTheme = createTheme();
        refreshTheme.flags.visualDesignRefresh = true;
        const field = pillField('a', [['AB', 'CDE']]);

        expect(computeWithPills([field], 1)).toEqual([81]);
        expect(computeWithPills([field], 1, refreshTheme)).toEqual([89]);
      });

      it('never sizes below the widest single pill, so no chip is clipped', () => {
        // avg row total is small (short and long rows), but the widest pill floors the width so it
        // is not truncated: "A".repeat(20) => 20*8+12 = 172; +CELL_CHROME 13 = 185.
        const [width] = computeWithPills([pillField('a', [['X'], ['A'.repeat(20)]])], 185);
        expect(width).toBe(185);
        // (average row total would only be (20 + 172) / 2 = 96, well below what we return)
        expect(width).toBeGreaterThan(96 + CELL_CHROME);
      });

      it('caps a many-pill column at MAX_AUTO_WIDTH so it wraps to a few lines and scrolls', () => {
        const manyPills = Array.from({ length: 10 }, () => 'XXXXXXXX'); // 10 pills, 8 chars each
        const [width] = computeWithPills([pillField('a', [manyPills])], 100);
        expect(width).toBe(COLUMN.MAX_AUTO_WIDTH);
      });

      it('measures the display-formatted pill text, not the raw value', () => {
        const field = pillField('a', [['x']]);
        // PillCell renders field.display(pill); a value mapping turns the raw "x" (1 char) into
        // "mapped" (6 chars) => 6*8+12 = 60; +CELL_CHROME 13 = 73. The raw "x" would only be
        // 1*8+12=20 (+13=33), so landing on 73 proves we measured the formatted text.
        field.display = (v) => ({ text: v === 'x' ? 'mapped' : String(v), numeric: NaN });
        const [width] = computeWithPills([field], 73);
        expect(width).toBe(73);
      });

      it('grows a pill column with more entries wider than a sparser pill column', () => {
        const fields: Field[] = [
          // 3 pills (4*8+12=44 each) + 2 gaps of 4 => 140; +CELL_CHROME 13 = 153
          pillField('A', [['xxxx', 'yyyy', 'zzzz']]),
          // 1 pill (4*8+12=44) => 44; +CELL_CHROME 13 = 57
          pillField('D', [['wwww']]),
        ];
        // contentTotal 210; availWidth 410 => leftover 200. Growth share is √(content) (both weight
        // 1): √153=12.37 vs √57=7.55 => total 19.92. The busier column takes the larger share:
        //   A: 153 + 200*(12.37/19.92) = 277; D: 57 + 200*(7.55/19.92) = 133.
        expect(computeWithPills(fields, 410)).toEqual([277, 133]);
      });

      it('measures wrapped pill columns by content instead of collapsing them to the header', () => {
        const wrappedPill = (name: string, values: unknown[]): Field => ({
          ...pillField(name, values),
          config: { custom: { wrapText: true, cellOptions: { type: TableCellDisplayMode.Pill } } },
        });
        // Wrapping is on, but pills are wrap-aware so they still size to their pill content — the
        // result matches the non-wrapped case above ([277, 133]). Before the fix, wrapText collapsed
        // both columns to their (equal, 21px) header width, so pill count made no difference.
        const fields = [wrappedPill('A', [['xxxx', 'yyyy', 'zzzz']]), wrappedPill('D', [['wwww']])];
        expect(computeWithPills(fields, 410)).toEqual([277, 133]);
      });
    });
  });

  describe('buildNestedColumnWidthsMap', () => {
    it('maps field display names to ColumnWidth entries', () => {
      const fields: Field[] = [
        { name: 'Time', type: FieldType.time, values: [], config: {}, state: { displayName: 'Time' } },
        { name: 'Value', type: FieldType.number, values: [], config: {}, state: { displayName: 'Value' } },
      ];
      const widths = [120, 200];

      const result = buildNestedColumnWidthsMap(fields, widths);

      expect(result.get('Time')).toEqual({ type: 'resized', width: 120 });
      expect(result.get('Value')).toEqual({ type: 'resized', width: 200 });
      expect(result.size).toBe(2);
    });

    it('uses the field display name (from state.displayName) as the map key', () => {
      const fields: Field[] = [
        {
          name: 'raw_name',
          type: FieldType.string,
          values: [],
          config: {},
          state: { displayName: 'Pretty Name' },
        },
      ];

      const result = buildNestedColumnWidthsMap(fields, [150]);

      expect(result.has('Pretty Name')).toBe(true);
      expect(result.has('raw_name')).toBe(false);
    });

    it('returns an empty map for empty inputs', () => {
      expect(buildNestedColumnWidthsMap([], []).size).toBe(0);
    });
  });

  describe('markEdgeColumns', () => {
    const col = (key: string, overrides: Partial<TableColumn> = {}): TableColumn =>
      ({
        key,
        name: key,
        field: { name: key, type: FieldType.string, values: [], config: {} },
        ...overrides,
      }) as TableColumn;

    it('tags the first and last columns on every cell variant', () => {
      const [first, middle, last] = markEdgeColumns([col('a'), col('b'), col('c')]);

      expect(first.headerCellClass).toContain(FIRST_COLUMN_CLASS);
      expect(first.cellClass).toContain(FIRST_COLUMN_CLASS);
      expect(first.summaryCellClass).toContain(FIRST_COLUMN_CLASS);
      expect(middle.headerCellClass).toBeUndefined();
      expect(last.headerCellClass).toContain(LAST_COLUMN_CLASS);
      expect(last.cellClass).toContain(LAST_COLUMN_CLASS);
      expect(last.summaryCellClass).toContain(LAST_COLUMN_CLASS);
    });

    it('tags a single column as both edges', () => {
      const [only] = markEdgeColumns([col('a')]);
      expect(only.headerCellClass).toContain(FIRST_COLUMN_CLASS);
      expect(only.headerCellClass).toContain(LAST_COLUMN_CLASS);
    });

    it('keeps edge markers out of columns reused in a reordered view', () => {
      const a = col('a', { headerCellClass: 'a' });
      const b = col('b', { headerCellClass: 'b' });
      const c = col('c', { headerCellClass: 'c' });

      const original = markEdgeColumns([a, b, c]);
      const reordered = markEdgeColumns([b, a, c]);

      expect(original[0].headerCellClass).toBe(`a ${FIRST_COLUMN_CLASS}`);
      expect(reordered[0].headerCellClass).toBe(`b ${FIRST_COLUMN_CLASS}`);
      expect(reordered[1].headerCellClass).toBe('a');
      expect([a.headerCellClass, b.headerCellClass, c.headerCellClass]).toEqual(['a', 'b', 'c']);
    });

    it('keeps existing classes, including ones computed per row', () => {
      const [first] = markEdgeColumns([
        col('a', { headerCellClass: 'existing-header', cellClass: (row) => `row-${row.__index}` }),
      ]);

      expect(first.headerCellClass).toBe(`existing-header ${FIRST_COLUMN_CLASS} ${LAST_COLUMN_CLASS}`);
      expect(typeof first.cellClass === 'function' && first.cellClass({ __index: 3, __depth: 0 })).toBe(
        `row-3 ${FIRST_COLUMN_CLASS} ${LAST_COLUMN_CLASS}`
      );
    });

    it('returns the list unchanged when there are no columns', () => {
      expect(markEdgeColumns([])).toEqual([]);
    });
  });

  describe('isShiftTabToHeader', () => {
    const shiftTab = { shiftKey: true, key: 'Tab' };

    it('is true for Shift+Tab on the first cell of the first row', () => {
      expect(isShiftTabToHeader({ key: 'c0' }, { __index: 0 }, shiftTab, 'c0')).toBe(true);
    });

    it('is false when the column is not the first column', () => {
      expect(isShiftTabToHeader({ key: 'c1' }, { __index: 0 }, shiftTab, 'c0')).toBe(false);
    });

    it('is false when the row is not the first row', () => {
      expect(isShiftTabToHeader({ key: 'c0' }, { __index: 3 }, shiftTab, 'c0')).toBe(false);
    });

    it('is false when Shift is not held or the key is not Tab', () => {
      expect(isShiftTabToHeader({ key: 'c0' }, { __index: 0 }, { shiftKey: false, key: 'Tab' }, 'c0')).toBe(false);
      expect(isShiftTabToHeader({ key: 'c0' }, { __index: 0 }, { shiftKey: true, key: 'Enter' }, 'c0')).toBe(false);
    });

    it('is false when column or row is undefined (keydown outside a data cell)', () => {
      expect(isShiftTabToHeader(undefined, { __index: 0 }, shiftTab, 'c0')).toBe(false);
      expect(isShiftTabToHeader({ key: 'c0' }, undefined, shiftTab, 'c0')).toBe(false);
    });
  });

  describe('displayJsonValue', () => {
    let field: Field;
    beforeEach(() => {
      field = {
        name: 'test',
        type: FieldType.string,
        config: {},
        state: { displayName: 'Test Display Name' },
        values: [],
        display: (val: unknown) => ({ text: String(val), numeric: NaN }),
      };
    });

    it('should parse and then stringify string values', () => {
      expect(displayJsonValue(field)('{"valid": "json"}').text).toBe('{\n "valid": "json"\n}');
    });

    it('should preserve precision of 64-bit integers in JSON strings', () => {
      expect(displayJsonValue(field)('{"foo": 10000000000000001}').text).toBe('{\n "foo": 10000000000000001\n}');
      expect(displayJsonValue(field)('{"id": 1443013704198389760, "neg": -9223372036854775808}').text).toBe(
        '{\n "id": 1443013704198389760,\n "neg": -9223372036854775808\n}'
      );
      expect(displayJsonValue(field)('{"emptyObj": {}, "emptyArr": [], "nested": [10000000000000001]}').text).toBe(
        '{\n "emptyObj": {},\n "emptyArr": [],\n "nested": [\n  10000000000000001\n ]\n}'
      );
    });

    it('should keep the last value for duplicate JSON keys without rounding other numbers', () => {
      expect(displayJsonValue(field)('{"a": 1, "a": 2}').text).toBe('{\n "a": 2\n}');
      expect(displayJsonValue(field)('{"a": 1, "a": 2, "id": 10000000000000001}').text).toBe(
        '{\n "a": 2,\n "id": 10000000000000001\n}'
      );
    });

    it('should not throw for non-serializable string values', () => {
      expect(displayJsonValue(field)('{"invalid": "json').text).toBe('{"invalid": "json');
    });

    it('should stringify non-string values', () => {
      expect(displayJsonValue(field)(42).text).toBe('42');
    });

    it('should use the underlying field.display method to format values and return numeric values', () => {
      field.display = (val: unknown) => ({ text: `**${val}**`, numeric: Number(val), suffix: 'ms' });
      expect(displayJsonValue(field)(42).text).toBe('**42**ms');
      expect(displayJsonValue(field)(42).numeric).toBe(42);
    });

    it('should not mangle objects into [object Object]', () => {
      expect(displayJsonValue(field)({ a: 1, b: 2 }).text).toBe('{\n "a": 1,\n "b": 2\n}');
    });

    it('should render arrays as JSON', () => {
      expect(displayJsonValue(field)([1, 2, 3]).text).toBe('[\n 1,\n 2,\n 3\n]');
    });

    it.each([false, true])('uses formatted text for circular values (array: %s)', (asArray) => {
      const value: { name: string; frame?: unknown } = { name: 'nested' };
      value.frame = value;
      field.display = getRawDisplayProcessor();

      expect(displayJsonValue(field)(asArray ? [value] : value).text).toBe(
        asArray ? '[{"name":"nested"}]' : '{"name":"nested"}'
      );
    });
  });

  describe('applySort', () => {
    it('returns the same records if no sort columns are provided', () => {
      const frame = createDataFrame({
        fields: [
          { name: 'time', values: [1, 2, 1] },
          { name: 'value', values: [30, 20, 10] },
        ],
      });
      const frameToRecords = compileFrameToRecords(frame.fields.map(getDisplayName));
      const sorted = applySort(frameToRecords(frame), frame.fields, [], getColumnTypes(frame.fields), false);
      expect(sorted).toMatchObject([
        { time: 1, value: 30 },
        { time: 2, value: 20 },
        { time: 1, value: 10 },
      ]);
    });

    it('sorts the records by the sort columns', () => {
      const frame = createDataFrame({
        fields: [
          { name: 'time', values: [1, 1, 2, 2] },
          { name: 'value', values: [10, 20, 30, 40] },
          { name: 'value2', values: [40, 20, 40, 30] },
        ],
      });
      const sortColumns: SortColumn[] = [
        { columnKey: 'time', direction: 'ASC' },
        { columnKey: 'value2', direction: 'DESC' },
      ];
      const frameToRecords = compileFrameToRecords(frame.fields.map(getDisplayName));
      const sorted = applySort(frameToRecords(frame), frame.fields, sortColumns, getColumnTypes(frame.fields), false);
      expect(sorted).toMatchObject([
        { time: 1, value: 10, value2: 40 },
        { time: 1, value: 20, value2: 20 },
        { time: 2, value: 30, value2: 40 },
        { time: 2, value: 40, value2: 30 },
      ]);
    });

    it('does not mutate the original records', () => {
      const frame = createDataFrame({
        fields: [
          { name: 'time', values: [1, 3, 2] },
          { name: 'value', values: [10, 20, 30] },
        ],
      });
      const frameToRecords = compileFrameToRecords(frame.fields.map(getDisplayName));
      const rows = frameToRecords(frame);
      const sortColumns: SortColumn[] = [{ columnKey: 'time', direction: 'ASC' }];
      const sorted = applySort(rows, frame.fields, sortColumns, getColumnTypes(frame.fields), false);
      expect(rows).toMatchObject([
        { time: 1, value: 10 },
        { time: 3, value: 20 },
        { time: 2, value: 30 },
      ]);
      expect(sorted).toMatchObject([
        { time: 1, value: 10 },
        { time: 2, value: 30 },
        { time: 3, value: 20 },
      ]);
    });

    it('handles nested frames', () => {
      const frame = createDataFrame({
        fields: [
          { name: 'time', values: [1, 1, 2] },
          { name: 'value', values: [30, 20, 10] },
          {
            name: 'nested',
            type: FieldType.nestedFrames,
            values: [
              [createDataFrame({ fields: [{ name: 'value2', values: [10, 30] }] })],
              [createDataFrame({ fields: [{ name: 'value2', values: [20, 40] }] })],
              [createDataFrame({ fields: [{ name: 'value2', values: [40, 30] }] })],
            ],
          },
        ],
      });
      const frameToRecords = compileFrameToRecords(frame.fields.map(getDisplayName), 'nested');
      const sorted = applySort(
        frameToRecords(frame),
        frame.fields,
        [
          { columnKey: 'value2', direction: 'DESC' },
          { columnKey: 'value', direction: 'ASC' },
        ],
        getColumnTypes(frame.fields),
        true
      );

      // the sort method won't sort the values in the nested data frame's "fields" here. useNestedRows calls applySort on the nested rows.
      expect(sorted).toMatchObject([
        { __depth: 0, __index: 2, time: 2, value: 10 },
        { __depth: 1, __index: 2 },
        { __depth: 0, __index: 1, time: 1, value: 20 },
        { __depth: 1, __index: 1 },
        { __depth: 0, __index: 0, time: 1, value: 30 },
        { __depth: 1, __index: 0 },
      ]);
    });

    it('sorts by nanos', () => {
      const frame = createDataFrame({
        fields: [
          { name: 'time', values: [1, 1, 2], nanos: [100, 99, 0] },
          { name: 'value', values: [10, 20, 30] },
        ],
      });

      const sortColumns: SortColumn[] = [{ columnKey: 'time', direction: 'ASC' }];

      const frameToRecords = compileFrameToRecords(frame.fields.map(getDisplayName));
      const sorted = applySort(frameToRecords(frame), frame.fields, sortColumns, getColumnTypes(frame.fields), false);

      expect(sorted).toMatchObject([
        { time: 1, value: 20 },
        { time: 1, value: 10 },
        { time: 2, value: 30 },
      ]);
    });
  });

  describe('calculateFooterHeight', () => {
    it('should return 0 if no footer is present', () => {
      const frame = createDataFrame({
        fields: [
          { name: 'time', values: [1, 1, 2], nanos: [100, 99, 0] },
          { name: 'value', values: [10, 20, 30] },
        ],
      });

      expect(calculateFooterHeight(frame.fields)).toBe(0);
    });

    it('should return the height in pixels for the max reducers on a given field', () => {
      const frame = createDataFrame({
        fields: [
          {
            name: 'time',
            values: [1, 1, 2],
            nanos: [100, 99, 0],
            config: { custom: { footer: { reducers: ['min', 'max', 'count'] } } },
          },
          { name: 'value', values: [10, 20, 30], config: { custom: { footer: { reducers: ['min'] } } } },
        ],
      });

      expect(calculateFooterHeight(frame.fields)).toBe(78); // 3 reducers * 22px line height + 12px padding
    });
  });

  describe('getDisplayName', () => {
    it('should return the display name if set', () => {
      const field: Field = {
        name: 'test',
        type: FieldType.string,
        config: {},
        state: { displayName: 'Test Display Name' },
        values: [],
      };
      expect(getDisplayName(field)).toBe('Test Display Name');
    });

    it('should return the field name if no display name is set', () => {
      const field: Field = {
        name: 'test',
        type: FieldType.string,
        state: {},
        config: {},
        values: [],
      };
      expect(getDisplayName(field)).toBe('test');
    });
  });

  describe('predicateByName', () => {
    it('should return true for matching field names', () => {
      const field: Field = { name: 'test', type: FieldType.string, config: {}, values: [] };
      const predicate = predicateByName('test');
      expect(predicate(field)).toBe(true);
    });

    it('should return true for a matching display name', () => {
      const field: Field = {
        name: 'test',
        type: FieldType.string,
        config: {},
        state: { displayName: 'Test Display Name' },
        values: [],
      };
      const predicate = predicateByName('Test Display Name');
      expect(predicate(field)).toBe(true);
    });

    it('should return false for non-matching field names', () => {
      const field: Field = { name: 'test', type: FieldType.string, config: {}, values: [] };
      const predicate = predicateByName('other');
      expect(predicate(field)).toBe(false);
    });
  });

  describe('orderFieldsByDisplayNames', () => {
    const fieldA: Field = { name: 'A', type: FieldType.string, config: {}, values: [] };
    const fieldB: Field = { name: 'B', type: FieldType.string, config: {}, values: [] };
    const fieldC: Field = { name: 'C', type: FieldType.string, config: {}, values: [] };
    const fields = [fieldA, fieldB, fieldC];

    it('returns fields unchanged when order is undefined', () => {
      expect(orderFieldsByDisplayNames(fields)).toBe(fields);
    });

    it('returns fields unchanged when order is empty', () => {
      expect(orderFieldsByDisplayNames(fields, [])).toBe(fields);
    });

    it('reorders fields to match the given display names', () => {
      expect(orderFieldsByDisplayNames(fields, ['C', 'A', 'B'])).toEqual([fieldC, fieldA, fieldB]);
    });

    it('appends fields missing from order, preserving their original relative order', () => {
      expect(orderFieldsByDisplayNames(fields, ['B'])).toEqual([fieldB, fieldA, fieldC]);
    });

    it('ignores names in order that do not match any field', () => {
      expect(orderFieldsByDisplayNames(fields, ['D', 'C'])).toEqual([fieldC, fieldA, fieldB]);
    });
  });

  describe('filterFieldsByHiddenColumns', () => {
    const fieldA: Field = { name: 'A', type: FieldType.string, config: {}, values: [] };
    const fieldB: Field = { name: 'B', type: FieldType.string, config: {}, values: [] };
    const fieldC: Field = { name: 'C', type: FieldType.string, config: {}, values: [] };
    const fields = [fieldA, fieldB, fieldC];

    it('returns fields unchanged when hiddenColumns is undefined', () => {
      expect(filterFieldsByHiddenColumns(fields)).toBe(fields);
    });

    it('returns fields unchanged when hiddenColumns is empty', () => {
      expect(filterFieldsByHiddenColumns(fields, new Set())).toBe(fields);
    });

    it('filters out fields whose display name is hidden', () => {
      expect(filterFieldsByHiddenColumns(fields, new Set(['B']))).toEqual([fieldA, fieldC]);
    });
  });

  describe('parseStyleJson', () => {
    it('parses the contents of the styleField for this row and returns a style object', () => {
      expect(parseStyleJson('{"color":"red"}')).toEqual({ color: 'red' });
    });

    it.each([
      { type: 'number', value: 12345 },
      { type: 'boolean', value: true },
      { type: 'null', value: null },
      { type: 'undefined', value: undefined },
      { type: 'object', value: { color: 'red' } },
      { type: 'array', value: ['not', 'a', 'string'] },
    ])('returns void if input is a $type', ({ value }) => {
      expect(parseStyleJson(value)).toBeUndefined();
    });

    it.each([
      { type: 'array', value: '["not","an","object"]' },
      { type: 'string', value: '"just a string"' },
      { type: 'number', value: '12345' },
      { type: 'boolean', value: 'true' },
      { type: 'null', value: 'null' },
    ])('returns void and does not throw if the parsed JSON is a $type', ({ value }) => {
      expect(parseStyleJson(value)).toBeUndefined();
    });

    it('returns void and does not throw if this is invalid JSON (but it does console.error)', () => {
      jest.spyOn(console, 'error').mockImplementation();
      expect(parseStyleJson('{"mal": "formed}')).toBeUndefined();
      expect(console.error).toHaveBeenCalled();
    });

    it('only calls console.error once for a given malformed style', () => {
      jest.spyOn(console, 'error').mockImplementation();
      for (let i = 0; i < 100; i++) {
        parseStyleJson('{"mal": "formed-in-a-new-way}');
      }
      expect(console.error).toHaveBeenCalledTimes(1);
    });

    it('returns an object with invalid style properties, because we do not validate the style properties', () => {
      expect(parseStyleJson('{"notARealStyle": "someValue"}')).toEqual({ notARealStyle: 'someValue' });
    });
  });

  describe('prepareSparklineValue', () => {
    it('should return an array of numbers when given an array of numbers', () => {
      expect(
        prepareSparklineValue([1, 2, 3, 4, 5], {
          name: 'test',
          type: FieldType.number,
          values: [1, 2, 3, 4, 5],
          config: {},
        })
      ).toEqual({
        y: {
          name: `test-sparkline`,
          type: FieldType.number,
          values: [1, 2, 3, 4, 5],
          config: {},
        },
      });
    });

    it('should parse the x and y values from a dataframe', () => {
      const frame = createDataFrame({
        fields: [
          { name: 'x', type: FieldType.time, values: [0, 1000, 2000, 3000, 4000] },
          { name: 'y', type: FieldType.number, values: [10, 20, 30, 40, 50] },
        ],
      });
      expect(
        prepareSparklineValue(frame, {
          name: 'test',
          type: FieldType.frame,
          values: [frame],
          config: {},
        })
      ).toEqual({
        x: {
          name: 'x',
          type: FieldType.time,
          values: [0, 1000, 2000, 3000, 4000],
          config: {},
        },
        y: {
          name: 'y',
          type: FieldType.number,
          values: [10, 20, 30, 40, 50],
          config: {},
        },
      });
    });

    it('should return undefined for non-array and non-dataframe values', () => {
      expect(
        prepareSparklineValue('not an array or dataframe', {
          name: 'test',
          type: FieldType.string,
          values: ['a', 'b', 'c'],
          config: {},
        })
      ).toBeUndefined();
    });
  });

  describe('getSparklineRangeForScope', () => {
    const sparkline = (values: number[]) =>
      createDataFrame({
        fields: [
          { name: 'time', type: FieldType.time, values: values.map((_, i) => i * 1000) },
          { name: 'value', type: FieldType.number, values },
        ],
      });

    const trendField = (name: string, values: unknown[]): Field => ({
      name,
      type: FieldType.frame,
      config: { custom: { cellOptions: { type: TableCellDisplayMode.Sparkline } } },
      values,
    });

    // row 0: a is 0..10, b is 100..200. row 1: a is 20..30, b is 1000..2000
    const a = trendField('a', [sparkline([0, 10]), sparkline([20, 30])]);
    const b = trendField('b', [sparkline([100, 200]), sparkline([1000, 2000])]);
    const label: Field = { name: 'label', type: FieldType.string, config: {}, values: ['x', 'y'] };
    const frame = createDataFrame({ fields: [label, a, b] });

    it('cell has no shared range', () => {
      expect(getSparklineRangeForScope('cell', a, frame, 0)).toBeUndefined();
    });

    it('column shares the range of the column only', () => {
      expect(getSparklineRangeForScope('column', a, frame, 0)).toEqual({ min: 0, max: 30, delta: 30 });
    });

    it('row shares the range of every sparkline column in that row', () => {
      expect(getSparklineRangeForScope('row', a, frame, 0)).toEqual({ min: 0, max: 200, delta: 200 });
      expect(getSparklineRangeForScope('row', a, frame, 1)).toEqual({ min: 20, max: 2000, delta: 1980 });
    });

    it('table shares the range of every sparkline column and row', () => {
      expect(getSparklineRangeForScope('table', a, frame, 0)).toEqual({ min: 0, max: 2000, delta: 2000 });
    });

    it('row and table need a frame', () => {
      expect(getSparklineRangeForScope('row', a, undefined, 0)).toBeUndefined();
      expect(getSparklineRangeForScope('table', a, undefined, 0)).toBeUndefined();
    });

    it('ignores sparkline fields hidden from the visualization', () => {
      const hidden: Field = {
        ...trendField('hidden', [sparkline([-500, 5000]), sparkline([-500, 5000])]),
        config: {
          custom: { cellOptions: { type: TableCellDisplayMode.Sparkline }, hideFrom: { viz: true } },
        },
      };
      const withHidden = createDataFrame({ fields: [label, a, b, hidden] });
      expect(getSparklineRangeForScope('row', a, withHidden, 0)).toEqual({ min: 0, max: 200, delta: 200 });
      expect(getSparklineRangeForScope('table', a, withHidden, 0)).toEqual({ min: 0, max: 2000, delta: 2000 });
    });

    it('table range follows the frame when its fields change', () => {
      const one = createDataFrame({ fields: [label, trendField('a', [sparkline([0, 10]), sparkline([20, 30])])] });
      expect(getSparklineRangeForScope('table', one.fields[1], one, 0)).toEqual({ min: 0, max: 30, delta: 30 });
      one.fields[1] = trendField('a', [sparkline([0, 10]), sparkline([20, 300])]);
      expect(getSparklineRangeForScope('table', one.fields[1], one, 0)).toEqual({ min: 0, max: 300, delta: 300 });
    });
  });

  describe('getSparklineColumnRange', () => {
    const sparkline = (values: Array<number | null>, config: Field['config'] = {}) =>
      createDataFrame({
        fields: [
          { name: 'time', type: FieldType.time, values: values.map((_, i) => i * 1000) },
          { name: 'value', type: FieldType.number, values, config },
        ],
      });

    const trendField = (values: unknown[]): Field => ({ name: 'trend', type: FieldType.frame, config: {}, values });

    it('combines the sparklines of every row into one range', () => {
      const field = trendField([sparkline([0, 5, 10]), sparkline([100, 150, 200])]);

      expect(getSparklineColumnRange(field)).toEqual({ min: 0, max: 200, delta: 200 });
    });

    it.each([
      {
        desc: 'a nested min on one row lowers the shared min',
        values: [sparkline([0, 10], { min: -50 }), sparkline([100, 200])],
        expected: { min: -50, max: 200, delta: 250 },
      },
      {
        desc: 'a nested max on one row raises the shared max',
        values: [sparkline([0, 10]), sparkline([100, 200], { max: 500 })],
        expected: { min: 0, max: 500, delta: 500 },
      },
      {
        desc: 'a nested max on an empty row raises the shared max',
        values: [sparkline([0, 10]), sparkline([], { max: 500 })],
        expected: { min: 0, max: 500, delta: 500 },
      },
    ])('$desc', ({ values, expected }) => {
      expect(getSparklineColumnRange(trendField(values))).toEqual(expected);
    });

    it('skips non-finite values', () => {
      const field = trendField([sparkline([0, Infinity, NaN]), sparkline([-Infinity, 200])]);

      expect(getSparklineColumnRange(field)).toEqual({ min: 0, max: 200, delta: 200 });
    });

    it('ignores rows that do not draw a sparkline', () => {
      const withoutNumberField = createDataFrame({
        fields: [
          { name: 'time', type: FieldType.time, values: [0, 1000] },
          { name: 'label', type: FieldType.string, values: ['a', 'b'] },
        ],
      });
      const field = trendField([
        undefined,
        createDataFrame({ fields: [] }),
        withoutNumberField,
        sparkline([]),
        sparkline([3, 7]),
      ]);

      expect(getSparklineColumnRange(field)).toEqual({ min: 3, max: 7, delta: 4 });
    });

    it('returns undefined when no row has a number to scale to', () => {
      const field = trendField([sparkline([null, null]), undefined]);

      expect(getSparklineColumnRange(field)).toBeUndefined();
    });

    it('recalculates the range when the column gets new values', () => {
      const field = trendField([sparkline([0, 10])]);
      expect(getSparklineColumnRange(field)).toEqual({ min: 0, max: 10, delta: 10 });

      field.values = [sparkline([100, 200])];

      expect(getSparklineColumnRange(field)).toEqual({ min: 100, max: 200, delta: 100 });
    });

    it.each([
      { desc: 'nested min and max', values: [0, 10], config: { min: -5, max: 50 }, expected: { min: -5, max: 50 } },
      { desc: 'nested min only', values: [0, 10], config: { min: -5 }, expected: { min: -5, max: 10 } },
      { desc: 'nested max only', values: [0, 10], config: { max: 50 }, expected: { min: 0, max: 50 } },
      {
        desc: 'non-finite values',
        values: [5, NaN, Infinity, -Infinity, 10],
        config: {},
        expected: { min: 5, max: 10 },
      },
      { desc: 'nulls', values: [null, 5, null, 10], config: {}, expected: { min: 5, max: 10 } },
      {
        desc: 'nulls with null value mode Null',
        values: [null, 5, 10],
        config: { nullValueMode: NullValueMode.Null },
        expected: { min: 5, max: 10 },
      },
      {
        desc: 'nulls with null value mode AsZero',
        values: [null, -10, -5],
        config: { nullValueMode: NullValueMode.AsZero },
        expected: { min: -10, max: 0 },
      },
      {
        desc: 'non-finite values with null value mode AsZero',
        values: [NaN, Infinity, 5, 10],
        config: { nullValueMode: NullValueMode.AsZero },
        expected: { min: 0, max: 10 },
      },
    ])('scales a single row with $desc like the row on its own', ({ values, config, expected }) => {
      const field = trendField([sparkline(values, config)]);

      expect(getSparklineColumnRange(field)).toEqual({ ...expected, delta: expected.max - expected.min });
    });

    it('takes a nested bound from a row that has no values to scale to', () => {
      const field = trendField([sparkline([null, null], { max: 50 }), sparkline([5])]);

      expect(getSparklineColumnRange(field)).toEqual({ min: 5, max: 50, delta: 45 });
    });

    it('does not read the values of a row with both a nested min and max', () => {
      const frame = sparkline([0, 10], { min: -5, max: 50 });
      const readIndexes: PropertyKey[] = [];
      frame.fields[1].values = new Proxy(frame.fields[1].values, {
        get: (target, prop, receiver) => {
          if (prop !== 'length') {
            readIndexes.push(prop);
          }
          return Reflect.get(target, prop, receiver);
        },
      });

      expect(getSparklineColumnRange(trendField([frame]))).toEqual({ min: -5, max: 50, delta: 55 });
      expect(readIndexes).toEqual([]);
    });
  });

  describe('buildInspectValue', () => {
    it.each([
      {
        name: 'object',
        value: '{"region":"eu","count":3}',
        enabled: true,
        mode: TableCellInspectorMode.code,
      },
      {
        name: 'array with surrounding whitespace',
        value: '  [1,2] \n',
        enabled: true,
        mode: TableCellInspectorMode.code,
      },
      {
        name: 'disabled detection',
        value: '{"count":3}',
        enabled: false,
        mode: TableCellInspectorMode.text,
      },
      {
        name: 'invalid object',
        value: '{not JSON}',
        enabled: true,
        mode: TableCellInspectorMode.text,
      },
      { name: 'invalid array', value: '[1,]', enabled: true, mode: TableCellInspectorMode.text },
      { name: 'scalar', value: '42', enabled: true, mode: TableCellInspectorMode.text },
      { name: 'null cell', value: null, enabled: true, mode: TableCellInspectorMode.text },
      { name: 'ordinary text', value: ' text ', enabled: true, mode: TableCellInspectorMode.text },
    ])('auto-detects JSON for inspection: $name', ({ value, enabled, mode }) => {
      const field: Field = { name: 'value', type: FieldType.string, values: [null, value], config: {} };
      // The value travels untouched; only the mode tells the inspector which tab to open.
      expect(buildInspectValue(value, field, enabled)).toEqual([value, mode]);
    });

    const numberFieldWithNulls: Field = {
      name: 'numbers-with-nulls',
      type: FieldType.number,
      values: [0, 1, 2, null, NaN],
      config: {},
    };
    const stringField: Field = {
      name: 'string',
      type: FieldType.string,
      values: ['foo', 'bar', 'baz', null],
      config: {},
    };
    const jsonStringField: Field = {
      ...stringField,
      values: ['{"valid": "json"}', '{"invalid": "json', null, '{"another": "one"}'],
      config: { custom: { cellOptions: { type: TableCellDisplayMode.JSONView } } },
    };
    const booleanField: Field = {
      name: 'boolean-field',
      type: FieldType.boolean,
      values: [true, false, true],
      config: {},
    };
    const sparklineField: Field = {
      name: 'sparkline-field',
      type: FieldType.frame,
      values: [
        createDataFrame({
          fields: [
            { name: 'x', type: FieldType.time, values: [0, 1000, 2000] },
            { name: 'y', type: FieldType.number, values: [10, 20, 30] },
          ],
        }),
      ],
      config: {},
    };
    const sparklineFieldNoX: Field = {
      name: 'sparkline-field-no-x',
      type: FieldType.other,
      values: [[2, 4, 6, 8, 10]],
      config: {
        custom: { cellOptions: { type: TableCellDisplayMode.Sparkline } },
      },
    };
    const arrayField: Field = {
      name: 'array-field',
      type: FieldType.other,
      values: [
        ['foo', 'bar', 'baz'],
        ['one', 'two', 'three'],
      ],
      config: {},
    };
    const objectField: Field = {
      name: 'array-field',
      type: FieldType.other,
      values: [
        { foo: true, b: 'baz' },
        { foo: false, b: 'qux' },
      ],
      config: {},
    };
    const geoField: Field = {
      name: 'geo-field',
      type: FieldType.geo,
      values: [new Point([0, -74.1])],
      config: {},
    };
    const geoFieldInvalid: Field = {
      name: 'geo-field',
      type: FieldType.geo,
      values: ['6y4h9b'],
      config: {},
    };

    it.each([
      { name: 'numbers', valueIdx: 0, field: numberFieldWithNulls, mode: TableCellInspectorMode.text },
      { name: 'string', valueIdx: 0, field: stringField, mode: TableCellInspectorMode.text },
      { name: 'string w/ JSON', valueIdx: 0, field: jsonStringField, mode: TableCellInspectorMode.code },
      {
        name: 'string w/ JSON (invalid JSON)',
        valueIdx: 1,
        field: jsonStringField,
        mode: TableCellInspectorMode.code,
      },
      { name: 'boolean', valueIdx: 0, field: booleanField, mode: TableCellInspectorMode.text },
      { name: 'NaN', valueIdx: 4, field: numberFieldWithNulls, mode: TableCellInspectorMode.text },
      { name: 'null', valueIdx: 3, field: numberFieldWithNulls, mode: TableCellInspectorMode.text },
      { name: 'null w/ JSON', valueIdx: 2, field: jsonStringField, mode: TableCellInspectorMode.code },
      { name: 'undefined', valueIdx: 6, field: numberFieldWithNulls, mode: TableCellInspectorMode.text },
      { name: 'sparkline', valueIdx: 0, field: sparklineField, mode: TableCellInspectorMode.code },
      { name: 'sparkline (no x)', valueIdx: 0, field: sparklineFieldNoX, mode: TableCellInspectorMode.code },
      { name: 'array', valueIdx: 0, field: arrayField, mode: TableCellInspectorMode.code },
      { name: 'object', valueIdx: 0, field: objectField, mode: TableCellInspectorMode.code },
      { name: 'geo', valueIdx: 0, field: geoField, mode: TableCellInspectorMode.code },
      { name: 'invalid geo', valueIdx: 0, field: geoFieldInvalid, mode: TableCellInspectorMode.text },
    ])('returns the raw value and initial mode for $name', ({ field, valueIdx = 0, mode }) => {
      const value = field.values[valueIdx];
      const [inspectValue, inspectMode] = buildInspectValue(value, field);
      expect(inspectValue).toBe(value);
      expect(inspectMode).toBe(mode);
    });
  });
});

describe('makeStripedRowClass', () => {
  const flatRows = (count: number): TableRow[] => Array.from({ length: count }, (_, i) => ({ __index: i, __depth: 0 }));

  it('stripes every other row of a flat table, starting from the second', () => {
    const rows = flatRows(5);
    const rowClass = makeStripedRowClass(rows);

    expect(rows.map(rowClass)).toEqual([undefined, STRIPED_ROW_CLASS, undefined, STRIPED_ROW_CLASS, undefined]);
  });

  // A nested table interleaves a container row after each parent that has nested data, in one
  // grid. Counting every row - as react-data-grid's own `rdg-row-odd` does - put the parity on the
  // containers and left every parent row unstriped.
  it('counts only the parent rows of a nested table, skipping the containers', () => {
    const rows: TableRow[] = [
      { __index: 0, __depth: 0 },
      { __index: 0, __depth: 1 },
      { __index: 1, __depth: 0 },
      { __index: 1, __depth: 1 },
      { __index: 2, __depth: 0 },
      { __index: 2, __depth: 1 },
    ];
    const rowClass = makeStripedRowClass(rows);

    expect(rows.map(rowClass)).toEqual([
      undefined,
      NESTED_ROW_CLASS,
      STRIPED_ROW_CLASS,
      NESTED_ROW_CLASS,
      undefined,
      NESTED_ROW_CLASS,
    ]);
  });

  // Only rows with nested data get a container row, so the interleaving isn't regular and the
  // parity can't be derived from the grid's own row index arithmetic either.
  it('keeps the rhythm when only some parents have a container row', () => {
    const rows: TableRow[] = [
      { __index: 0, __depth: 0 },
      { __index: 0, __depth: 1 },
      { __index: 1, __depth: 0 },
      { __index: 2, __depth: 0 },
      { __index: 2, __depth: 1 },
    ];
    const rowClass = makeStripedRowClass(rows);

    expect(rows.filter((r) => r.__depth === 0).map(rowClass)).toEqual([undefined, STRIPED_ROW_CLASS, undefined]);
  });
});
