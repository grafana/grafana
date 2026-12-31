import { type FC, type Ref, type SyntheticEvent } from 'react';

import {
  type AbsoluteTimeRange,
  type DataFrame,
  type Field,
  type GrafanaTheme2,
  type InterpolateFunction,
  type KeyValue,
  type TimeRange,
  type FieldConfigSource,
  type ActionModel,
  type FieldType,
  type DataFrameWithValue,
} from '@grafana/data';
import { type CellRendererProps, type Column } from '@grafana/react-data-grid';
import { type MatcherScope, type TableCellHeight } from '@grafana/schema';

import { type TableCellInspectorMode } from '../TableCellInspector';
import { type GetActionsFunction, type TableCellOptions, type TableFooterCalc } from '../types';

import { type TableRowTransformations } from './TableFilterContext';
import { type CellOption } from './cellMenuOptions';
import { type TextAlign } from './styles';
import { type ApplyFilterResult } from './utils';

export const FILTER_FOR_OPERATOR = '=';
export const FILTER_OUT_OPERATOR = '!=';

type AdHocFilterOperator = typeof FILTER_FOR_OPERATOR | typeof FILTER_OUT_OPERATOR;
export type AdHocFilterItem = { key: string; value: string; operator: AdHocFilterOperator };
export type TableFilterActionCallback = (item: AdHocFilterItem) => void;
type TableColumnResizeActionCallback = (fieldDisplayName: string, width: number, fieldScope?: MatcherScope) => void;
type TableSortByActionCallback = (state: TableSortByFieldState[]) => void;
type TableDisplayedRowIndicesCallback = (rowIndices: number[]) => void;
type FooterItem = Array<KeyValue<string>> | string | undefined;

export type GetActionsFunctionLocal = (field: Field, rowIndex: number) => ActionModel[];

export enum FilterOperator {
  CONTAINS = 'Contains',
  EQUALS = '=',
  NOT_EQUALS = '!=',
  GREATER = '>',
  GREATER_OR_EQUAL = '>=',
  LESS = '<',
  LESS_OR_EQUAL = '<=',
  EXPRESSION = 'Expression',
}

/* ----------------------------- Table specific types ----------------------------- */
export interface TableSummaryRow {
  [columnName: string]: string | number | undefined;
}

export interface TableColumn extends Column<TableRow, TableSummaryRow> {
  field: Field; // Grafana field data/config
  width?: number | string; // Column width
  minWidth?: number; // Min width constraint
}

// Possible values for table cells based on field types
type TableCellValue =
  | string // FieldType.string, FieldType.enum
  | number // FieldType.number
  | boolean // FieldType.boolean
  | Date // FieldType.time
  | DataFrame // For nested data
  | DataFrame[] // For nested frames
  | DataFrameWithValue // For sparklines
  | null // For null values
  | undefined; // For undefined values

export interface TableRow {
  // Required metadata properties
  __depth: number;
  __index: number;

  // Nested table properties
  data?: DataFrame;
  __expanded?: boolean; // For row expansion state
  __parentIndex?: number; // For nested table parent tracking

  // Generic typing for column values
  [columnName: string]: TableCellValue;
}

export interface TableSortByFieldState {
  displayName: string;
  desc?: boolean;
}

/**
 * Controls how the `sortBy` prop is applied.
 * `initial` will only read from the options on initial render,
 * while `managed` will update the sort order whenever the sortBy array is changed.
 */
export type SortByBehavior = 'initial' | 'managed';

export interface TableFilterInteraction {
  filter_type: 'local' | 'transformation' | 'adhoc';
  filter_kind: 'values' | 'numeric_range' | 'date_range' | 'other';
}

