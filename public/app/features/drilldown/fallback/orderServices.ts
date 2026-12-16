import { type Signal } from '../datasources/dataSources';

import { type FiringAlert } from './firingAlerts';
import { parseServiceValue } from './labelMap';

// A data source holds values that are not services, such as `__internal__` and `<aggregated>`. They are listed after
// the real ones so the first services shown are the ones a user would look for.
const PLACEHOLDER = /^[_<]/;

interface UrgentService {
  namespace?: string;
  /** The position of the most urgent alert that names the service. */
  rank: number;
}

/**
 * The values of a service label in the order the page shows them: the services the most urgent firing alerts name
 * first, most urgent alert first, then the other values in the order given, then the placeholder values. The alerts are
 * given most urgent first. A value is the service of an alert when it names the same service, in the same namespace
 * when both the value and the alert carry one. The order only chooses which services are shown first, so a match that
 * is looser than the one the panels use costs nothing.
 */
export function orderValues(
  values: readonly string[],
  { signal, label, alerts }: { signal: Signal; label: string; alerts: readonly FiringAlert[] }
): string[] {
  const urgent = new Map<string, UrgentService[]>();
  alerts.forEach((alert, rank) => {
    urgent.set(alert.service, [...(urgent.get(alert.service) ?? []), { namespace: alert.namespace, rank }]);
  });

  const rankOf = (value: string): number | undefined => {
    const name = parseServiceValue(signal, label, value);
    const candidates = name === undefined ? undefined : urgent.get(name.service);
    const fitting = candidates?.filter(
      (one) => one.namespace === undefined || name?.namespace === undefined || one.namespace === name.namespace
    );
    return fitting && fitting.length > 0 ? Math.min(...fitting.map((one) => one.rank)) : undefined;
  };

  const ranked: Array<{ value: string; rank: number }> = [];
  const others: string[] = [];
  const placeholders: string[] = [];
  for (const value of values) {
    const rank = rankOf(value);
    if (rank !== undefined) {
      ranked.push({ value, rank });
    } else if (PLACEHOLDER.test(value)) {
      placeholders.push(value);
    } else {
      others.push(value);
    }
  }
  // The sort is stable, so values of the same alert stay in the order given.
  ranked.sort((a, b) => a.rank - b.rank);
  return [...ranked.map((one) => one.value), ...others, ...placeholders];
}
