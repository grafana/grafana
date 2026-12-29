import { debounce, isEqual } from 'lodash';
import {
  useState,
  useSyncExternalStore,
  useMemo,
  useCallback,
  useRef,
  useLayoutEffect,
  type RefObject,
  type CSSProperties,
  useEffect,
} from 'react';

import {
  createDataFrame,
  type DataFrame,
  type Field,
  FieldType,
  formattedValueToString,
  type GrafanaTheme2,
  reduceField,
  ReducerID,
} from '@grafana/data';
import {
  type Column,
  type ColumnWidths,
  type DataGridHandle,
  type DataGridProps,
  type SortColumn,
} from '@grafana/react-data-grid';
import { type MatcherScope } from '@grafana/schema';

import { useStyles2, useTheme2 } from '../../../themes/ThemeContext';
import { type TableColumnResizeActionCallback } from '../types';

import { useTableFilters, useHeaderFilterState } from './TableFilterContext';
import { buildCellHeightMeasurers } from './cellHeightMeasurers';
import {
  CELL_HORIZONTAL_CHROME,
  COLUMN,
  FIRST_COLUMN_EXTRA_PADDING,
  getPaginationChromeHeight,
  NESTED_TABLE_VERTICAL_PADDING,
  REFRESHED_NESTED_TABLE_VERTICAL_PADDING,
  SCROLL_SHADOW_THRESHOLD,
  TABLE,
} from './constants';
import { getColumnMenuOptions } from './menuOptions';
import { prepareFieldsForDisplay } from './render-hooks';
import { getScrollShadowStyles, IS_SAFARI_26 } from './styles';
import { transformTableFilters } from './transformations/rowProjection';
import {
  type GetActionsFunctionLocal,
  type NestedRowEntry,
  type SortByBehavior,
  type TableRow,
  type TableSortByFieldState,
  type TableSummaryRow,
  type TypographyCtx,
  type TextWrapFallback,
} from './types';
import {
  getDisplayName,
  getHeaderAffordanceWidth,
  applySort,
  getColumnTypes,
  getRowHeight,
  computeColWidths,
  computeContentAwareColWidths,
  buildNestedColumnWidthsMap,
  buildHeaderHeightMeasurers,
  compileFrameToRecords,
  extractPixelValue,
  getTypographyContext,
  getTypographyContextCacheGeneration,
  isFieldFilterable,
  isVisibleField,
  RESERVED_ROW_KEYS,
  subscribeToTypographyContextCache,
} from './utils';

export function useFilteredRows(rows: TableRow[], fields: Field[]) {
  const view = useTableFilters();
  const filterResult = useMemo(() => transformTableFilters(rows, fields, view?.filters ?? []), [rows, fields, view]);
  return { rows: filterResult.filteredRows, filterResult };
}

export interface SortedRowsOptions {
  hasNestedFrames?: boolean;
  initialSortBy?: TableSortByFieldState[];
}

export interface SortedRowsResult {
  rows: TableRow[];
  sortColumns: SortColumn[];
  setSortColumns: React.Dispatch<React.SetStateAction<SortColumn[]>>;
}

interface ManagedSortProps {
  sortByBehavior: SortByBehavior;
  setSortColumns: React.Dispatch<React.SetStateAction<SortColumn[]>>;
  sortBy?: TableSortByFieldState[];
}

export function useManagedSort({ sortByBehavior, setSortColumns, sortBy }: ManagedSortProps) {
  useEffect(() => {
    if (sortByBehavior === 'managed' && sortBy) {
      setSortColumns(
        sortBy.map(({ displayName, desc }) => ({
          columnKey: displayName,
          direction: desc === true ? 'DESC' : 'ASC',
        }))
      );
    }
  }, [setSortColumns, sortBy, sortByBehavior]);
}

export function useSortedRows(
  rows: TableRow[],
  fields: Field[],
  nestedFields: Field[],
  { initialSortBy, hasNestedFrames }: SortedRowsOptions
): SortedRowsResult {
  const allFields = useMemo(() => [...fields, ...nestedFields], [fields, nestedFields]);
  const initialSortColumns = useMemo<SortColumn[]>(
    () =>
      initialSortBy?.flatMap(({ displayName, desc }) => {
        if (!allFields.some((f) => getDisplayName(f) === displayName)) {
          return [];
        }
        return [
          {
            columnKey: displayName,
            direction: desc ? ('DESC' as const) : ('ASC' as const),
          },
        ];
      }) ?? [],
    [] // eslint-disable-line react-hooks/exhaustive-deps
  );
  const [sortColumns, setSortColumns] = useState<SortColumn[]>(initialSortColumns);
  const columnTypes = useMemo(() => getColumnTypes(fields), [fields]);

  const sortedRows = useMemo(
    () => applySort(rows, fields, sortColumns, columnTypes, hasNestedFrames),
    [rows, fields, sortColumns, columnTypes, hasNestedFrames]
  );

  return {
    rows: sortedRows,
    sortColumns,
    setSortColumns,
  };
}

/**
 * Notify when the table's filtered + sorted parent-row order changes.
 */
export function useNotifyDisplayedRowIndices(
  sortedRows: TableRow[],
  onDisplayedRowIndicesChange?: (rowIndices: number[]) => void
) {
  const callbackRef = useRef(onDisplayedRowIndicesChange);
  useLayoutEffect(() => {
    callbackRef.current = onDisplayedRowIndicesChange;
  }, [onDisplayedRowIndicesChange]);
  const prevIndicesRef = useRef<number[] | undefined>(undefined);

  useEffect(() => {
    const callback = callbackRef.current;
    if (!callback) {
      return;
    }

    const indices: number[] = [];
    let hasDifferences = !prevIndicesRef.current;
    for (let i = 0; i < sortedRows.length; i++) {
      const row = sortedRows[i];
      if (row.__depth === 0) {
        if (!hasDifferences && prevIndicesRef.current?.[indices.length] !== row.__index) {
          hasDifferences = true;
        }
        indices.push(row.__index);
      }
    }
    if (!hasDifferences && prevIndicesRef.current?.length !== indices.length) {
      hasDifferences = true;
    }
    if (!hasDifferences) {
      return;
    }

    prevIndicesRef.current = indices;
    callback(indices);
  }, [sortedRows]);
}

export interface PaginatedRowsOptions {
  tableRefreshEnabled?: boolean;
  transparent?: boolean;
  height: number;
  width: number;
  rowHeight: NonNullable<CSSProperties['height']> | ((row: TableRow) => number);
  headerHeight: number;
  footerHeight: number;
  paginationHeight?: number;
  enabled: boolean;
  hasNestedFrames?: boolean;
  /** Whether the panel has dropped its own padding — the pagination controls then need their own bottom margin. */
  noPanelPadding?: boolean;
  /** When set to a positive value, fixes the number of rows per page instead of deriving it from the panel height. */
  pageSize?: number;
}

