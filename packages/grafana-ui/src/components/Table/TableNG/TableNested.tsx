import { clsx } from 'clsx';
import { memoize } from 'micro-memoize';
import { useCallback, useId, useMemo, useRef, useState } from 'react';

import { type DataFrame, type Field, FieldType } from '@grafana/data';
import { t, Trans } from '@grafana/i18n';
import {
  Cell,
  DataGrid,
  type DataGridHandle,
  type DataGridProps,
  type Renderers,
  type SortColumn,
} from '@grafana/react-data-grid';

import { useStyles2, useTheme2 } from '../../../themes/ThemeContext';
import { getTextColorForBackground as _getTextColorForBackground } from '../../../utils/colors';
import { usePanelContext } from '../../PanelChrome';
import { type DataLinksActionsTooltipState } from '../cellUtils';

import { TableDataGrid } from './TableDataGrid';
import { EmptyTablePlaceholder } from './components/EmptyTablePlaceholder';
import { RowExpander } from './components/RowExpander';
import {
  createRowNumberColumn,
  getDisplayedParentRowNumbers,
  getRowNumberGutterWidth,
  ROW_NUMBER_COLUMN_KEY,
} from './components/RowNumberColumn';
import { COLUMN, NESTED_LAST_ROW_CLASS, TABLE } from './constants';
import {
  createNestedLayoutGetter,
  useColumnResize,
  useColWidths,
  useColumnWidthReset,
  useContentAwareWidths,
  useFilteredRows,
  useHeaderHeight,
  useManagedSort,
  useNotifyDisplayedRowIndices,
  useNestedColWidths,
  useNestedRows,
  usePaginatedRows,
  useRowCompiler,
  useRowHeight,
  useScrollbarWidth,
  useSortedRows,
  useTypographyCtx,
  useHeaderTypographyCtx,
  useTextWrapFallback,
} from './hooks';
import {
  type ColumnBuildConfig,
  prepareFieldsForDisplay,
  useColumnBuilderFromFields,
  useDataGridRows,
} from './render-hooks';
import { useTableScrollHandle } from './scrollApi';
import { getGridStyles, IS_SAFARI_26 } from './styles';
import {
  type CellRootRenderer,
  type FromFieldsResult,
  type InspectCellProps,
  type TableColumn,
  type TableNGProps,
  type TableRow,
  type TableSummaryRow,
} from './types';
import {
  calculateFooterHeight,
  getCellColorInlineStylesFactory,
  getCellLinks,
  getDefaultRowHeight,
  getDisplayName,
  getStableRowKey,
  getVisibleFields,
  isShiftTabToHeader,
  makeStripedRowClass,
  markEdgeColumns,
} from './utils';

const EXPANDED_COLUMN_KEY = 'expanded';
type OnCellClick = NonNullable<DataGridProps<TableRow, TableSummaryRow>['onCellClick']>;

