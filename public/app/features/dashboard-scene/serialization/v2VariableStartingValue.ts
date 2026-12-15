import { type IntervalVariableKind, type TextVariableKind } from '@grafana/schema/apis/dashboard.grafana.app/v2';

import { getIntervalsFromQueryString } from '../utils/utils';

/**
 * The value a v2 Text variable loads with. An empty `current` falls back to `query`, so code that
 * compares against a definition's starting value must use this rather than `spec.current`.
 */
export function getTextVariableStartingValue(variable: TextVariableKind): string {
  const current = variable.spec.current?.value;
  if (!current) {
    return variable.spec.query ?? '';
  }
  return typeof current === 'string' ? current : (current[0] ?? '');
}

export function getIntervalVariableIntervals(variable: IntervalVariableKind): string[] {
  if (variable.spec.query) {
    return getIntervalsFromQueryString(variable.spec.query);
  }
  if (variable.spec.options && variable.spec.options.length > 0) {
    // Matches the backend, which reads intervals from options when query is missing.
    return variable.spec.options.map((opt) => String(opt.value || opt.text)).filter(Boolean);
  }
  return getIntervalsFromQueryString('');
}

/**
 * The value a v2 Interval variable loads with: `current` when it is one of `intervals`, otherwise
 * the first interval.
 */
export function getIntervalVariableStartingValue(variable: IntervalVariableKind, intervals: string[]): string {
  const currentValue = variable.spec.current?.value;
  const selectedInterval = Array.isArray(currentValue) ? currentValue[0] : currentValue;

  // No intervals: IntervalVariable falls back to its own default.
  if (intervals.length === 0) {
    return '';
  }

  if (!selectedInterval) {
    return intervals[0];
  }

  // Older dashboards store `$__auto_interval_<name>`.
  if (variable.spec.auto && selectedInterval.startsWith('$__auto')) {
    return '$__auto';
  }

  return intervals.includes(selectedInterval) ? selectedInterval : intervals[0];
}
