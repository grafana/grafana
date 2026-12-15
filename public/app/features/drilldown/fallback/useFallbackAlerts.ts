import { useMemo } from 'react';
import { useAsync } from 'react-use';

import { getDataSourceInstanceList } from '@grafana/runtime';

import { type DataSourceChoices, SIGNALS, type Signal } from '../datasources/dataSources';
import { type PanelRange } from '../panels/panelClient';
import { type ServiceTargets } from '../telemetry/useSignalTargets';

import { buildFallbackTargets } from './buildTargets';
import { type FiringAlert, fetchFiringAlerts, GRAFANA_ALERTMANAGER, topAlerts } from './firingAlerts';
import { translateServiceName } from './labelMap';
import { discoverAll } from './useFallbackServices';

export interface AlertmanagerSource {
  /** The uid the alerting API addresses the Alertmanager by. */
  value: string;
  label: string;
}

/** The Alertmanagers to read alerts from: Grafana's own, then each Alertmanager data source. */
export function useAlertmanagerSources(grafanaLabel: string): AlertmanagerSource[] {
  const listed = useAsync(async () => {
    const items = await getDataSourceInstanceList({ type: 'alertmanager' });
    return items.filter((item) => item.type === 'alertmanager').map((item) => ({ value: item.uid, label: item.name }));
  }, []);
  return useMemo(
    () => [{ value: GRAFANA_ALERTMANAGER, label: grafanaLabel }, ...(listed.value ?? [])],
    [listed.value, grafanaLabel]
  );
}

export type FiringAlertsState =
  | { status: 'loading' }
  | { status: 'error'; message: string }
  | {
      status: 'ready';
      /** The most urgent alerts that name a service. */
      alerts: FiringAlert[];
      /** How many alerts name a service. */
      total: number;
    };

/** The most urgent firing alerts of an Alertmanager that name a service. */
export function useFiringAlerts(alertmanagerUid: string): FiringAlertsState {
  const fetched = useAsync(() => fetchFiringAlerts(alertmanagerUid), [alertmanagerUid]);

  return useMemo((): FiringAlertsState => {
    if (fetched.loading) {
      return { status: 'loading' };
    }
    if (fetched.error || fetched.value === undefined) {
      return { status: 'error', message: fetched.error?.message ?? '' };
    }
    return fetched.value.status === 'error'
      ? { status: 'error', message: fetched.value.message }
      : { status: 'ready', alerts: topAlerts(fetched.value.alerts), total: fetched.value.alerts.length };
  }, [fetched.loading, fetched.error, fetched.value]);
}

export interface UseAlertTargetsOptions {
  alerts: readonly FiringAlert[];
  range: PanelRange;
  /** The label that holds the service name in each signal, the ones the services section uses. */
  labels: Record<Signal, string>;
  datasourceChoices: DataSourceChoices;
}

const NO_TARGETS: ReadonlyMap<string, ServiceTargets> = new Map();

/**
 * Where each alert's service is in every signal, by the alert's fingerprint, so a link can open an app on it. The
 * service is matched against the values of each data source, with the alert's namespace when it has one. Nothing is
 * read while there are no alerts.
 */
export function useAlertTargets({
  alerts,
  range,
  labels,
  datasourceChoices,
}: UseAlertTargetsOptions): ReadonlyMap<string, ServiceTargets> {
  const choicesKey = JSON.stringify(datasourceChoices);
  const labelsKey = JSON.stringify(labels);
  const wanted = alerts.length > 0;
  const { startMs, endMs } = range;

  const discovered = useAsync(
    async () => (wanted ? discoverAll(JSON.parse(choicesKey), JSON.parse(labelsKey), { startMs, endMs }) : undefined),
    [wanted, choicesKey, labelsKey, startMs, endMs]
  );

  return useMemo(() => {
    if (!discovered.value) {
      return NO_TARGETS;
    }
    const { uids, answers } = discovered.value;
    const valuesBySignal: Partial<Record<Signal, readonly string[]>> = {};
    for (const signal of SIGNALS) {
      const answer = answers[signal];
      if (answer?.status === 'ok') {
        valuesBySignal[signal] = answer.values;
      }
    }
    const used: Record<Signal, string> = JSON.parse(labelsKey);
    return new Map(
      alerts.map((alert) => [
        alert.fingerprint,
        buildFallbackTargets({
          translation: translateServiceName(
            { service: alert.service, namespace: alert.namespace },
            valuesBySignal,
            used
          ),
          datasourceUids: uids,
        }),
      ])
    );
  }, [discovered.value, alerts, labelsKey]);
}