export interface PaginatedRowsResult {
  rows: TableRow[];
  page: number;
  setPage: React.Dispatch<React.SetStateAction<number>>;
  numPages: number;
  numRows: number;
  rowsPerPage: number;
  pageRangeStart: number;
  pageRangeEnd: number;
  smallPagination: boolean;
}

export function usePaginatedRows(
  rows: TableRow[],
  {
    height,
    width,
    headerHeight,
    footerHeight,
    rowHeight,
    enabled,
    hasNestedFrames,
    pageSize,
    noPanelPadding,
    tableRefreshEnabled = false,
    transparent,
  }: PaginatedRowsOptions
): PaginatedRowsResult {
  // TODO: allow persisted page selection via url
  const [page, setPage] = useState(0);
  const numRows = useMemo(() => rows.filter((r) => r.__depth === 0).length, [rows]);

  // calculate average row height if row height is variable.
  const avgRowHeight = useMemo(() => {
    if (!enabled) {
      return 0;
    }

    if (typeof rowHeight === 'number') {
      return rowHeight;
    }

    // when using auto-sized rows, we're just going to have to pick a number. the alternative
    // is to measure each row, which we could do but would be expensive.
    if (typeof rowHeight === 'string') {
      return TABLE.MAX_CELL_HEIGHT;
    }

    // we'll just measure 100 rows to estimate (skipping nested rows. we don't want to consider nested rows to avoid hiding and showing
    // them as they are collapsed and expanded)
    let sum = 0;
    let count = 0;
    for (let i = 0; i < Math.min(100, rows.length); i++) {
      const row = rows[i];
      if (row.__depth > 0) {
        continue;
      }
      sum += rowHeight(rows[i]);
      count++;
    }
    return sum / count;
  }, [rows, rowHeight, enabled]);

  const smallPagination = useMemo(() => enabled && width < TABLE.PAGINATION_LIMIT, [enabled, width]);

  // using dimensions of the panel, calculate pagination parameters
  const { numPages, rowsPerPage, pageRangeStart, pageRangeEnd } = useMemo((): {
    numPages: number;
    rowsPerPage: number;
    pageRangeStart: number;
    pageRangeEnd: number;
  } => {
    if (!enabled) {
      return { numPages: 0, rowsPerPage: 0, pageRangeStart: 1, pageRangeEnd: numRows };
    }

    // a user-configured page size takes precedence; otherwise derive rowsPerPage from the height stack
    let rowsPerPage: number;
    if (pageSize != null && pageSize > 0) {
      // ensure at least one row per page so a fractional size in (0, 1) doesn't floor to 0
      rowsPerPage = Math.max(1, Math.floor(pageSize));
    } else {
      const frameHeight = tableRefreshEnabled && (!noPanelPadding || transparent) ? TABLE.FRAME_BORDER_WIDTH * 2 : 0;
      const rowAreaHeight =
        height - headerHeight - footerHeight - getPaginationChromeHeight(noPanelPadding) - frameHeight;
      const heightPerRow = Math.floor(rowAreaHeight / (avgRowHeight || 1));
      // ensure at least one row per page is displayed
      rowsPerPage = heightPerRow > 1 ? heightPerRow : 1;
    }

    // calculate row range for pagination summary display
    const pageRangeStart = page * rowsPerPage + 1;
    let pageRangeEnd = pageRangeStart + rowsPerPage - 1;
    if (pageRangeEnd > numRows) {
      pageRangeEnd = numRows;
    }

    const numPages = Math.ceil(numRows / rowsPerPage);
    return {
      numPages,
      rowsPerPage,
      pageRangeStart,
      pageRangeEnd,
    };
  }, [
    height,
    headerHeight,
    footerHeight,
    avgRowHeight,
    enabled,
    numRows,
    page,
    pageSize,
    noPanelPadding,
    tableRefreshEnabled,
    transparent,
  ]);

  if (enabled && page > Math.max(0, numPages - 1)) {
    setPage(Math.max(0, numPages - 1));
  }

  // apply pagination to the sorted rows
  const paginatedRows = useMemo(() => {
    if (!enabled) {
      return rows;
    }

    const result = [];
    const pageOffset = page * rowsPerPage;

    let count = hasNestedFrames ? -1 * pageOffset : 0;
    let i = hasNestedFrames ? 0 : pageOffset;
    while (count <= rowsPerPage && i < rows.length) {
      const currRow = rows[i];
      i++;

      if (currRow.__depth === 0) {
        count++;
      }
      if (count >= 1 && count <= rowsPerPage) {
        result.push(currRow);
      }
    }

    return result;
  }, [page, rowsPerPage, rows, enabled, hasNestedFrames]);

  return {
    rows: paginatedRows,
    page: enabled ? page : -1,
    numRows,
    setPage,
    numPages,
    rowsPerPage,
    pageRangeStart,
    pageRangeEnd,
    smallPagination,
  };
}

export const useRowCompiler = (dataFrame: DataFrame, nestedFramesFieldName?: string) => {
  const orderedFieldNames = useMemo(() => dataFrame.fields.map(getDisplayName), [dataFrame]);
  const stringified = useMemo(() => JSON.stringify(orderedFieldNames), [orderedFieldNames]);
  return useMemo(
    () => compileFrameToRecords(orderedFieldNames, nestedFramesFieldName),
    [stringified, nestedFramesFieldName] // eslint-disable-line react-hooks/exhaustive-deps
  );
};

export const useNestedRows = (
  rows: TableRow[],
  nestedData: Array<DataFrame | undefined> | undefined,
  firstFrame: DataFrame | undefined,
  nestedFramesFieldName: string | undefined,
  sortColumns: SortColumn[]
): NestedRowEntry[] => {
  const view = useTableFilters();
  const theme = useTheme2();
  const frameToRecords = useRowCompiler(firstFrame ?? createDataFrame({ fields: [] }));

  return useMemo(() => {
    const result: NestedRowEntry[] = [];
    if (!nestedFramesFieldName || !firstFrame || !nestedData) {
      return result;
    }

    const columns = firstFrame.fields;
    for (const parentRow of rows) {
      if (parentRow.__depth > 0) {
        continue;
      }

      const nestedFrame = nestedData[parentRow.__index];
      if (!nestedFrame) {
        continue;
      }

      const { fields } = nestedFrame;
      // The shared compiler creates positional getters even for hidden fields.
      if (
        fields.length < columns.length &&
        (nestedFrame.length ?? fields[0]?.values.length ?? 0) > 0 &&
        columns.slice(fields.length).some((field) => !RESERVED_ROW_KEYS.has(getDisplayName(field)))
      ) {
        result[parentRow.__index] = {
          raw: [],
          final: [],
          filterResult: transformTableFilters([], [], [], parentRow.__index),
          hasColumnMismatch: true,
        };
        continue;
      }

      // Row keys must match the display names used by this frame's column renderers.
      const relabeled =
        fields.length !== columns.length ||
        fields.some((field, index) => getDisplayName(field) !== getDisplayName(columns[index]));
      const needsOwnFields =
        relabeled ||
        fields.some(
          (field, i) => field.type !== columns[i].type || !isEqual(field.config.custom, columns[i].config.custom)
        );
      const compileRows = relabeled ? compileFrameToRecords(fields.map(getDisplayName)) : frameToRecords;
      const rawRows = compileRows(nestedFrame, parentRow.__index);
      const filterResult = transformTableFilters(rawRows, nestedFrame.fields, view?.filters ?? [], parentRow.__index);
      const sortedRows = applySort(
        filterResult.filteredRows,
        nestedFrame.fields,
        sortColumns,
        getColumnTypes(nestedFrame.fields)
      );
      result[parentRow.__index] = {
        raw: rawRows,
        final: sortedRows,
        filterResult,
        relabeledFields: needsOwnFields ? prepareFieldsForDisplay(fields.filter(isVisibleField), theme) : undefined,
      };
    }

    return result;
  }, [nestedFramesFieldName, rows, sortColumns, firstFrame, frameToRecords, nestedData, view, theme]);
};

