import { cache } from '@emotion/css';
import { act, renderHook } from '@testing-library/react';
import { createElement, useLayoutEffect } from 'react';

import { createDataFrame, createTheme, type Field, FieldType, ReducerID } from '@grafana/data';
import { type DataGridHandle } from '@grafana/react-data-grid';
import { TableCellDisplayMode } from '@grafana/schema';

import { TableFilterProvider, useTableFilters } from './TableFilterContext';
import { COLUMN, NESTED_TABLE_VERTICAL_PADDING, REFRESHED_NESTED_TABLE_VERTICAL_PADDING, TABLE } from './constants';
import {
  createNestedLayoutGetter,
  useFilteredRows,
  useNestedColWidths,
  useNotifyDisplayedRowIndices,
  usePaginatedRows,
  useSortedRows,
  useHeaderHeight,
  useRowHeight,
  useReducerEntries,
  useManagedSort,
  useNestedRows,
  useColWidths,
  useColumnWidthReset,
  useRowCompiler,
  useScrollShadows,
  useScrollbarWidth,
  useFlatRowHeight,
  useTextWrapFallback,
  useTypographyCtx,
  useHeaderTypographyCtx,
} from './hooks';
import { type TableRow, type TypographyCtx } from './types';
import {
  createTypographyContext,
  compileFrameToRecords,
  computeContentAwareColWidths,
  __resetTypographyContextCacheForTests,
} from './utils';

const emptyFilterResult = { filteredRows: [], crossFilterOrder: [], crossFilterRows: {}, crossFilterTailRows: [] };

describe('useScrollbarWidth', () => {
  it('measures the displaced width during layout without waiting for a timer or resize notification', () => {
    jest.useFakeTimers();
    try {
      let layoutFinished = false;
      const measurementPhases: boolean[] = [];
      const element = document.createElement('div');
      Object.defineProperties(element, {
        offsetWidth: { value: 500 },
        clientWidth: {
          get: () => {
            measurementPhases.push(layoutFinished);
            return 485;
          },
        },
      });
      const ref = { current: { element } as DataGridHandle };
      const { result, unmount } = renderHook(() => {
        const width = useScrollbarWidth(ref, 300);
        useLayoutEffect(() => {
          layoutFinished = true;
        }, []);
        return width;
      });

      expect(measurementPhases[0]).toBe(false);
      expect(result.current).toBe(15);
      unmount();
    } finally {
      jest.useRealTimers();
    }
  });
});

