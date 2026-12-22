import { type DataQuery, type LogsSortOrder } from '@grafana/schema';

import { type PreferredVisualisationType } from './data';
import { type SelectableValue } from './select';
import { type TimeRange } from './time';

type AnyQuery = DataQuery & Record<string, any>;

// enforce type-incompatibility with RawTimeRange to ensure it's parsed and converted.
// URLRangeValue may be a string representing UTC time in ms, which is not a compatible
// value for RawTimeRange when used as a string (it could only be an ISO formatted date)
export type URLRangeValue = string | { __brand: 'URL Range Value' };

/**
 * @internal
 */
export type URLRange = {
  from: URLRangeValue;
  to: URLRangeValue;
};

/**
 * @internal
 */
export interface TraceSearchProps {
  serviceName?: string;
  serviceNameOperator: string;
  spanName?: string;
  spanNameOperator: string;
  from?: string;
  fromOperator: string;
  to?: string;
  toOperator: string;
  tags: TraceSearchTag[];
  adhocFilters?: Array<SelectableValue<string>>;
  query?: string;
  matchesOnly: boolean;
  criticalPathOnly: boolean;
}

export interface TraceSearchTag {
  id: string;
  key?: string;
  operator: string;
  value?: string;
}

/** @internal */
export interface ExploreUrlVariable {
  name: string;
  label?: string;
  description?: string;
  query: string;
  valuesFormat?: 'csv' | 'json';
  isMulti?: boolean;
  includeAll?: boolean;
  allValue?: string;
  allowCustomValue?: boolean;
  value?: string | string[];
  text?: string | string[];
}

/** @internal */
export interface ExploreUrlState<T extends DataQuery = AnyQuery> {
  datasource: string | null;
  queries: T[];
  range: URLRange;
  panelsState?: ExplorePanelsState;
  compact?: boolean;
  variables?: ExploreUrlVariable[];
}

export interface ExplorePanelsState extends Partial<Record<PreferredVisualisationType, {}>> {
  trace?: ExploreTracePanelState;
  logs?: ExploreLogsPanelState;
}

/**
 * Keep a list of vars the correlations editor / helper in explore will use
 *
 * vars can be modified by transformation variables, origVars is so we can rebuild the original list
 */
/** @internal */
export interface ExploreCorrelationHelperData {
  resultField: string;
  origVars: Record<string, string>;
  vars: Record<string, string>;
}

export interface ExploreTracePanelState {
  spanId?: string;
  expandSpan?: boolean;
  spanFilters?: TraceSearchProps;
}

export interface ExploreLogsPanelState {
  id?: string;
  // @deprecated - only used in tableRT
  columns?: Record<number, string>;
  visualisationType?: 'table' | 'logs';
  labelFieldName?: string;
  // Used for logs table visualisation, contains the refId of the dataFrame that is currently visualized
  refId?: string;
  displayedFields?: string[];
  sortOrder?: LogsSortOrder;
  // Column sort state for table view. Persists between query changes.
  tableSortBy?: string;
  tableSortDir?: 'asc' | 'desc';
}

export interface SplitOpenOptions<T extends AnyQuery = AnyQuery> {
  datasourceUid: string;
  queries: T[];
  range?: TimeRange;
  panelsState?: ExplorePanelsState;
  correlationHelperData?: ExploreCorrelationHelperData;
  compact?: boolean;
}

/**
 * SplitOpen type is used in Explore and related components.
 */
export type SplitOpen = (options?: SplitOpenOptions | undefined) => void;
