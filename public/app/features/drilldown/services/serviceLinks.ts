import { type TargetFilter } from '../telemetry/mapEntityToFilters';

export type SignalApp = 'logs' | 'traces' | 'metrics' | 'profiles';

export const SIGNAL_APP_IDS: Record<SignalApp, string> = {
  logs: 'grafana-lokiexplore-app',
  traces: 'grafana-exploretraces-app',
  metrics: 'grafana-metricsdrilldown-app',
  profiles: 'grafana-pyroscope-app',
};

/** Where one signal for a service lives: a datasource and the filters that narrow it to the service. */
export interface LinkTarget {
  datasourceUid: string;
  filters: readonly TargetFilter[];
}

export interface LinkOptions {
  from?: string;
  to?: string;
  /** Logs only: the detected level the link opens on, so it shows the lines the panel that links here counts. */
  level?: string;
}

const DEFAULT_FROM = 'now-1h';
const DEFAULT_TO = 'now';

// Logs Drilldown marks a value as typed by a user so it is not escaped a second time when it renders the query.
const LOGS_USER_INPUT_PREFIX = '__CVΩ__';

const LOGS_SERVICE_LABEL = 'service_name';
const LOGS_LEVEL_LABEL = 'detected_level';
const PROFILES_SERVICE_LABEL = 'service_name';

// Scenes reads a filter as key|operator|value, with a comma separating a value from its label. Pipes and commas
// inside a value are replaced so they cannot be read as separators. The apps do not export their helpers.
function escapePipes(value: string): string {
  return value.replace(/\|/g, '__gfp__');
}

function escapeDelimiters(value: string): string {
  return escapePipes(value).replace(/,/g, '__gfc__');
}

function filterParam({ key, operator, value }: TargetFilter, escape: (value: string) => string): string {
  return `${key}|${operator}|${escape(value)}`;
}

// Only Metrics Drilldown's own link builder is known to take an operator other than equals in a filter, so the other
// apps get the equality filters and a link with a negation or a pattern left out is broader than the query.
const equalityOnly = (filters: readonly TargetFilter[]) => filters.filter((filter) => filter.operator === '=');

type Param = [name: string, value: string];

function appUrl(app: SignalApp, path: string, entries: Param[]): string {
  const params = new URLSearchParams();
  for (const [key, value] of entries) {
    params.append(key, value);
  }
  return `/a/${SIGNAL_APP_IDS[app]}${path}?${params.toString()}`;
}

// Logs Drilldown puts the primary label value in the path. A slash or backslash would split the route, so it
// becomes a dash.
function logsPathValue(value: string): string {
  return encodeURIComponent(value.replace(/[/\\]/g, '-'));
}

// A logs filter carries the value as typed and again as the label shown for it.
function logsFilterParam({ key, value }: TargetFilter): string {
  return `${key}|=|${escapeDelimiters(LOGS_USER_INPUT_PREFIX + value)},${escapeDelimiters(value)}`;
}

function logsLink(target: LinkTarget, from: string, to: string, level?: string): string {
  const labels = target.filters.filter((filter) => filter.kind === 'label');
  const fields = target.filters.filter((filter) => filter.kind === 'field');
  const common: Param[] = [
    ['var-ds', target.datasourceUid],
    ['from', from],
    ['to', to],
  ];

  // Logs Drilldown opens a service on its first label filter. Without one it can only show the service picker.
  const [primary] = labels;
  if (!primary) {
    return appUrl('logs', '/explore', common);
  }
  const pathLabel = primary.key === LOGS_SERVICE_LABEL ? 'service' : primary.key;
  // Logs Drilldown reads the level filter from its own variable, as `detected_level|=|<level>`.
  const levels: Param[] = level === undefined ? [] : [['var-levels', `${LOGS_LEVEL_LABEL}|=|${escapePipes(level)}`]];

  return appUrl('logs', `/explore/${pathLabel}/${logsPathValue(primary.value)}/logs`, [
    ...common,
    ...labels.map((filter): Param => ['var-filters', logsFilterParam(filter)]),
    ...fields.map((filter): Param => ['var-metadata', logsFilterParam(filter)]),
    ...levels,
  ]);
}

function tracesLink(target: LinkTarget, from: string, to: string): string {
  const primarySignal: Param[] = target.filters.length > 0 ? [['var-primarySignal', 'true']] : [];
  return appUrl('traces', '/explore', [
    ['var-ds', target.datasourceUid],
    ['from', from],
    ['to', to],
    // Traces Drilldown starts from the filtered spans only when there is a filter.
    ...primarySignal,
    ...target.filters.map((filter): Param => ['var-filters', filterParam(filter, escapeDelimiters)]),
  ]);
}

function metricsLink(target: LinkTarget, from: string, to: string): string {
  // The labels the Knowledge Graph adds to a service, such as asserts_env, are on its recorded rules and not on the
  // metrics Metrics Drilldown lists, so a link that filters by them shows no data. The job is on every series of the
  // service. Without one the link keeps every filter it was given.
  const job = target.filters.find((filter) => filter.key === 'job' && filter.operator === '=');
  const filters = job ? [job] : target.filters;
  return appUrl('metrics', '/drilldown', [
    ['var-ds', target.datasourceUid],
    ['from', from],
    ['to', to],
    // Metrics Drilldown escapes pipes only, and takes one var-filters parameter per filter.
    ...filters.map((filter): Param => ['var-filters', filterParam(filter, escapePipes)]),
  ]);
}

function profilesLink(target: LinkTarget, from: string, to: string): string {
  const service = target.filters.find((filter) => filter.key === PROFILES_SERVICE_LABEL);
  // Without a service Profiles Drilldown shows every service and ignores other filters.
  if (!service) {
    return appUrl('profiles', '/explore', [
      ['var-dataSource', target.datasourceUid],
      ['explorationType', 'all'],
      ['from', from],
      ['to', to],
    ]);
  }
  const others = target.filters.filter((filter) => filter !== service);
  const otherFilters: Param[] =
    others.length > 0 ? [['var-filters', others.map((filter) => filterParam(filter, escapeDelimiters)).join(',')]] : [];

  return appUrl('profiles', '/explore', [
    ['var-dataSource', target.datasourceUid],
    ['var-serviceName', service.value],
    ['explorationType', 'labels'],
    ['from', from],
    ['to', to],
    // Profiles Drilldown reads the other filters from one comma separated parameter.
    ...otherFilters,
  ]);
}

/** The URL that opens one drilldown app on one service, from the target resolved for that signal. */
export function buildServiceLink(app: SignalApp, target: LinkTarget, options: LinkOptions = {}): string {
  const { from = DEFAULT_FROM, to = DEFAULT_TO, level } = options;

  const equality: LinkTarget = { ...target, filters: equalityOnly(target.filters) };

  switch (app) {
    case 'logs':
      return logsLink(equality, from, to, level);
    case 'traces':
      return tracesLink(equality, from, to);
    case 'metrics':
      return metricsLink(target, from, to);
    case 'profiles':
      return profilesLink(equality, from, to);
  }
}
