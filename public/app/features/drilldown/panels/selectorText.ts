import { type TargetFilter } from '../telemetry/mapEntityToFilters';

/** A selector as a person reads it: each filter with its operator, such as `service_name="banking", pod!="canary"`. */
export function selectorText(filters: readonly TargetFilter[]): string {
  return filters.map(({ key, operator, value }) => `${key}${operator}"${value}"`).join(', ');
}
