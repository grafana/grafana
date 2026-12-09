import { type FilterRole, type TargetFilter } from './mapEntityToFilters';

/** The most steps a signal tries. */
export const MAX_STEPS = 8;

export type PlanSignal = 'log' | 'trace' | 'metric' | 'profile';

/** A filter with the role it plays for the service, which decides how a step may change it. */
export interface RoledFilter {
  filter: TargetFilter;
  role?: FilterRole;
}

export type StepKind = 'full' | 'rename' | 'drop' | 'identity' | 'workload';

/** What a step changed from the full label set, so a reader can name it without comparing queries. */
export interface StepMeta {
  kind: StepKind;
  /** The label whose field a rename swaps. */
  role?: FilterRole;
  /** The field a rename uses. */
  field?: string;
  /** The filters of the full label set this step leaves out. */
  dropped: TargetFilter[];
}

export interface PlannedStep {
  meta: StepMeta;
  filters: TargetFilter[];
}

// The field a label can take per signal, in the order the steps try them. The first is the field a selector built
// from the label alone uses. A label with no entry, such as the namespace in metrics, has no rename.
const CANDIDATES: Partial<Record<PlanSignal, Partial<Record<VariedRole, readonly string[]>>>> = {
  log: {
    service_name: ['service_name', 'service'],
    cluster: ['cluster', 'k8s_cluster_name'],
    namespace: ['namespace', 'k8s_namespace_name'],
  },
  metric: {
    service_name: ['service'],
    cluster: ['service_cluster', 'cluster'],
  },
  trace: {
    service_name: ['resource.service.name', 'span.service_name'],
    cluster: ['span.cluster', 'resource.k8s.cluster.name'],
    namespace: ['span.namespace', 'resource.k8s.namespace.name'],
  },
};

/** The labels that have more than one field somewhere, in the order their rename steps are built. */
export const VARIED_ROLES = ['service_name', 'cluster', 'namespace'] as const;
type VariedRole = (typeof VARIED_ROLES)[number];

export function candidateFields(signal: PlanSignal, role: VariedRole): readonly string[] {
  return CANDIDATES[signal]?.[role] ?? [];
}

/**
 * The labels that name the service or its workload. A selector with none of them reaches whatever else runs in the
 * namespace, so a step only exists when a positive filter on one of them is left.
 */
export const IDENTITY_KEYS = new Set([
  'service_name',
  'job',
  'container',
  'app',
  'workload',
  'resource.service.name',
  'span.service_name',
  'resource.k8s.container.name',
  'resource.k8s.deployment.name',
  'resource.k8s.statefulset.name',
]);

const isPositive = (filter: TargetFilter) => filter.operator === '=' || filter.operator === '=~';

const hasIdentity = (filters: readonly TargetFilter[]) =>
  filters.some((filter) => filter.kind === 'label' && isPositive(filter) && IDENTITY_KEYS.has(filter.key));

/** A positive filter a step may leave out. The env and the filter that names the service stay in every step. */
const isRemovable = ({ filter, role }: RoledFilter) => isPositive(filter) && role !== 'env' && role !== 'service_name';

const sameFilter = (a: TargetFilter, b: TargetFilter) =>
  a.key === b.key && a.operator === b.operator && a.value === b.value && a.kind === b.kind;

/** The filters with each distinct one once, in order, so a label chosen on the page that repeats the env is sent once. */
export function uniqueFilters(filters: readonly TargetFilter[]): TargetFilter[] {
  return filters.reduce<TargetFilter[]>(
    (kept, filter) => (kept.some((other) => sameFilter(other, filter)) ? kept : [...kept, filter]),
    []
  );
}

export const filtersWithout = (full: readonly TargetFilter[], step: readonly TargetFilter[]): TargetFilter[] =>
  full.filter((filter) => !step.some((kept) => sameFilter(kept, filter)));

const sameStep = (a: readonly TargetFilter[], b: readonly TargetFilter[]) =>
  a.length === b.length && a.every((filter) => b.some((other) => sameFilter(filter, other)));

/**
 * Drops the steps that ask what an earlier step asked, and keeps at most `MAX_STEPS`.
 */
export function distinctSteps(steps: readonly PlannedStep[]): PlannedStep[] {
  const kept: PlannedStep[] = [];
  for (const step of steps) {
    if (!kept.some((other) => sameStep(other.filters, step.filters))) {
      kept.push(step);
    }
  }
  return kept.slice(0, MAX_STEPS);
}

const FULL: StepMeta = { kind: 'full', dropped: [] };

/**
 * The steps to try for one signal, in order. Step 0 is the full label set, exactly the selector the signal sends.
 * Then one step per label whose field can be swapped, in the order service_name, cluster, namespace, and one step
 * per positive filter left out. A field that another filter holds is not swapped in. No step swaps a field and leaves a filter out, or swaps two fields. Without a
 * positive filter that names the service, and for profiles, only step 0 exists.
 */
export function planSteps(signal: PlanSignal, roled: readonly RoledFilter[]): PlannedStep[] {
  const filters = uniqueFilters(roled.map(({ filter }) => filter));
  const steps: PlannedStep[] = [{ meta: FULL, filters }];
  if (signal === 'profile' || !hasIdentity(filters)) {
    return steps;
  }

  for (const role of VARIED_ROLES) {
    const target = roled.find((item) => item.role === role);
    if (!target) {
      continue;
    }
    for (const field of candidateFields(signal, role)) {
      // A field another filter already holds is not swapped in, because the two would ask for different values.
      if (field !== target.filter.key && !roled.some((item) => item.filter.key === field)) {
        steps.push({
          meta: { kind: 'rename', role, field, dropped: [] },
          filters: uniqueFilters(roled.map((item) => (item === target ? { ...item.filter, key: field } : item.filter))),
        });
      }
    }
  }

  for (const removed of roled.filter(isRemovable)) {
    const rest = roled.filter((item) => item !== removed).map(({ filter }) => filter);
    if (hasIdentity(rest)) {
      steps.push({ meta: { kind: 'drop', dropped: [removed.filter] }, filters: uniqueFilters(rest) });
    }
  }
  return distinctSteps(steps);
}
