import { type KgEntity } from '../kg/kgTypes';
import { hasScope, NO_SCOPE, type ScopeChoice } from '../scope/scope';

import { mapEntityToRoledFilters, type TargetFilter } from './mapEntityToFilters';
import { selectTelemetryConfig } from './matchConfig';
import { serviceIdentityFilters } from './serviceIdentity';
import {
  candidateFields,
  distinctSteps,
  filtersWithout,
  type PlannedStep,
  planSteps,
  type RoledFilter,
  type StepMeta,
} from './stepPlan';
import { type AllSignalConfigs, type TelemetrySignal } from './telemetryTypes';

export type ConfiguredSignal = Extract<TelemetrySignal, 'log' | 'trace' | 'profile'>;

export type SignalTarget =
  | {
      status: 'resolved';
      configName: string;
      datasourceUid: string;
      filters: TargetFilter[];
      /** Selectors to try, in order, when `filters` find nothing. Left out when there are none. */
      alternatives?: TargetFilter[][];
      /** What each of `filters` and then the alternatives changes from the full label set, in the same order. */
      steps?: StepMeta[];
      /** The filters a selector built from the service's own names keeps, so it stays in the service's environment. */
      keep?: TargetFilter[];
    }
  // The configs loaded and none applies to this entity, so the signal is not set up for it.
  | { status: 'not-configured' }
  // The configs did not load, so it is unknown whether the signal is set up.
  | { status: 'unknown'; message: string };

export type SignalTargets = Record<ConfiguredSignal, SignalTarget>;

const eq = (key: string, value: string): TargetFilter => ({ key, value, operator: '=', kind: 'label' });

/**
 * The config's filters plus the cluster and namespace the user chose. A chosen cluster is a filter of its own, even
 * when the config's env filter holds the same value, so its field can be swapped in a step. A namespace the config
 * already maps is not added twice. Profiles take no scope filter, because their selector is built from Pyroscope's
 * own values.
 */
export function withScope(
  roled: readonly RoledFilter[],
  signal: ConfiguredSignal | 'metric',
  scope: ScopeChoice
): RoledFilter[] {
  const cluster = candidateFields(signal, 'cluster')[0];
  const namespace = candidateFields(signal, 'namespace')[0];
  const added: RoledFilter[] = [
    ...(scope.cluster !== undefined && cluster !== undefined
      ? [{ role: 'cluster' as const, filter: eq(cluster, scope.cluster) }]
      : []),
    ...(scope.namespace !== undefined && namespace !== undefined && !roled.some((item) => item.role === 'namespace')
      ? [{ role: 'namespace' as const, filter: eq(namespace, scope.namespace) }]
      : []),
  ];
  return hasScope(scope) ? [...roled, ...added] : [...roled];
}

/** The planned steps, then the extra selectors the service's own names give, as the fields of a resolved target. */
function targetSteps(
  planned: readonly PlannedStep[],
  extras: readonly PlannedStep[]
): { filters: TargetFilter[]; alternatives?: TargetFilter[][]; steps: StepMeta[] } {
  const [first, ...rest] = distinctSteps([...planned, ...extras]);
  const alternatives = rest.map((step) => step.filters);
  return {
    filters: first.filters,
    ...(alternatives.length > 0 && { alternatives }),
    steps: [first, ...rest].map((step) => step.meta),
  };
}

/** A selector built from the service's own names, as a step: what it leaves out of the full label set is its meta. */
export function extraStep(kind: 'identity' | 'workload', full: readonly TargetFilter[], filters: TargetFilter[]) {
  return { meta: { kind, dropped: filtersWithout(full, filters) }, filters } satisfies PlannedStep;
}

/**
 * The filters a selector built from the service's own names keeps: the env, and the cluster and namespace the user
 * chose. Those selectors find a service by another name, so without these a same-named service in another
 * environment could answer first, and a panel stops at the first answer.
 *
 * The chosen cluster is the service's env, so a config that maps the env already holds it on the config's own label.
 * The chosen cluster then stays out, because its field is the first candidate and a stream may carry another one,
 * which these selectors cannot swap. Without a mapped env the chosen cluster is the only guard and stays.
 */
function keptFilters(roled: readonly RoledFilter[], scope: ScopeChoice): TargetFilter[] {
  const hasEnv = roled.some(({ role }) => role === 'env');
  return roled.flatMap(({ filter, role }) =>
    role === 'env' ||
    (role === 'cluster' && !hasEnv) ||
    (role === 'namespace' && scope.namespace !== undefined && filter.value === scope.namespace)
      ? [filter]
      : []
  );
}

/** The selector with the filters to keep added, except one on a key the selector already holds. */
export function withKept(filters: TargetFilter[], keep: readonly TargetFilter[]): TargetFilter[] {
  return [...filters, ...keep.filter((item) => !filters.some((held) => held.key === item.key))];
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
    // Only a Service gets scope filters and steps after the full label set. Profiles get their service name from
    // Pyroscope's values afterwards, so a selector built here would not hold it.
    const roled = entity.type === 'Service' ? withScope(mapped, signal, scope) : mapped;
    const planned = entity.type === 'Service' ? planSteps(signal, roled) : planSteps('profile', roled);
    const full = planned[0].filters;
    const keep = keptFilters(roled, scope);
    const extras = serviceIdentityFilters(signal, entity).map((filters) =>
      extraStep('identity', full, withKept(filters, keep))
    );
    return {
      status: 'resolved',
      configName: config.name,
      datasourceUid: config.dataSourceUid,
      ...targetSteps(planned, extras),
      ...(keep.length > 0 && { keep }),
    };
  };

  const [log, trace, profile] = CONFIGURED_SIGNALS.map(resolve);
  return { log, trace, profile };
}
