export const StateFilterValues = {
  all: 'all',
  firing: 'Alerting',
  normal: 'Normal',
  pending: 'Pending',
  noData: 'NoData',
  error: 'Error',
  recovering: 'Recovering',
} as const;

export const LIMIT_EVENTS = 5000; // limit is hard-capped at 5000 at the BE level.

export const STATE_FILTER_TO = 'STATE_FILTER_TO';
export const STATE_FILTER_FROM = 'STATE_FILTER_FROM';