interface BaseTableProps {
  onFilterInteraction?: (interaction: TableFilterInteraction) => void;
  /** Experimental transformation-backed table view, explicitly owned by its host. */
  rowTransformationsEnabled?: boolean;
  rowTransformations?: TableRowTransformations;
  /** Stable identity for local filters when the host changes a frame's shape or display settings. */
  localFilterScope?: string;
  /** Called once when table value-filter evaluation fails. The host may show a notification. */
  onFilterError?: (error: Error) => void;
  ariaLabel?: string;
  data: DataFrame;
  width: number;
  height: number;
  maxHeight?: number;
  /** Minimal column width specified in pixels */
  columnMinWidth?: number;
  noHeader?: boolean;
  showTypeIcons?: boolean;
  resizable?: boolean;
  /** Whether all columns can be reordered from the header or sidebar. */
  reorderable?: boolean;
  /**
   * @deprecated Use `sortBy` instead. Applied like `sortBy` with `sortByBehavior="initial"`, and ignored when
   * `sortBy` is set.
   */
  initialSortBy?: TableSortByFieldState[];
  sortBy?: TableSortByFieldState[];
  sortByBehavior?: SortByBehavior;
  onColumnResize?: TableColumnResizeActionCallback;
  onSortByChange?: TableSortByActionCallback;
  /**
   * Called when the filtered + sorted row order changes. Values are original
   * frame indexes (`TableRow.__index`), not the current page slice.
   */
  onDisplayedRowIndicesChange?: TableDisplayedRowIndicesCallback;
  onFieldAddToAssistant?: (frame: DataFrame, field: Field) => void;
  onCellFilterAdded?: TableFilterActionCallback;
  onCellAddToAssistant?: (frame: DataFrame, field: Field, rowIndex: number) => void;
  /** @deprecated Configure footer reducers on fields instead. */
  footerOptions?: TableFooterCalc;
  /** @deprecated Configure footer reducers on fields instead. */
  footerValues?: FooterItem[];
  frozenColumns?: number;
  enablePagination?: boolean;
  /** When pagination is enabled, fixes the number of rows per page instead of deriving it from the panel height. */
  pageSize?: number;
  cellHeight?: TableCellHeight;
  maxRowHeight?: number;
  structureRev?: number;
  transparent?: boolean;
  /**
   * Set by callers whose surrounding panel renders without padding, so the table can indent the
   * first column's content back into line with the panel title.
   */
  noPanelPadding?: boolean;
  /* message to show when no rows are present */
  noValue?: string;
  /** used by SparklineCell when provided */
  timeRange?: TimeRange;
  /** Lets sparkline cells set the dashboard time range; omitted when the feature is off. */
  onTimeRangeSelected?: (range: AbsoluteTimeRange) => void;
  /** Timezone used by the field display processors and value-filter matcher. */
  timeZone?: string;
  enableSharedCrosshair?: boolean;
  // The index of the field value that the table will initialize scrolled to
  initialRowIndex?: number;
  fieldConfig?: FieldConfigSource;
  getActions?: GetActionsFunction;
  /** @deprecated Capture variable interpolation in your getActions callback instead. */
  replaceVariables?: InterpolateFunction;
  /**
   * Renders every row into the DOM instead of only the visible window. Needed when the
   * table is captured as a static image (PDF reporting) rather than scrolled by a user.
   */
  enableVirtualization?: boolean;
  // for MarkdownCell, this flag disables sanitization of HTML content. Configured via config.ini.
  disableSanitizeHtml?: boolean;
  // if true, disables all keyboard events in the table. this is used when previewing a table (i.e. suggestions)
  disableKeyboardEvents?: boolean;
  // controls whether cells overflow when hovered. Selected cells always overflow.
  hoverOverflow?: boolean;
  // Overrides content-aware auto column widths; defaults to tableRefreshEnabled.
  contentAwareWidthsEnabled?: boolean;
  /**
   * Set by callers that would rather see a column's content truncated than have the table scroll
   * sideways — a table embedded in a fixed layout, where a horizontal scrollbar hides columns the
   * surrounding UI has already reserved room for. Auto columns are then levelled down to fit the
   * available width, widest first, instead of keeping their content width. Only affects
   * content-aware widths (`contentAwareWidthsEnabled`).
   */
  preventHorizontalOverflow?: boolean;
  // temporary feature toggle to manage rollout of the refreshed table experience (table.refresh)
  tableRefreshEnabled?: boolean;
  /** Overrides JSON syntax highlighting; defaults to tableRefreshEnabled. */
  jsonSyntaxHighlightingEnabled?: boolean;
  /** Auto-detect JSON strings when inspecting cell values; defaults to tableRefreshEnabled. */
  autoDetectJsonEnabled?: boolean;
  /** Overrides numeric and date range filter editors; defaults to tableRefreshEnabled. */
  rangeFiltersEnabled?: boolean;
  // alternates the background color of every other row (table.refresh)
  zebraStriping?: boolean;
  /** Display generated row positions in a presentation-only gutter. */
  showRowNumbers?: boolean;
  /** Offer a local show/hide control for row numbers in the columns sidebar (feature-gated). */
  /** Initial sidebar state. Later prop changes also update the sidebar. */
  showColumnsSidebar?: boolean;
  /** Controlled column order, by display name. */
  columnOrder?: string[];
  onColumnOrderChange?: (columnOrder: string[]) => void;
  /** Controlled hidden columns, by display name. */
  hiddenColumns?: ReadonlySet<string>;
  onHiddenColumnsChange?: (hiddenColumns: ReadonlySet<string>) => void;
  /** All columns the controlling owner can show, including those removed from `data`. */
  columnCatalog?: string[];
}

