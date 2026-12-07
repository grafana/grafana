import { useMemo } from 'react';

import {
  type AlertmanagerDataSourceInstance,
  getAlertmanagerDataSources,
  isVanillaPrometheusAlertmanager,
  isVanillaPrometheusAlertmanagerInSettings,
  useAlertmanagerDataSources,
} from '@grafana/alerting/internal';

import { logWarning } from '../Analytics';
import { GRAFANA_RULES_SOURCE_NAME } from '../utils/constants';

export interface VanillaPrometheusAlertmanagerNamesResult {
  names: Set<string>;
  isLoading: boolean;
  error?: Error;
  /** The list is loading or failed, so a name missing from `names` can still be a plain Prometheus Alertmanager. */
  isTypeUnknown: boolean;
}

export interface IsVanillaPrometheusAlertmanagerResult {
  isVanilla: boolean;
  isLoading: boolean;
  error?: Error;
  /** The list is loading or failed, so `isVanilla` is not known. Treat the Alertmanager as read-only. */
  isTypeUnknown: boolean;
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
 * The names of the plain Prometheus Alertmanager data sources. These have no configuration API. Empty while loading
 * and after a failure, so check `isTypeUnknown`.
 */
export function useVanillaPrometheusAlertmanagerNames(): VanillaPrometheusAlertmanagerNamesResult {
  const { items, isLoading, error } = useAlertmanagerDataSources();
  const names = useMemo(() => toVanillaNames(items), [items]);

  return { names, isLoading, error, isTypeUnknown: isLoading || error !== undefined };
}

/**
 * Whether the Alertmanager with this name is a plain Prometheus Alertmanager. `false` while loading and after a
 * failure, so treat `isTypeUnknown` as read-only. `false` for the Grafana Alertmanager and for an unknown name.
 */
export function useIsVanillaPrometheusAlertmanager(name: string | undefined): IsVanillaPrometheusAlertmanagerResult {
  const { names, isLoading, error, isTypeUnknown } = useVanillaPrometheusAlertmanagerNames();

  return { isVanilla: name !== undefined && names.has(name), isLoading, error, isTypeUnknown };
}

/**
 * The async version of {@link useIsVanillaPrometheusAlertmanager}, for code that runs outside React or inside
 * async callbacks. Does not reject: when the list fails, it reads the data source settings instead.
 */
export async function isVanillaPrometheusAlertmanagerByName(name: string): Promise<boolean> {
  if (name === GRAFANA_RULES_SOURCE_NAME) {
    return false;
  }
  try {
    return toVanillaNames(await getAlertmanagerDataSources()).has(name);
  } catch (error) {
    // Callers use the answer to pick an endpoint. A failed list must not block an Alertmanager that is healthy.
    logWarning('Failed to load the Alertmanager data source list', {
      error: error instanceof Error ? error.message : String(error),
    });
    return isVanillaPrometheusAlertmanagerInSettings(name);
  }
}
