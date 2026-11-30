import { useMemo } from 'react';

import {
  type AlertmanagerDataSourceInstance,
  getAlertmanagerDataSources,
  isVanillaPrometheusAlertmanager,
  useAlertmanagerDataSources,
} from '@grafana/alerting/internal';

import { GRAFANA_RULES_SOURCE_NAME } from '../utils/datasource';

export interface VanillaPrometheusAlertmanagerNamesResult {
  names: Set<string>;
  isLoading: boolean;
  error?: Error;
}

export interface IsVanillaPrometheusAlertmanagerResult {
  isVanilla: boolean;
  isLoading: boolean;
  error?: Error;
}

// Keyed by name, because Alertmanager URLs and the Alertmanager picker identify an Alertmanager by its name.
function toVanillaNames(alertmanagers: AlertmanagerDataSourceInstance[]): Set<string> {
  return new Set(
    alertmanagers
      .filter((am) => am.name !== GRAFANA_RULES_SOURCE_NAME && isVanillaPrometheusAlertmanager(am))
      .map((am) => am.name)
  );
}

/**
 * The names of the plain Prometheus Alertmanager data sources. These have no configuration API. Empty while loading.
 */
export function useVanillaPrometheusAlertmanagerNames(): VanillaPrometheusAlertmanagerNamesResult {
  const { items, isLoading, error } = useAlertmanagerDataSources();
  const names = useMemo(() => toVanillaNames(items), [items]);

  return { names, isLoading, error };
}

/**
 * Whether the Alertmanager with this name is a plain Prometheus Alertmanager. `false` while loading, so treat
 * `isLoading` as read-only. `false` for the Grafana Alertmanager and for an unknown name.
 */
export function useIsVanillaPrometheusAlertmanager(name: string | undefined): IsVanillaPrometheusAlertmanagerResult {
  const { names, isLoading, error } = useVanillaPrometheusAlertmanagerNames();

  return { isVanilla: name !== undefined && names.has(name), isLoading, error };
}

/**
 * The async version of {@link useIsVanillaPrometheusAlertmanager}, for code that runs outside React or inside
 * async callbacks.
 */
export async function isVanillaPrometheusAlertmanagerByName(name: string): Promise<boolean> {
  if (name === GRAFANA_RULES_SOURCE_NAME) {
    return false;
  }
  return toVanillaNames(await getAlertmanagerDataSources()).has(name);
}