/**
 * Imperative scrolling for a TableNG instance. Pass it as the component ref.
 *
 * Indexes are positions in the rows the grid is currently showing: after sorting and
 * filtering, including nested sub-table rows, and only the current page when pagination
 * is on. They are not raw DataFrame indexes. Scrolling does not change the selected cell.
 */
export interface TableNGApi {
  /** Scroll so the first displayed row is at the top of the grid. */
  scrollToTop: () => void;
  /**
   * Scroll to the bottom of the displayed rows. The position is corrected after layout,
   * so a variable-height last row or an expanded sub-table still ends in view.
   */
  scrollToBottom: () => void;
  /**
   * Scroll a displayed row into view. Indexes outside the displayed rows do nothing.
   */
  scrollToRow: (index: number) => void;
}

/* ---------------------------- Table cell props ---------------------------- */
export interface TableNGProps extends BaseTableProps {
  /**
   * Imperative scrolling API. React 19 passes `ref` as a regular prop for function
   * components, so attach a ref here to call `scrollToTop`, `scrollToBottom` and
   * `scrollToRow` on the rendered table.
   */
  ref?: Ref<TableNGApi>;
}

export type TableCellRenderer = FC<TableCellRendererProps>;

export interface TableCellRendererProps {
  tableRefreshEnabled?: boolean;
  jsonSyntaxHighlightingEnabled?: boolean;
  rowIdx: number;
  frame: DataFrame;
  timeRange?: TimeRange;
  onTimeRangeSelected?: (range: AbsoluteTimeRange) => void;
  value: TableCellValue;
  height: number;
  // flags that are static per column
  field: Field;
  cellOptions: TableCellOptions;
  width: number;
  theme: GrafanaTheme2;
  cellInspect: boolean;
  showFilters: boolean;
  getActions?: GetActionsFunctionLocal;
  disableSanitizeHtml?: boolean;
  getTextColorForBackground: (color: string) => string;
}

export type InspectCellProps = {
  rowIdx?: number;
  /** may be string, object, array, etc - the different inspect tabs will format as needed */
  value: unknown;
  field?: Field;
  mode?: TableCellInspectorMode.code | TableCellInspectorMode.text;
};

interface TableCellActionsBaseProps {
  autoDetectJsonEnabled?: boolean;
  onAddToAssistant?: () => void;
  field: Field;
  value: TableCellValue;
  displayName: string;
  setInspectCell: React.Dispatch<React.SetStateAction<InspectCellProps | null>>;
  className?: string;
  onCellFilterAdded?: TableFilterActionCallback;
}

export type TableCellActionsProps = TableCellActionsBaseProps &
  (
    | { tableRefreshEnabled: true; groups: CellOption[][]; cellInspect?: never; showFilters?: never }
    | { tableRefreshEnabled?: false; groups?: never; cellInspect: boolean; showFilters: boolean }
  );

/* ------------------------- Specialized Cell Props ------------------------- */
export interface RowExpanderNGProps {
  onCellExpand: (e: SyntheticEvent) => void;
  rowId: string;
  isExpanded?: boolean;
}

export interface SparklineCellProps {
  field: Field;
  /** needed for the row and table range scopes */
  frame?: DataFrame;
  rowIdx: number;
  theme: GrafanaTheme2;
  timeRange?: TimeRange;
  onTimeRangeSelected?: (range: AbsoluteTimeRange) => void;
  value: TableCellValue;
  width: number;
}

