import {
  createTheme,
  type Field,
  FieldType,
  getDisplayProcessor,
  type LinkModel,
  MappingType,
  type ValueMapping,
} from '@grafana/data';

import { TableCellDisplayMode } from '../types';

import { buildCellHeightMeasurers } from './cellHeightMeasurers';
import { computeContentAwareColWidths, getPillMetrics, getRowHeight, getTypographyContext } from './utils';

describe('buildCellHeightMeasurers', () => {
  const theme = createTheme();
  const ctx = {
    fontFamily: 'sans-serif',
    letterSpacing: 0.15,
    ctx: {} as CanvasRenderingContext2D,
    measureHeight: jest.fn(() => 2),
    estimateHeight: jest.fn(() => 2),
    measureWidth: (text: string) => text.length * 8,
    avgCharWidth: 7,
    numericCharWidth: 7,
    monoCharWidth: 7,
  };

  it('sets up text height measurers for each text column if wrapping is on', () => {
    const fields: Field[] = [
      { name: 'Name', type: FieldType.string, values: [], config: { custom: { wrapText: true } } },
      {
        name: 'Address',
        type: FieldType.string,
        values: [],
        config: { custom: { wrapText: true } },
      },
    ];
    const measurers = buildCellHeightMeasurers(fields, ctx, theme);
    expect(measurers![0].measure).toEqual(expect.any(Function));
    expect(measurers![0].fieldIdxs).toEqual([0, 1]);
  });

  it('does not return the index of columns which are not wrapped', () => {
    const fields: Field[] = [
      { name: 'Name', type: FieldType.string, values: [], config: { custom: {} } },
      {
        name: 'Address',
        type: FieldType.string,
        values: [],
        config: { custom: { wrapText: true } },
      },
    ];

    const measurers = buildCellHeightMeasurers(fields, ctx, theme);
    expect(measurers![0].fieldIdxs).toEqual([1]);
  });

  it('sets up line counting for pills if present and wrapping is on', () => {
    const fields: Field[] = [
      {
        name: 'Tags',
        type: FieldType.string,
        values: ['tag1,tag2', 'tag3', '["tag4","tag5","tag6"]'],
        config: { custom: { wrapText: true, cellOptions: { type: TableCellDisplayMode.Pill } } },
      },
    ];
    const measurers = buildCellHeightMeasurers(fields, ctx, theme);
    // pills are measured precisely (the cheap estimate was removed because it mis-ranked columns)
    expect(measurers![0].measure).toEqual(expect.any(Function));
    expect(measurers![0].measure('tag1,tag2', 100, fields[0], 0, 22)).toEqual(expect.any(Number));
    expect(measurers![0].fieldIdxs).toEqual([0]);
    expect(measurers![0].rawValue).toBe(true);
  });

  it('measures a Pill option on a number field as text, matching the AutoCell fallback', () => {
    const fields: Field[] = [
      {
        name: 'Level',
        type: FieldType.number,
        values: [1, 2],
        config: { custom: { wrapText: true, cellOptions: { type: TableCellDisplayMode.Pill } } },
      },
    ];
    const measurers = buildCellHeightMeasurers(fields, ctx, theme);
    // The Auto measurer carries the cheap estimate; the pill measurer does not.
    expect(measurers).toHaveLength(1);
    expect(measurers![0].estimate).toEqual(expect.any(Function));
    expect(measurers![0].fieldIdxs).toEqual([0]);
    expect(measurers![0].rawValue).toBeUndefined();
  });

  it('measures an other Pill column as pills regardless of values, as nested frames may differ on arrays', () => {
    // Nested measurers come from the first frame, so a value-based check (e.g. for arrays)
    // would not hold for later frames; only the pill measurer covers the column.
    for (const values of [[{ a: 1 }], [['tag1', 'tag2']]]) {
      const field: Field = {
        name: 'Tags',
        type: FieldType.other,
        values,
        config: { custom: { wrapText: true, cellOptions: { type: TableCellDisplayMode.Pill } } },
      };
      const measurers = buildCellHeightMeasurers([field], ctx, theme)!;
      expect(measurers).toHaveLength(1);
      expect(measurers[0].rawValue).toBe(true);
      expect(measurers[0].fieldIdxs).toEqual([0]);
    }
  });

  it.each([
    [false, 22, 48],
    [true, 24, 52],
  ])('measures pill height with visual refresh %s', (visualDesignRefresh, singleHeight, wrappedHeight) => {
    const pillTheme = createTheme();
    pillTheme.flags.visualDesignRefresh = visualDesignRefresh;
    expect(getPillMetrics(pillTheme).fontSize).toBe(12);
    const field: Field = {
      name: 'Tags',
      type: FieldType.string,
      values: ['tag1', 'tag1,tag2'],
      config: { custom: { wrapText: true, cellOptions: { type: TableCellDisplayMode.Pill } } },
    };
    const measurers = buildCellHeightMeasurers([field], ctx, pillTheme)!;
    expect(measurers[0].measure('tag1', 1000, field, 0, 22)).toBe(singleHeight);
    expect(measurers[0].measure('tag1,tag2', 1, field, 1, 22)).toBe(wrappedHeight);
  });

  it('uses theme tag typography for refreshed pill measurements', () => {
    const pillTheme = createTheme();
    pillTheme.flags.visualDesignRefresh = true;
    pillTheme.typography.size.sm = '16px';
    expect(getPillMetrics(pillTheme)).toEqual({ fontSize: 16, height: 30, spacing: 16, gap: 4 });
  });

  it.each([
    // 'a', 'b', 'c' pills (1px text + 12 spacing, 4 gap) fit one 50px line: 22 + 12 padding, clamped to 36.
    { name: 'raw tokens without mappings', mappings: [], expected: 36 },
    // Mapped labels (22, 25, 27px text + 12 spacing) each need their own 50px line: 3 * 22 + 2 * 4 + 12 padding.
    {
      name: 'mapped labels with value mappings',
      mappings: [
        {
          type: MappingType.ValueToText,
          options: {
            a: { text: 'Production API service' },
            b: { text: 'Staging background worker' },
            c: { text: 'Customer analytics pipeline' },
          },
        } satisfies ValueMapping,
      ],
      expected: 86,
    },
  ])('sizes wrapped pill rows from the $name', ({ mappings, expected }) => {
    const field: Field = {
      name: 'Service',
      type: FieldType.string,
      values: ['a,b,c'],
      config: { mappings, custom: { wrapText: true, cellOptions: { type: TableCellDisplayMode.Pill } } },
    };
    field.display = getDisplayProcessor({ field, theme });
    const measurers = buildCellHeightMeasurers([field], ctx, theme);

    expect(getRowHeight([field], { __index: 0, __depth: 0, Service: 'a,b,c' }, [50], 36, measurers)).toBe(expected);
  });

  it('sets up line counting for datalinks if present and wrapping is on', () => {
    const fields: Field[] = [
      {
        name: 'Links',
        type: FieldType.string,
        values: ['http://example.com/1', 'http://example.com/2'],
        config: { custom: { wrapText: true, cellOptions: { type: TableCellDisplayMode.DataLinks } } },
        getLinks: jest.fn((): LinkModel[] => [
          { title: 'Link 1', href: 'http://example.com/1', target: '_blank', origin: { datasourceUid: 'test' } },
          { title: 'Link 2', href: 'http://example.com/2', target: '_self', origin: { datasourceUid: 'test' } },
        ]),
      },
    ];
    const measurers = buildCellHeightMeasurers(fields, ctx, theme);
    expect(measurers![0].measure).toEqual(expect.any(Function));
    expect(measurers![0].measure('http://example.com/1', 100, fields[0], 0, 22)).toEqual(expect.any(Number));
    expect(measurers![0].fieldIdxs).toEqual([0]);
  });

  it('enables text counting for Time fields rendered by AutoCellRenderer', () => {
    const fields: Field[] = [
      { name: 'Name', type: FieldType.string, values: [], config: { custom: {} } },
      {
        name: 'Time',
        type: FieldType.time,
        values: [],
        config: { custom: { wrapText: true } },
        display: (v) => ({ text: '2024-03-26 14:30:00', numeric: v as number, color: undefined, title: undefined }),
      },
    ];

    const measurers = buildCellHeightMeasurers(fields, ctx, theme);
    // Time fields use AutoCellRenderer (same as string fields) and can produce long formatted strings
    expect(measurers).toBeDefined();
    expect(measurers![0].fieldIdxs).toEqual([1]);
  });

  it('enables text counting for Number fields rendered by AutoCellRenderer', () => {
    const fields: Field[] = [
      {
        name: 'Value',
        type: FieldType.number,
        values: [],
        config: { custom: { wrapText: true } },
        display: (v) => ({ text: String(v), numeric: v as number, color: undefined, title: undefined }),
      },
    ];

    const measurers = buildCellHeightMeasurers(fields, ctx, theme);
    expect(measurers).toBeDefined();
    expect(measurers![0].fieldIdxs).toEqual([0]);
  });

  it('does not enable text counting for non-AutoCellRenderer fields like Gauge', () => {
    const fields: Field[] = [
      { name: 'Name', type: FieldType.string, values: [], config: { custom: {} } },
      {
        name: 'Score',
        type: FieldType.number,
        values: [],
        config: { custom: { wrapText: true, cellOptions: { type: TableCellDisplayMode.Gauge } } },
      },
    ];

    const measurers = buildCellHeightMeasurers(fields, ctx, theme);
    // Gauge cells don't use AutoCellRenderer, so no measurer is set up
    expect(measurers).toBeUndefined();
  });

  it('returns an undefined if no columns are wrapped', () => {
    const fields: Field[] = [
      { name: 'Name', type: FieldType.string, values: [], config: { custom: {} } },
      { name: 'Age', type: FieldType.number, values: [], config: { custom: {} } },
    ];

    const measurers = buildCellHeightMeasurers(fields, ctx, theme);
    expect(measurers).toBeUndefined();
  });

  it('reuses the pill typography context between width and height measurement', () => {
    const theme = createTheme();
    const headerCtx = getTypographyContext(theme, {
      fontSize: theme.typography.fontSize,
      fontFamily: theme.typography.fontFamily,
      letterSpacing: 0.15,
      fontWeight: theme.typography.fontWeightMedium,
    });
    const field: Field = {
      name: 'Tags',
      type: FieldType.string,
      values: ['tag1,tag2'],
      config: { custom: { wrapText: true, cellOptions: { type: TableCellDisplayMode.Pill } } },
    };
    const createElement = jest.spyOn(document, 'createElement');

    try {
      computeContentAwareColWidths([field], 500, {
        typographyCtx: ctx,
        headerTypographyCtx: headerCtx,
        theme,
      });
      computeContentAwareColWidths([field], 600, {
        typographyCtx: ctx,
        headerTypographyCtx: headerCtx,
        theme,
      });
      const measurers = buildCellHeightMeasurers([field], ctx, theme);
      measurers![0].measure!('tag1,tag2', 500, field, 0, 20);

      expect(createElement.mock.calls.filter(([tagName]) => tagName === 'canvas')).toHaveLength(1);
    } finally {
      createElement.mockRestore();
    }
  });

  it('clamps by maxHeight if set', () => {
    const fields: Field[] = [
      {
        name: 'Tags',
        type: FieldType.string,
        values: ['tag1,tag2', 'tag3', '["tag4","tag5","tag6"]'],
        config: { custom: { wrapText: true, cellOptions: { type: TableCellDisplayMode.Pill } } },
      },
    ];
    const measurers = buildCellHeightMeasurers(fields, ctx, theme);
    expect(measurers![0].measure!(fields[0].values[2], 20, fields[0], 2, 100)).toBeGreaterThan(50);

    fields[0].config!.custom!.maxHeight = 50;
    const measurersWithMax = buildCellHeightMeasurers(fields, ctx, theme, 50);
    expect(measurersWithMax![0].measure!(fields[0].values[2], 20, fields[0], 2, 100)).toBe(50);
  });
});