interface UseHeaderHeightOptions {
  hasAssistantAction?: boolean;
  lastColumnExtraPadding?: number;
  enabled: boolean;
  fields: Field[];
  columnWidths: number[];
  /**
   * Measures the header label. Must be the medium-weight context (see `useHeaderTypographyCtx`) —
   * the label renders at `fontWeightMedium`, so measuring it with the body context wraps it later
   * than the browser does and the header comes out a line short.
   */
  typographyCtx: TypographyCtx;
  showTypeIcons?: boolean;
  noPanelPadding?: boolean;
  tableRefreshEnabled?: boolean;
  hasColumnSidebar?: boolean;
  reorderable?: boolean;
  filterParentCount?: number;
}

export function useHeaderHeight({
  fields,
  enabled,
  columnWidths,
  typographyCtx,
  showTypeIcons = false,
  noPanelPadding = false,
  tableRefreshEnabled = false,
  lastColumnExtraPadding = 0,
  hasColumnSidebar = false,
  reorderable = false,
  hasAssistantAction = false,
  filterParentCount,
}: UseHeaderHeightOptions): number {
  const measurers = useMemo(() => buildHeaderHeightMeasurers(fields, typographyCtx), [fields, typographyCtx]);
  const headerFilterState = useHeaderFilterState();

  const columnAvailableWidths = useMemo(
    () =>
      columnWidths.map((c, idx) => {
        if (idx >= fields.length) {
          return 0; // no width available for this column yet
        }

        const field = fields[idx];
        const filterState = headerFilterState?.(field, filterParentCount);
        const filterable = isFieldFilterable(field) && (filterState?.controlVisible ?? true);
        let width = c - CELL_HORIZONTAL_CHROME;
        if (idx === fields.length - 1) {
          width -= lastColumnExtraPadding;
        }
        if (noPanelPadding && idx === 0) {
          width -= FIRST_COLUMN_EXTRA_PADDING;
        }
        width -= getHeaderAffordanceWidth(field, {
          showTypeIcons,
          tableRefreshEnabled,
          isFiltered: filterable && (filterState?.filterEnabled ?? false),
          filterable,
          reorderable,
          hasColumnOptions:
            getColumnMenuOptions({
              filterable,
              hideable: field.config.custom?.hideable,
              hasColumnSidebar,
              hasAssistantAction,
            }).length > 0,
        });
        return Math.floor(width);
      }),
    [
      fields,
      columnWidths,
      showTypeIcons,
      noPanelPadding,
      tableRefreshEnabled,
      headerFilterState,
      filterParentCount,
      lastColumnExtraPadding,
      hasColumnSidebar,
      reorderable,
      hasAssistantAction,
    ]
  );

  const headerHeight = useMemo(() => {
    if (!enabled) {
      return 0;
    }
    return getRowHeight(
      fields,
      { __index: -1, __depth: 0 },
      columnAvailableWidths,
      TABLE.HEADER_HEIGHT,
      measurers,
      // the header label's own line box, and the cell's padding on *both* block edges
      TABLE.HEADER_LINE_HEIGHT,
      TABLE.CELL_PADDING * 2
    );
  }, [fields, enabled, columnAvailableWidths, measurers]);

  return headerHeight;
}

function createTextWrapFallbackStore(data: DataFrame) {
  let disabledFields = new Set<string>();
  const pending = new Set<string>();
  const listeners = new Set<() => void>();
  return {
    data,
    subscribe: (listener: () => void) => {
      listeners.add(listener);
      return () => {
        listeners.delete(listener);
      };
    },
    getSnapshot: () => disabledFields,
    flush: () => {
      if (pending.size === 0) {
        return;
      }
      disabledFields = new Set([...disabledFields, ...pending]);
      pending.clear();
      listeners.forEach((listener) => listener());
    },
    shouldDisable: (field: Field, value: unknown) => {
      const name = getDisplayName(field);
      if (disabledFields.has(name) || pending.has(name)) {
        return true;
      }
      if (value != null && String(value).length > TABLE.MAX_WRAP_TEXT_LENGTH) {
        pending.add(name);
        return true;
      }
      return false;
    },
  };
}

export function useTextWrapFallback(data: DataFrame): TextWrapFallback {
  // Height callbacks run during child render, so collect discoveries separately from React state
  // and publish them before paint. New data starts a fresh set of disabled fields.
  const store = useMemo(() => createTextWrapFallbackStore(data), [data]);
  const disabledFields = useSyncExternalStore(store.subscribe, store.getSnapshot, store.getSnapshot);
  useLayoutEffect(() => {
    store.flush();
  });
  return useMemo(() => ({ disabledFields, shouldDisable: store.shouldDisable }), [disabledFields, store]);
}

export function createNestedLayoutGetter(
  entries: NestedRowEntry[],
  fields: Field[],
  widths: number[],
  columnWidths = buildNestedColumnWidthsMap(fields, widths)
) {
  const shared = {
    fields,
    widths,
    columnWidths: columnWidths.size > fields.length ? buildNestedColumnWidthsMap(fields, widths) : columnWidths,
  };
  const layouts = new Map<number, typeof shared>();

  return (index: number) => {
    const childFields = entries[index]?.relabeledFields;
    if (!childFields) {
      return shared;
    }

    let layout = layouts.get(index);
    if (!layout) {
      // Follow resized columns by key. A renamed column can still inherit its positional width.
      const childWidths = childFields.map(
        (field, i) =>
          columnWidths.get(getDisplayName(field))?.width ??
          (field.config.custom?.width || undefined) ??
          (childFields.length === fields.length ? widths[i] : undefined) ??
          Math.max(COLUMN.DEFAULT_WIDTH, field.config.custom?.minWidth ?? 0)
      );
      layout = {
        fields: childFields,
        widths: childWidths,
        columnWidths: buildNestedColumnWidthsMap(childFields, childWidths),
      };
      layouts.set(index, layout);
    }
    return layout;
  };
}

