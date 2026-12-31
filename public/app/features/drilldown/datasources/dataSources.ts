import { type UrlQueryMap } from '@grafana/data';
import { t } from '@grafana/i18n';

import { type MetricsTarget } from '../metrics/resolveMetricsTarget';
import { type SignalTarget } from '../telemetry/resolveSignalTargets';

export type Signal = 'metrics' | 'logs' | 'traces' | 'profiles';

export const SIGNALS: readonly Signal[] = ['metrics', 'logs', 'traces', 'profiles'];

export function signalLabels(): Record<Signal, string> {
  return {
    metrics: t('drilldown.datasources.metrics', 'Metrics'),
    logs: t('drilldown.datasources.logs', 'Logs'),
    traces: t('drilldown.datasources.traces', 'Traces'),
    profiles: t('drilldown.datasources.profiles', 'Profiles'),
  };
}

/** The plugin ids of the data sources that can answer each signal's queries. */
export const SIGNAL_TYPES: Record<Signal, string[]> = {
  metrics: ['prometheus'],
  logs: ['loki'],
  traces: ['tempo'],
  profiles: ['grafana-pyroscope-datasource'],
};

/**
 * The chosen data sources live in the URL as one `var-ds-<signal>` variable each. The names belong to this page: the
 * Drilldown apps read `var-ds`, and Profiles Drilldown `var-dataSource`, which the links fill with the chosen uid.
 */
export const dataSourceParam = (signal: Signal) => `var-ds-${signal}`;

export type DataSourceChoices = Partial<Record<Signal, string>>;

/** The data sources the URL names. A signal the URL does not name, or names with anything but text, has none. */
export function chosenDataSources(query: UrlQueryMap): DataSourceChoices {
  const choices: DataSourceChoices = {};
  for (const signal of SIGNALS) {
    const value = query[dataSourceParam(signal)];
    if (typeof value === 'string' && value !== '') {
      choices[signal] = value;
    }
  }
  return choices;
}

interface Targets {
  log: SignalTarget;
  trace: SignalTarget;
  profile: SignalTarget;
  metric: MetricsTarget;
}

const swap = <T extends SignalTarget | MetricsTarget>(target: T, uid: string | undefined): T =>
  target.status === 'resolved' && uid !== undefined ? { ...target, datasourceUid: uid } : target;

/**
 * Moves the signals the user chose a data source for onto it. The filters stay as the telemetry config and the
 * Knowledge Graph gave them, because they say which service it is, not where it is stored. A signal that is not
 * resolved has no filters to carry over, so a choice does not make it so.
 */
export function withChosenDataSources<T extends Targets>(targets: T, choices: DataSourceChoices): T {
  return {
    ...targets,
    log: swap(targets.log, choices.logs),
    trace: swap(targets.trace, choices.traces),
    profile: swap(targets.profile, choices.profiles),
    metric: swap(targets.metric, choices.metrics),
  };
}