export interface BarGaugeCellProps {
  field: Field;
  height: number;
  rowIdx: number;
  theme: GrafanaTheme2;
  value: TableCellValue;
  width: number;
}

export interface ImageCellProps {
  cellOptions: TableCellOptions;
  field: Field;
  value: TableCellValue;
  rowIdx: number;
}

export interface DataLinksCellProps {
  field: Field;
  rowIdx: number;
}

export interface GeoCellProps {
  value: TableCellValue;
  height: number;
}

export interface AutoCellProps {
  tableRefreshEnabled?: boolean;
  field: Field;
  value: TableCellValue;
  rowIdx: number;
}

export interface MarkdownCellProps {
  field: Field;
  rowIdx: number;
  disableSanitizeHtml?: boolean;
}

export interface ActionCellProps {
  field: Field;
  rowIdx: number;
  getActions: GetActionsFunctionLocal;
}

export interface PillCellProps {
  theme: GrafanaTheme2;
  field: Field;
  rowIdx: number;
  getTextColorForBackground: (color: string) => string;
}

export interface TableWarning {
  id: string;
  message: string;
}

export interface TableCellStyleOptions {
  tableRefreshEnabled?: boolean;
  textWrap: boolean;
  textAlign: TextAlign;
  shouldOverflow: boolean;
  hoverOverflow: boolean;
  maxHeight?: number;
}

export type TableCellStyles = (theme: GrafanaTheme2, options: TableCellStyleOptions) => string;

// Comparator for sorting table values
export type Comparator = (a: TableCellValue, b: TableCellValue) => number;

// Type for converting a DataFrame into an array of TableRows
export type FrameToRowsConverter = (frame: DataFrame, nestedRowIndex?: number) => TableRow[];

export interface NestedRowEntry {
  raw: TableRow[];
  final: TableRow[];
  filterResult: ApplyFilterResult;
}

// Type for mapping column names to their field types
export type ColumnTypes = Record<string, FieldType>;

export interface TypographyCtx {
  ctx: CanvasRenderingContext2D;
  fontFamily: string;
  letterSpacing: number;
  avgCharWidth: number;
  /**
   * Width of a single digit under `font-variant-numeric: tabular-nums` (which react-data-grid applies
   * to every cell): all digits render at this uniform, wider advance. Used to size digit-heavy
   * numeric/date columns, which `avgCharWidth` (a prose average) under-measures.
   * Only applied when `dataviz.tabularNums` is enabled, otherwise set to `normal`.
   */
  numericCharWidth: number;
  /** Width of a single character in the monospace font used by JSON/Geo cells (all chars are equal). */
  monoCharWidth: number;
  estimateHeight: MeasureCellHeight;
  measureHeight: MeasureCellHeight;
  /**
   * The narrowest width at which the line counter keeps a string on one line — see
   * `createTypographyContext`. Anything that sizes a column so its text fits has to measure with
   * this rather than with `ctx.measureText`, or the counter and the sizing disagree about the same
   * string and the row reserves a line the browser doesn't draw.
   */
  measureWidth: (text: string) => number;
}

export type MeasureCellHeight = (
  value: unknown,
  width: number,
  field: Field,
  rowIdx: number,
  lineHeight: number
) => number;

export interface TextWrapFallback {
  disabledFields: ReadonlySet<string>;
  shouldDisable: (field: Field, value: unknown) => boolean;
}

export interface MeasureCellHeightEntry {
  /**
   * given a values and the available width, returns the line count for that value
   */
  measure: MeasureCellHeight;
  /**
   * if getting an accurate line count is expensive, you can provide an estimate method
   * which will be used when looping over the row. the method will only be invoked
   * for the cell which is the maximum line count for the row.
   */
  estimate?: MeasureCellHeight;
  /**
   * indicates which field indexes of the visible fields this measurer applies to.
   */
  fieldIdxs: number[];
  /** pass the raw cell value; the measurer formats it itself (pills) */
  rawValue?: boolean;
}

export type CellRootRenderer = (key: React.Key, props: CellRendererProps<TableRow, TableSummaryRow>) => React.ReactNode;

export interface FromFieldsResult {
  columns: TableColumn[];
  cellRootRenderers: Record<string, CellRootRenderer>;
}
