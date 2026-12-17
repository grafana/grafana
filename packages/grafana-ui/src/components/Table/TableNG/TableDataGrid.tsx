import '@grafana/react-data-grid/lib/styles.css';
import { clsx } from 'clsx';
import {
  type Dispatch,
  type Ref,
  type RefObject,
  type SetStateAction,
  useEffect,
  useImperativeHandle,
  useMemo,
  useState,
} from 'react';

import { Trans } from '@grafana/i18n';
import { DataGrid, type DataGridHandle, type DataGridProps, type SortColumn } from '@grafana/react-data-grid';

import { useStyles2 } from '../../../themes/ThemeContext';
import { Pagination } from '../../Pagination/Pagination';
import { DataLinksActionsTooltip } from '../DataLinksActionsTooltip';
import { TableCellInspector, TableCellInspectorMode } from '../TableCellInspector';
import { type DataLinksActionsTooltipState } from '../cellUtils';
import { useOpenLayersContext } from '../geo';

import { EmptyTablePlaceholder } from './components/EmptyTablePlaceholder';
import { getPaginationChromeHeight, TABLE } from './constants';
import { useScrollShadows } from './hooks';
import { getGridStyles, IS_SAFARI_26 } from './styles';
import {
  type CellRootRenderer,
  type InspectCellProps,
  type TableNGHandle,
  type TableNGProps,
  type TableRow,
  type TableSummaryRow,
} from './types';
import { rowKeyGetter } from './utils';

type OnCellClick = NonNullable<DataGridProps<TableRow, TableSummaryRow>['onCellClick']>;
type OnCellKeyDown = NonNullable<DataGridProps<TableRow, TableSummaryRow>['onCellKeyDown']>;
type RenderRowFn = NonNullable<NonNullable<DataGridProps<TableRow, TableSummaryRow>['renderers']>['renderRow']>;

// Props that TableDataGrid manages internally — consumers must not override these.
type OmittedDataGridProps =
  | 'role'
  | 'rowKeyGetter'
  | 'selectedRows'
  | 'onSelectedRowsChange'
  | 'isRowSelectionDisabled'
  | 'onSortColumnsChange'
  | 'defaultColumnOptions'
  | 'bottomSummaryRows'
  | 'summaryRowHeight'
  | 'headerRowHeight'
  | 'headerRowClass'
  | 'renderers'
  | 'rowHeight'
  | 'sortColumns'
  | 'onCellClick'
  | 'onCellKeyDown';

export interface TableDataGridProps extends Omit<DataGridProps<TableRow, TableSummaryRow>, OmittedDataGridProps> {
  role: 'grid' | 'treegrid';
  gridRef: RefObject<DataGridHandle | null>;
  tableRef?: Ref<TableNGHandle>;
  noValue?: string;
  renderers: {
    renderRow: RenderRowFn;
    renderCell: CellRootRenderer;
  };
  onCellClick: OnCellClick;
  onCellKeyDown: OnCellKeyDown;
  sortColumns: SortColumn[];
  setSortColumns: Dispatch<SetStateAction<SortColumn[]>>;
  onSortByChange?: TableNGProps['onSortByChange'];
  rowHeight: NonNullable<DataGridProps<TableRow, TableSummaryRow>['rowHeight']>;
  getRowHeight: (row: TableRow) => number;
  height: number;
  hasFooter: boolean;
  footerHeight: number;
  noHeader: boolean;
  headerHeight: number;
  transparent?: boolean;
  tableRefreshEnabled?: boolean;
  zebraStriping?: boolean;
  showColumnSidebarBorder?: boolean;
  noPanelPadding?: boolean;
  initialRowIndex?: number;
  sortedRows: TableRow[];
  enablePagination: boolean;
  numRows: number;
  page: number;
  setPage: (page: number) => void;
  numPages: number;
  pageRangeStart: number;
  pageRangeEnd: number;
  smallPagination: boolean;
  tooltipState?: DataLinksActionsTooltipState;
  onTooltipClose: () => void;
  inspectCell?: InspectCellProps | null;
  onInspectCellDismiss: () => void;
}