interface UseRowHeightOptions {
  getNestedLayout?: ReturnType<typeof createNestedLayoutGetter>;
  wrapFallback?: TextWrapFallback;
  nestedWrapFallback?: TextWrapFallback;
  lastColumnExtraPadding?: number;
  columnWidths: number[];
  fields: Field[];
  hasNestedFrames: boolean;
  defaultHeight: NonNullable<CSSProperties['height']>;
  defaultNestedHeight: NonNullable<CSSProperties['height']>;
  visibleNestedRowCounts: Array<number | null>;
  typographyCtx: TypographyCtx;
  maxHeight?: number;
  nestedData?: DataFrame[] | undefined;
  nestedRows: NestedRowEntry[];
  nestedFields: Field[];
  nestedColWidths: number[];
  nestedFooterHeight?: number;
  tableRefreshEnabled?: boolean;
}

const getTrueColWidths = (cw: number[], noPanelPadding = false, lastColumnExtraPadding = 0): number[] =>
  cw.map(
    (c, i) =>
      c -
      CELL_HORIZONTAL_CHROME -
      (noPanelPadding && i === 0 ? FIRST_COLUMN_EXTRA_PADDING : 0) -
      (i === cw.length - 1 ? lastColumnExtraPadding : 0)
  );

// TODO: maybe there's a way to decouple the nested rows from the top-level rows here.
export function useRowHeight({
  wrapFallback,
  nestedWrapFallback,
  getNestedLayout,
  columnWidths,
  fields,
  defaultHeight,
  defaultNestedHeight,
  typographyCtx,
  maxHeight,
  hasNestedFrames,
  nestedData,
  nestedRows,
  nestedFields,
  nestedColWidths,
  visibleNestedRowCounts,
  nestedFooterHeight = 0,
  lastColumnExtraPadding = 0,
  tableRefreshEnabled = false,
}: UseRowHeightOptions): NonNullable<CSSProperties['height']> | ((row: TableRow) => number) {
  const theme = useTheme2();
  const totalParentWidth = useMemo(() => columnWidths.reduce((acc, width) => acc + width, 0), [columnWidths]);
  const getNestedMetrics = useMemo(() => {
    const layoutFor = getNestedLayout ?? createNestedLayoutGetter(nestedRows, nestedFields, nestedColWidths);
    const measure = ({ fields, widths }: ReturnType<typeof layoutFor>) => ({
      fields,
      widths: getTrueColWidths(widths),
      totalWidth: widths.reduce((sum, width) => sum + width, 0),
      measurers: buildCellHeightMeasurers(fields, typographyCtx, theme, maxHeight, nestedWrapFallback),
    });
    const cache = new Map<ReturnType<typeof layoutFor>, ReturnType<typeof measure>>();
    return (index: number) => {
      const layout = layoutFor(index);
      let metrics = cache.get(layout);
      if (!metrics) {
        metrics = measure(layout);
        cache.set(layout, metrics);
      }
      return metrics;
    };
  }, [getNestedLayout, nestedRows, nestedFields, nestedColWidths, typographyCtx, theme, maxHeight, nestedWrapFallback]);

  const getNestedRowHeightWithCache = useMemo(
    () => createNestedRowHeightCalculator(getNestedMetrics, defaultNestedHeight, visibleNestedRowCounts),
    [getNestedMetrics, defaultNestedHeight, visibleNestedRowCounts]
  );

  const measurers = useMemo(
    () => buildCellHeightMeasurers(fields, typographyCtx, theme, maxHeight, wrapFallback),
    [fields, typographyCtx, maxHeight, theme, wrapFallback]
  );
  const hasWrappedCols = (measurers?.length ?? 0) > 0;

  const getRowHeightWithCache = useMemo(
    () =>
      createRowHeightCalculator(fields, columnWidths, defaultHeight, measurers, hasWrappedCols, lastColumnExtraPadding),
    [fields, columnWidths, defaultHeight, measurers, hasWrappedCols, lastColumnExtraPadding]
  );

  const rowHeight = useMemo(() => {
    // row height is only complicated when there are nested frames or wrapped columns.
    if (typeof defaultHeight === 'string' || !(hasWrappedCols || hasNestedFrames)) {
      return defaultHeight;
    }

    if (typeof defaultNestedHeight === 'string') {
      return defaultNestedHeight;
    }

    return (row: TableRow): number => {
      // nested rows
      if (row.__depth > 0) {
        // if unexpanded, height === 0
        const visibleNestedRowCount = visibleNestedRowCounts[row.__index];
        if (visibleNestedRowCount == null) {
          return 0;
        }

        // if expanded with no rows, height === no data height
        if (visibleNestedRowCount === 0) {
          return TABLE.NESTED_NO_DATA_HEIGHT + TABLE.CELL_PADDING * 2 + nestedFooterHeight;
        }

        const nestedHeaderHeight = nestedData?.[row.__index]?.meta?.custom?.noHeader ? 0 : defaultNestedHeight;
        const { measurers, totalWidth } = getNestedMetrics(row.__index);
        const nestedRowsHeight = measurers?.length
          ? nestedRows[row.__index].final.reduce((acc, row) => acc + getNestedRowHeightWithCache(row), 0)
          : nestedRows[row.__index].final.length * defaultNestedHeight;
        const scrollbarHeight = totalWidth > totalParentWidth ? TABLE.SCROLLBAR_AFFORDANCE : 0;
        const nestedTableVerticalPadding = tableRefreshEnabled
          ? REFRESHED_NESTED_TABLE_VERTICAL_PADDING
          : NESTED_TABLE_VERTICAL_PADDING;
        return (
          nestedRowsHeight + nestedHeaderHeight + nestedFooterHeight + nestedTableVerticalPadding + scrollbarHeight
        );
      }

      return row.__parentIndex != null ? getNestedRowHeightWithCache(row) : getRowHeightWithCache(row);
    };
  }, [
    getNestedRowHeightWithCache,
    getRowHeightWithCache,
    defaultHeight,
    defaultNestedHeight,
    hasNestedFrames,
    hasWrappedCols,
    getNestedMetrics,
    nestedFooterHeight,
    totalParentWidth,
    nestedRows,
    nestedData,
    tableRefreshEnabled,
    visibleNestedRowCounts,
  ]);

  return rowHeight;
}

interface UseFlatRowHeightOptions {
  wrapFallback?: TextWrapFallback;
  columnWidths: number[];
  fields: Field[];
  defaultHeight: NonNullable<CSSProperties['height']>;
  typographyCtx: TypographyCtx;
  maxHeight?: number;
  noPanelPadding?: boolean;
}

/**
 * Simplified row height hook for flat (non-nested) tables.
 * Unlike `useRowHeight`, this does not handle nested frame rows.
 */
