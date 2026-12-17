import { useCallback, useMemo } from 'react';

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
  /**
   * Whether the list knows the type of the Alertmanager with this name. `false` while the list loads, after it
   * fails, and for a name that the list does not have. Treat an Alertmanager without a known type as read-only.
   */
  isTypeKnown: (name: string) => boolean;
}

export interface IsVanillaPrometheusAlertmanagerResult {
  isVanilla: boolean;
  isLoading: boolean;
  error?: Error;
  /** The type of this Alertmanager is not known, so `isVanilla` can be wrong. Treat the Alertmanager as read-only. */
  isTypeUnknown: boolean;
}

interface AlertmanagerTypes {
  /** Every Alertmanager name that the list has, so its type is known. */
  knownNames: Set<string>;
  vanillaNames: Set<string>;
}

// Keyed by name, because Alertmanager URLs and the Alertmanager picker identify an Alertmanager by its name.
function toAlertmanagerTypes(alertmanagers: AlertmanagerDataSourceInstance[]): AlertmanagerTypes {
  const external = alertmanagers.filter((am) => am.name !== GRAFANA_RULES_SOURCE_NAME);
  return {
    knownNames: new Set(external.map((am) => am.name)),
    vanillaNames: new Set(external.filter(isVanillaPrometheusAlertmanager).map((am) => am.name)),
  };
}

/**
 * The names of the plain Prometheus Alertmanager data sources. These have no configuration API. Empty while loading
 * and after a failure, so check `isTypeKnown` before you treat a name as editable.
 */
export function useVanillaPrometheusAlertmanagerNames(): VanillaPrometheusAlertmanagerNamesResult {
  const { items, isLoading, error } = useAlertmanagerDataSources();
  const types = useMemo(() => toAlertmanagerTypes(items), [items]);
  const isListReady = !isLoading && error === undefined;
  const isTypeKnown = useCallback(
    // The list can miss a name that the page uses, for example after a rename when the list refresh failed.
    (name: string) => name === GRAFANA_RULES_SOURCE_NAME || (isListReady && types.knownNames.has(name)),
    [isListReady, types]
  );

  return { names: types.vanillaNames, isLoading, error, isTypeKnown };
}

/**
 * Whether the Alertmanager with this name is a plain Prometheus Alertmanager. `false` for the Grafana Alertmanager.
 * Treat `isTypeUnknown` as read-only.
 */
export function useIsVanillaPrometheusAlertmanager(name: string | undefined): IsVanillaPrometheusAlertmanagerResult {
  const { names, isLoading, error, isTypeKnown } = useVanillaPrometheusAlertmanagerNames();

  return {
    isVanilla: name !== undefined && names.has(name),
    isLoading,
    error,
    isTypeUnknown: name !== undefined && !isTypeKnown(name),
  };
}

/**
 * The async version of {@link useIsVanillaPrometheusAlertmanager}, for code that runs outside React or inside
 * async callbacks. Does not reject: when the list fails or does not have the name, it reads the data source
 * settings instead.
 */
export async function isVanillaPrometheusAlertmanagerByName(name: string): Promise<boolean> {
  if (name === GRAFANA_RULES_SOURCE_NAME) {
    return false;
  }
  // Callers use the answer to pick an endpoint. A list that fails or misses the name must not block a healthy
  // Alertmanager, so the settings decide in those cases.
  try {
    const types = toAlertmanagerTypes(await getAlertmanagerDataSources());
    if (types.knownNames.has(name)) {
      return types.vanillaNames.has(name);
    }
    logWarning('The Alertmanager data source list does not have the selected Alertmanager', { name });
  } catch (error) {
    logWarning('Failed to load the Alertmanager data source list', {
      error: error instanceof Error ? error.message : String(error),
    });
  }
  return isVanillaPrometheusAlertmanagerInSettings(name);
}