describe('TableNG hooks', () => {
  describe('oversized wrapped text', () => {
    const typographyCtx = createTypographyContext(14, 'sans-serif');
    const columnWidths = [300, 300, 300];
    const data = createDataFrame({
      fields: ['first', 'second', 'unaffected'].map((name) => ({
        name,
        type: FieldType.string,
        config: { custom: { wrapText: true } },
        values: [],
      })),
    });
    const fields = data.fields;

    it('returns a constant height without reading values when no fields wrap, including after refresh', () => {
      const frame = createDataFrame({
        fields: [{ name: 'message', type: FieldType.string, values: ['x'.repeat(28_000)] }],
      });
      const values = frame.fields[0].values;
      const readValues = jest.fn(() => values);
      Object.defineProperty(frame.fields[0], 'values', { get: readValues });
      const { result, rerender } = renderHook(
        ({ frame }) => {
          const wrapFallback = useTextWrapFallback(frame);
          return useFlatRowHeight({
            fields: frame.fields,
            columnWidths,
            defaultHeight: 34,
            typographyCtx,
            wrapFallback,
          });
        },
        { initialProps: { frame } }
      );

      expect(result.current).toBe(34);
      rerender({ frame: { ...frame } });
      expect(result.current).toBe(34);
      expect(readValues).not.toHaveBeenCalled();
    });

    it('calculates unwrapped nested height from the row count without visiting nested rows or values', () => {
      const frame = createDataFrame({
        fields: [{ name: 'message', type: FieldType.string, values: ['x'.repeat(28_000), 'short'] }],
      });
      const values = frame.fields[0].values;
      const readValues = jest.fn(() => values);
      Object.defineProperty(frame.fields[0], 'values', { get: readValues });
      const nestedRecords = [
        { __index: 0, __depth: 0, __parentIndex: 0 },
        { __index: 1, __depth: 0, __parentIndex: 0 },
      ];
      const firstRow = nestedRecords[0];
      const readRow = jest.fn(() => firstRow);
      Object.defineProperty(nestedRecords, '0', { get: readRow });
      const entry = {
        raw: [],
        final: nestedRecords,
        filterResult: emptyFilterResult,
      };
      const { result } = renderHook(() => {
        const wrapFallback = useTextWrapFallback(frame);
        const rowHeight = useRowHeight({
          fields: frame.fields,
          nestedFields: frame.fields,
          columnWidths,
          nestedColWidths: columnWidths,
          defaultHeight: 34,
          defaultNestedHeight: 34,
          typographyCtx,
          wrapFallback,
          nestedWrapFallback: wrapFallback,
          hasNestedFrames: true,
          visibleNestedRowCounts: [2],
          nestedRows: [entry],
        });
        return typeof rowHeight === 'function' ? rowHeight({ __index: 0, __depth: 1 }) : rowHeight;
      });

      expect(result.current).toBe(114);
      expect(readRow).not.toHaveBeenCalled();
      expect(readValues).not.toHaveBeenCalled();
    });

    it('collects multiple columns in one scan and repairs earlier cached heights once', () => {
      const measureHeight = jest.fn((value: unknown) => String(value).split('\n').length * 22);
      const typography = { ...typographyCtx, measureHeight };
      const rows: TableRow[] = [
        { __index: 0, __depth: 0, first: 'a\nb\nc', second: 'a\nb', unaffected: 'x\ny' },
        { __index: 1, __depth: 0, first: 'a'.repeat(10_001), second: 'a', unaffected: 'x' },
        { __index: 2, __depth: 0, first: 'a', second: 'b'.repeat(10_001), unaffected: 'x' },
      ];
      const scans: unknown[][] = [];
      const { result, rerender } = renderHook(() => {
        const wrapFallback = useTextWrapFallback(data);
        const rowHeight = useFlatRowHeight({
          fields,
          columnWidths,
          defaultHeight: 34,
          typographyCtx: typography,
          wrapFallback,
        });
        const heights = rows.map((row) => (typeof rowHeight === 'function' ? rowHeight(row) : rowHeight));
        scans.push(heights);
        return { wrapFallback, rowHeight };
      });

      expect(scans).toEqual([
        [78, 34, 34],
        [56, 34, 34],
      ]);
      expect([...result.current.wrapFallback.disabledFields]).toEqual(['first', 'second']);
      expect(measureHeight.mock.calls.map(([value]) => value)).toEqual(['a\nb\nc', 'x\ny']);
      const repairedHeight = result.current.rowHeight;
      rerender();
      expect(result.current.rowHeight).toBe(repairedHeight);
      expect(measureHeight).toHaveBeenCalledTimes(2);
    });

    it.each([9_999, 10_000, 10_001])('checks all %i characters before the single-line estimate shortcut', (length) => {
      const value = 'a'.repeat(length);
      const { result } = renderHook(() => {
        const wrapFallback = useTextWrapFallback(data);
        const rowHeight = useFlatRowHeight({ fields, columnWidths, defaultHeight: 34, typographyCtx, wrapFallback });
        const height =
          typeof rowHeight === 'function' ? rowHeight({ __index: 0, __depth: 0, first: value }) : rowHeight;
        return { height, disabled: [...wrapFallback.disabledFields] };
      });

      expect(result.current).toEqual({ height: 34, disabled: length > 10_000 ? ['first'] : [] });
    });

    it('recalculates pagination from repaired heights after a late discovery in its sample', () => {
      const rows: TableRow[] = Array.from({ length: 101 }, (_, index) => ({
        __index: index,
        __depth: 0,
        first: index === 99 ? 'x'.repeat(10_001) : 'a\nb\nc',
      }));
      const typography = {
        ...typographyCtx,
        measureHeight: (value: unknown) => String(value).split('\n').length * 22,
      };
      const { result } = renderHook(() => {
        const wrapFallback = useTextWrapFallback(data);
        const rowHeight = useFlatRowHeight({
          fields,
          columnWidths,
          defaultHeight: 34,
          typographyCtx: typography,
          wrapFallback,
        });
        return usePaginatedRows(rows, {
          height: 200,
          width: 800,
          headerHeight: 34,
          footerHeight: 0,
          rowHeight,
          enabled: true,
        });
      });

      expect(result.current.rowsPerPage).toBe(3);
      expect(result.current.numPages).toBe(34);
      expect(result.current.pageRangeEnd).toBe(3);
    });
  });

  function setupData() {
    // Mock data for testing
    const fields: Field[] = [
      {
        name: 'name',
        type: FieldType.string,
        display: (v) => ({ text: v as string, numeric: NaN }),
        config: {},
        values: ['Alice', 'Bob', 'Charlie'],
      },
      {
        name: 'age',
        type: FieldType.number,
        display: (v) => ({ text: (v as number).toString(), numeric: v as number }),
        config: {},
        values: [30, 25, 35],
      },
      {
        name: 'active',
        type: FieldType.boolean,
        display: (v) => ({ text: (v as boolean).toString(), numeric: NaN }),
        config: {},
        values: [true, false, true],
      },
    ];

    const rows = [
      { name: 'Alice', age: 30, active: true, __depth: 0, __index: 0 },
      { name: 'Bob', age: 25, active: false, __depth: 0, __index: 1 },
      { name: 'Charlie', age: 35, active: true, __depth: 0, __index: 2 },
    ];

    return { fields, rows };
  }

  describe('useFilteredRows', () => {
    it('filters and clears rows through table transformation state', () => {
      const { fields, rows } = setupData();
      const props = { data: { fields, length: rows.length }, width: 500, height: 300 };
      const { result } = renderHook(() => ({ filtered: useFilteredRows(rows, fields), view: useTableFilters() }), {
        wrapper: ({ children }) => createElement(TableFilterProvider, { props, children }),
      });

      expect(result.current.filtered.rows.map((row) => row.name)).toEqual(['Alice', 'Bob', 'Charlie']);
      act(() =>
        result.current.view?.applyFilter(fields[0], {
          id: 'inSet',
          options: { mode: 'display', values: ['Alice'] },
        })
      );
      expect(result.current.filtered.rows.map((row) => row.name)).toEqual(['Alice']);
      act(() => result.current.view?.clearFilter(fields[0]));
      expect(result.current.filtered.rows.map((row) => row.name)).toEqual(['Alice', 'Bob', 'Charlie']);
    });
  });

  describe('useManagedSort', () => {
    it('Should not update if sortBy is undefined', () => {
      const setSortColumns = jest.fn();
      renderHook(() =>
        useManagedSort({
          sortBy: undefined,
          sortByBehavior: 'managed',
          setSortColumns,
        })
      );

      expect(setSortColumns).toHaveBeenCalledTimes(0);
    });

    it.each([true, false])('Should not update if behavior is managed', (desc) => {
      const setSortColumns = jest.fn();
      renderHook(() =>
        useManagedSort({
          sortBy: [
            {
              displayName: 'Alice',
              desc,
            },
          ],
          sortByBehavior: 'managed',
          setSortColumns,
        })
      );

      expect(setSortColumns).toHaveBeenCalledTimes(1);
      expect(setSortColumns).toHaveBeenCalledWith([
        {
          columnKey: 'Alice',
          direction: desc ? 'DESC' : 'ASC',
        },
      ]);
    });

    it.each([true, false])('Should not update if behavior is initial', (desc) => {
      const setSortColumns = jest.fn();
      renderHook(() =>
        useManagedSort({
          sortBy: [
            {
              displayName: 'Alice',
              desc,
            },
          ],
          sortByBehavior: 'initial',
          setSortColumns,
        })
      );

      expect(setSortColumns).toHaveBeenCalledTimes(0);
    });
  });

  describe('useNotifyDisplayedRowIndices', () => {
    it('reports parent row __index values in display order and skips nested rows', () => {
      const onDisplayedRowIndicesChange = jest.fn();
      const rows: TableRow[] = [
        { __depth: 0, __index: 2 },
        { __depth: 1, __index: 2 },
        { __depth: 0, __index: 0 },
        { __depth: 1, __index: 0 },
      ];

      renderHook(() => useNotifyDisplayedRowIndices(rows, onDisplayedRowIndicesChange));

      expect(onDisplayedRowIndicesChange).toHaveBeenCalledTimes(1);
      expect(onDisplayedRowIndicesChange).toHaveBeenCalledWith([2, 0]);
    });

    it('does not notify again when the index order is unchanged', () => {
      const onDisplayedRowIndicesChange = jest.fn();
      const { rerender } = renderHook(({ rows }) => useNotifyDisplayedRowIndices(rows, onDisplayedRowIndicesChange), {
        initialProps: {
          rows: [
            { __depth: 0, __index: 0 },
            { __depth: 0, __index: 1 },
          ] as TableRow[],
        },
      });

      expect(onDisplayedRowIndicesChange).toHaveBeenCalledTimes(1);

      rerender({
        rows: [
          { __depth: 0, __index: 0 },
          { __depth: 0, __index: 1 },
        ],
      });

      expect(onDisplayedRowIndicesChange).toHaveBeenCalledTimes(1);
    });

    it('notifies when sort order changes', () => {
      const onDisplayedRowIndicesChange = jest.fn();
      const { rerender } = renderHook(({ rows }) => useNotifyDisplayedRowIndices(rows, onDisplayedRowIndicesChange), {
        initialProps: {
          rows: [
            { __depth: 0, __index: 0 },
            { __depth: 0, __index: 1 },
          ] as TableRow[],
        },
      });

      rerender({
        rows: [
          { __depth: 0, __index: 1 },
          { __depth: 0, __index: 0 },
        ],
      });

      expect(onDisplayedRowIndicesChange).toHaveBeenCalledTimes(2);
      expect(onDisplayedRowIndicesChange).toHaveBeenLastCalledWith([1, 0]);
    });

    it('does not notify again when parent order is unchanged even if nested rows are present', () => {
      const onDisplayedRowIndicesChange = jest.fn();
      const { rerender } = renderHook(({ rows }) => useNotifyDisplayedRowIndices(rows, onDisplayedRowIndicesChange), {
        initialProps: {
          rows: [
            { __depth: 0, __index: 2 },
            { __depth: 1, __index: 2 },
            { __depth: 0, __index: 0 },
            { __depth: 1, __index: 0 },
          ] as TableRow[],
        },
      });

      expect(onDisplayedRowIndicesChange).toHaveBeenCalledTimes(1);
      expect(onDisplayedRowIndicesChange).toHaveBeenCalledWith([2, 0]);

      rerender({
        rows: [
          { __depth: 0, __index: 2 },
          { __depth: 1, __index: 2 },
          { __depth: 0, __index: 0 },
          { __depth: 1, __index: 0 },
        ],
      });

      expect(onDisplayedRowIndicesChange).toHaveBeenCalledTimes(1);
    });

    it('does not notify when only nested rows are added, removed, or moved', () => {
      const onDisplayedRowIndicesChange = jest.fn();
      const { rerender } = renderHook(({ rows }) => useNotifyDisplayedRowIndices(rows, onDisplayedRowIndicesChange), {
        initialProps: {
          rows: [
            { __depth: 0, __index: 0 },
            { __depth: 0, __index: 1 },
          ] as TableRow[],
        },
      });

      expect(onDisplayedRowIndicesChange).toHaveBeenCalledWith([0, 1]);

      rerender({
        rows: [
          { __depth: 0, __index: 0 },
          { __depth: 1, __index: 0 },
          { __depth: 0, __index: 1 },
          { __depth: 1, __index: 1 },
        ],
      });

      rerender({
        rows: [
          { __depth: 0, __index: 0 },
          { __depth: 0, __index: 1 },
          { __depth: 1, __index: 1 },
        ],
      });

      expect(onDisplayedRowIndicesChange).toHaveBeenCalledTimes(1);
    });

    it('notifies when a parent row is filtered out', () => {
      const onDisplayedRowIndicesChange = jest.fn();
      const { rerender } = renderHook(({ rows }) => useNotifyDisplayedRowIndices(rows, onDisplayedRowIndicesChange), {
        initialProps: {
          rows: [
            { __depth: 0, __index: 0 },
            { __depth: 1, __index: 0 },
            { __depth: 0, __index: 1 },
            { __depth: 0, __index: 2 },
          ] as TableRow[],
        },
      });

      rerender({
        rows: [
          { __depth: 0, __index: 0 },
          { __depth: 1, __index: 0 },
          { __depth: 0, __index: 2 },
        ],
      });

      expect(onDisplayedRowIndicesChange).toHaveBeenCalledTimes(2);
      expect(onDisplayedRowIndicesChange).toHaveBeenLastCalledWith([0, 2]);
    });

    it('notifies when a parent row is added', () => {
      const onDisplayedRowIndicesChange = jest.fn();
      const { rerender } = renderHook(({ rows }) => useNotifyDisplayedRowIndices(rows, onDisplayedRowIndicesChange), {
        initialProps: {
          rows: [
            { __depth: 0, __index: 0 },
            { __depth: 0, __index: 2 },
          ] as TableRow[],
        },
      });

      rerender({
        rows: [
          { __depth: 0, __index: 0 },
          { __depth: 0, __index: 1 },
          { __depth: 0, __index: 2 },
        ],
      });

      expect(onDisplayedRowIndicesChange).toHaveBeenCalledTimes(2);
      expect(onDisplayedRowIndicesChange).toHaveBeenLastCalledWith([0, 1, 2]);
    });

    it('notifies when displayed parent rows become empty', () => {
      const onDisplayedRowIndicesChange = jest.fn();
      const { rerender } = renderHook(({ rows }) => useNotifyDisplayedRowIndices(rows, onDisplayedRowIndicesChange), {
        initialProps: {
          rows: [
            { __depth: 0, __index: 0 },
            { __depth: 0, __index: 1 },
          ] as TableRow[],
        },
      });

      rerender({ rows: [] });

      expect(onDisplayedRowIndicesChange).toHaveBeenCalledTimes(2);
      expect(onDisplayedRowIndicesChange).toHaveBeenLastCalledWith([]);
    });

    it('notifies when a single parent index changes and the list length stays the same', () => {
      const onDisplayedRowIndicesChange = jest.fn();
      const { rerender } = renderHook(({ rows }) => useNotifyDisplayedRowIndices(rows, onDisplayedRowIndicesChange), {
        initialProps: {
          rows: [
            { __depth: 0, __index: 0 },
            { __depth: 1, __index: 0 },
            { __depth: 0, __index: 1 },
            { __depth: 0, __index: 2 },
          ] as TableRow[],
        },
      });

      rerender({
        rows: [
          { __depth: 0, __index: 0 },
          { __depth: 1, __index: 0 },
          { __depth: 0, __index: 3 },
          { __depth: 0, __index: 2 },
        ],
      });

      expect(onDisplayedRowIndicesChange).toHaveBeenCalledTimes(2);
      expect(onDisplayedRowIndicesChange).toHaveBeenLastCalledWith([0, 3, 2]);
    });

    it('does not notify when only the callback reference changes', () => {
      const firstCallback = jest.fn();
      const secondCallback = jest.fn();
      const rows: TableRow[] = [
        { __depth: 0, __index: 0 },
        { __depth: 0, __index: 1 },
      ];
      const { rerender } = renderHook(
        ({ rows, onDisplayedRowIndicesChange }) => useNotifyDisplayedRowIndices(rows, onDisplayedRowIndicesChange),
        {
          initialProps: { rows, onDisplayedRowIndicesChange: firstCallback },
        }
      );

      rerender({ rows, onDisplayedRowIndicesChange: secondCallback });

      expect(firstCallback).toHaveBeenCalledTimes(1);
      expect(firstCallback).toHaveBeenCalledWith([0, 1]);
      expect(secondCallback).not.toHaveBeenCalled();
    });
  });

  describe('useSortedRows', () => {
    it('should correctly set up the table with an initial sort', () => {
      const { fields, rows } = setupData();
      const { result } = renderHook(() =>
        useSortedRows(rows, fields, [], {
          initialSortBy: [{ displayName: 'age', desc: false }],
          hasNestedFrames: false,
        })
      );

      // Initial state checks
      expect(result.current.sortColumns).toEqual([{ columnKey: 'age', direction: 'ASC' }]);
      expect(result.current.rows[0].name).toBe('Bob');
    });

    it('should change the sort on setSortColumns', () => {
      const { fields, rows } = setupData();
      const { result } = renderHook(() =>
        useSortedRows(rows, fields, [], {
          initialSortBy: [{ displayName: 'age', desc: false }],
          hasNestedFrames: false,
        })
      );

      expect(result.current.rows[0].name).toBe('Bob');

      act(() => {
        result.current.setSortColumns([{ columnKey: 'age', direction: 'DESC' }]);
      });

      expect(result.current.rows[0].name).toBe('Charlie');

      act(() => {
        result.current.setSortColumns([{ columnKey: 'name', direction: 'ASC' }]);
      });

      expect(result.current.rows[0].name).toBe('Alice');
    });

    it('should allow initial sort by nested fields', () => {
      const { fields } = setupData();
      const frame = createDataFrame({
        fields: [
          { name: 'id', type: FieldType.number, values: [1, 3, 2], config: {} },
          {
            name: 'nested',
            type: FieldType.nestedFrames,
            values: [[createDataFrame({ fields })], [createDataFrame({ fields })], [createDataFrame({ fields })]],
            config: {},
          },
        ],
      });
      const frameToRecords = compileFrameToRecords(
        frame.fields.map((f) => f.name),
        'nested'
      );
      const rows = frameToRecords(frame);
      const { result } = renderHook(() =>
        useSortedRows(rows, frame.fields, fields, {
          initialSortBy: [
            { displayName: 'id', desc: false },
            { displayName: 'age', desc: false },
            { displayName: 'some-fake-name', desc: false },
          ],
          hasNestedFrames: true,
        })
      );
      expect(result.current.rows[0].id).toBe(1);
      expect(result.current.rows[2].id).toBe(2);
      expect(result.current.rows[4].id).toBe(3);

      // sort for the nested rows is handled elsewhere, and tested elsewhere. the most important thing is that the sort columns are set correctly
      // and that `age` is permitted as a sort column since it's from a nested field, and that `some-fake-name` is not permitted and is ignored.
      expect(result.current.sortColumns).toEqual([
        { columnKey: 'id', direction: 'ASC' },
        { columnKey: 'age', direction: 'ASC' },
      ]);
    });
  });

  describe('usePaginatedRows', () => {
    it.each([
      { tableRefreshEnabled: true, noPanelPadding: false, height: 58, pageSize: undefined, expected: 1 },
      { tableRefreshEnabled: false, noPanelPadding: false, height: 58, pageSize: undefined, expected: 2 },
      { tableRefreshEnabled: true, noPanelPadding: true, height: 66, pageSize: undefined, expected: 2 },
      { tableRefreshEnabled: true, noPanelPadding: true, transparent: true, height: 66, expected: 1 },
      { tableRefreshEnabled: false, noPanelPadding: true, transparent: true, height: 66, expected: 2 },
      { tableRefreshEnabled: true, noPanelPadding: false, height: 58, pageSize: 2, expected: 2 },
    ])(
      'fits $expected rows with refresh=$tableRefreshEnabled, noPanelPadding=$noPanelPadding, transparent=$transparent, pageSize=$pageSize',
      ({ expected, ...options }) => {
        const { rows } = setupData();
        const { result } = renderHook(() =>
          usePaginatedRows(rows, {
            ...options,
            enabled: true,
            width: 800,
            rowHeight: 10,
            headerHeight: 0,
            footerHeight: 0,
          })
        );
        expect(result.current.rowsPerPage).toBe(expected);
      }
    );
    it('should return defaults for pagination values when pagination is disabled', () => {
      const { rows } = setupData();
      const { result } = renderHook(() =>
        usePaginatedRows(rows, {
          rowHeight: 30,
          height: 300,
          width: 800,
          enabled: false,
          headerHeight: TABLE.HEADER_HEIGHT,
          footerHeight: 0,
        })
      );

      expect(result.current.page).toBe(-1);
      expect(result.current.rowsPerPage).toBe(0);
      expect(result.current.pageRangeStart).toBe(1);
      expect(result.current.pageRangeEnd).toBe(3);
      expect(result.current.rows.length).toBe(3);
    });

    it('should handle pagination correctly', () => {
      // with the numbers provided here, we have 3 rows, with 2 rows per page, over 2 pages total:
      // (60 - pagination chrome 38) / rowHeight 10 = 2.
      const { rows } = setupData();
      const { result } = renderHook(() =>
        usePaginatedRows(rows, {
          enabled: true,
          height: 60,
          width: 800,
          rowHeight: 10,
          headerHeight: 0,
          footerHeight: 0,
        })
      );

      expect(result.current.page).toBe(0);
      expect(result.current.rowsPerPage).toBe(2);
      expect(result.current.pageRangeStart).toBe(1);
      expect(result.current.pageRangeEnd).toBe(2);
      expect(result.current.rows.length).toBe(2);

      act(() => {
        result.current.setPage(1);
      });

      expect(result.current.page).toBe(1);
      expect(result.current.rowsPerPage).toBe(2);
      expect(result.current.pageRangeStart).toBe(3);
      expect(result.current.pageRangeEnd).toBe(3);
      expect(result.current.rows.length).toBe(1);
    });

    it('should handle header and footer correctly', () => {
      // with the numbers provided here, we have 3 rows, with 2 rows per page, over 2 pages total.
      const { rows } = setupData();
      const { result } = renderHook(() =>
        usePaginatedRows(rows, {
          enabled: true,
          height: 140,
          width: 800,
          rowHeight: 10,
          headerHeight: TABLE.HEADER_HEIGHT,
          footerHeight: 45,
        })
      );

      expect(result.current.page).toBe(0);
      expect(result.current.rowsPerPage).toBe(2);
      expect(result.current.pageRangeStart).toBe(1);
      expect(result.current.pageRangeEnd).toBe(2);
      expect(result.current.rows.length).toBe(2);

      act(() => {
        result.current.setPage(1);
      });

      expect(result.current.page).toBe(1);
      expect(result.current.rowsPerPage).toBe(2);
      expect(result.current.pageRangeStart).toBe(3);
      expect(result.current.pageRangeEnd).toBe(3);
      expect(result.current.rows.length).toBe(1);
    });

    it('should handle nested frames correctly', () => {
      const { fields } = setupData();
      const frame = createDataFrame({
        fields: [
          { name: 'id', type: FieldType.string, values: ['1', '2', '3', '4', '5'], config: {} },
          {
            name: 'nested',
            type: FieldType.nestedFrames,
            values: Array(5).fill([[createDataFrame({ fields })]]),
            config: {},
          },
        ],
      });
      const frameToRecords = compileFrameToRecords(
        frame.fields.map((f) => f.name),
        'nested'
      );
      const rows = frameToRecords(frame);
      const { result } = renderHook(() =>
        usePaginatedRows(rows, {
          enabled: true,
          height: 140,
          width: 800,
          rowHeight: 10,
          headerHeight: TABLE.HEADER_HEIGHT,
          footerHeight: 45,
          hasNestedFrames: true,
        })
      );

      expect(result.current.page).toBe(0);
      expect(result.current.rows.length).toBe(4);
      expect(result.current.rows[0].__index).toBe(0);
      expect(result.current.rows[1].__index).toBe(0);
      expect(result.current.rows[2].__index).toBe(1);
      expect(result.current.rows[3].__index).toBe(1);
      expect(result.current.pageRangeStart).toBe(1);
      expect(result.current.pageRangeEnd).toBe(2);
      expect(result.current.rowsPerPage).toBe(2);

      act(() => {
        result.current.setPage(1);
      });

      expect(result.current.page).toBe(1);
      expect(result.current.rows.length).toBe(4);
      expect(result.current.rows[0].__index).toBe(2);
      expect(result.current.rows[1].__index).toBe(2);
      expect(result.current.rows[2].__index).toBe(3);
      expect(result.current.rows[3].__index).toBe(3);
      expect(result.current.pageRangeStart).toBe(3);
      expect(result.current.pageRangeEnd).toBe(4);
      expect(result.current.rowsPerPage).toBe(2);

      act(() => {
        result.current.setPage(2);
      });

      expect(result.current.page).toBe(2);
      expect(result.current.rows.length).toBe(2);
      expect(result.current.rows[0].__index).toBe(4);
      expect(result.current.rows[1].__index).toBe(4);
      expect(result.current.pageRangeStart).toBe(5);
      expect(result.current.pageRangeEnd).toBe(5);
      expect(result.current.rowsPerPage).toBe(2);
    });

    it('should use pageSize for rowsPerPage instead of deriving it from the panel height', () => {
      // height alone would fit all 3 rows on one page ((300 - 38) / 10 = 26 rows); pageSize must win.
      const { rows } = setupData();
      const { result } = renderHook(() =>
        usePaginatedRows(rows, {
          enabled: true,
          height: 300,
          width: 800,
          rowHeight: 10,
          headerHeight: 0,
          footerHeight: 0,
          pageSize: 2,
        })
      );

      expect(result.current.rowsPerPage).toBe(2);
      expect(result.current.numPages).toBe(2);
      expect(result.current.pageRangeStart).toBe(1);
      expect(result.current.pageRangeEnd).toBe(2);
      expect(result.current.rows.length).toBe(2);

      act(() => {
        result.current.setPage(1);
      });

      expect(result.current.pageRangeStart).toBe(3);
      expect(result.current.pageRangeEnd).toBe(3);
      expect(result.current.rows.length).toBe(1);
      expect(result.current.rows[0].__index).toBe(2);
    });

    it('reserves an extra margin under the controls when the panel has no padding of its own', () => {
      // The pager only needs a bottom margin when the panel has dropped its padding, and that margin
      // comes out of the row area: (58 - 38) / 10 = 2 rows with the panel's padding in place, and
      // (58 - 46) / 10 = 1 without it.
      const { rows } = setupData();
      const options = {
        enabled: true,
        height: 58,
        width: 800,
        rowHeight: 10,
        headerHeight: 0,
        footerHeight: 0,
      };

      const { result: withPanelPadding } = renderHook(() => usePaginatedRows(rows, options));
      expect(withPanelPadding.current.rowsPerPage).toBe(2);

      const { result: withoutPanelPadding } = renderHook(() =>
        usePaginatedRows(rows, { ...options, noPanelPadding: true })
      );
      expect(withoutPanelPadding.current.rowsPerPage).toBe(1);
    });

    it('should fall back to the height-derived page size when pageSize is not a positive number', () => {
      // (60 - pagination chrome 38) / 10 = 2 rows per page from height; pageSize: 0 must not
      // override that.
      const { rows } = setupData();
      const { result } = renderHook(() =>
        usePaginatedRows(rows, {
          enabled: true,
          height: 60,
          width: 800,
          rowHeight: 10,
          headerHeight: 0,
          footerHeight: 0,
          pageSize: 0,
        })
      );

      expect(result.current.rowsPerPage).toBe(2);
      expect(result.current.numPages).toBe(2);
    });

    it('should clamp a fractional pageSize in (0, 1) to one row per page instead of flooring to 0', () => {
      // pageSize 0.5 is positive but floors to 0; without a guard that yields numPages = Infinity and crashes Pagination.
      const { rows } = setupData();
      const { result } = renderHook(() =>
        usePaginatedRows(rows, {
          enabled: true,
          height: 300,
          width: 800,
          rowHeight: 10,
          headerHeight: 0,
          footerHeight: 0,
          pageSize: 0.5,
        })
      );

      expect(result.current.rowsPerPage).toBe(1);
      expect(result.current.numPages).toBe(3);
      expect(result.current.rows.length).toBe(1);
    });

    it('should clamp the page to the last valid page when pageSize grows and drops the page count', () => {
      // 3 rows. pageSize 1 -> 3 pages (indices 0..2); land on the last page.
      const { rows } = setupData();
      const { result, rerender } = renderHook(
        ({ pageSize }) =>
          usePaginatedRows(rows, {
            enabled: true,
            height: 300,
            width: 800,
            rowHeight: 10,
            headerHeight: 0,
            footerHeight: 0,
            pageSize,
          }),
        { initialProps: { pageSize: 1 } }
      );

      expect(result.current.numPages).toBe(3);

      act(() => {
        result.current.setPage(2);
      });
      expect(result.current.page).toBe(2);

      // pageSize 2 -> 2 pages (indices 0..1). page 2 now overflows and must snap to the last valid page,
      // rather than sitting on an empty page with a broken range summary.
      rerender({ pageSize: 2 });

      expect(result.current.numPages).toBe(2);
      expect(result.current.page).toBe(1);
      expect(result.current.pageRangeStart).toBe(3);
      expect(result.current.pageRangeEnd).toBe(3);
      expect(result.current.rows.length).toBe(1);
      expect(result.current.rows[0].__index).toBe(2);
    });
  });

  describe('useNestedRows', () => {
    it('should return the nested rows', () => {
      const { fields } = setupData();
      const frame = createDataFrame({
        fields: [
          { name: 'id', type: FieldType.string, values: ['1'], config: {} },
          { name: 'nested', type: FieldType.nestedFrames, values: [[createDataFrame({ fields })]], config: {} },
        ],
      });

      const frameToRecords = compileFrameToRecords(
        frame.fields.map((f) => f.name),
        'nested'
      );
      const parentRows = frameToRecords(frame);
      const { result } = renderHook(() =>
        useNestedRows(
          parentRows,
          frame.fields[1].values.map((v) => v[0]),
          frame.fields[1].values[0][0],
          'nested',
          []
        )
      );
      expect(result.current[0].raw[0].name).toBe('Alice');
      expect(result.current[0].raw[0].age).toBe(30);
      expect(result.current[0].raw[0].active).toBe(true);

      expect(result.current[0].raw[1].name).toBe('Bob');
      expect(result.current[0].raw[1].age).toBe(25);
      expect(result.current[0].raw[1].active).toBe(false);

      expect(result.current[0].raw[2].name).toBe('Charlie');
      expect(result.current[0].raw[2].age).toBe(35);
      expect(result.current[0].raw[2].active).toBe(true);
    });

    it.each([
      { lastColumn: '__index', values: ['Alice'] },
      { lastColumn: 'age', values: [] },
    ])('allows a shorter frame when no row getter needs $lastColumn', ({ lastColumn, values }) => {
      const reference = createDataFrame({
        fields: [
          { name: 'name', type: FieldType.string, values: ['Bob'] },
          { name: lastColumn, type: FieldType.number, values: [1] },
        ],
      });
      const nested = createDataFrame({ fields: [{ name: 'name', type: FieldType.string, values }] });
      const parent = createDataFrame({
        fields: [{ name: 'nested', type: FieldType.nestedFrames, values: [[nested]] }],
      });
      const rows = compileFrameToRecords(['nested'], 'nested')(parent);
      const { result } = renderHook(() => useNestedRows(rows, [nested], reference, 'nested', []));

      expect(result.current[0].hasColumnMismatch).toBeFalsy();
      expect(result.current[0].final.map((row) => row.name)).toEqual(values);
    });

    it('should apply sorting and filtering', () => {
      const { fields } = setupData();
      const frame = createDataFrame({
        fields: [
          { name: 'id', type: FieldType.string, values: ['1'], config: {} },
          { name: 'nested', type: FieldType.nestedFrames, values: [[createDataFrame({ fields })]], config: {} },
        ],
      });

      const frameToRecords = compileFrameToRecords(
        frame.fields.map((f) => f.name),
        'nested'
      );

      const props = { data: frame, width: 500, height: 300 };
      const nestedData = frame.fields[1].values[0];
      const { result } = renderHook(
        () => ({
          nested: useNestedRows(frameToRecords(frame), nestedData, nestedData[0], 'nested', [
            { columnKey: 'age', direction: 'ASC' },
          ]),
          view: useTableFilters(),
        }),
        { wrapper: ({ children }) => createElement(TableFilterProvider, { props, children }) }
      );
      act(() =>
        result.current.view?.applyFilter(
          fields[0],
          { id: 'inSet', options: { mode: 'display', values: ['Alice', 'Bob'] } },
          0
        )
      );

      // filtering reduced raw (3 rows) to final (2 rows: Alice + Bob), sorted by age ASC
      expect(result.current.nested[0].raw).toHaveLength(3);
      expect(result.current.nested[0].final.map((r) => r['name'])).toEqual(['Bob', 'Alice']);
    });
  });

  describe('useHeaderHeight', () => {
    const typographyCtx = createTypographyContext(14, 'sans-serif');

    it('should return 0 when no header is present', () => {
      const { fields } = setupData();
      const { result } = renderHook(() => {
        return useHeaderHeight({
          fields,
          columnWidths: [],
          enabled: false,
          typographyCtx,
        });
      });
      expect(result.current).toBe(0);
    });

    it('should return the default height when wrap is disabled', () => {
      const { fields } = setupData();
      const { result } = renderHook(() => {
        return useHeaderHeight({
          fields,
          columnWidths: [],
          enabled: true,
          typographyCtx,
        });
      });
      expect(result.current).toBe(TABLE.HEADER_HEIGHT);
    });

    it('should return the appropriate height for wrapped text', () => {
      const { fields } = setupData();
      const { result } = renderHook(() => {
        return useHeaderHeight({
          fields: fields.map((field) => {
            if (field.name === 'name') {
              return {
                ...field,
                name: 'Longer name that needs wrapping',
                config: {
                  ...field.config,
                  custom: {
                    ...field.config?.custom,
                    wrapHeaderText: true,
                  },
                },
              };
            }
            return field;
          }),
          columnWidths: [100, 100, 100],
          enabled: true,
          // two lines at the header label's own line box
          typographyCtx: {
            ...typographyCtx,
            avgCharWidth: 5,
            measureHeight: jest.fn(() => 2 * TABLE.HEADER_LINE_HEIGHT),
          },
        });
      });

      // ...plus the cell's 6px padding on both block edges. The header row was 2px short of this
      // while it multiplied the *row* line height (22) and counted the padding only once.
      expect(result.current).toBe(2 * TABLE.HEADER_LINE_HEIGHT + 2 * TABLE.CELL_PADDING);
    });

    it('should calculate the available width for a header cell based on the icons rendered within it', () => {
      const heightFn = jest.fn(() => 20);

      const { fields } = setupData();

      let modifiedFields = fields.map((field) => {
        if (field.name === 'name') {
          return {
            ...field,
            name: 'Longer name that needs wrapping',
            config: {
              ...field.config,
              custom: {
                ...field.config?.custom,
                wrapHeaderText: true,
              },
            },
          };
        }
        return field;
      });

      renderHook(() => {
        return useHeaderHeight({
          fields: modifiedFields,
          columnWidths: [100, 100, 100],
          enabled: true,
          typographyCtx: { ...typographyCtx, measureHeight: heightFn },
          showTypeIcons: false,
        });
      });

      // colWidth 100 - chrome 13 - the sort arrow (reserved on every sortable column) 22 = 65
      expect(heightFn).toHaveBeenCalledWith(
        'Longer name that needs wrapping',
        65,
        modifiedFields[0],
        -1,
        TABLE.HEADER_LINE_HEIGHT
      );

      modifiedFields = fields.map((field) => {
        if (field.name === 'name') {
          return {
            ...field,
            name: 'Longer name that needs wrapping',
            config: {
              ...field.config,
              custom: {
                ...field.config?.custom,
                filterable: true,
                wrapHeaderText: true,
              },
            },
          };
        }
        return field;
      });

      renderHook(() => {
        return useHeaderHeight({
          fields: modifiedFields,
          columnWidths: [100, 100, 100],
          enabled: true,
          typographyCtx: { ...typographyCtx, measureHeight: heightFn },
          showTypeIcons: true,
        });
      });

      // colWidth 100 - chrome 13 - 3 icons (filter + sort + type) * 22 = 21
      expect(heightFn).toHaveBeenCalledWith(
        'Longer name that needs wrapping',
        21,
        modifiedFields[0],
        -1,
        TABLE.HEADER_LINE_HEIGHT
      );
    });

    it('leaves room for the header tooltip button, as the width path does', () => {
      // The info button renders in both header variants, so a wrapped label has 22px less room than
      // the height path used to give it — it wrapped a line late and the header clipped.
      const heightFn = jest.fn(() => 20);
      const { fields } = setupData();
      const withTooltip = fields.map((field) =>
        field.name === 'name'
          ? {
              ...field,
              config: {
                ...field.config,
                custom: { ...field.config?.custom, wrapHeaderText: true, headerTooltip: 'why' },
              },
            }
          : field
      );

      renderHook(() =>
        useHeaderHeight({
          fields: withTooltip,
          columnWidths: [100, 100, 100],
          enabled: true,
          typographyCtx: { ...typographyCtx, measureHeight: heightFn },
        })
      );

      // colWidth 100 - chrome 13 - sort arrow 22 - tooltip button 22 = 43
      expect(heightFn).toHaveBeenCalledWith('name', 43, withTooltip[0], -1, TABLE.HEADER_LINE_HEIGHT);
    });

    it('gives a wrapped label exactly the room the width path sized its column for', () => {
      // The two paths are halves of one sum: `computeContentAwareColWidths` adds the label width, the
      // cell chrome and the header affordances up into a column width, and `useHeaderHeight` subtracts
      // the chrome and affordances back out to find the label's room. Drop an affordance on either
      // side, or measure the label any differently from the way the line counter measures it, and a
      // content-sized column lands a fraction inside the wrap boundary: the header then reserves a
      // second line for a label the browser draws on one.
      const CHAR_W = 8;
      const measureWidth = (text: string) => text.length * CHAR_W;
      const ctx: TypographyCtx = {
        ...typographyCtx,
        measureWidth,
        // count lines the way uwrap does — off the summed per-character widths, not a kerned string
        measureHeight: (value, width, _field, _rowIdx, lineHeight) =>
          Math.max(1, Math.ceil(measureWidth(String(value)) / width)) * lineHeight,
      };

      const displayName = 'Longer name that needs wrapping';
      const { fields } = setupData();
      // type icon, sort arrow, tooltip button, and column menu
      const headerFields = fields.map((field) =>
        field.name === 'name'
          ? {
              ...field,
              name: displayName,
              config: {
                ...field.config,
                custom: { ...field.config?.custom, wrapHeaderText: true, filterable: true, headerTooltip: 'why' },
              },
            }
          : field
      );
      const opts = {
        showTypeIcons: true,
        tableRefreshEnabled: true,
      };

      // availWidth 0, so nothing is grown into leftover space and each column is its content width
      const columnWidths = computeContentAwareColWidths(headerFields, 0, {
        typographyCtx: ctx,
        headerTypographyCtx: ctx,
        ...opts,
      });

      const headerHeight = (widths: number[]) =>
        renderHook(() =>
          useHeaderHeight({ fields: headerFields, columnWidths: widths, enabled: true, typographyCtx: ctx, ...opts })
        ).result.current;

      expect(headerHeight(columnWidths)).toBe(TABLE.HEADER_HEIGHT);
      // and the column is that wide exactly, not comfortably wider: a single pixel less wraps
      expect(headerHeight(columnWidths.map((w, i) => (i === 0 ? w - 1 : w)))).toBe(
        2 * TABLE.HEADER_LINE_HEIGHT + 2 * TABLE.CELL_PADDING
      );
    });

    it('does not throw if a field has been deleted but the colWidth has not yet been updated', () => {
      const { fields } = setupData();
      const { result } = renderHook(() => {
        return useHeaderHeight({
          fields,
          columnWidths: [100, 100, 100, 100],
          enabled: true,
          typographyCtx,
        });
      });
      expect(result.current).toBe(TABLE.HEADER_HEIGHT);
    });
  });

  describe('useRowHeight', () => {
    it.each([0, 6])('measures the last column with %ipx extra padding', (lastColumnExtraPadding) => {
      const frame = createDataFrame({
        fields: [{ name: 'text', type: FieldType.string, values: ['wrapped'], config: { custom: { wrapText: true } } }],
      });
      const measureHeight = jest.fn<number, Parameters<TypographyCtx['measureHeight']>>(() => 40);
      const { result } = renderHook(() =>
        useRowHeight({
          fields: frame.fields,
          columnWidths: [100],
          defaultHeight: 30,
          defaultNestedHeight: 30,
          typographyCtx: {
            ...createTypographyContext(14, 'Arial'),
            measureHeight,
            estimateHeight: () => 40,
          },
          hasNestedFrames: true,
          visibleNestedRowCounts: [],
          nestedRows: [],
          nestedFields: [],
          nestedColWidths: [],
          lastColumnExtraPadding,
        })
      );
      if (typeof result.current !== 'function') {
        throw new Error('Expected a row height function');
      }
      expect(result.current({ __index: 0, __depth: 0, text: 'wrapped' })).toBeGreaterThan(30);
      expect(measureHeight.mock.calls[0][1]).toBe(lastColumnExtraPadding === 6 ? 81 : 87);
    });
    const typographyCtx = createTypographyContext(14, 'sans-serif');
    const expectHeightWithoutNestedTablePadding = (height: number, tableRefreshEnabled = false) =>
      expect(height - (tableRefreshEnabled ? REFRESHED_NESTED_TABLE_VERTICAL_PADDING : NESTED_TABLE_VERTICAL_PADDING));

    it('returns the default height if there are no wrapped columns or nested frames', () => {
      const { fields } = setupData();

      const defaultHeight = 40;

      expect(
        renderHook(() => {
          return useRowHeight({
            fields,
            columnWidths: [100, 100, 100],
            defaultHeight,
            defaultNestedHeight: defaultHeight,
            typographyCtx: typographyCtx,
            hasNestedFrames: false,
            nestedRows: [],
            nestedFields: [],
            nestedColWidths: [],
            visibleNestedRowCounts: [],
          });
        }).result.current
      ).toBe(defaultHeight);
    });

    describe('nested frames', () => {
      it('returns 0 if the parent row is not expanded', () => {
        const { fields } = setupData();
        const frame = createDataFrame({ fields });
        const frameToRecords = compileFrameToRecords(
          frame.fields.map((f) => f.name),
          'nested'
        );
        const nestedRows = frameToRecords(frame);

        expect(
          renderHook(() => {
            const rowHeight = useRowHeight({
              nestedData: [frame],
              fields: [
                { name: 'id', type: FieldType.string, values: ['1'], config: {} },
                { name: 'nested', type: FieldType.nestedFrames, values: [frame], config: {} },
              ],
              columnWidths: [100],
              defaultHeight: 40,
              defaultNestedHeight: 40,
              typographyCtx: typographyCtx,
              hasNestedFrames: true,
              nestedRows: [{ raw: nestedRows, final: nestedRows, filterResult: emptyFilterResult }],
              nestedFields: fields,
              nestedColWidths: [100, 100, 100],
              visibleNestedRowCounts: [null],
            });
            if (typeof rowHeight !== 'function') {
              throw new Error('Expected rowHeight to be a function');
            }
            return rowHeight({ __depth: 1, data: frame, __index: 0 });
          }).result.current
        ).toBe(0);
      });

      it('returns a static height if there are no rows in the nested frame', () => {
        const { fields } = setupData();
        const frame = createDataFrame({ fields });
        const frameToRecords = compileFrameToRecords(
          frame.fields.map((f) => f.name),
          'nested'
        );
        const nestedRows = frameToRecords(frame);

        expect(
          renderHook(() => {
            const rowHeight = useRowHeight({
              nestedData: [frame],
              fields: [
                { name: 'id', type: FieldType.string, values: ['1'], config: {} },
                { name: 'nested', type: FieldType.nestedFrames, values: [frame], config: {} },
              ],
              columnWidths: [100],
              defaultHeight: 40,
              defaultNestedHeight: 40,
              typographyCtx: typographyCtx,
              hasNestedFrames: true,
              nestedRows: [{ raw: nestedRows, final: nestedRows, filterResult: emptyFilterResult }],
              nestedFields: fields,
              nestedColWidths: [100, 100, 100],
              visibleNestedRowCounts: [0],
            });
            if (typeof rowHeight !== 'function') {
              throw new Error('Expected rowHeight to be a function');
            }
            return rowHeight({
              __depth: 1,
              data: undefined,
              __index: 0,
            });
          }).result.current
        ).toBe(TABLE.NESTED_NO_DATA_HEIGHT + TABLE.CELL_PADDING * 2);
      });

      it('includes nestedFooterHeight in expanded row height', () => {
        const { fields } = setupData();
        const frame = createDataFrame({ fields });
        const fieldNames = frame.fields.map((f) => f.name);
        const frameToRecords = compileFrameToRecords(fieldNames, 'nested');
        const nestedRows = frameToRecords(frame);
        const defaultHeight = 40;
        const nestedFooterHeight = 34; // equivalent to 1 reducer: LINE_HEIGHT + CELL_PADDING * 2

        expectHeightWithoutNestedTablePadding(
          renderHook(() => {
            const rowHeight = useRowHeight({
              nestedData: [frame],
              fields: [
                { name: 'id', type: FieldType.string, values: ['1'], config: {} },
                { name: 'nested', type: FieldType.nestedFrames, values: [frame], config: {} },
              ],
              columnWidths: [100],
              defaultHeight,
              defaultNestedHeight: defaultHeight,
              typographyCtx: typographyCtx,
              hasNestedFrames: true,
              nestedRows: [{ raw: nestedRows, final: nestedRows, filterResult: emptyFilterResult }],
              nestedFields: fields,
              nestedColWidths: [100, 100, 100],
              visibleNestedRowCounts: [3],
              nestedFooterHeight,
            });
            if (typeof rowHeight !== 'function') {
              throw new Error('Expected rowHeight to be a function');
            }
            return rowHeight({ __index: 0, __depth: 1, data: frame });
          }).result.current
          // 3 nested rows + header + footer + scrollbar
        ).toBe(defaultHeight * 4 + TABLE.SCROLLBAR_AFFORDANCE + nestedFooterHeight);
      });

      it('includes nestedFooterHeight in the no-data expanded row height', () => {
        const { fields } = setupData();
        const frame = createDataFrame({ fields });
        const fieldNames = frame.fields.map((f) => f.name);
        const frameToRecords = compileFrameToRecords(fieldNames, 'nested');
        const nestedRows = frameToRecords(frame);
        const nestedFooterHeight = 34;

        expect(
          renderHook(() => {
            const rowHeight = useRowHeight({
              nestedData: [frame],
              fields: [
                { name: 'id', type: FieldType.string, values: ['1'], config: {} },
                { name: 'nested', type: FieldType.nestedFrames, values: [frame], config: {} },
              ],
              columnWidths: [100],
              defaultHeight: 40,
              defaultNestedHeight: 40,
              typographyCtx: typographyCtx,
              hasNestedFrames: true,
              nestedRows: [{ raw: nestedRows, final: nestedRows, filterResult: emptyFilterResult }],
              nestedFields: fields,
              nestedColWidths: [100, 100, 100],
              visibleNestedRowCounts: [0],
              nestedFooterHeight,
            });
            if (typeof rowHeight !== 'function') {
              throw new Error('Expected rowHeight to be a function');
            }
            return rowHeight({ __depth: 1, data: undefined, __index: 0 });
          }).result.current
        ).toBe(TABLE.NESTED_NO_DATA_HEIGHT + TABLE.CELL_PADDING * 2 + nestedFooterHeight);
      });

      it.each([false, true])('calculates the height with table.refresh=%s', (tableRefreshEnabled) => {
        const { fields } = setupData();
        const frame = createDataFrame({ fields });
        const fieldNames = frame.fields.map((f) => f.name);
        const frameToRecords = compileFrameToRecords(fieldNames, 'nested');
        const nestedRows = frameToRecords(frame);
        const defaultHeight = 40;

        expectHeightWithoutNestedTablePadding(
          renderHook(() => {
            const rowHeight = useRowHeight({
              nestedData: [frame],
              fields: [
                { name: 'id', type: FieldType.string, values: ['1'], config: {} },
                { name: 'nested', type: FieldType.nestedFrames, values: [frame], config: {} },
              ],
              columnWidths: [100],
              defaultHeight,
              defaultNestedHeight: defaultHeight,
              typographyCtx: typographyCtx,
              hasNestedFrames: true,
              nestedRows: [{ raw: nestedRows, final: nestedRows, filterResult: emptyFilterResult }],
              nestedFields: fields,
              nestedColWidths: [100, 100, 100],
              visibleNestedRowCounts: [3],
              tableRefreshEnabled,
            });
            if (typeof rowHeight !== 'function') {
              throw new Error('Expected rowHeight to be a function');
            }
            return rowHeight({
              __index: 0,
              __depth: 1,
              data: frame,
            });
          }).result.current,
          tableRefreshEnabled
        ).toBe(defaultHeight * 4 + TABLE.SCROLLBAR_AFFORDANCE); // 3 rows + header + scrollbar
      });

      it('uses defaultNestedHeight (not defaultHeight) for the nested sub-table header', () => {
        const { fields } = setupData();
        const frame = createDataFrame({ fields });
        const fieldNames = frame.fields.map((f) => f.name);
        const frameToRecords = compileFrameToRecords(fieldNames, 'nested');
        const nestedRows = frameToRecords(frame);
        const defaultNonNestedHeight = 60;
        const defaultNestedHeight = 40;

        expectHeightWithoutNestedTablePadding(
          renderHook(() => {
            const rowHeight = useRowHeight({
              fields: [
                { name: 'id', type: FieldType.string, values: ['1'], config: {} },
                { name: 'nested', type: FieldType.nestedFrames, values: [frame], config: {} },
              ],
              columnWidths: [100],
              defaultHeight: defaultNonNestedHeight,
              defaultNestedHeight,
              typographyCtx: typographyCtx,
              hasNestedFrames: true,
              nestedRows: [{ raw: nestedRows, final: nestedRows, filterResult: emptyFilterResult }],
              nestedFields: fields,
              nestedColWidths: [100, 100, 100],
              visibleNestedRowCounts: [3],
            });
            if (typeof rowHeight !== 'function') {
              throw new Error('Expected rowHeight to be a function');
            }
            return rowHeight({
              __index: 0,
              __depth: 1,
              data: frame,
            });
          }).result.current
          // 3 nested rows + nested header (uses defaultNestedHeight, not parent defaultHeight) + scrollbar
        ).toBe(defaultNestedHeight * 4 + TABLE.SCROLLBAR_AFFORDANCE);
      });

      it('uses a string-based default height for the nested rows', () => {
        const { fields } = setupData();
        const frame = createDataFrame({ fields });
        const fieldNames = frame.fields.map((f) => f.name);
        const frameToRecords = compileFrameToRecords(fieldNames, 'nested');
        const nestedRows = frameToRecords(frame);

        expect(
          renderHook(() => {
            return useRowHeight({
              nestedData: [frame],
              fields: [
                { name: 'id', type: FieldType.string, values: ['1'], config: {} },
                { name: 'nested', type: FieldType.nestedFrames, values: [frame], config: {} },
              ],
              columnWidths: [100],
              defaultHeight: 40,
              defaultNestedHeight: 'min-content',
              typographyCtx: typographyCtx,
              hasNestedFrames: true,
              nestedRows: [{ raw: nestedRows, final: nestedRows, filterResult: emptyFilterResult }],
              nestedFields: fields,
              nestedColWidths: [100, 100, 100],
              visibleNestedRowCounts: [3],
            });
          }).result.current
        ).toBe('min-content');
      });

      it('removes the header if configured', () => {
        const { fields } = setupData();
        const frame = createDataFrame({ fields, meta: { custom: { noHeader: true } } });
        const fieldNames = frame.fields.map((f) => f.name);
        const frameToRecords = compileFrameToRecords(fieldNames, 'nested');
        const nestedRecords = frameToRecords(frame);
        const defaultHeight = 40;

        expectHeightWithoutNestedTablePadding(
          renderHook(() => {
            const rowHeight = useRowHeight({
              nestedData: [frame],
              fields: [{ name: 'nested', type: FieldType.nestedFrames, values: [frame], config: {} }],
              columnWidths: [100, 100, 100],
              defaultHeight,
              defaultNestedHeight: defaultHeight,
              typographyCtx: typographyCtx,
              hasNestedFrames: true,
              visibleNestedRowCounts: [1],
              nestedRows: [
                {
                  raw: nestedRecords,
                  final: nestedRecords,
                  filterResult: emptyFilterResult,
                },
              ],
              nestedFields: fields,
              nestedColWidths: [100, 100, 100],
            });
            if (typeof rowHeight !== 'function') {
              throw new Error('Expected rowHeight to be a function');
            }
            return rowHeight({
              __index: 0,
              __depth: 1,
              data: frame,
            });
          }).result.current
        ).toBe(defaultHeight * 3); // 3 rows (no header)
      });
    });

    // we test the cell height measurerers and getRowHeight directly to check
    //that all of that  math is working correctly. we mainly want to confirm that
    // the cache is clearing and that the local logic in this hook works.
    describe('wrapped columns', () => {
      let rows: TableRow[];
      let fieldsWithWrappedText: Field[];

      beforeEach(() => {
        const { fields, rows: _rows } = setupData();

        rows = _rows;
        fieldsWithWrappedText = fields.map((field) => {
          if (field.name === 'name') {
            return {
              ...field,
              name: 'Longer name that needs wrapping',
              config: {
                ...field.config,
                custom: {
                  ...field.config?.custom,
                  wrapText: true,
                  cellOptions: {
                    cellType: TableCellDisplayMode.Auto,
                  },
                },
              },
            };
          }
          return field;
        });
      });

      it('handles changes to default height on re-render', () => {
        const { result, rerender } = renderHook(
          ({ defaultHeight }) => {
            const rowHeight = useRowHeight({
              fields: fieldsWithWrappedText,
              columnWidths: [100, 100, 100],
              defaultHeight,
              defaultNestedHeight: defaultHeight,
              typographyCtx: typographyCtx,
              hasNestedFrames: false,
              visibleNestedRowCounts: [],
              nestedRows: [],
              nestedFields: [],
              nestedColWidths: [],
            });
            if (typeof rowHeight !== 'function') {
              throw new Error('Expected rowHeight to be a function');
            }
            return rowHeight;
          },
          {
            initialProps: { defaultHeight: 40 },
          }
        );

        expect(result.current(rows[0])).toBe(40);

        // change the column widths
        rerender({ defaultHeight: 50 });

        expect(result.current(rows[0])).toBe(50);
      });

      it('adjusts the width of the columns based on the cell padding and border', () => {
        fieldsWithWrappedText[0].values[0] = 'Annie Lennox';
        const frame = createDataFrame({ fields: fieldsWithWrappedText });
        const fieldNames = frame.fields.map((f) => f.name);
        const frameToRecords = compileFrameToRecords(fieldNames, 'nested');
        rows = frameToRecords(frame);

        const measureHeightFn = jest.fn(() => 40);
        const estimateHeightFn = jest.fn(() => 40);
        const { result } = renderHook(() => {
          const rowHeight = useRowHeight({
            fields: fieldsWithWrappedText,
            columnWidths: [100, 100, 100],
            defaultHeight: 40,
            defaultNestedHeight: 40,
            typographyCtx: { ...typographyCtx, measureHeight: measureHeightFn, estimateHeight: estimateHeightFn },
            hasNestedFrames: false,
            visibleNestedRowCounts: [],
            nestedRows: [],
            nestedFields: [],
            nestedColWidths: [],
          });
          if (typeof rowHeight !== 'function') {
            throw new Error('Expected rowHeight to be a function');
          }
          return rowHeight;
        });

        expect(result.current(rows[0])).toEqual(expect.any(Number));

        expect(measureHeightFn).toHaveBeenCalledWith(
          'Annie Lennox',
          100 - TABLE.CELL_PADDING * 2 - TABLE.BORDER_RIGHT,
          fieldsWithWrappedText[0],
          0,
          22
        );
      });

      it.each([
        { schema: 'reordered', widths: [180, 90], textWidth: 180 },
        { schema: 'extra', widths: [90, 180, 120], textWidth: 120 },
        { schema: 'hidden', widths: [180], textWidth: 180 },
        { schema: 'wrap only', widths: [90, 180], textWidth: 180 },
      ])('uses the $schema child layout for both row and expanded heights', ({ schema, widths, textWidth }) => {
        const field = (name: string, custom = {}): Field => ({
          name,
          type: FieldType.string,
          values: [name],
          config: { custom },
        });
        const first = createDataFrame({ fields: [field('a'), field('b')] });
        const wrapped = field('b', { wrapText: true });
        const child = createDataFrame({
          fields: [schema === 'hidden' ? field('a', { hideFrom: { viz: true } }) : field('a'), wrapped],
        });
        if (schema === 'reordered') {
          child.fields.reverse();
        } else if (schema === 'extra') {
          child.fields = [...first.fields, field('extra', { wrapText: true, width: 120 })];
        }

        const measureHeight = jest.fn(() => 80);
        const { result } = renderHook(() => {
          const nestedRows = useNestedRows(rows, [first, child], first, 'nested', []);
          const nestedColWidths = [90, 180];
          const getNestedLayout = createNestedLayoutGetter(nestedRows, first.fields, nestedColWidths);
          const height = useRowHeight({
            fields: [],
            columnWidths: [300],
            defaultHeight: 40,
            defaultNestedHeight: 40,
            typographyCtx: { ...typographyCtx, measureHeight, estimateHeight: () => 80 },
            hasNestedFrames: true,
            visibleNestedRowCounts: [1, 1],
            nestedRows,
            nestedFields: first.fields,
            nestedColWidths,
            getNestedLayout,
          });
          if (typeof height !== 'function') {
            throw new Error('Expected a row height function');
          }
          return { height, getNestedLayout, row: nestedRows[1].final[0] };
        });

        const { height, getNestedLayout, row } = result.current;
        expect(getNestedLayout(0).fields).toBe(first.fields);
        expect(getNestedLayout(1).widths).toEqual(widths);
        const key = schema === 'extra' ? 'extra' : 'b';
        expect(getNestedLayout(1).columnWidths.get(key)?.width).toBe(textWidth);
        const expanded = height({ __index: 1, __depth: 1 });
        const measured = height(row);
        expect(measured).toBeGreaterThan(40);
        expectHeightWithoutNestedTablePadding(expanded).toBe(
          measured + 40 + (schema === 'extra' ? TABLE.SCROLLBAR_AFFORDANCE : 0)
        );
        expect(measureHeight).toHaveBeenCalledTimes(1);
        expect(measureHeight).toHaveBeenCalledWith(
          key,
          textWidth - TABLE.CELL_PADDING * 2 - TABLE.BORDER_RIGHT,
          expect.objectContaining({ name: key }),
          0,
          22
        );
      });

      it.each(['original', 'relabeled', 'JSON'])('measures wrapped nested text with %s labels', (label) => {
        fieldsWithWrappedText[0].values[0] = 'Annie Lennox';
        const topFrame = createDataFrame({
          fields: [
            { name: 'foo', type: FieldType.string, values: ['1'] },
            {
              name: 'nested',
              type: FieldType.nestedFrames,
              values: [[createDataFrame({ fields: fieldsWithWrappedText })]],
            },
          ],
        });
        const topFrameFieldNames = topFrame.fields.map((f) => f.name);
        const frameToRecords = compileFrameToRecords(topFrameFieldNames, 'nested');
        rows = frameToRecords(topFrame);
        const nestedFrame = createDataFrame({ fields: fieldsWithWrappedText });
        if (label === 'JSON') {
          nestedFrame.fields[0] = {
            ...nestedFrame.fields[0],
            type: FieldType.other,
            values: [{ artist: 'Annie Lennox' }],
            config: {},
            state: { displayName: 'Metadata' },
          };
        } else if (label === 'relabeled') {
          nestedFrame.fields[0] = { ...nestedFrame.fields[0], state: { displayName: 'Artist' } };
        }

        const measureHeightFn = jest.fn(() => 40);
        const estimateHeightFn = jest.fn(() => 40);
        const { result } = renderHook(() => {
          const nestedRows = useNestedRows(rows, [nestedFrame], topFrame.fields[1].values[0][0], 'nested', []);
          const rowHeight = useRowHeight({
            nestedData: [nestedFrame],
            fields: topFrame.fields,
            columnWidths: [330],
            defaultHeight: 40,
            defaultNestedHeight: 40,
            typographyCtx: { ...typographyCtx, measureHeight: measureHeightFn, estimateHeight: estimateHeightFn },
            hasNestedFrames: true,
            visibleNestedRowCounts: [3],
            nestedRows,
            nestedFields: fieldsWithWrappedText,
            nestedColWidths: [100, 100, 100],
          });
          if (typeof rowHeight !== 'function') {
            throw new Error('Expected rowHeight to be a function');
          }
          if (label === 'JSON') {
            const prepared = nestedRows[0].relabeledFields?.[0];
            expect(prepared?.display?.(prepared.values[0]).text).toContain('Annie Lennox');
          }
          return () => rowHeight(nestedRows[0].final[0]);
        });

        expect(result.current()).toEqual(expect.any(Number));
        if (label === 'JSON') {
          return;
        }
        expect(measureHeightFn).toHaveBeenCalledWith(
          'Annie Lennox',
          100 - TABLE.CELL_PADDING * 2 - TABLE.BORDER_RIGHT,
          nestedFrame.fields[0],
          0,
          22
        );
      });

      it('handles wrapped Time fields in nested frames (uses display-formatted value)', () => {
        const FORMATTED_TIME = '2024-03-26 14:30:00';
        const EPOCH_MS = 1711462200000;

        const nestedFieldsWithTime: Field[] = [
          {
            name: 'Time',
            type: FieldType.time,
            values: [EPOCH_MS, EPOCH_MS, EPOCH_MS],
            config: { custom: { wrapText: true } },
            display: jest.fn(() => ({ text: FORMATTED_TIME, numeric: EPOCH_MS, color: undefined, title: undefined })),
          },
        ];

        const topFrame = createDataFrame({
          fields: [
            { name: 'foo', type: FieldType.string, values: ['1'] },
            {
              name: 'nested',
              type: FieldType.nestedFrames,
              values: [[createDataFrame({ fields: nestedFieldsWithTime })]],
            },
          ],
        });
        const nestedFrame = createDataFrame({ fields: nestedFieldsWithTime });
        const fieldNames = nestedFrame.fields.map((f) => f.name);
        const nestedFrameToRecords = compileFrameToRecords(fieldNames, 'nested');
        const nestedRows = nestedFrameToRecords(nestedFrame, 0);

        const measureHeightFn = jest.fn(() => 40);
        const estimateHeightFn = jest.fn(() => 40);
        const { result } = renderHook(() => {
          const rowHeight = useRowHeight({
            nestedData: [nestedFrame],
            fields: topFrame.fields,
            columnWidths: [330],
            defaultHeight: 40,
            defaultNestedHeight: 40,
            typographyCtx: { ...typographyCtx, measureHeight: measureHeightFn, estimateHeight: estimateHeightFn },
            hasNestedFrames: true,
            visibleNestedRowCounts: [3],
            nestedRows: [{ raw: nestedRows, final: nestedRows, filterResult: emptyFilterResult }],
            nestedFields: nestedFieldsWithTime,
            nestedColWidths: [200],
          });
          if (typeof rowHeight !== 'function') {
            throw new Error('Expected rowHeight to be a function');
          }
          return rowHeight;
        });

        result.current(nestedRows[0]);

        // The measurer must receive the display-formatted string, not the raw epoch timestamp
        expect(measureHeightFn).toHaveBeenCalledWith(
          FORMATTED_TIME,
          200 - TABLE.CELL_PADDING * 2 - TABLE.BORDER_RIGHT,
          nestedFieldsWithTime[0],
          0,
          22
        );
      });

      it('uses a string-based default height when set', () => {
        const { fields } = setupData();
        const { result } = renderHook(() => {
          return useRowHeight({
            fields,
            columnWidths: [100, 100, 100],
            defaultHeight: 'min-content',
            defaultNestedHeight: 40,
            typographyCtx: typographyCtx,
            hasNestedFrames: false,
            visibleNestedRowCounts: [],
            nestedRows: [],
            nestedFields: [],
            nestedColWidths: [],
          });
        });
        expect(result.current).toBe('min-content');
      });
    });
  });

  describe('useReducerEntries', () => {
    it('should return the correct reducers for a field', () => {
      const { fields, rows } = setupData();
      fields[0].config.custom = {
        footer: {
          reducers: [ReducerID.first],
        },
      };
      fields[1].config.custom = {
        footer: {
          reducers: [ReducerID.mean, 'max', 'min', ReducerID.first],
        },
      };

      const { result } = renderHook(() => useReducerEntries(fields[0], rows, 'name', 0));
      expect(result.current).toEqual([[ReducerID.first, 'Alice']]);

      const { result: result2 } = renderHook(() => useReducerEntries(fields[1], rows, 'age', 0));
      expect(result2.current).toEqual([
        [ReducerID.mean, '30'],
        ['max', '35'],
        ['min', '25'],
        [ReducerID.first, '30'],
      ]);
    });

    it('should return an empty array if no reducers are configured', () => {
      const { fields, rows } = setupData();
      const { result } = renderHook(() => useReducerEntries(fields[0], rows, 'name', 0));
      expect(result.current).toEqual([]);
    });

    it('should return an empty array if all of the reducers are numeric and the field non-numeric', () => {
      const { fields, rows } = setupData();
      fields[0].config.custom = {
        footer: {
          reducers: [ReducerID.mean, 'max'],
        },
      };

      const { result } = renderHook(() => useReducerEntries(fields[0], rows, 'name', 0));
      expect(result.current).toEqual([]);
    });

    it('should return null for non-numeric fields for numeric reducers', () => {
      const { fields, rows } = setupData();
      fields[0].config.custom = {
        footer: {
          reducers: [ReducerID.mean, ReducerID.first],
        },
      };
      const { result } = renderHook(() => useReducerEntries(fields[0], rows, 'name', 0));
      expect(result.current).toEqual([
        [ReducerID.mean, null],
        [ReducerID.first, 'Alice'],
      ]);
    });

    it('should return null when the colIdx is not 0 for the countAll reducer', () => {
      const { fields, rows } = setupData();
      fields[0].config.custom = {
        footer: {
          reducers: [ReducerID.countAll, ReducerID.first],
        },
      };

      const { result } = renderHook(() => useReducerEntries(fields[0], rows, 'name', 1));
      expect(result.current).toEqual([
        [ReducerID.countAll, null],
        [ReducerID.first, 'Alice'],
      ]);
    });

    it('should return null (and should not throw) for an unknown reducer', () => {
      const { fields, rows } = setupData();
      fields[0].config.custom = {
        footer: {
          reducers: ['unknownReducer', ReducerID.first],
        },
      };

      const { result } = renderHook(() => useReducerEntries(fields[0], rows, 'name', 0));
      expect(result.current).toEqual([
        ['unknownReducer', null],
        [ReducerID.first, 'Alice'],
      ]);
    });

    it('should format the value for most reducers', () => {
      const { fields, rows } = setupData();
      fields[1].config.custom = {
        footer: {
          reducers: [ReducerID.mean, ReducerID.first],
        },
      };
      fields[1].display = (v) => ({ text: `$${v}`, numeric: v as number });
      const { result } = renderHook(() => useReducerEntries(fields[1], rows, 'age', 0));
      expect(result.current).toEqual([
        [ReducerID.mean, '$30'],
        [ReducerID.first, '$30'],
      ]);
    });

    it.each([ReducerID.count, ReducerID.countAll])('should not format the value for the %s reducer', (reducerId) => {
      const { fields, rows } = setupData();
      fields[1].config.custom = {
        footer: {
          reducers: [reducerId, ReducerID.first],
        },
      };
      fields[1].display = (v) => ({ text: `${v} years`, numeric: v as number });

      const { result } = renderHook(() => useReducerEntries(fields[1], rows, 'age', 0));
      expect(result.current).toEqual([
        [reducerId, '3'],
        [ReducerID.first, '30 years'],
      ]);
    });

    it('should recalculate when the rows change but the row count stays the same', () => {
      const { fields, rows } = setupData();
      fields[1].config.custom = {
        footer: {
          reducers: [ReducerID.sum],
        },
      };

      const { result, rerender } = renderHook(({ rows }) => useReducerEntries(fields[1], rows, 'age', 0), {
        initialProps: { rows: [rows[0]] },
      });
      expect(result.current).toEqual([[ReducerID.sum, '30']]);

      rerender({ rows: [rows[1]] });
      expect(result.current).toEqual([[ReducerID.sum, '25']]);
    });

    it('should not change order-sensitive reducers when the rows are sorted', () => {
      const { fields, rows } = setupData();
      fields[1].config.custom = {
        footer: {
          reducers: [ReducerID.first, ReducerID.last],
        },
      };

      const { result, rerender } = renderHook(({ rows }) => useReducerEntries(fields[1], rows, 'age', 0), {
        initialProps: { rows },
      });
      expect(result.current).toEqual([
        [ReducerID.first, '30'],
        [ReducerID.last, '35'],
      ]);

      rerender({ rows: [rows[2], rows[0], rows[1]] });
      expect(result.current).toEqual([
        [ReducerID.first, '30'],
        [ReducerID.last, '35'],
      ]);
    });
  });

  describe('useNestedColWidths', () => {
    function makeFields(names: string[], width = 100): Field[] {
      return names.map((name) => ({
        name,
        type: FieldType.string,
        config: { custom: { width } },
        values: [],
      }));
    }

    it('keeps extra and renamed widths across grid updates without changing reference measurements', () => {
      const fields = makeFields(['a', 'b']);
      const entries = [makeFields(['a', 'b', 'extra']), makeFields(['a', 'renamed'], 0)].map((relabeledFields) => ({
        raw: [],
        final: [],
        filterResult: emptyFilterResult,
        relabeledFields,
      }));
      const { result } = renderHook(() => useNestedColWidths({ nestedVisibleFields: fields, availableWidth: 300 }));
      const layout = (index: number) =>
        createNestedLayoutGetter(
          entries,
          fields,
          result.current.nestedFieldWidths,
          result.current.nestedColWidths
        )(index);
      const resize = (index: number, key: string, width: number) => {
        const previous = layout(index).columnWidths;
        const next = new Map(previous);
        next.set(key, { type: 'resized', width });
        act(() => result.current.handleNestedColumnWidthsChange(next, previous));
      };

      resize(0, 'extra', 190);
      resize(1, 'a', 125);
      resize(0, 'b', 140);
      expect(layout(1).widths).toEqual([125, 140]);
      resize(1, 'renamed', 220);

      expect(result.current.nestedFieldWidths).toEqual([125, 140]);
      expect([...layout(2).columnWidths.keys()]).toEqual(['a', 'b']);
      expect(layout(0).widths).toEqual([125, 140, 190]);
      expect(layout(0).columnWidths.get('extra')?.width).toBe(190);
      expect(layout(1).widths).toEqual([125, 220]);
      expect(layout(1).columnWidths.get('renamed')?.width).toBe(220);
    });

    it('uses the larger of default and minimum width for unmatched auto columns', () => {
      const fields = makeFields(['a']);
      const relabeledFields = makeFields(['a', 'small', 'large']);
      relabeledFields[1].config.custom = { minWidth: COLUMN.DEFAULT_WIDTH - 10 };
      relabeledFields[2].config.custom = { minWidth: COLUMN.DEFAULT_WIDTH + 10 };
      const entries = [{ raw: [], final: [], filterResult: emptyFilterResult, relabeledFields }];
      const layout = createNestedLayoutGetter(entries, fields, [100])(0);

      expect(layout.widths).toEqual([100, COLUMN.DEFAULT_WIDTH, COLUMN.DEFAULT_WIDTH + 10]);
    });

    it('initializes nestedFieldWidths and nestedColWidths from schema', () => {
      const fields = makeFields(['a', 'b']);
      const { result } = renderHook(() => useNestedColWidths({ nestedVisibleFields: fields, availableWidth: 300 }));

      expect(result.current.nestedFieldWidths).toEqual([100, 100]);
      expect(result.current.nestedColWidths.get('a')).toEqual({ type: 'resized', width: 100 });
      expect(result.current.nestedColWidths.get('b')).toEqual({ type: 'resized', width: 100 });
    });

    it('re-flows auto (unconfigured) column widths when the panel width changes', () => {
      const fields: Field[] = ['a', 'b'].map((name) => ({ name, type: FieldType.string, config: {}, values: [] }));
      const { result, rerender } = renderHook(
        ({ availableWidth }: { availableWidth: number }) =>
          useNestedColWidths({ nestedVisibleFields: fields, availableWidth }),
        { initialProps: { availableWidth: 300 } }
      );

      const before = [...result.current.nestedFieldWidths];
      rerender({ availableWidth: 600 });
      const after = result.current.nestedFieldWidths;

      // widening the panel widens the auto-sized nested columns (previously they stayed put until a
      // structure change, so they ignored panel resize).
      expect(after[0]).toBeGreaterThan(before[0]);
      expect(after[1]).toBeGreaterThan(before[1]);
    });

    it('preserves a manual nested resize across a panel resize before it persists to config', () => {
      const fields = makeFields(['a', 'b']); // configured width 100 each
      const { result, rerender } = renderHook(
        ({ availableWidth }: { availableWidth: number }) =>
          useNestedColWidths({ nestedVisibleFields: fields, availableWidth }),
        { initialProps: { availableWidth: 300 } }
      );

      // user drags column 'a' — local widths update immediately; config persists later on pointer-up.
      act(() => {
        result.current.handleNestedColumnWidthsChange(new Map([['a', { type: 'resized', width: 250 }]]));
      });
      expect(result.current.nestedFieldWidths[0]).toBe(250);

      // a panel resize lands before the drag persists — it must not overwrite the in-progress resize.
      rerender({ availableWidth: 600 });
      expect(result.current.nestedFieldWidths[0]).toBe(250);
    });

    it('handleNestedColumnWidthsChange updates nestedFieldWidths and nestedColWidths', () => {
      const fields = makeFields(['a', 'b']);
      const { result } = renderHook(() => useNestedColWidths({ nestedVisibleFields: fields, availableWidth: 300 }));

      act(() => {
        result.current.handleNestedColumnWidthsChange(
          new Map([
            ['a', { type: 'resized', width: 200 }],
            ['b', { type: 'resized', width: 150 }],
          ])
        );
      });

      expect(result.current.nestedFieldWidths).toEqual([200, 150]);
      expect(result.current.nestedColWidths.get('a')).toEqual({ type: 'resized', width: 200 });
      expect(result.current.nestedColWidths.get('b')).toEqual({ type: 'resized', width: 150 });
    });

    it('handleNestedColumnWidthsChange preserves existing width for missing columns', () => {
      const fields = makeFields(['a', 'b']);
      const { result } = renderHook(() => useNestedColWidths({ nestedVisibleFields: fields, availableWidth: 300 }));

      act(() => {
        // only update 'a', leave 'b' absent from the map
        result.current.handleNestedColumnWidthsChange(new Map([['a', { type: 'resized', width: 250 }]]));
      });

      expect(result.current.nestedFieldWidths).toEqual([250, 100]);
    });

    it('resets to schema widths when field schema changes', () => {
      const fields = makeFields(['a', 'b']);
      const { result, rerender } = renderHook(
        ({ nestedVisibleFields, structureRev }: { nestedVisibleFields: Field[]; structureRev: number }) =>
          useNestedColWidths({ nestedVisibleFields, availableWidth: 300, structureRev }),
        { initialProps: { nestedVisibleFields: fields, structureRev: 1 } }
      );

      // simulate a user drag
      act(() => {
        result.current.handleNestedColumnWidthsChange(
          new Map([
            ['a', { type: 'resized', width: 200 }],
            ['b', { type: 'resized', width: 200 }],
          ])
        );
      });
      expect(result.current.nestedFieldWidths).toEqual([200, 200]);

      // now the field schema changes (different configured width) — structureRev bumped to signal the change
      const newFields = makeFields(['a', 'b'], 120);
      rerender({ nestedVisibleFields: newFields, structureRev: 2 });

      expect(result.current.nestedFieldWidths).toEqual([120, 120]);
    });

    it('resets when a new field is added', () => {
      const fields = makeFields(['a', 'b']);
      const { result, rerender } = renderHook(
        ({ nestedVisibleFields, structureRev }: { nestedVisibleFields: Field[]; structureRev: number }) =>
          useNestedColWidths({ nestedVisibleFields, availableWidth: 300, structureRev }),
        { initialProps: { nestedVisibleFields: fields, structureRev: 1 } }
      );

      // simulate a user drag on the original columns
      act(() => {
        result.current.handleNestedColumnWidthsChange(
          new Map([
            ['a', { type: 'resized', width: 200 }],
            ['b', { type: 'resized', width: 200 }],
          ])
        );
      });

      const fieldsWithExtra = makeFields(['a', 'b', 'c']);
      rerender({ nestedVisibleFields: fieldsWithExtra, structureRev: 2 });

      expect(result.current.nestedFieldWidths).toHaveLength(3);
      expect(result.current.nestedFieldWidths).toEqual([100, 100, 100]);
    });

    it('does not reset on re-render if schema is unchanged (stable between drags)', () => {
      const fields = makeFields(['a', 'b']);
      const { result, rerender } = renderHook(
        ({ nestedVisibleFields, availableWidth }: { nestedVisibleFields: Field[]; availableWidth: number }) =>
          useNestedColWidths({ nestedVisibleFields, availableWidth }),
        { initialProps: { nestedVisibleFields: fields, availableWidth: 300 } }
      );

      act(() => {
        result.current.handleNestedColumnWidthsChange(
          new Map([
            ['a', { type: 'resized', width: 200 }],
            ['b', { type: 'resized', width: 200 }],
          ])
        );
      });
      expect(result.current.nestedFieldWidths).toEqual([200, 200]);

      // rerender with same fields reference — state must be preserved
      rerender({ nestedVisibleFields: fields, availableWidth: 300 });

      expect(result.current.nestedFieldWidths).toEqual([200, 200]);
    });
  });

  describe('useColWidths', () => {
    function makeFields(names: string[]): Field[] {
      return names.map((name) => ({
        name,
        type: FieldType.string,
        config: {},
        values: [],
      }));
    }

    it('recomputes widths when reset key changes without new field objects', () => {
      const fields = makeFields(['a', 'b']);
      const { result, rerender } = renderHook(
        ({ resetKey }: { resetKey?: symbol }) => useColWidths(fields, 600, undefined, resetKey),
        { initialProps: { resetKey: undefined as symbol | undefined } }
      );

      expect(result.current[0]).toEqual([300, 300]);

      fields[0].config.custom = { width: 100 };
      rerender({ resetKey: Symbol() });
      expect(result.current[0]).toEqual([100, 500]);

      fields[0].config.custom = {};
      rerender({ resetKey: Symbol() });

      expect(result.current[0]).toEqual([300, 300]);
    });
  });

  describe('useRowCompiler', () => {
    it('returns a converter that maps a frame to rows with column getters and metadata', () => {
      const frame = createDataFrame({
        fields: [
          { name: 'time', type: FieldType.number, values: [1, 2] },
          { name: 'value', type: FieldType.string, values: ['a', 'b'] },
        ],
      });

      const { result } = renderHook(() => useRowCompiler(frame));
      const rows = result.current(frame);

      expect(rows).toHaveLength(2);
      expect(rows[0]).toMatchObject({ __depth: 0, __index: 0, time: 1, value: 'a' });
      expect(rows[1]).toMatchObject({ __depth: 0, __index: 1, time: 2, value: 'b' });
    });

    it('resolves column keys from the display name rather than the raw field name', () => {
      const frame = createDataFrame({
        fields: [{ name: 'raw', type: FieldType.number, values: [1] }],
      });
      // getDisplayName reads field.state.displayName; set it directly since
      // createDataFrame does not derive it from config here.
      frame.fields[0].state = { displayName: 'Display' };

      const { result } = renderHook(() => useRowCompiler(frame));
      const rows = result.current(frame);

      expect(rows[0].Display).toBe(1);
    });

    it('emits an expander placeholder row for non-empty nested frames and hides the nested column', () => {
      const child = createDataFrame({
        fields: [{ name: 'inner', type: FieldType.number, values: [10] }],
      });
      const frame = createDataFrame({
        fields: [
          { name: 'id', type: FieldType.string, values: ['x', 'y'] },
          { name: 'nested', type: FieldType.nestedFrames, values: [[child], undefined] },
        ],
      });

      const { result } = renderHook(() => useRowCompiler(frame, 'nested'));
      const rows = result.current(frame);

      // 'x' has a nested frame -> data row + expander placeholder; 'y' has none -> data row only.
      expect(rows).toHaveLength(3);
      expect(rows[0]).toMatchObject({ __depth: 0, __index: 0, id: 'x' });
      expect(rows[1]).toMatchObject({ __depth: 1, __index: 0 });
      expect(rows[2]).toMatchObject({ __depth: 0, __index: 1, id: 'y' });
      // the nested-frames column is not exposed as a data key.
      expect(rows[0].nested).toBeUndefined();
    });

    it('tags rows with __parentIndex when a nested row index is passed to the converter', () => {
      const frame = createDataFrame({
        fields: [{ name: 'value', type: FieldType.number, values: [1, 2] }],
      });

      const { result } = renderHook(() => useRowCompiler(frame));
      const rows = result.current(frame, 7);

      expect(rows[0].__parentIndex).toBe(7);
      expect(rows[1].__parentIndex).toBe(7);
    });

    it('returns a stable converter across re-renders when field names are unchanged', () => {
      const frame = createDataFrame({
        fields: [{ name: 'value', type: FieldType.number, values: [1] }],
      });

      const { result, rerender } = renderHook(() => useRowCompiler(frame));
      const first = result.current;
      rerender();

      expect(result.current).toBe(first);
    });

    it('keeps the same converter when the frame identity changes but field names do not', () => {
      const makeFrame = () => createDataFrame({ fields: [{ name: 'value', type: FieldType.number, values: [1] }] });

      const { result, rerender } = renderHook(({ frame }) => useRowCompiler(frame), {
        initialProps: { frame: makeFrame() },
      });
      const first = result.current;

      rerender({ frame: makeFrame() });

      expect(result.current).toBe(first);
    });

    it('returns a new converter when the field display names change', () => {
      const frameA = createDataFrame({
        fields: [{ name: 'a', type: FieldType.number, values: [1] }],
      });
      const frameB = createDataFrame({
        fields: [{ name: 'b', type: FieldType.number, values: [1] }],
      });

      const { result, rerender } = renderHook(({ frame }) => useRowCompiler(frame), {
        initialProps: { frame: frameA },
      });
      const first = result.current;

      rerender({ frame: frameB });

      expect(result.current).not.toBe(first);
    });

    it('returns a new converter when nestedFramesFieldName changes', () => {
      const frame = createDataFrame({
        fields: [{ name: 'value', type: FieldType.number, values: [1] }],
      });

      const { result, rerender } = renderHook(
        ({ nestedName }: { nestedName?: string }) => useRowCompiler(frame, nestedName),
        { initialProps: { nestedName: undefined as string | undefined } }
      );
      const first = result.current;

      rerender({ nestedName: 'nested' });

      expect(result.current).not.toBe(first);
    });
  });
});

