import { clsx } from 'clsx';
import { memoize } from 'micro-memoize';
import { useCallback, useEffect, useMemo, useRef, useState } from 'react';

import { type Field } from '@grafana/data';
import { selectors } from '@grafana/e2e-selectors';
import { Cell, type DataGridHandle, type DataGridProps } from '@grafana/react-data-grid';

import { useStyles2, useTheme2 } from '../../../themes/ThemeContext';
import { clamp } from '../../../utils/clamp';
import { getTextColorForBackground as _getTextColorForBackground } from '../../../utils/colors';
import { usePanelContext } from '../../PanelChrome';
import { useSplitter } from '../../Splitter/useSplitter';
import { type DataLinksActionsTooltipState } from '../cellUtils';

import { TableDataGrid } from './TableDataGrid';
import { createRowNumberColumn, getRowNumberGutterWidth, ROW_NUMBER_COLUMN_KEY } from './components/RowNumberColumn';
import { TableSidebar, type SidebarColumn } from './components/TableSidebar';
import { COLUMN_SETTLE_MS, FIRST_COLUMN_EXTRA_PADDING, getPaginationChromeHeight, TABLE } from './constants';
import {
  useColumnResize,
  useColumnViewState,
  useColWidths,
  useColumnWidthReset,
  useContentAwareWidths,
  useFlatRowHeight,
  useFilteredRows,
  useHeaderHeight,
  useInspectCell,
  useManagedSort,
  useNotifyDisplayedRowIndices,
  usePaginatedRows,
  useNativeScrollbarWidth,
  useSortedRows,
  useRowCompiler,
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
import { shouldReserveScrollbarGutter } from './scrollbar';
import { getGridStyles } from './styles';
import {
  type CellRootRenderer,
  type TableColumn,
  type TableNGProps,
  type TableRow,
  type TableSummaryRow,
} from './types';
import {
  calculateFooterHeight,
  filterFieldsByHiddenColumns,
  getCellColorInlineStylesFactory,
  getCellLinks,
  getDefaultRowHeight,
  getDisplayName,
  getVisibleFields,
  isShiftTabToHeader,
  makeStripedRowClass,
  markEdgeColumns,
  orderFieldsByDisplayNames,
  isFieldHideable,
} from './utils';

type OnCellClick = NonNullable<DataGridProps<TableRow, TableSummaryRow>['onCellClick']>;

// Flat tables have no depth-1 rows, so expandedRows is never consulted.
// Stable references avoid invalidating useDataGridRows' memo on every render.
const EMPTY_EXPANDED_ROWS: Set<string> = new Set();
const NOOP_STABLE_KEY = () => '';

const COLUMN_VISIBILITY_PANEL_DEFAULT_WIDTH = 220;
const COLUMN_VISIBILITY_PANEL_MIN_WIDTH = 160;
const COLUMN_VISIBILITY_PANEL_MAX_WIDTH = 400;
// Must match useSplitter's unexported `sm` handle width.
const COLUMN_VISIBILITY_SPLITTER_HANDLE_WIDTH = 8;
const COLUMN_VISIBILITY_TABLE_BORDER_WIDTH = 1;

export function TableFlat(props: TableNGProps) {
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
    frozenColumns: _frozenColumns = 0,
    getActions = () => [],
    height,
    pageSize,
    maxRowHeight: _maxRowHeight,
    noHeader,
    noValue,
    onCellFilterAdded,
    onFieldAddToAssistant,
    onCellAddToAssistant,
    onInspectCell,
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
    showColumnsSidebar = false,
    reorderable = false,
    columnOrder: columnOrderProp,
    onColumnOrderChange,
    hiddenColumns: hiddenColumnsProp,
    onHiddenColumnsChange,
    columnCatalog,
  } = props;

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
  const wrapFallback = useTextWrapFallback(data);
  // Measure the prepared display values so JSON cells are not treated as "[object Object]".
  const preparedFields = useMemo(() => prepareFieldsForDisplay(visibleFields, theme), [visibleFields, theme]);
  const hasHeader = !noHeader;
  const hasFooter = useMemo(
    () => visibleFields.some((field) => Boolean(field.config.custom?.footer?.reducers?.length)),
    [visibleFields]
  );
  const footerHeight = useMemo(
    () => (hasFooter ? calculateFooterHeight(visibleFields) : 0),
    [hasFooter, visibleFields]
  );

  const { columnOrder, hiddenColumns, setColumnOrder, setHiddenColumns } = useColumnViewState({
    columnOrder: columnOrderProp,
    onColumnOrderChange,
    hiddenColumns: hiddenColumnsProp,
    onHiddenColumnsChange,
    structureRev,
  });

  // Briefly highlight the dragged column and its drop target after a reorder.
  const [settlingColumnKeys, setSettlingColumnKeys] = useState<ReadonlySet<string>>(() => new Set());
  const settleTimeoutRef = useRef<ReturnType<typeof setTimeout> | undefined>(undefined);

  const [previousStructureRev, setPreviousStructureRev] = useState(structureRev);
  if (previousStructureRev !== structureRev) {
    setPreviousStructureRev(structureRev);
    setSettlingColumnKeys(new Set());
  }

  useEffect(() => {
    return () => clearTimeout(settleTimeoutRef.current);
  }, []);

  const markColumnsSettling = useCallback((displayNames: string[]) => {
    setSettlingColumnKeys(new Set(displayNames));
    clearTimeout(settleTimeoutRef.current);
    settleTimeoutRef.current = setTimeout(() => setSettlingColumnKeys(new Set()), COLUMN_SETTLE_MS);
  }, []);

  // Reorder using the saved order or catalog, not only currently rendered columns.
  const handleColumnsReorder = useCallback(
    (sourceColumnKey: string, targetColumnKey: string) => {
      const next = [...(columnOrder ?? columnCatalog ?? visibleFields.map(getDisplayName))];
      const sourceIndex = next.indexOf(sourceColumnKey);
      const targetIndex = next.indexOf(targetColumnKey);

      // A drag cannot update an order that omits either dragged column.
      if (sourceIndex < 0 || targetIndex < 0) {
        return;
      }

      next.splice(targetIndex, 0, next.splice(sourceIndex, 1)[0]);
      setColumnOrder(next);
      markColumnsSettling([sourceColumnKey, targetColumnKey]);
    },
    [columnOrder, columnCatalog, markColumnsSettling, setColumnOrder, visibleFields]
  );

  const orderedVisibleFields = useMemo(
    () => orderFieldsByDisplayNames(preparedFields, columnOrder),
    [preparedFields, columnOrder]
  );

  // Also filter controlled data during the render before its transformed frame arrives.
  const displayedFields = useMemo(
    () => filterFieldsByHiddenColumns(orderedVisibleFields, hiddenColumns),
    [orderedVisibleFields, hiddenColumns]
  );
  // The order the grid header actually renders in: display order minus hidden.
  const displayedRawFields = useMemo(
    () => filterFieldsByHiddenColumns(orderFieldsByDisplayNames(visibleFields, columnOrder), hiddenColumns),
    [visibleFields, columnOrder, hiddenColumns]
  );

  const resizeHandler = useColumnResize(onColumnResize);

  const frameToRecords = useRowCompiler(data);
  const rows = useMemo(() => frameToRecords(data), [frameToRecords, data]);

  const { rows: filteredRows, filterResult } = useFilteredRows(rows, data.fields);
  const {
    rows: sortedRows,
    sortColumns,
    setSortColumns,
  } = useSortedRows(filteredRows, data.fields, [], { initialSortBy: sortBy });

  useManagedSort({ sortByBehavior, setSortColumns, sortBy });
  useNotifyDisplayedRowIndices(sortedRows, onDisplayedRowIndicesChange);

  const canHideAnotherColumn =
    (columnCatalog ?? preparedFields.map(getDisplayName)).filter((name) => !hiddenColumns.has(name)).length > 1;

  // Column index to focus in the header row after a hide-column re-render.
  // Set by handleHideColumn; consumed and cleared by the effect near gridRef
  // (below) so the grid has already re-rendered without the hidden column.
  const [pendingHeaderFocusIdx, setPendingHeaderFocusIdx] = useState<number | null>(null);

  // Shared state updates for hiding a column; no focus management. Used by
  // both the header menu (which then also moves focus) and the sidebar
  // (which must keep focus on the sidebar checkbox the user clicked).
  const hideColumnStateUpdates = useCallback(
    (displayName: string) => {
      setHiddenColumns(new Set(hiddenColumns).add(displayName));
      setSortColumns((current) => current.filter((sort) => sort.columnKey !== displayName));
    },
    [hiddenColumns, setHiddenColumns, setSortColumns]
  );

  const handleHideColumn = useCallback(
    (displayName: string) => {
      if (!canHideAnotherColumn) {
        return;
      }

      // Determine which visible column should receive focus after this one is
      // hidden: the next sibling, or the previous one when hiding the last.
      // Without this the unmounted header cell's focus falls to <body> and the
      // next Tab restarts from the top of the page. Derive the index from the
      // columns the grid actually renders (display order), not the catalog, so
      // a manual reorder or a catalog-only column cannot shift it.
      const visibleBefore = displayedRawFields.map(getDisplayName);
      const hideIdx = visibleBefore.indexOf(displayName);

      hideColumnStateUpdates(displayName);

      const visibleAfter = visibleBefore.filter((name) => name !== displayName);
      const focusIdx = Math.min(hideIdx, visibleAfter.length - 1);
      if (focusIdx >= 0) {
        setPendingHeaderFocusIdx(focusIdx);
      }
    },
    [canHideAnotherColumn, displayedRawFields, hideColumnStateUpdates]
  );

  // Sidebar-driven visibility toggle: hides through the shared state updates
  // only, so focus stays on the sidebar checkbox the user interacted with.
  const handleToggleColumnVisibility = useCallback(
    (displayName: string, visible: boolean) => {
      if (!visible) {
        if (canHideAnotherColumn) {
          hideColumnStateUpdates(displayName);
        }
        return;
      }
      const next = new Set(hiddenColumns);
      next.delete(displayName);
      setHiddenColumns(next);
    },
    [canHideAnotherColumn, hideColumnStateUpdates, hiddenColumns, setHiddenColumns]
  );

  // Catalog-only columns were necessarily hideable.
  const sidebarColumns: SidebarColumn[] = useMemo(() => {
    const capabilities = new Map(
      orderedVisibleFields.map((field) => [getDisplayName(field), { hideable: isFieldHideable(field) }])
    );

    return (columnCatalog ?? Array.from(capabilities.keys())).map((name) => ({
      name,
      ...(capabilities.get(name) ?? { hideable: true }),
    }));
  }, [columnCatalog, orderedVisibleFields]);
  const displayRowNumbers = showRowNumbers;

  // The catalog includes restored columns before they return in the transformed data.
  const hasColumnSidebar = reorderable || sidebarColumns.some((column) => column.hideable);

  const [isColumnVisibilityPanelOpen, setIsColumnVisibilityPanelOpen] = useState(showColumnsSidebar);
  const [sidebarFocusRequest, setSidebarFocusRequest] = useState(0);
  const columnSidebarOpener = useRef<string | null>(null);

  const restoreFocusOnSidebarClose = useRef(false);
  const openColumnSidebar = useCallback((columnKey: string) => {
    columnSidebarOpener.current = columnKey;
    setSidebarFocusRequest((current) => current + 1);
    setIsColumnVisibilityPanelOpen(true);
  }, []);
  const closeColumnSidebar = useCallback((restoreFocus = false) => {
    restoreFocusOnSidebarClose.current = restoreFocus;
    setSidebarFocusRequest(0);
    setIsColumnVisibilityPanelOpen(false);
  }, []);
  // Follow option changes without overriding local open/close actions on every render.
  const [prevShowColumnsSidebar, setPrevShowColumnsSidebar] = useState(showColumnsSidebar);
  if (prevShowColumnsSidebar !== showColumnsSidebar) {
    setPrevShowColumnsSidebar(showColumnsSidebar);
    setIsColumnVisibilityPanelOpen(showColumnsSidebar);
    setSidebarFocusRequest(0);
  }
  const [columnVisibilityPanelWidth, setColumnVisibilityPanelWidth] = useState(COLUMN_VISIBILITY_PANEL_DEFAULT_WIDTH);
  const splitterAvailableWidth = Math.max(width - COLUMN_VISIBILITY_SPLITTER_HANDLE_WIDTH, 0);
  const maxSidebarWidth = Math.min(COLUMN_VISIBILITY_PANEL_MAX_WIDTH, splitterAvailableWidth / 2);
  const sidebarWidth = clamp(columnVisibilityPanelWidth, 0, maxSidebarWidth);
  const handlePanelResizing = useCallback((_flexFraction: number, sidebarPixels: number) => {
    setColumnVisibilityPanelWidth(sidebarPixels);
  }, []);
  const handlePanelResizeEnd = useCallback(
    (_flexFraction: number, sidebarPixels: number) => {
      if (sidebarPixels < COLUMN_VISIBILITY_PANEL_MIN_WIDTH) {
        closeColumnSidebar();
        setColumnVisibilityPanelWidth(COLUMN_VISIBILITY_PANEL_DEFAULT_WIDTH);
        return;
      }
      setColumnVisibilityPanelWidth(sidebarPixels);
    },
    [closeColumnSidebar]
  );
  // useSplitter applies the fraction after reserving the handle, so exclude it from the denominator.
  const { containerProps, primaryProps, secondaryProps, splitterProps } = useSplitter({
    direction: 'row',
    initialSize: sidebarWidth / Math.max(splitterAvailableWidth, 1),
    dragPosition: 'middle',
    handleSize: 'sm',
    onResizing: handlePanelResizing,
    onSizeChanged: handlePanelResizeEnd,
  });

  const { inspectCell, setInspectCell, dismissInspectCell } = useInspectCell(onInspectCell);
  const [tooltipState, setTooltipState] = useState<DataLinksActionsTooltipState>();
  const onCellClick: OnCellClick = useCallback(
    ({ column, row }, ev) => {
      if (column.key === ROW_NUMBER_COLUMN_KEY) {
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

  const gridRef = useRef<DataGridHandle>(null);

  // Move focus to the header of the column that took the hidden column's
  // position. Runs after re-render (the hidden column's DOM is gone) so the
  // grid indices are current. Without this, the unmounted header cell drops
  // focus to <body> and the next Tab restarts from the top of the page.
  //
  // setActivePosition alone is not enough: when the active position already
  // matches the target index (the common case when hiding the first column),
  // the grid short-circuits on "same position" and never calls focus(), and
  // with shouldFocus it only moves the roving tabindex. Focusing the rendered
  // header cell directly is what keeps keyboard focus in the header row.
  useEffect(() => {
    if (pendingHeaderFocusIdx !== null && gridRef.current) {
      gridRef.current.setActivePosition({ rowIdx: -1, idx: pendingHeaderFocusIdx }, { shouldFocus: true });
      const grid = gridRef.current.element;
      const header = grid?.querySelector<HTMLElement>(
        `[role="columnheader"][aria-colindex="${pendingHeaderFocusIdx + 1}"]`
      );
      (header ?? grid)?.focus();
      setPendingHeaderFocusIdx(null);
    }
  }, [pendingHeaderFocusIdx]);

  const columnVisibilityPanelAllocation =
    hasColumnSidebar && hasHeader && isColumnVisibilityPanelOpen
      ? sidebarWidth + COLUMN_VISIBILITY_SPLITTER_HANDLE_WIDTH + COLUMN_VISIBILITY_TABLE_BORDER_WIDTH
      : 0;
  const frameSize = tableRefreshEnabled && (!noPanelPadding || transparent) ? TABLE.FRAME_BORDER_WIDTH * 2 : 0;
  const fullWidth = Math.max(width - frameSize - columnVisibilityPanelAllocation, 0);

  const getCellColorInlineStyles = useMemo(() => getCellColorInlineStylesFactory(theme), [theme]);
  const getTextColorForBackground = useMemo(() => memoize(_getTextColorForBackground, { maxSize: 1000 }), []);

  const typographyCtx = useTypographyCtx(theme);
  const headerTypographyCtx = useHeaderTypographyCtx(theme);

  // Reserve space from the existing viewport instead of expanding the RDG width.
  // Count all sorted/filtered positions, including those not currently virtualized.
  const rowNumberWidth = displayRowNumbers
    ? getRowNumberGutterWidth(
        sortedRows.length,
        typographyCtx.monoCharWidth,
        parseFloat(theme.spacing(4)),
        parseFloat(theme.spacing(0.5)),
        noPanelPadding
      )
    : 0;
  // The gutter is now the first grid column; field columns no longer carry the
  // panel-edge inset when row numbers are shown.
  const fieldHasFirstColumnInset = noPanelPadding && !displayRowNumbers;
  const fullFieldWidth = Math.max(0, fullWidth - rowNumberWidth);

  const frozenColumns = _frozenColumns;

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
    hasColumnSidebar,
    reorderable,
    noPanelPadding: fieldHasFirstColumnInset,
    preventHorizontalOverflow,
  });

  const [fullWidths] = useColWidths(
    displayedFields,
    fullFieldWidth,
    frozenColumns,
    widthConfigResetKey,
    contentAwareWidths
  );

  const fullHeaderHeight = useHeaderHeight({
    hasAssistantAction: onFieldAddToAssistant != null,
    columnWidths: fullWidths,
    fields: displayedFields,
    enabled: hasHeader,
    showTypeIcons: showTypeIcons ?? false,
    typographyCtx: headerTypographyCtx,
    noPanelPadding: fieldHasFirstColumnInset,
    tableRefreshEnabled,
    hasColumnSidebar,
    reorderable,
  });
  const maxRowHeight = _maxRowHeight != null ? Math.max(TABLE.LINE_HEIGHT, _maxRowHeight) : undefined;

  const defaultRowHeight = useMemo(
    () => getDefaultRowHeight(theme, visibleFields, cellHeight),
    [theme, visibleFields, cellHeight]
  );

  const fullRowHeight = useFlatRowHeight({
    wrapFallback,
    columnWidths: fullWidths,
    fields: displayedFields,
    defaultHeight: defaultRowHeight,
    typographyCtx,
    maxHeight: maxRowHeight,
    noPanelPadding: fieldHasFirstColumnInset,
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
    width: fullWidth,
    height,
    footerHeight,
    headerHeight: hasHeader ? fullHeaderHeight : 0,
    rowHeight: fullRowHeight,
    pageSize,
    noPanelPadding,
    tableRefreshEnabled,
    transparent,
  });
  useTableScrollHandle(ref, gridRef, paginatedRows.length);
  const showPagination = enablePagination && numRows > 0;
  const scrollbarWidth = useNativeScrollbarWidth(gridRef);
  const needsScrollbarSpace = useMemo(
    () =>
      scrollbarWidth > 0 &&
      shouldReserveScrollbarGutter(
        paginatedRows,
        fullRowHeight,
        displayRowNumbers ? [rowNumberWidth, ...fullWidths] : fullWidths,
        fullWidth,
        height -
          frameSize -
          (hasHeader ? fullHeaderHeight : 0) -
          footerHeight -
          (showPagination ? getPaginationChromeHeight(noPanelPadding) : 0)
      ),
    [
      scrollbarWidth,
      paginatedRows,
      fullRowHeight,
      fullWidths,
      fullWidth,
      rowNumberWidth,
      displayRowNumbers,
      height,
      frameSize,
      hasHeader,
      fullHeaderHeight,
      footerHeight,
      showPagination,
      noPanelPadding,
    ]
  );
  const availableWidth = fullWidth - (needsScrollbarSpace ? scrollbarWidth : 0);
  const availableFieldWidth = Math.max(0, availableWidth - rowNumberWidth);
  const [widths, numFrozenColsFullyInView] = useColWidths(
    displayedFields,
    availableFieldWidth,
    frozenColumns,
    widthConfigResetKey,
    contentAwareWidths
  );
  const headerHeight = useHeaderHeight({
    hasAssistantAction: onFieldAddToAssistant != null,
    columnWidths: widths,
    fields: displayedFields,
    enabled: hasHeader,
    showTypeIcons: showTypeIcons ?? false,
    typographyCtx: headerTypographyCtx,
    noPanelPadding: fieldHasFirstColumnInset,
    tableRefreshEnabled,
    hasColumnSidebar,
    reorderable,
  });
  const rowHeight = useFlatRowHeight({
    wrapFallback,
    columnWidths: widths,
    fields: displayedFields,
    defaultHeight: defaultRowHeight,
    typographyCtx,
    maxHeight: maxRowHeight,
    noPanelPadding: fieldHasFirstColumnInset,
  });
  const styles = useStyles2(getGridStyles, showPagination, transparent, tableRefreshEnabled, noPanelPadding);

  const rowHeightFn = useCallback(
    (row: TableRow): number => {
      if (typeof rowHeight === 'function') {
        // eslint-disable-next-line @typescript-eslint/consistent-type-assertions
        return (rowHeight as unknown as (row: TableRow) => number)(row);
      }
      if (typeof rowHeight === 'string') {
        return TABLE.MAX_CELL_HEIGHT;
      }
      return rowHeight;
    },
    [rowHeight]
  );

  const renderRow = useDataGridRows(
    data.fields,
    panelContext,
    EMPTY_EXPANDED_ROWS,
    enableSharedCrosshair,
    NOOP_STABLE_KEY
  );

  const columnBuildConfig = useMemo(
    (): ColumnBuildConfig => ({
      wrapFallback,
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
      hasColumnSidebar,
      reorderable,
      settlingColumnKeys,
      onHideColumn: handleHideColumn,
      canHideColumn: canHideAnotherColumn,
      onOpenColumnPanel: hasColumnSidebar ? openColumnSidebar : undefined,
      // The gutter carries the panel-edge inset when visible, not the first data field.
      firstColumnExtraPadding: fieldHasFirstColumnInset ? FIRST_COLUMN_EXTRA_PADDING : 0,
    }),
    [
      wrapFallback,
      theme,
      getCellColorInlineStyles,
      getTextColorForBackground,
      rowHeight,
      rowHeightFn,
      setInspectCell,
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
      hasColumnSidebar,
      reorderable,
      settlingColumnKeys,
      handleHideColumn,
      openColumnSidebar,
      canHideAnotherColumn,
      fieldHasFirstColumnInset,
    ]
  );

  const fromFields = useColumnBuilderFromFields(filterResult, columnBuildConfig);

  const { columns, cellRootRenderers } = useMemo(() => {
    // The column builder prepares display processors itself; wrapping JSON processors twice repeats units.
    const result = fromFields(displayedRawFields, widths, data, rows, sortedRows);
    if (displayRowNumbers) {
      // A presentation-only column: no new DataFrame field or changes to row/source indices.
      result.columns.unshift(createRowNumberColumn(pageRangeStart, rowNumberWidth));
      result.cellRootRenderers[ROW_NUMBER_COLUMN_KEY] = function renderRowNumberCell(key, cellProps) {
        return <Cell key={key} {...cellProps} />;
      };
    }
    return { ...result, columns: markEdgeColumns(result.columns) };
  }, [
    fromFields,
    displayedRawFields,
    widths,
    data,
    rows,
    sortedRows,
    displayRowNumbers,
    pageRangeStart,
    rowNumberWidth,
  ]);

  useEffect(() => {
    if (isColumnVisibilityPanelOpen) {
      return;
    }

    const shouldRestoreFocus = restoreFocusOnSidebarClose.current;
    const openerKey = columnSidebarOpener.current;
    restoreFocusOnSidebarClose.current = false;
    columnSidebarOpener.current = null;
    if (!shouldRestoreFocus) {
      return;
    }

    const grid = gridRef.current?.element;
    const openerIndex = columns.findIndex((column) => column.key === openerKey);
    const header =
      openerIndex >= 0 ? grid?.querySelector(`[role="columnheader"][aria-colindex="${openerIndex + 1}"]`) : null;
    const opener = header?.querySelector<HTMLButtonElement>(
      `[data-testid="${selectors.components.Panels.Visualization.TableNG.headerColumnMenu.button}"]`
    );
    (opener ?? grid)?.focus();
  }, [columns, isColumnVisibilityPanelOpen]);

  // invalidate columns on every structureRev change to support width editing in fieldConfig.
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

  const dataGrid = (
    <TableDataGrid
      role="grid"
      gridRef={gridRef}
      columns={structureRevColumns}
      rows={paginatedRows}
      rowClass={rowClass}
      noValue={noValue}
      renderers={{ renderRow, renderCell: renderCellRoot }}
      columnWidths={resetColumnWidths}
      onColumnWidthsChange={resetColumnWidths != null ? setColumnWidths : undefined}
      onColumnResize={resizeHandler}
      onColumnsReorder={reorderable ? handleColumnsReorder : undefined}
      onCellClick={onCellClick}
      className={clsx(noPanelPadding && styles.firstColumnInset)}
      onCellKeyDown={({ column, row }, event) => {
        if (isShiftTabToHeader(column, row, event, columns[0].key)) {
          event.preventGridDefault();
          gridRef.current?.setActivePosition({ rowIdx: -1, idx: columns.length - 1 });
          return;
        }
        if (disableKeyboardEvents) {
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
      showColumnSidebarBorder={hasColumnSidebar && isColumnVisibilityPanelOpen}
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
      onInspectCellDismiss={dismissInspectCell}
    />
  );

  if (!hasColumnSidebar || !hasHeader) {
    return dataGrid;
  }

  return (
    // The splitter needs an explicit height to preserve the grid's percentage-based scroll region.
    <div {...containerProps} style={{ height: '100%' }}>
      <div
        {...primaryProps}
        style={{
          ...primaryProps.style,
          // Override the flex min-content width so the pane can cross the close threshold.
          minWidth: 0,
          maxWidth: maxSidebarWidth,
          overflow: 'hidden',
          display: isColumnVisibilityPanelOpen ? undefined : 'none',
        }}
      >
        {isColumnVisibilityPanelOpen && (
          <TableSidebar
            focusRequest={sidebarFocusRequest}
            columns={sidebarColumns}
            reorderable={reorderable}
            hiddenColumns={hiddenColumns}
            onToggleColumn={handleToggleColumnVisibility}
            onColumnsReorder={handleColumnsReorder}
            onClose={closeColumnSidebar}
            headerHeight={headerHeight}
            transparent={transparent}
            willCloseOnRelease={columnVisibilityPanelWidth < COLUMN_VISIBILITY_PANEL_MIN_WIDTH}
          />
        )}
      </div>
      <div
        {...splitterProps}
        style={{ ...splitterProps.style, display: isColumnVisibilityPanelOpen ? undefined : 'none' }}
      />
      <div
        {...secondaryProps}
        style={{
          ...secondaryProps.style,
          minWidth: 0,
          flexDirection: 'column',
          flexGrow: isColumnVisibilityPanelOpen ? secondaryProps.style.flexGrow : 1,
        }}
      >
        {dataGrid}
      </div>
    </div>
  );
}