export function useFlatRowHeight({
  wrapFallback,
  columnWidths,
  fields,
  defaultHeight,
  typographyCtx,
  maxHeight,
  noPanelPadding = false,
}: UseFlatRowHeightOptions): NonNullable<CSSProperties['height']> | ((row: TableRow) => number) {
  const theme = useTheme2();
  const measurers = useMemo(
    () => buildCellHeightMeasurers(fields, typographyCtx, theme, maxHeight, wrapFallback),
    [fields, typographyCtx, maxHeight, theme, wrapFallback]
  );
  const hasWrappedCols = (measurers?.length ?? 0) > 0;

  return useMemo(() => {
    if (typeof defaultHeight === 'string' || !hasWrappedCols) {
      return defaultHeight;
    }

    const trueColWidths = getTrueColWidths(columnWidths, noPanelPadding);
    const cache: Array<number | undefined> = Array(fields[0]?.values.length ?? 0);
    return (row: TableRow) => {
      let result = cache[row.__index];
      if (result == null) {
        result = cache[row.__index] = getRowHeight(fields, row, trueColWidths, defaultHeight, measurers);
      }
      return result;
    };
  }, [fields, columnWidths, defaultHeight, measurers, hasWrappedCols, noPanelPadding]);
}

/**
 * react-data-grid is a little unwieldy when it comes to column resize events.
 * we want to detect a few different column resize signals:
 *   - dragging the handle (only want to dispatch when handle is released)
 *   - double-clicking the handle (sets the column to the minimum width to fit content)
 * `onColumnResize` dispatches events throughout a dragged resize, and `onColumnWidthsChanged` doesn't
 * emit an event when double-click resizing occurs, so we have to build something custom on top of these
 * behaviors in order to get everything working.
 */
interface UseColumnResizeState {
  columnKey: string | undefined;
  width: number;
  fieldScope?: MatcherScope;
}

const INITIAL_COL_RESIZE_STATE = Object.freeze({ columnKey: undefined, width: 0 }) satisfies UseColumnResizeState;

export function useColumnResize(
  onColumnResize: TableColumnResizeActionCallback = () => {},
  fieldScope?: MatcherScope
): DataGridProps<TableRow, TableSummaryRow>['onColumnResize'] {
  // these must be refs. if we used setState, we would run into race conditions with these event listeners
  const colResizeState = useRef<UseColumnResizeState>({ ...INITIAL_COL_RESIZE_STATE });
  const pointerIsDown = useRef(false);

  // to detect whether we got a double-click resize, we track whether the pointer is currently down
  useLayoutEffect(() => {
    function pointerDown(_event: PointerEvent) {
      pointerIsDown.current = true;
    }

    function pointerUp(_event: PointerEvent) {
      pointerIsDown.current = false;
    }

    window.addEventListener('pointerdown', pointerDown);
    window.addEventListener('pointerup', pointerUp);

    return () => {
      window.removeEventListener('pointerdown', pointerDown);
      window.removeEventListener('pointerup', pointerUp);
    };
  });

  const dispatchEvent = useCallback(
    function dispatchResize() {
      if (colResizeState.current.columnKey) {
        onColumnResize(
          colResizeState.current.columnKey,
          Math.floor(colResizeState.current.width),
          colResizeState.current.fieldScope
        );
        colResizeState.current = { ...INITIAL_COL_RESIZE_STATE };
      }
      window.removeEventListener('click', dispatchResize, { capture: true });
    },
    [onColumnResize]
  );

  // this is the callback that gets passed to react-data-grid
  const dataGridResizeHandler = useCallback(
    (column: Column<TableRow, TableSummaryRow>, width: number) => {
      if (!colResizeState.current.columnKey) {
        window.addEventListener('click', dispatchEvent, { capture: true });
      }

      colResizeState.current.columnKey = column.key;
      colResizeState.current.width = width;

      if (fieldScope) {
        colResizeState.current.fieldScope = fieldScope;
      }

      // when double clicking to resize, this handler will fire, but the pointer will not be down,
      // meaning that we should immediately flush the new width
      if (!pointerIsDown.current) {
        dispatchEvent();
      }
    },
    [fieldScope, dispatchEvent]
  );

  return dataGridResizeHandler;
}

export function useNativeScrollbarWidth(ref: RefObject<DataGridHandle | null>) {
  const [width, setWidth] = useState(0);
  useLayoutEffect(() => {
    const grid = ref.current?.element;
    if (!grid || IS_SAFARI_26) {
      return;
    }
    // Measuring the grid after applying stable would detect the space we introduced ourselves.
    // Match its scrollbar styling, but force overflow and an auto gutter on an isolated probe.
    const probe = document.createElement('div');
    probe.className = grid.className;
    probe.setAttribute('role', 'grid');
    probe.setAttribute('aria-hidden', 'true');
    Object.assign(probe.style, {
      position: 'absolute',
      visibility: 'hidden',
      pointerEvents: 'none',
      inset: '0 auto auto 0',
      width: '100px',
      height: '100px',
      inlineSize: '100px',
      blockSize: '100px',
      display: 'block',
      border: '0',
      padding: '0',
      contain: 'strict',
      contentVisibility: 'visible',
      overflowX: 'hidden',
      overflowY: 'scroll',
      scrollbarGutter: 'auto',
      scrollbarWidth: getComputedStyle(grid).scrollbarWidth,
    });
    const content = document.createElement('div');
    content.style.height = '200px';
    probe.appendChild(content);
    grid.parentElement?.appendChild(probe);
    const measure = () => setWidth(probe.offsetWidth - probe.clientWidth);
    measure();
    const observer = new ResizeObserver(measure);
    observer.observe(probe);
    return () => {
      observer.disconnect();
      probe.remove();
    };
  }, [ref]);
  return width;
}

export function useScrollbarWidth(ref: RefObject<DataGridHandle | null>, height: number, reserveGutter?: boolean) {
  const [scrollbarWidth, setScrollbarWidth] = useState(0);

  useLayoutEffect(() => {
    const el = ref.current?.element;
    if (!el || IS_SAFARI_26) {
      return;
    }

    const measureScrollbarWidth = () => setScrollbarWidth(el.offsetWidth - el.clientWidth);
    // Reserve scrollbar space before paint; debouncing this first read makes the columns jump.
    measureScrollbarWidth();

    const updateScrollbarDimensions = debounce(measureScrollbarWidth, 150);
    const resizeObserver = new ResizeObserver(updateScrollbarDimensions);
    resizeObserver.observe(el);
    return () => {
      resizeObserver.disconnect();
      updateScrollbarDimensions.cancel();
    };
  }, [ref, height, reserveGutter]);

  return scrollbarWidth;
}

/**
 * Fades a shadow in at the top or bottom edge of the grid's scroll viewport while rows are scrolled
 * out of view in that direction, the same cue `ScrollContainer`'s `showScrollIndicators` gives:
 * the table's scrollbar is thin and, on platforms that overlay it, invisible until the user
 * scrolls, so nothing otherwise tells them more rows exist.
 *
 * React state updates only when shadow visibility or geometry changes.
 */