describe('useScrollShadows', () => {
  it('does not insert new CSS rules when shadow width changes', () => {
    const element = document.createElement('div');
    Object.defineProperties(element, {
      scrollHeight: { value: 1000 },
      clientHeight: { value: 200 },
      offsetHeight: { value: 210 },
      clientWidth: { value: 400, configurable: true },
    });
    element.style.gridTemplateColumns = '1000px';
    const ref = { current: { element } as DataGridHandle };
    const { result, rerender } = renderHook(() => useScrollShadows(ref, true, { topOffset: 30, bottomOffset: 20 }));
    expect(result.current).toMatchObject({ top: false, bottom: true, scrollbarHeight: 10 });
    const insertedRules = Object.keys(cache.inserted).length;

    for (let width = 401; width <= 420; width++) {
      Object.defineProperty(element, 'clientWidth', { value: width });
      rerender();
    }

    expect(Object.keys(cache.inserted)).toHaveLength(insertedRules);
  });

  it('keeps the same class name and drives shadow opacity through custom properties', () => {
    const element = document.createElement('div');
    Object.defineProperties(element, {
      scrollHeight: { value: 1000 },
      clientHeight: { value: 200 },
      offsetHeight: { value: 200 },
    });
    const ref = { current: { element } as DataGridHandle };
    const { result } = renderHook(() => useScrollShadows(ref, true, { topOffset: 30, bottomOffset: 20 }));
    const { className } = result.current;

    act(() => {
      element.scrollTop = 400;
      result.current.onScroll();
    });
    expect(result.current.className).toBe(className);
    expect(result.current.style).toMatchObject({
      '--table-scroll-shadow-top-opacity': '1',
      '--table-scroll-shadow-bottom-opacity': '1',
    });

    act(() => {
      element.scrollTop = 800;
      result.current.onScroll();
    });
    expect(result.current.className).toBe(className);
    expect(result.current.style).toMatchObject({
      '--table-scroll-shadow-top-opacity': '1',
      '--table-scroll-shadow-bottom-opacity': '0',
    });

    act(() => {
      element.scrollTop = 0;
      result.current.onScroll();
    });
    expect(result.current.className).toBe(className);
    expect(result.current.style).toMatchObject({
      '--table-scroll-shadow-top-opacity': '0',
      '--table-scroll-shadow-bottom-opacity': '1',
    });
  });

  it('tracks scroll edges without rerendering between visibility transitions', () => {
    const wrapper = document.createElement('div');
    const element = document.createElement('div');
    wrapper.appendChild(element);
    Object.defineProperties(element, {
      scrollHeight: { value: 1000 },
      clientHeight: { value: 200 },
      offsetHeight: { value: 210, configurable: true },
    });
    const ref = { current: { element } as DataGridHandle };
    let count = 0;
    const { result, rerender } = renderHook(
      ({ enabled }) => {
        count++;
        return useScrollShadows(ref, enabled, { topOffset: 30, bottomOffset: 20 });
      },
      { initialProps: { enabled: true } }
    );

    expect(result.current).toMatchObject({ top: false, bottom: true });
    expect(result.current.scrollbarHeight).toBe(10);

    act(() => {
      element.scrollTop = 100;
      result.current.onScroll();
    });
    expect(result.current).toMatchObject({ top: true, bottom: true });
    const countAfterTransition = count;
    act(() => {
      element.scrollTop = 200;
      result.current.onScroll();
    });
    expect(count).toBe(countAfterTransition);

    rerender({ enabled: true });
    expect(result.current).toMatchObject({ top: true, bottom: true });

    act(() => {
      element.scrollTop = 800;
      result.current.onScroll();
    });
    expect(result.current).toMatchObject({ top: true, bottom: false });

    Object.defineProperty(element, 'offsetHeight', { value: 200 });
    rerender({ enabled: true });
    expect(result.current.scrollbarHeight).toBe(0);

    rerender({ enabled: false });
    expect(result.current).toMatchObject({ top: false, bottom: false, className: '' });
    element.scrollTop = 0;
    rerender({ enabled: true });
    expect(result.current).toMatchObject({ top: false, bottom: true });
  });
});

