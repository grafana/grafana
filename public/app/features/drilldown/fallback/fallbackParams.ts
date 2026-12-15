import { type UrlQueryMap } from '@grafana/data';

import { SIGNALS, type Signal } from '../datasources/dataSources';

import { GRAFANA_ALERTMANAGER } from './firingAlerts';
import { SERVICE_LABELS } from './labelMap';

/** The signal whose data source services are listed from. */
export const DISCOVER_SIGNAL_PARAM = 'var-discover-signal';
/** The label of that signal's data source that holds the service name. */
export const DISCOVER_LABEL_PARAM = 'var-discover-label';
/** The label that holds the service name in another signal's data source. */
export const labelParam = (signal: Signal) => `var-label-${signal}`;

/** The Alertmanager the recommendations read alerts from. */
export const ALERTS_SOURCE_PARAM = 'var-alerts-source';

/** The Alertmanager named in the URL, else Grafana's own. */
export function alertsSource(query: UrlQueryMap): string {
  return text(query[ALERTS_SOURCE_PARAM]) ?? GRAFANA_ALERTMANAGER;
}

const DEFAULT_SIGNAL: Signal = 'metrics';

export interface FallbackChoices {
  /** The signal services are listed from. */
  signal: Signal;
  /** The label each signal holds the service name in: the one chosen in the URL, else the first of its table. */
  labels: Record<Signal, string>;
}

const text = (value: unknown): string | undefined =>
  typeof value === 'string' && value.trim() !== '' ? value.trim() : undefined;

/**
 * What the URL says about listing services from a data source. A signal it does not name, or names with anything but
 * one of the four signals, is metrics. A label it does not name is the first label in the table of its signal.
 */
export function fallbackChoices(query: UrlQueryMap): FallbackChoices {
  const named = text(query[DISCOVER_SIGNAL_PARAM]);
  const signal = SIGNALS.find((one) => one === named) ?? DEFAULT_SIGNAL;
  const labelOf = (one: Signal) =>
    (one === signal ? text(query[DISCOVER_LABEL_PARAM]) : text(query[labelParam(one)])) ?? SERVICE_LABELS[one][0];

  return {
    signal,
    labels: {
      metrics: labelOf('metrics'),
      logs: labelOf('logs'),
      traces: labelOf('traces'),
      profiles: labelOf('profiles'),
    },
  };
}