export function useScrollShadows(
  ref: RefObject<DataGridHandle | null>,
  enabled: boolean,
  { topOffset, bottomOffset }: { topOffset: number; bottomOffset: number }
) {
  const [visibility, setVisibility] = useState({ top: false, bottom: false, scrollbarHeight: 0, width: 0 });
  const visibilityRef = useRef(visibility);
  const styles = useStyles2(getScrollShadowStyles);
  // Keep changing geometry out of Emotion's stylesheet cache during resizing.
  const style: CSSProperties & Record<`--${string}`, string> = {
    '--table-scroll-shadow-width': `${visibility.width}px`,
    '--table-scroll-shadow-top': `${topOffset}px`,
    '--table-scroll-shadow-bottom': `${bottomOffset + visibility.scrollbarHeight}px`,
    '--table-scroll-shadow-top-opacity': visibility.top ? '1' : '0',
    '--table-scroll-shadow-bottom-opacity': visibility.bottom ? '1' : '0',
  };

  const sync = useCallback(() => {
    const el = ref.current?.element;
    if (!enabled || !el) {
      return;
    }
    const { scrollTop, scrollHeight, clientHeight, offsetHeight, clientWidth } = el;
    // The grid fills the panel even when its columns don't. Read resolved tracks so resized and
    // auto-sized columns, including virtualized ones, bound the shadows rather than the panel.
    const columnWidth = getComputedStyle(el)
      .gridTemplateColumns.split(' ')
      .reduce((total, track) => total + (parseFloat(track) || 0), 0);
    const width = Math.min(columnWidth, clientWidth);
    // A horizontal scrollbar takes its space out of the bottom of the grid's padding box, below
    // both the rows and the sticky footer, so the bottom shadow has to clear it or it sits on the
    // scrollbar instead of on the last visible row. The grid draws no border (see `getGridStyles`),
    // so the difference between the two heights is the scrollbar alone.
    const scrollbarHeight = offsetHeight - clientHeight;
    const scrollBottom = scrollHeight - clientHeight - scrollTop;
    const top = scrollTop > SCROLL_SHADOW_THRESHOLD;
    const bottom = scrollBottom > SCROLL_SHADOW_THRESHOLD;
    if (
      visibilityRef.current.top !== top ||
      visibilityRef.current.bottom !== bottom ||
      visibilityRef.current.scrollbarHeight !== scrollbarHeight ||
      visibilityRef.current.width !== width
    ) {
      const nextVisibility = { top, bottom, scrollbarHeight, width };
      visibilityRef.current = nextVisibility;
      setVisibility(nextVisibility);
    }
  }, [ref, enabled]);

  // Content height changes arrive through a render: rows change, nested rows expand, or resized
  // columns re-wrap their cells. Measure after every commit so those changes do not need their own
  // invalidation signal. A passive effect keeps the geometry reads out of React's commit phase.
  useEffect(sync);

  useEffect(() => {
    const el = ref.current?.element;
    if (!enabled || !el) {
      return;
    }

    // Panel resizing changes what fits without moving the scroll position.
    const resizeObserver = new ResizeObserver(sync);
    resizeObserver.observe(el);
    // Column resizing inside react-data-grid changes its tracks without resizing the viewport
    // or necessarily rendering this hook's owner.
    const mutationObserver = new MutationObserver(sync);
    mutationObserver.observe(el, { attributes: true, attributeFilter: ['style'] });
    return () => {
      resizeObserver.disconnect();
      mutationObserver.disconnect();
    };
  }, [ref, enabled, sync]);

  return {
    className: enabled ? styles.scrollShadows : '',
    style: enabled ? style : undefined,
    top: enabled && visibility.top,
    bottom: enabled && visibility.bottom,
    scrollbarHeight: enabled ? visibility.scrollbarHeight : 0,
    onScroll: sync,
  };
}

/**
 * When present, columns without a configured width are sized to fit their content
 * ({@link computeContentAwareColWidths}) rather than sharing the leftover space evenly. Gated by
 * the `table.refresh` feature toggle and threaded down as a prop.
 */
export interface ContentAwareWidths {
  typographyCtx: TypographyCtx;
  headerTypographyCtx: TypographyCtx;
  theme: GrafanaTheme2;
  showTypeIcons?: boolean;
  /** Whether the table renders a header row; when it doesn't, header labels don't bound the columns. */
  hasHeader?: boolean;
  getActions?: GetActionsFunctionLocal;
  tableRefreshEnabled?: boolean;
  isFiltered?: (field: Field) => boolean;
  headerFilterState?: (field: Field, parentCount?: number) => { controlVisible: boolean; filterEnabled: boolean };
  filterParentCount?: number;
  hasColumnSidebar?: boolean;
  reorderable?: boolean;
  noPanelPadding?: boolean;
  preventHorizontalOverflow?: boolean;
}

const pickColWidths = (fields: Field[], availWidth: number, contentAware?: ContentAwareWidths): number[] =>
  contentAware ? computeContentAwareColWidths(fields, availWidth, contentAware) : computeColWidths(fields, availWidth);

/**
 * Builds the typography context the table uses to measure text (row heights, header heights). Shared
 * by the flat and nested tables so the memoization lives in one place.
 */
export function useTypographyCtx(theme: GrafanaTheme2): TypographyCtx {
  const generation = useSyncExternalStore(
    subscribeToTypographyContextCache,
    getTypographyContextCacheGeneration,
    getTypographyContextCacheGeneration
  );

  // The generation dependency recomputes measurements after web fonts finish loading.
  return useMemo(
    () =>
      getTypographyContext(theme, {
        fontSize: theme.typography.fontSize,
        fontFamily: theme.typography.fontFamily,
        letterSpacing: extractPixelValue(theme.typography.body.letterSpacing!) * theme.typography.fontSize,
      }),
    // eslint-disable-next-line react-hooks/exhaustive-deps
    [theme, generation]
  );
}

/**
 * Builds the typography context header labels are measured with. They render at `fontWeightMedium`,
 * wider than the body text `useTypographyCtx` measures, so both the width path (how wide an auto
 * column must be) and the height path (how many lines a wrapped label takes) measure with this one.
 */
export function useHeaderTypographyCtx(theme: GrafanaTheme2): TypographyCtx {
  const generation = useSyncExternalStore(
    subscribeToTypographyContextCache,
    getTypographyContextCacheGeneration,
    getTypographyContextCacheGeneration
  );

  // The generation dependency recomputes measurements after web fonts finish loading.
  return useMemo(
    () =>
      getTypographyContext(theme, {
        fontSize: theme.typography.fontSize,
        fontFamily: theme.typography.fontFamily,
        letterSpacing: extractPixelValue(theme.typography.body.letterSpacing!) * theme.typography.fontSize,
        fontWeight: theme.typography.fontWeightMedium,
      }),
    // eslint-disable-next-line react-hooks/exhaustive-deps
    [theme, generation]
  );
}

interface UseContentAwareWidthsOptions {
  hasAssistantAction?: boolean;
  enabled: boolean;
  typographyCtx: TypographyCtx;
  showTypeIcons?: boolean;
  hasHeader?: boolean;
  getActions?: GetActionsFunctionLocal;
  tableRefreshEnabled?: boolean;
  hasColumnSidebar?: boolean;
  reorderable?: boolean;
  noPanelPadding?: boolean;
  preventHorizontalOverflow?: boolean;
  filterParentCount?: number;
}