export function TableDataGrid({
  role,
  gridRef,
  tableRef,
  columns,
  rows,
  rowClass,
  noValue,
  renderers,
  onColumnResize,
  onScroll,
  onCellClick,
  onCellKeyDown,
  sortColumns,
  setSortColumns,
  onSortByChange,
  rowHeight,
  getRowHeight,
  height,
  enableVirtualization,
  hasFooter,
  footerHeight,
  noHeader,
  headerHeight,
  transparent,
  tableRefreshEnabled,
  zebraStriping,
  showColumnSidebarBorder,
  noPanelPadding,
  initialRowIndex,
  sortedRows,
  enablePagination,
  numRows,
  page,
  setPage,
  numPages,
  pageRangeStart,
  pageRangeEnd,
  smallPagination,
  tooltipState,
  onTooltipClose,
  inspectCell,
  onInspectCellDismiss,
  className,
  ...dataGridOverrides
}: TableDataGridProps) {
  const { formatGeometry } = useOpenLayersContext();
  const [selectedRows, setSelectedRows] = useState((): ReadonlySet<string> => new Set());

  const [scrollToIndex, setScrollToIndex] = useState(initialRowIndex);
  useEffect(() => {
    if (scrollToIndex !== undefined && sortedRows && gridRef.current?.scrollToCell) {
      const rowIdx = sortedRows.findIndex((row) => row.__index === scrollToIndex);
      gridRef.current.scrollToCell({ rowIdx });
      setScrollToIndex(undefined);
      setSelectedRows(new Set<string>([rowKeyGetter(sortedRows[rowIdx])]));
    }
  }, [scrollToIndex, sortedRows, gridRef]);

  useImperativeHandle(
    tableRef,
    () => ({
      scrollToTop: () => {
        if (rows.length > 0) {
          gridRef.current?.scrollToCell({ rowIdx: 0 });
        }
      },
      scrollToBottom: () => {
        if (rows.length > 0) {
          gridRef.current?.scrollToCell({ rowIdx: rows.length - 1 });
        }
      },
      scrollToRow: (rowIndex: number) => {
        if (rows.length > 0) {
          const clampedIndex = Math.max(0, Math.min(rowIndex, rows.length - 1));
          gridRef.current?.scrollToCell({ rowIdx: clampedIndex });
        }
      },
    }),
    [gridRef, rows.length]
  );

  const showPagination = enablePagination && numRows > 0;
  const hasGridFrame = tableRefreshEnabled && (!noPanelPadding || transparent);
  const bodyHeight =
    height -
    headerHeight -
    footerHeight -
    (showPagination ? getPaginationChromeHeight(noPanelPadding) : 0) -
    (hasGridFrame ? TABLE.FRAME_BORDER_WIDTH * 2 : 0);
  const visibleRowsHeight = useMemo(
    () => rows.reduce((combinedHeight, row) => combinedHeight + getRowHeight(row), 0),
    [getRowHeight, rows]
  );
  const omitFinalRowBorder = tableRefreshEnabled && visibleRowsHeight >= bodyHeight;
  const styles = useStyles2(
    getGridStyles,
    showPagination,
    transparent,
    tableRefreshEnabled,
    noPanelPadding,
    zebraStriping,
    showColumnSidebarBorder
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
      rowHeight,
      sortColumns,
      setSortColumns,
      onSortByChange,
      hasFooter,
      footerHeight,
      noHeader,
      headerHeight,
    ]
  );

  // Only the refreshed table gets the scroll cue, alongside the rest of its chrome changes.
  const scrollShadows = useScrollShadows(gridRef, Boolean(tableRefreshEnabled), {
    topOffset: noHeader ? 0 : headerHeight,
    bottomOffset: hasFooter ? footerHeight : 0,
  });

  const itemsRangeStart = pageRangeStart;
  const displayedEnd = pageRangeEnd;

  return (
    <>
      <div className={styles.gridFrame}>
        <div className={clsx(styles.gridWrapper, scrollShadows.className)} style={scrollShadows.style}>
          <DataGrid<TableRow, TableSummaryRow, string>
            {...dataGridOverrides}
            {...commonDataGridProps}
            role={role}
            ref={gridRef}
            className={clsx(styles.grid, className)}
            columns={columns}
            rows={rows}
            rowClass={(row, rowIdx) =>
              clsx(
                rowClass?.(row, rowIdx),
                omitFinalRowBorder && rowIdx === rows.length - 1 && styles.lastRowWithoutBorder
              )
            }
            rowKeyGetter={rowKeyGetter}
            isRowSelectionDisabled={() => initialRowIndex !== undefined}
            selectedRows={selectedRows}
            onSelectedRowsChange={setSelectedRows}
            headerRowClass={clsx(styles.headerRow, noHeader ? styles.displayNone : '')}
            headerRowHeight={headerHeight}
            onColumnResize={onColumnResize}
            onScroll={
              tableRefreshEnabled
                ? (event) => {
                    scrollShadows.onScroll();
                    onScroll?.(event);
                  }
                : onScroll
            }
            onCellClick={onCellClick}
            onCellKeyDown={onCellKeyDown}
            renderers={{
              renderRow: renderers.renderRow,
              renderCell: renderers.renderCell,
              noRowsFallback: <EmptyTablePlaceholder noValue={noValue} />,
            }}
          />
        </div>
      </div>

      {showPagination && (
        <div className={styles.paginationContainer}>
          <Pagination
            className="table-ng-pagination"
            currentPage={page + 1}
            numberOfPages={numPages}
            showSmallVersion={smallPagination}
            onNavigate={(toPage) => {
              setPage(toPage - 1);
            }}
          />
          {!smallPagination && (
            <div className={styles.paginationSummary}>
              <Trans i18nKey="grafana-ui.table.pagination-summary">
                {{ itemsRangeStart }} - {{ displayedEnd }} of {{ numRows }} rows
              </Trans>
            </div>
          )}
        </div>
      )}

      {tooltipState && (
        <DataLinksActionsTooltip
          links={tooltipState.links ?? []}
          actions={tooltipState.actions}
          coords={tooltipState.coords}
          onTooltipClose={onTooltipClose}
        />
      )}

      {inspectCell && (
        <TableCellInspector
          mode={inspectCell.mode ?? TableCellInspectorMode.text}
          value={inspectCell.value}
          field={inspectCell.field}
          formatGeometry={formatGeometry}
          onDismiss={onInspectCellDismiss}
        />
      )}
    </>
  );
}
