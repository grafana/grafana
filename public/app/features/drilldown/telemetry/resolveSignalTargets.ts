import { type KgEntity } from '../kg/kgTypes';
import { hasScope, NO_SCOPE, type ScopeChoice } from '../scope/scope';

import { mapEntityToRoledFilters, type RoledMapped, type TargetFilter, uniqueFilters } from './mapEntityToFilters';
import { selectTelemetryConfig } from './matchConfig';
import { type AllSignalConfigs, type TelemetrySignal } from './telemetryTypes';

export type ConfiguredSignal = Extract<TelemetrySignal, 'log' | 'trace' | 'profile'>;

export type SignalTarget =
  | {
      status: 'resolved';
      /** The telemetry config that gave the target. A service found by a label in a data source has none. */
      configName?: string;
      datasourceUid: string;
      filters: TargetFilter[];
    }
  // The configs loaded and none applies to this entity, so the signal is not set up for it.
  | { status: 'not-configured' }
  // The configs did not load, so it is unknown whether the signal is set up.
  | { status: 'unknown'; message: string };

export type SignalTargets = Record<ConfiguredSignal, SignalTarget>;

const eq = (key: string, value: string): TargetFilter => ({ key, value, operator: '=', kind: 'label' });

// The field each signal's data holds the chosen cluster and namespace in. A signal with no entry takes no filter for
// it: metrics have no namespace field of their own, and profiles take no scope filter at all.
const SCOPE_FIELDS: Partial<Record<ConfiguredSignal | 'metric', { cluster?: string; namespace?: string }>> = {
  log: { cluster: 'cluster', namespace: 'namespace' },
  metric: { cluster: 'service_cluster' },
  trace: { cluster: 'span.cluster', namespace: 'span.namespace' },
};

/**
 * The config's filters plus the cluster and namespace the user chose. A namespace the config already maps is not
 * added twice. Profiles take no scope filter, because their selector is built from Pyroscope's own values.
 */
export function withScope(
  roled: readonly RoledMapped[],
  signal: ConfiguredSignal | 'metric',
  scope: ScopeChoice
): RoledMapped[] {
  const { cluster, namespace } = SCOPE_FIELDS[signal] ?? {};
  const added: RoledMapped[] = [
    ...(scope.cluster !== undefined && cluster !== undefined
      ? [{ role: 'cluster' as const, filter: eq(cluster, scope.cluster) }]
      : []),
    ...(scope.namespace !== undefined && namespace !== undefined && !roled.some((item) => item.role === 'namespace')
      ? [{ role: 'namespace' as const, filter: eq(namespace, scope.namespace) }]
      : []),
  ];
  return hasScope(scope) ? [...roled, ...added] : [...roled];
}

const CONFIGURED_SIGNALS: readonly ConfiguredSignal[] = ['log', 'trace', 'profile'];

/**
 * Resolves, for logs, traces and profiles, the datasource and filters that open the signal for an entity.
 * Metrics are not here: the Knowledge Graph's entity tabs do not read metric mapping configs, and take
 * their datasource from its Prometheus setting.
 */
export function resolveSignalTargets(
  configs: AllSignalConfigs,
  entity: KgEntity,
  scope: ScopeChoice = NO_SCOPE
): SignalTargets {
  const resolve = (signal: ConfiguredSignal): SignalTarget => {
    const loaded = configs[signal];
    if (loaded.status === 'error') {
      return { status: 'unknown', message: loaded.message };
    }
    const config = selectTelemetryConfig(loaded.configs, entity);
    if (!config) {
      return { status: 'not-configured' };
    }
    const mapped = mapEntityToRoledFilters(config, entity);
    // Only a Service gets scope filters. Profiles get their service name from Pyroscope's values afterwards, so a
    // scope filter built here would not hold it.
    const roled = entity.type === 'Service' ? withScope(mapped, signal, scope) : mapped;
    return {
      status: 'resolved',
      configName: config.name,
      datasourceUid: config.dataSourceUid,
      filters: uniqueFilters(roled.map(({ filter }) => filter)),
    };
  };

  const [log, trace, profile] = CONFIGURED_SIGNALS.map(resolve);
  return { log, trace, profile };
}