/**
 * Assembles the {@link ContentAwareWidths} options for the column width hooks, or `undefined` when
 * content-aware widths are disabled. Header labels render at medium weight, so they are measured
 * with a separate typography context.
 */
export function useContentAwareWidths({
  enabled,
  typographyCtx,
  showTypeIcons = false,
  hasHeader = true,
  getActions,
  tableRefreshEnabled = false,
  hasColumnSidebar = false,
  reorderable = false,
  noPanelPadding = false,
  preventHorizontalOverflow = false,
  hasAssistantAction = false,
  filterParentCount,
}: UseContentAwareWidthsOptions): ContentAwareWidths | undefined {
  const headerFilterState = useHeaderFilterState();
  const theme = useTheme2();
  const headerTypographyCtx = useHeaderTypographyCtx(theme);
  return useMemo(
    () =>
      enabled
        ? {
            typographyCtx,
            headerTypographyCtx,
            hasAssistantAction,
            theme,
            showTypeIcons,
            hasHeader,
            getActions,
            tableRefreshEnabled,
            headerFilterState,
            filterParentCount,
            hasColumnSidebar,
            reorderable,
            noPanelPadding,
            preventHorizontalOverflow,
          }
        : undefined,
    [
      enabled,
      typographyCtx,
      headerTypographyCtx,
      hasAssistantAction,
      showTypeIcons,
      hasHeader,
      getActions,
      headerFilterState,
      filterParentCount,
      tableRefreshEnabled,
      theme,
      hasColumnSidebar,
      reorderable,
      noPanelPadding,
      preventHorizontalOverflow,
    ]
  );
}

interface UseNestedColWidthsOptions {
  nestedVisibleFields: Field[];
  availableWidth: number;
  structureRev?: number;
  contentAware?: ContentAwareWidths;
}

interface UseNestedColWidthsResult {
  nestedFieldWidths: number[];
  nestedColWidths: ColumnWidths;
  handleNestedColumnWidthsChange: (newColWidths: ColumnWidths, previous?: ColumnWidths) => void;
}

/**
 * Manages per-column widths for nested tables.
 */
export function useNestedColWidths({
  nestedVisibleFields,
  availableWidth,
  structureRev,
  contentAware,
}: UseNestedColWidthsOptions): UseNestedColWidthsResult {
  // before we do anything, figure out what the widths are based on the panel configuration.
  const configuredWidths = useMemo(
    () => pickColWidths(nestedVisibleFields, availableWidth, contentAware),
    [nestedVisibleFields, availableWidth, contentAware]
  );

  const [nestedFieldWidths, setNestedFieldWidths] = useState(() => configuredWidths);
  // Previous config-derived widths, so we can tell which columns actually changed upstream.
  const prevConfiguredWidths = useRef(configuredWidths);

  // Re-sync from config-derived widths whenever they change — structure changes and, crucially,
  // panel resize (availableWidth feeds configuredWidths), so content-aware auto columns re-flow to
  // the new width. We adopt a column's new width only when its *config-derived* width changed; a
  // column that changed only locally (an in-progress manual drag, which persists to field config
  // later on pointer-up) keeps its local width, so an interleaved resize doesn't clobber the drag.
  useEffect(() => {
    const prevConfigured = prevConfiguredWidths.current;
    prevConfiguredWidths.current = configuredWidths;
    setNestedFieldWidths((current) => {
      if (current.length !== configuredWidths.length) {
        return configuredWidths;
      }
      let changed = false;
      const next = current.map((width, i) => {
        if (configuredWidths[i] !== prevConfigured[i]) {
          changed = changed || width !== configuredWidths[i];
          return configuredWidths[i];
        }
        return width;
      });
      return changed ? next : current;
    });
  }, [configuredWidths, structureRev]);

  // Child-only keys have no position in the reference array used for measurements.
  const [childWidths, setChildWidths] = useState<ColumnWidths>(() => new Map());
  useEffect(() => {
    setChildWidths((current) => (current.size ? new Map() : current));
  }, [structureRev]);

  const referenceWidths = useMemo(
    () => buildNestedColumnWidthsMap(nestedVisibleFields, nestedFieldWidths),
    [nestedVisibleFields, nestedFieldWidths]
  );
  const nestedColWidths = useMemo(
    () => (childWidths.size ? new Map([...childWidths, ...referenceWidths]) : referenceWidths),
    [childWidths, referenceWidths]
  );

  const handleNestedColumnWidthsChange = useCallback(
    (newColWidths: ColumnWidths, previous?: ColumnWidths) => {
      // The grid reports the whole layout. Leave unchanged siblings free to inherit widths.
      const changes = new Map([...newColWidths].filter(([key, entry]) => previous?.get(key)?.width !== entry.width));
      const extras = [...changes].filter(([key]) => !referenceWidths.has(key));
      if (changes.size > extras.length) {
        setNestedFieldWidths((current) =>
          nestedVisibleFields.map((field, i) => changes.get(getDisplayName(field))?.width ?? current[i])
        );
      }
      if (extras.length) {
        setChildWidths((current) => new Map([...current, ...extras]));
      }
    },
    [nestedVisibleFields, referenceWidths]
  );

  return { nestedFieldWidths, nestedColWidths, handleNestedColumnWidthsChange };
}

export function useColWidths(
  visibleFields: Field[],
  availableWidth: number,
  frozenColumns?: number,
  resetKey?: Symbol,
  contentAware?: ContentAwareWidths
): [number[], number] {
  const widths = useMemo(
    () => pickColWidths(visibleFields, availableWidth, contentAware),
    // Width override removals can mutate width config onto existing field objects.
    // eslint-disable-next-line react-hooks/exhaustive-deps
    [visibleFields, availableWidth, resetKey, contentAware]
  );

  // this is to avoid buggy situations where all visible columns are frozen
  const numFrozenColsFullyInView = useMemo(() => {
    if (!frozenColumns || frozenColumns <= 0) {
      return -1;
    }

    const fullyVisibleCols = widths.reduce(
      ([count, remainingWidth], nextWidth) => {
        if (remainingWidth - nextWidth >= 0) {
          return [count + 1, remainingWidth - nextWidth];
        }
        return [count, 0];
      },
      [0, availableWidth]
    )[0];

    // de-noise memoized changes to the columns array, and only change this
    // number when the number of frozen columns changes or once there are fewer
    // visible columns than the number of frozen columns.
    return Math.min(fullyVisibleCols, frozenColumns);
  }, [widths, availableWidth, frozenColumns]);

  return [widths, numFrozenColsFullyInView];
}

