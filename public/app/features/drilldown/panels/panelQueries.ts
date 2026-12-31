import { type TargetFilter } from '../telemetry/mapEntityToFilters';

/** The resolution of every panel series, in seconds. A step of one minute reads a count in a step as a count per minute. */
export const PANEL_STEP_SECONDS = 60;

const escapeValue = (value: string) => value.replace(/\\/g, '\\\\').replace(/"/g, '\\"');

const matcher = ({ key, operator, value }: TargetFilter) => `${key}${operator}"${escapeValue(value)}"`;

const labelsOf = (filters: readonly TargetFilter[]) => filters.filter((filter) => filter.kind === 'label');

/*
 * Every builder returns undefined when it has nothing to select by. A query with no selector would run over every
 * service in the datasource, and a panel would then show another service's data as this one's.
 */

/** Spans per minute by status, for every span that matches the traces filters, as Traces Drilldown's All spans does. */
export function traceCountQuery(filters: readonly TargetFilter[]): string | undefined {
  const selector = labelsOf(filters).map(matcher).join(' && ');
  return selector ? `{ ${selector} } | count_over_time() by (status)` : undefined;
}

// Prometheus rejects a selector whose matchers all match the empty string, as a negation does. A regular expression is
// read the way Prometheus anchors it, so `(.+/)?banking` selects and `|banking` does not.
function selectsSomething({ operator, value }: TargetFilter): boolean {
  if (operator === '=') {
    return value !== '';
  }
  if (operator === '!=') {
    return false;
  }
  try {
    return !new RegExp(`^(?:${value})$`).test('');
  } catch {
    return false;
  }
}

/**
 * How many series carry the labels, which tells whether the service has metrics without naming a metric. A selector
 * of labels alone selects series of every metric that has them. With no matcher that selects something, there is no
 * query.
 */
export function seriesCountQuery(filters: readonly TargetFilter[]): string | undefined {
  const labels = labelsOf(filters);
  return labels.some(selectsSomething) ? `count({${labels.map(matcher).join(',')}})` : undefined;
}

// The label filters make the stream selector and the field filters narrow it.
function streamOf(filters: readonly TargetFilter[]): string | undefined {
  const stream = labelsOf(filters).map(matcher).join(', ');
  if (!stream) {
    return undefined;
  }
  const fields = filters.filter((filter) => filter.kind === 'field').map((filter) => ` | ${matcher(filter)}`);
  return `{${stream}}${fields.join('')}`;
}

/** The level the logs panel counts, and the level its link opens Logs Drilldown on. */
export const LOG_PANEL_LEVEL = 'error';

/**
 * Error-level lines per minute. A target with only field filters has no stream to read and gives undefined.
 */
export function errorLogCountQuery(filters: readonly TargetFilter[]): string | undefined {
  const stream = streamOf(filters);
  return stream
    ? `sum(count_over_time(${stream} | detected_level="${LOG_PANEL_LEVEL}" [${PANEL_STEP_SECONDS}s]))`
    : undefined;
}

/** The lines of the same stream, whatever their level. A stream with lines and no errors has a count of zero. */
export function logLinesQuery(filters: readonly TargetFilter[]): string | undefined {
  return streamOf(filters);
}

/** The Pyroscope label selector for the service's profiles. */
export function profileSelector(filters: readonly TargetFilter[]): string | undefined {
  const selector = labelsOf(filters).map(matcher).join(',');
  return selector ? `{${selector}}` : undefined;
}