export function TableNested(props: TableNGProps & { nestedFramesField: Field<DataFrame[]> }) {
  const {
    ref,
    cellHeight,
    data,
    disableKeyboardEvents,
    hoverOverflow,
    disableSanitizeHtml,
    onTimeRangeSelected,
    enablePagination = false,
    enableSharedCrosshair = false,
    enableVirtualization,
    getActions = () => [],
    height,
    pageSize,
    maxRowHeight: _maxRowHeight,
    nestedFramesField,
    noHeader,
    noValue,
    onCellFilterAdded,
    onFieldAddToAssistant,
    onCellAddToAssistant,
    onColumnResize,
    onDisplayedRowIndicesChange,
    onSortByChange,
    showTypeIcons,
    structureRev,
    timeRange,
    timeZone,
    transparent,
    noPanelPadding = false,
    width,
    initialRowIndex,
    sortBy,
    sortByBehavior = 'initial',
    tableRefreshEnabled = false,
    contentAwareWidthsEnabled = tableRefreshEnabled,
    jsonSyntaxHighlightingEnabled = tableRefreshEnabled,
    autoDetectJsonEnabled = tableRefreshEnabled,
    preventHorizontalOverflow = false,
    zebraStriping = false,
    showRowNumbers = false,
  } = props;

  const uniqueId = useId();
  const theme = useTheme2();
  const panelContext = usePanelContext();
  const userCanExecuteActions = useMemo(() => panelContext.canExecuteActions?.() ?? false, [panelContext]);

  const getCellActions = useCallback(
    (field: Field, rowIdx: number) => {
      if (!userCanExecuteActions) {
        return [];
      }
      return getActions(data, field, rowIdx);
    },
    [getActions, data, userCanExecuteActions]
  );

  const visibleFields = useMemo(() => getVisibleFields(data.fields), [data.fields]);
  const hasHeader = !noHeader;
  const hasFooter = useMemo(
    () => visibleFields.some((field) => Boolean(field.config.custom?.footer?.reducers?.length)),
    [visibleFields]
  );
  const footerHeight = useMemo(
    () => (hasFooter ? calculateFooterHeight(visibleFields) : 0),
    [hasFooter, visibleFields]
  );

  const resizeHandler = useColumnResize(onColumnResize);
  const nestedResizeHandler = useColumnResize(onColumnResize, 'nested');

  const nestedFramesFieldName = useMemo(() => getDisplayName(nestedFramesField), [nestedFramesField]);
  // New results can reuse the nested field while replacing frames inside its values buffer.
  // eslint-disable-next-line react-hooks/exhaustive-deps
  const nestedData = useMemo(() => nestedFramesField.values.map((v) => v?.[0]), [nestedFramesField, data]);

  const frameToRecords = useRowCompiler(data, nestedFramesFieldName);
  const rows = useMemo(() => frameToRecords(data), [frameToRecords, data]);

  const getRowStableKeyForRowIdx = useCallback(
    (rowIdx: number): string => getStableRowKey(rowIdx, nestedData[rowIdx]),
    [nestedData]
  );

  const firstNestedFrame = useMemo(() => nestedData.find(Boolean), [nestedData]);
  const nestedFields = useMemo(() => firstNestedFrame?.fields ?? [], [firstNestedFrame]);
  const nestedVisibleFields = useMemo(() => getVisibleFields(nestedFields), [nestedFields]);
  const wrapFallback = useTextWrapFallback(data);
  const nestedWrapFallback = useTextWrapFallback(data);
  // Row-height and column-width measurement must both see the same rendered value column-building
  // does: a JSON cell's `.display` is only JSON-aware on the prepared copy (see
  // `prepareFieldsForDisplay`), so measuring against the raw visible fields would stringify its raw
  // object value to "[object Object]" — a single short line that never grows the row past one line,
  // and that content-aware width sizes no wider than a plain short string column.
  const preparedFields = useMemo(() => prepareFieldsForDisplay(visibleFields, theme), [visibleFields, theme]);
  const nestedPreparedFields = useMemo(
    () => prepareFieldsForDisplay(nestedVisibleFields, theme),
    [nestedVisibleFields, theme]
  );
  const nestedHasFooter = useMemo(
    () => nestedVisibleFields.some((field) => Boolean(field.config.custom?.footer?.reducers?.length)),
    [nestedVisibleFields]
  );
  const nestedFooterHeight = useMemo(
    () => (nestedHasFooter ? calculateFooterHeight(nestedVisibleFields) : 0),
    [nestedHasFooter, nestedVisibleFields]
  );

  const { rows: filteredRows, filterResult } = useFilteredRows(rows, data.fields);

  const {
    rows: sortedRows,
    sortColumns,
    setSortColumns,
  } = useSortedRows(filteredRows, data.fields, nestedFields, { hasNestedFrames: true, initialSortBy: sortBy });

  useManagedSort({ sortByBehavior, setSortColumns, sortBy });
  useNotifyDisplayedRowIndices(sortedRows, onDisplayedRowIndicesChange);

  const nestedRows = useNestedRows(rows, nestedData, firstNestedFrame, nestedFramesFieldName, sortColumns);

  const [inspectCell, setInspectCell] = useState<InspectCellProps | null>(null);
  const [tooltipState, setTooltipState] = useState<DataLinksActionsTooltipState>();
  const onCellClick: OnCellClick = useCallback(
    ({ column, row }, ev) => {
      if (column.key === EXPANDED_COLUMN_KEY || column.key === ROW_NUMBER_COLUMN_KEY) {
        return;
      }
      // eslint-disable-next-line @typescript-eslint/consistent-type-assertions
      const field = (column as unknown as TableColumn).field;

      if (ev.target instanceof HTMLElement && ev.target.closest('a[aria-haspopup], .rdg-cell')?.matches('a')) {
        const rowIdx = row.__index;
        setTooltipState({
          coords: {
            clientX: ev.clientX,
            clientY: ev.clientY,
            contextElement: ev.target.closest('.rdg-cell') ?? ev.target,
          },
          links: getCellLinks(field, rowIdx),
          actions: getCellActions(field, rowIdx),
        });
        ev.preventGridDefault();
      }
    },
    [getCellActions]
  );

  const expandAllRows = Boolean(data.meta?.custom?.expandAllRows);
  // Holds only the rows the user toggled, so rows a later result adds follow the default.
  const [expansionOverrides, setExpansionOverrides] = useState<Map<string, boolean>>(() => new Map());
  const expandedRows = useMemo(() => {
    const keys = nestedData.map((frame, i) => getStableRowKey(i, frame));
    return new Set(keys.filter((key) => expansionOverrides.get(key) ?? expandAllRows));
  }, [nestedData, expansionOverrides, expandAllRows]);

  const gridRef = useRef<DataGridHandle>(null);
  const scrollbarWidth = useScrollbarWidth(gridRef, height);
  const typographyCtx = useTypographyCtx(theme);
  const headerTypographyCtx = useHeaderTypographyCtx(theme);
  const parentRowCount = sortedRows.reduce((count, row) => count + (row.__depth === 0 ? 1 : 0), 0);
  const parentGutterWidth = showRowNumbers
    ? getRowNumberGutterWidth(
        parentRowCount,
        typographyCtx.monoCharWidth,
        parseFloat(theme.spacing(4)),
        parseFloat(theme.spacing(0.5)),
        noPanelPadding
      )
    : 0;
  // Each nested DataGrid starts numbering at one. Reserve enough room for the
  // largest nested result, not just the current virtualized/expanded rows.
  const maxNestedRows = nestedRows.reduce((count, entry) => Math.max(count, entry?.final.length ?? 0), 0);
  const nestedGutterWidth = showRowNumbers
    ? getRowNumberGutterWidth(
        maxNestedRows,
        typographyCtx.monoCharWidth,
        parseFloat(theme.spacing(4)),
        parseFloat(theme.spacing(0.5))
      )
    : 0;
  // nested tables don't support frozen columns; subtract expander column width
  const frozenColumns = 0;
  const numFrozenColsFullyInView = 0;
  // A scrollbar appearing/disappearing changes how much room the columns have, so factor it out.
  const availableWidth = useMemo(
    () =>
      width -
      COLUMN.EXPANDER_WIDTH -
      parentGutterWidth -
      scrollbarWidth -
      (tableRefreshEnabled && (!noPanelPadding || transparent) ? TABLE.FRAME_BORDER_WIDTH * 2 : 0),
    [width, scrollbarWidth, parentGutterWidth, tableRefreshEnabled, noPanelPadding, transparent]
  );
  const nestedAvailableWidth = Math.max(0, availableWidth - TABLE.CELL_PADDING - 1 - nestedGutterWidth);

  const getCellColorInlineStyles = useMemo(() => getCellColorInlineStylesFactory(theme), [theme]);
  const getTextColorForBackground = useMemo(() => memoize(_getTextColorForBackground, { maxSize: 1000 }), []);

  // When a width override is removed from field config, the configured-width count drops. That
  // change to field.config.custom.width is a mutation on the existing field objects, so it doesn't
  // re-trigger memoization on its own. We detect the drop here and pass a fresh reset key to force
  // recomputation and clear react-data-grid's internal column widths so columns re-flow to auto.
  const configuredWidthCount = visibleFields.reduce(
    (count, field) => count + (field.config.custom?.width != null ? 1 : 0),
    0
  );
  const {
    resetKey: widthConfigResetKey,
    columnWidths: resetColumnWidths,
    setColumnWidths,
  } = useColumnWidthReset(configuredWidthCount);

  const contentAwareWidths = useContentAwareWidths({
    hasAssistantAction: onFieldAddToAssistant != null,
    enabled: contentAwareWidthsEnabled,
    typographyCtx,
    showTypeIcons,
    hasHeader,
    getActions: getCellActions,
    tableRefreshEnabled,
    preventHorizontalOverflow,
  });

  const [widths] = useColWidths(preparedFields, availableWidth, frozenColumns, widthConfigResetKey, contentAwareWidths);
  const lastColumnExtraPadding = tableRefreshEnabled ? TABLE.CELL_PADDING : 0;

  const headerHeight = useHeaderHeight({
    hasAssistantAction: onFieldAddToAssistant != null,
    columnWidths: widths,
    fields: visibleFields,
    enabled: hasHeader,
    showTypeIcons: showTypeIcons ?? false,
    typographyCtx: headerTypographyCtx,
    lastColumnExtraPadding,
    tableRefreshEnabled,
  });
  const maxRowHeight = _maxRowHeight != null ? Math.max(TABLE.LINE_HEIGHT, _maxRowHeight) : undefined;
  const visibleNestedRowCounts = useMemo(
    () => nestedRows.map((row, idx) => (expandedRows.has(getRowStableKeyForRowIdx(idx)) ? row.final.length : null)),
    [nestedRows, expandedRows, getRowStableKeyForRowIdx]
  );

  const hasNestedHeaders = useMemo(() => firstNestedFrame?.meta?.custom?.noHeader !== true, [firstNestedFrame]);
  // Nested frames carry their own header visibility, so the nested columns can't reuse the outer
  // table's measurement options verbatim.
  const nestedContentAwareWidths = useMemo(
    () =>
      contentAwareWidths
        ? { ...contentAwareWidths, hasHeader: hasNestedHeaders, filterParentCount: data.length }
        : undefined,
    [contentAwareWidths, hasNestedHeaders, data.length]
  );

  const { nestedFieldWidths, nestedColWidths, handleNestedColumnWidthsChange } = useNestedColWidths({
    nestedVisibleFields: nestedPreparedFields,
    availableWidth: nestedAvailableWidth,
    structureRev,
    contentAware: nestedContentAwareWidths,
  });

  const nestedHeaderHeight = useHeaderHeight({
    hasAssistantAction: onFieldAddToAssistant != null,
    columnWidths: nestedFieldWidths,
    fields: nestedVisibleFields,
    enabled: hasNestedHeaders,
    showTypeIcons: showTypeIcons ?? false,
    typographyCtx: headerTypographyCtx,
    tableRefreshEnabled,
    filterParentCount: data.length,
  });

  const defaultRowHeight = useMemo(
    () => getDefaultRowHeight(theme, visibleFields, cellHeight),
    [theme, visibleFields, cellHeight]
  );
  const defaultNestedRowHeight = useMemo(
    () => getDefaultRowHeight(theme, nestedVisibleFields, cellHeight),
    [theme, nestedVisibleFields, cellHeight]
  );

  const getNestedLayout = useMemo(
    () => createNestedLayoutGetter(nestedRows, nestedPreparedFields, nestedFieldWidths, nestedColWidths),
    [nestedRows, nestedPreparedFields, nestedFieldWidths, nestedColWidths]
  );

  const rowHeight = useRowHeight({
    getNestedLayout,
    wrapFallback,
    nestedWrapFallback,
    columnWidths: widths,
    fields: preparedFields,
    hasNestedFrames: true,
    defaultHeight: defaultRowHeight,
    lastColumnExtraPadding,
    defaultNestedHeight: defaultNestedRowHeight,
    visibleNestedRowCounts,
    typographyCtx,
    maxHeight: maxRowHeight,
    nestedColWidths: nestedFieldWidths,
    nestedFields: nestedPreparedFields,
    nestedRows,
    nestedFooterHeight,
    tableRefreshEnabled,
  });

  const {
    rows: paginatedRows,
    page,
    setPage,
    numPages,
    numRows,
    pageRangeStart,
    pageRangeEnd,
    smallPagination,
  } = usePaginatedRows(sortedRows, {
    enabled: enablePagination,
    width: availableWidth,
    height,
    footerHeight,
    headerHeight: hasHeader ? headerHeight : 0,
    rowHeight,
    hasNestedFrames: true,
    pageSize,
    noPanelPadding,
    tableRefreshEnabled,
    transparent,
  });
  useTableScrollHandle(ref, gridRef, paginatedRows.length);

  const displayedParentRowNumbers = useMemo(
    () => getDisplayedParentRowNumbers(paginatedRows, pageRangeStart),
    [paginatedRows, pageRangeStart]
  );
  const showPagination = enablePagination && numRows > 0;
  const styles = useStyles2(
    getGridStyles,
    showPagination,
    transparent,
    tableRefreshEnabled,
    noPanelPadding,
    zebraStriping
  );

  const rowHeightFn = useCallback(
    (row: TableRow): number => {
      if (typeof defaultNestedRowHeight === 'string') {
        return expandedRows.has(getRowStableKeyForRowIdx(row.__index)) ? TABLE.MAX_CELL_HEIGHT : 0;
      }
      if (typeof rowHeight === 'function') {
        // safe: we only return a (row: TableRow) => string function when defaultNestedRowHeight is a string.
        // eslint-disable-next-line @typescript-eslint/consistent-type-assertions
        return (rowHeight as unknown as (row: TableRow) => number)(row);
      }
      if (typeof rowHeight === 'string') {
        return TABLE.MAX_CELL_HEIGHT;
      }
      return rowHeight;
    },
    [rowHeight, defaultNestedRowHeight, expandedRows, getRowStableKeyForRowIdx]
  );

  const renderRow = useDataGridRows(
    data.fields,
    panelContext,
    expandedRows,
    enableSharedCrosshair,
    getRowStableKeyForRowIdx
  );

  const renderRowNested = useDataGridRows(
    nestedFields,
    panelContext,
    expandedRows,
    enableSharedCrosshair,
    getRowStableKeyForRowIdx
  );

  const commonDataGridProps = useMemo(
    () =>
      ({
        enableVirtualization: !IS_SAFARI_26 && enableVirtualization !== false && typeof rowHeight !== 'string',
        defaultColumnOptions: {
          minWidth: 50,
          resizable: true,
          sortable: true,
        },
        onSortColumnsChange: (newSortColumns: SortColumn[]) => {
          setSortColumns(newSortColumns);
          onSortByChange?.(
            newSortColumns.map(({ columnKey, direction }) => ({
              displayName: columnKey,
              desc: direction === 'DESC',
            }))
          );
        },
        sortColumns,
        rowHeight,
        bottomSummaryRows: hasFooter ? [{}] : undefined,
        summaryRowHeight: footerHeight,
        headerRowHeight: noHeader ? 0 : headerHeight,
      }) satisfies Partial<DataGridProps<TableRow, TableSummaryRow>>,
    [
      enableVirtualization,
      hasFooter,
      sortColumns,
      rowHeight,
      noHeader,
      setSortColumns,
      onSortByChange,
      footerHeight,
      headerHeight,
    ]
  );

  const columnBuildConfig = useMemo(
    (): ColumnBuildConfig => ({
      wrapFallback,
      nestedWrapFallback,
      theme,
      getCellColorInlineStyles,
      getTextColorForBackground,
      rowHeight,
      rowHeightFn,
      setInspectCell,
      gridRef,
      getCellActions,
      onCellFilterAdded,
      onFieldAddToAssistant,
      onCellAddToAssistant,
      frozenColumns,
      numFrozenColsFullyInView,
      maxRowHeight,
      disableKeyboardEvents,
      hoverOverflow,
      disableSanitizeHtml,
      autoDetectJsonEnabled,
      onTimeRangeSelected,
      jsonSyntaxHighlightingEnabled,
      showTypeIcons,
      timeRange,
      timeZone,
      tableRefreshEnabled,
      typographyCtx,
    }),
    [
      wrapFallback,
      nestedWrapFallback,
      disableKeyboardEvents,
      hoverOverflow,
      disableSanitizeHtml,
      autoDetectJsonEnabled,
      onTimeRangeSelected,
      jsonSyntaxHighlightingEnabled,
      getCellActions,
      getCellColorInlineStyles,
      getTextColorForBackground,
      maxRowHeight,
      onCellFilterAdded,
      onFieldAddToAssistant,
      onCellAddToAssistant,
      rowHeight,
      rowHeightFn,
      showTypeIcons,
      theme,
      timeRange,
      timeZone,
      tableRefreshEnabled,
      typographyCtx,
    ]
  );

  const fromFields = useColumnBuilderFromFields(filterResult, columnBuildConfig, nestedRows);

  const buildNestedTableExpanderColumn = useCallback(
    (
      nestedColumnsMatrix: FromFieldsResult[],
      hasNestedHeaders: boolean,
      nestedHeaderHeightPx: number,
      hasNestedFooter: boolean,
      nestedFooterHeightPx: number,
      renderers: Renderers<TableRow, TableSummaryRow>
    ): TableColumn => ({
      key: EXPANDED_COLUMN_KEY,
      sortable: false,
      resizable: false,
      name: t('grafana-ui.table.nested-table.expander-column-name', 'Expand nested rows'),
      field: {
        name: '',
        type: FieldType.other,
        config: {},
        values: [],
      },
      cellClass(row) {
        if (row.__depth !== 0) {
          return styles.cellNested;
        }
        return;
      },
      colSpan(args) {
        return args.type === 'ROW' && args.row.__depth === 1 ? data.fields.length : 1;
      },
      renderCell: ({ row }) => {
        const rowId = `${uniqueId}-nested-table-${row.__index}`;

        if (row.__depth === 0) {
          const rowIdx = row.__index;
          const stableKey = getRowStableKeyForRowIdx(rowIdx);
          const isExpanded = expandedRows.has(stableKey);

          return (
            <RowExpander
              rowId={rowId}
              isExpanded={isExpanded}
              onCellExpand={() => setExpansionOverrides((overrides) => new Map(overrides).set(stableKey, !isExpanded))}
            />
          );
        }

        const expandedRecords = nestedRows[row.__index]?.final ?? [];
        if (!expandedRecords.length) {
          return (
            <div className={styles.noDataNested}>
              {nestedRows[row.__index]?.hasColumnMismatch ? (
                <Trans i18nKey="grafana-ui.table.nested-table.column-mismatch">
                  This nested table is missing columns.
                </Trans>
              ) : (
                <Trans i18nKey="grafana-ui.table.nested-table.no-data">No data</Trans>
              )}
            </div>
          );
        }

        const { columnWidths } = getNestedLayout(row.__index);
        const nestedColumns = nestedColumnsMatrix[row.__index].columns;
        const nestedStripedRowClass = zebraStriping ? makeStripedRowClass(expandedRecords) : undefined;

        return (
          <div id={rowId}>
            <DataGrid<TableRow, TableSummaryRow>
              {...commonDataGridProps}
              className={clsx(styles.grid, styles.gridNested)}
              headerRowClass={clsx(styles.headerRow, hasNestedHeaders ? '' : styles.displayNone)}
              headerRowHeight={hasNestedHeaders ? nestedHeaderHeightPx : 0}
              bottomSummaryRows={hasNestedFooter ? [{}] : undefined}
              summaryRowHeight={nestedFooterHeightPx}
              onColumnResize={nestedResizeHandler}
              columns={nestedColumns}
              rows={expandedRecords}
              rowClass={(nestedRow, rowIdx) =>
                clsx(
                  nestedStripedRowClass?.(nestedRow),
                  tableRefreshEnabled &&
                    rowIdx === expandedRecords.length - 1 &&
                    (hasNestedFooter ? styles.lastRowWithoutBorder : NESTED_LAST_ROW_CLASS)
                )
              }
              renderers={{ ...renderers, noRowsFallback: <EmptyTablePlaceholder noValue={noValue} /> }}
              onCellClick={onCellClick}
              columnWidths={columnWidths}
              onColumnWidthsChange={(next) => handleNestedColumnWidthsChange(next, columnWidths)}
            />
          </div>
        );
      },
      renderHeaderCell(props) {
        return <div className="sr-only">{props.column.name}</div>;
      },
      width: COLUMN.EXPANDER_WIDTH,
      minWidth: COLUMN.EXPANDER_WIDTH,
    }),
    [
      styles.cellNested,
      styles.grid,
      styles.gridNested,
      styles.headerRow,
      styles.displayNone,
      styles.lastRowWithoutBorder,
      styles.noDataNested,
      data.fields.length,
      commonDataGridProps,
      expandedRows,
      getRowStableKeyForRowIdx,
      nestedRows,
      noValue,
      onCellClick,
      tableRefreshEnabled,
      uniqueId,
      zebraStriping,
      getNestedLayout,
      nestedResizeHandler,
      handleNestedColumnWidthsChange,
    ]
  );

  const nestedColumnsMatrix = useMemo(() => {
    const result: FromFieldsResult[] = Array.from({ length: nestedData.length });
    for (const row of rows) {
      if (row.__depth > 0) {
        const rowNestedFrame = nestedData[row.__index];
        const entry = nestedRows[row.__index];
        if (!rowNestedFrame || !entry || entry.hasColumnMismatch) {
          continue;
        }

        const layout = getNestedLayout(row.__index);
        const built = fromFields(
          entry.relabeledFields ?? getVisibleFields(rowNestedFrame.fields),
          layout.widths,
          rowNestedFrame,
          entry.raw,
          entry.final
        );
        if (showRowNumbers) {
          built.columns.unshift(createRowNumberColumn(1, nestedGutterWidth));
          built.cellRootRenderers[ROW_NUMBER_COLUMN_KEY] = function renderNestedRowNumberCell(key, cellProps) {
            return <Cell key={key} {...cellProps} />;
          };
        }
        // Each nested table is its own grid with its own header row, so it needs its own edge
        // markers — the outer table's markers sit on the outer columns, the first of which is the
        // expander that this nested grid is rendered inside.
        result[row.__index] = { ...built, columns: markEdgeColumns(built.columns) };
      }
    }
    return result;
  }, [rows, nestedData, nestedRows, getNestedLayout, fromFields, showRowNumbers, nestedGutterWidth]);

  const { columns, cellRootRenderers } = useMemo(() => {
    const result = fromFields(visibleFields, widths, data, rows, sortedRows, lastColumnExtraPadding);

    // Keep the expander column even with no rows: nested tables have no first-column inset of their
    // own, so without it the first header cell sits closer to the panel edge than the panel title.
    const expanderCellRenderer: CellRootRenderer = (key, cellProps) => <Cell key={key} {...cellProps} />;
    result.cellRootRenderers[EXPANDED_COLUMN_KEY] = expanderCellRenderer;

    result.columns.unshift(
      buildNestedTableExpanderColumn(
        nestedColumnsMatrix,
        hasNestedHeaders,
        nestedHeaderHeight,
        nestedHasFooter,
        nestedFooterHeight,
        {
          renderRow: renderRowNested,
          renderCell: (key, cellProps) =>
            nestedColumnsMatrix[cellProps.row.__parentIndex!].cellRootRenderers[cellProps.column.key](key, cellProps),
        }
      )
    );

    if (showRowNumbers) {
      // Parent positions never count the depth-1 rows carrying expanded grids.
      result.columns.unshift(
        createRowNumberColumn(1, parentGutterWidth, (row) =>
          row.__depth === 0 ? displayedParentRowNumbers.get(row.__index) : undefined
        )
      );
      result.cellRootRenderers[ROW_NUMBER_COLUMN_KEY] = function renderParentRowNumberCell(key, cellProps) {
        return <Cell key={key} {...cellProps} />;
      };
    }

    // Tag edge columns after all fixed presentation columns have been added.
    return { ...result, columns: markEdgeColumns(result.columns) };
  }, [
    buildNestedTableExpanderColumn,
    data,
    fromFields,
    hasNestedHeaders,
    nestedColumnsMatrix,
    nestedFooterHeight,
    nestedHasFooter,
    nestedHeaderHeight,
    renderRowNested,
    rows,
    sortedRows,
    visibleFields,
    widths,
    lastColumnExtraPadding,
    showRowNumbers,
    parentGutterWidth,
    displayedParentRowNumbers,
  ]);

  // eslint-disable-next-line react-hooks/exhaustive-deps
  const structureRevColumns = useMemo(() => columns, [columns, structureRev]);
  const renderCellRoot: CellRootRenderer = useCallback(
    (key, cellProps) => cellRootRenderers[cellProps.column.key](key, cellProps),
    [cellRootRenderers]
  );

  // Striping is applied through `rowClass` rather than react-data-grid's own row parity - see
  // `makeStripedRowClass`.
  const rowClass = useMemo(
    () => (zebraStriping ? makeStripedRowClass(paginatedRows) : undefined),
    [zebraStriping, paginatedRows]
  );

  return (
    <TableDataGrid
      role="treegrid"
      className={clsx(
        tableRefreshEnabled && styles.lastColumnInset,
        showRowNumbers && noPanelPadding && styles.firstColumnInset
      )}
      gridRef={gridRef}
      columns={structureRevColumns}
      rows={paginatedRows}
      rowClass={rowClass}
      noValue={noValue}
      renderers={{ renderRow, renderCell: renderCellRoot }}
      columnWidths={resetColumnWidths}
      onColumnWidthsChange={resetColumnWidths != null ? setColumnWidths : undefined}
      onColumnResize={resizeHandler}
      onCellClick={onCellClick}
      onCellKeyDown={({ column, row }, event) => {
        if (isShiftTabToHeader(column, row, event, columns[0].key)) {
          event.preventGridDefault();
          gridRef.current?.setActivePosition({ rowIdx: -1, idx: columns.length - 1 });
          return;
        }
        if (disableKeyboardEvents || event.isDefaultPrevented()) {
          event.preventGridDefault();
        }
      }}
      sortColumns={sortColumns}
      setSortColumns={setSortColumns}
      onSortByChange={onSortByChange}
      rowHeight={rowHeight}
      getRowHeight={rowHeightFn}
      height={height}
      enableVirtualization={enableVirtualization}
      hasFooter={hasFooter}
      footerHeight={footerHeight}
      noHeader={!!noHeader}
      headerHeight={headerHeight}
      transparent={transparent}
      tableRefreshEnabled={tableRefreshEnabled}
      zebraStriping={zebraStriping}
      noPanelPadding={noPanelPadding}
      initialRowIndex={initialRowIndex}
      sortedRows={sortedRows}
      enablePagination={enablePagination}
      numRows={numRows}
      page={page}
      setPage={setPage}
      numPages={numPages}
      pageRangeStart={pageRangeStart}
      pageRangeEnd={pageRangeEnd}
      smallPagination={smallPagination}
      tooltipState={tooltipState}
      onTooltipClose={() => setTooltipState(undefined)}
      inspectCell={inspectCell}
      onInspectCellDismiss={() => setInspectCell(null)}
    />
  );
}