describe('useColumnWidthReset', () => {
  it('clears overrides when their count drops and accepts subsequent resize measurements', () => {
    const { result, rerender } = renderHook(({ count }) => useColumnWidthReset(count), {
      initialProps: { count: 2 },
    });
    expect(result.current.columnWidths).toBeUndefined();

    rerender({ count: 1 });
    expect(result.current.columnWidths).toEqual(new Map());
    const resetKey = result.current.resetKey;

    act(() => result.current.setColumnWidths(new Map([['value', { type: 'resized', width: 240 }]])));
    rerender({ count: 1 });
    expect(result.current.columnWidths).toEqual(new Map([['value', { type: 'resized', width: 240 }]]));
    expect(result.current.resetKey).toBe(resetKey);

    rerender({ count: 2 });
    expect(result.current.columnWidths).toEqual(new Map([['value', { type: 'resized', width: 240 }]]));
    rerender({ count: 0 });
    expect(result.current.columnWidths).toEqual(new Map());
    expect(result.current.resetKey).not.toBe(resetKey);
  });
});

describe('useTypographyCtx', () => {
  it('shares one body context across hook instances using the same theme', () => {
    const theme = createTheme();
    const { result: firstResult } = renderHook(() => useTypographyCtx(theme));
    const { result: secondResult } = renderHook(() => useTypographyCtx(theme));

    expect(secondResult.current).toBe(firstResult.current);
  });

  it('keeps the same context across rerenders with the same theme', () => {
    const theme = createTheme();
    const { result, rerender } = renderHook(({ theme }) => useTypographyCtx(theme), {
      initialProps: { theme },
    });
    const first = result.current;

    rerender({ theme });

    expect(result.current).toBe(first);
  });

  it('creates a new context when the theme object changes', () => {
    const firstTheme = createTheme();
    const secondTheme = createTheme();
    const { result, rerender } = renderHook(({ theme }) => useTypographyCtx(theme), {
      initialProps: { theme: firstTheme },
    });
    const first = result.current;

    rerender({ theme: secondTheme });

    expect(result.current).not.toBe(first);
  });

  it('recomputes when the typography cache is invalidated without a theme change', () => {
    const theme = createTheme();
    const { result } = renderHook(() => useTypographyCtx(theme));
    const first = result.current;

    act(() => __resetTypographyContextCacheForTests());

    expect(result.current).not.toBe(first);
  });
});

describe('useHeaderTypographyCtx', () => {
  it('shares the medium-weight context across hook instances and keeps it separate from body text', () => {
    const theme = createTheme();
    const body = renderHook(() => useTypographyCtx(theme)).result.current;
    const firstHeader = renderHook(() => useHeaderTypographyCtx(theme)).result.current;
    const secondHeader = renderHook(() => useHeaderTypographyCtx(theme)).result.current;

    expect(secondHeader).toBe(firstHeader);
    expect(firstHeader).not.toBe(body);
    expect(body.ctx.font).toBe(`${theme.typography.fontSize}px ${theme.typography.fontFamily}`);
    expect(firstHeader.ctx.font).toBe(
      `${theme.typography.fontWeightMedium} ${theme.typography.fontSize}px ${theme.typography.fontFamily}`
    );
  });

  it('recomputes when the typography cache is invalidated without a theme change', () => {
    const theme = createTheme();
    const { result } = renderHook(() => useHeaderTypographyCtx(theme));
    const first = result.current;

    act(() => __resetTypographyContextCacheForTests());

    expect(result.current).not.toBe(first);
  });
});