const isReducer = (maybeReducer: string): maybeReducer is ReducerID => maybeReducer in ReducerID;
const nonMathReducers = new Set<ReducerID>([
  ReducerID.allValues,
  ReducerID.changeCount,
  ReducerID.count,
  ReducerID.countAll,
  ReducerID.distinctCount,
  ReducerID.first,
  ReducerID.firstNotNull,
  ReducerID.last,
  ReducerID.lastNotNull,
  ReducerID.uniqueValues,
]);
const isNonMathReducer = (reducer: string) => isReducer(reducer) && nonMathReducers.has(reducer);
const noFormattingReducers = new Set<ReducerID>([ReducerID.count, ReducerID.countAll]);
const shouldReducerSkipFormatting = (reducer: string) => isReducer(reducer) && noFormattingReducers.has(reducer);

export const useReducerEntries = (
  field: Field,
  rows: TableRow[],
  displayName: string,
  colIdx: number
): Array<[string, string | null]> => {
  return useMemo(() => {
    const reducers: string[] = field.config.custom?.footer?.reducers ?? [];

    if (
      reducers.length === 0 ||
      (field.type !== FieldType.number && reducers.every((reducerId) => !isNonMathReducer(reducerId)))
    ) {
      return [];
    }

    // reduce the rows in their original order, so sorting the table does not change
    // order-sensitive reducers like first, last or diff.
    const rowsInOriginalOrder = [...rows].sort((a, b) => a.__index - b.__index);

    // Calculate all specified reducers
    const results: Record<string, number | null> = reduceField({
      field: {
        ...field,
        values: rowsInOriginalOrder.map((row) => row[displayName]),
        state: undefined,
      },
      reducers,
    });

    return reducers.map((reducerId) => {
      if (
        results[reducerId] === undefined ||
        // For non-number fields, only show special count reducers
        (field.type !== FieldType.number && !isNonMathReducer(reducerId)) ||
        // for countAll, only show the reducer in the first column
        (reducerId === ReducerID.countAll && colIdx !== 0)
      ) {
        return [reducerId, null];
      }

      const value = results[reducerId];
      let result = null;
      if (!shouldReducerSkipFormatting(reducerId) && field.display) {
        result = formattedValueToString(field.display(value));
      } else if (value != null) {
        result = String(value);
      }

      return [reducerId, result];
    });
  }, [field, rows, displayName, colIdx]);
};

interface ColumnViewStateOptions {
  columnOrder?: string[];
  onColumnOrderChange?: (columnOrder: string[]) => void;
  hiddenColumns?: ReadonlySet<string>;
  onHiddenColumnsChange?: (hiddenColumns: ReadonlySet<string>) => void;
  structureRev?: number;
}

interface ColumnViewState {
  columnOrder?: string[];
  hiddenColumns: ReadonlySet<string>;
  setColumnOrder: (columnOrder: string[]) => void;
  setHiddenColumns: (hiddenColumns: ReadonlySet<string>) => void;
}

const NO_HIDDEN_COLUMNS: ReadonlySet<string> = new Set();

// Change handlers select controlled mode because controlled values may initially be empty.
export function useColumnViewState({
  columnOrder,
  onColumnOrderChange,
  hiddenColumns,
  onHiddenColumnsChange,
  structureRev,
}: ColumnViewStateOptions): ColumnViewState {
  const [localColumnOrder, setLocalColumnOrder] = useState<string[]>();
  const [localHiddenColumns, setLocalHiddenColumns] = useState<ReadonlySet<string>>(NO_HIDDEN_COLUMNS);

  const [previousStructureRev, setPreviousStructureRev] = useState(structureRev);
  if (previousStructureRev !== structureRev) {
    setPreviousStructureRev(structureRev);
    if (!onColumnOrderChange) {
      setLocalColumnOrder(undefined);
    }
    if (!onHiddenColumnsChange) {
      setLocalHiddenColumns(NO_HIDDEN_COLUMNS);
    }
  }

  const setColumnOrder = useCallback(
    (next: string[]) => (onColumnOrderChange ? onColumnOrderChange(next) : setLocalColumnOrder(next)),
    [onColumnOrderChange]
  );

  const setHiddenColumns = useCallback(
    (next: ReadonlySet<string>) => (onHiddenColumnsChange ? onHiddenColumnsChange(next) : setLocalHiddenColumns(next)),
    [onHiddenColumnsChange]
  );

  return {
    columnOrder: onColumnOrderChange ? columnOrder : localColumnOrder,
    hiddenColumns: (onHiddenColumnsChange ? hiddenColumns : localHiddenColumns) ?? NO_HIDDEN_COLUMNS,
    setColumnOrder,
    setHiddenColumns,
  };
}

export function useColumnWidthReset(configuredWidthCount: number) {
  const [previousCount, setPreviousCount] = useState(configuredWidthCount);
  const [resetKey, setResetKey] = useState<symbol>();
  const [columnWidths, setColumnWidths] = useState<ColumnWidths>();
  if (previousCount !== configuredWidthCount) {
    setPreviousCount(configuredWidthCount);
    if (configuredWidthCount < previousCount) {
      setResetKey(Symbol());
      setColumnWidths(new Map());
    }
  }
  return { resetKey, columnWidths, setColumnWidths };
}

function createNestedRowHeightCalculator(
  getNestedMetrics: (index: number) => {
    fields: Field[];
    widths: number[];
    measurers: ReturnType<typeof buildCellHeightMeasurers>;
  },
  defaultNestedHeight: NonNullable<CSSProperties['height']>,
  visibleNestedRowCounts: Array<number | null>
) {
  if (typeof defaultNestedHeight === 'string') {
    return () => 0;
  }

  const nestedRowCache: number[][] = [];

  return (row: TableRow) => {
    if (row.__parentIndex == null) {
      return 0;
    }

    const { fields, widths, measurers } = getNestedMetrics(row.__parentIndex);
    if (!measurers?.length) {
      return defaultNestedHeight;
    }
    if (visibleNestedRowCounts[row.__parentIndex] == null) {
      return 0;
    }

    const cache = (nestedRowCache[row.__parentIndex] ??= []);
    let result = cache[row.__index];
    if (result == null) {
      result = cache[row.__index] = getRowHeight(fields, row, widths, defaultNestedHeight, measurers);
    }
    return result;
  };
}

function createRowHeightCalculator(
  fields: Field[],
  columnWidths: number[],
  defaultHeight: NonNullable<CSSProperties['height']>,
  measurers: ReturnType<typeof buildCellHeightMeasurers>,
  hasWrappedCols: boolean,
  lastColumnExtraPadding: number
) {
  if (typeof defaultHeight === 'string') {
    return () => 0;
  }

  if (!hasWrappedCols) {
    return () => defaultHeight;
  }

  const trueColWidths = getTrueColWidths(columnWidths, false, lastColumnExtraPadding);
  const cache: Array<number | undefined> = Array(fields[0].values.length);
  return (row: TableRow) => {
    let result = cache[row.__index];
    if (result == null) {
      result = cache[row.__index] = getRowHeight(fields, row, trueColWidths, defaultHeight, measurers);
    }
    return result;
  };
}
