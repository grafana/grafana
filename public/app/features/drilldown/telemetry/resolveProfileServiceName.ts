import { type KgEntity } from '../kg/kgTypes';
import { type KgWorkload } from '../kg/kgWorkload';

import { type SignalTarget } from './resolveSignalTargets';

const SERVICE_NAME_LABEL = 'service_name';
const CLUSTER_LABEL = 'cluster';

/**
 * Picks the Pyroscope `service_name` value that stands for a service. Pyroscope names often carry a prefix or the
 * namespace, as in `ebpf/shop/banking`, so the entity name alone rarely matches. The order is an exact match, a value
 * that is `<namespace>/<name>` with or without a prefix, a value whose last path segment is the name, then the entity
 * name itself when Pyroscope has no value that fits. A value that only contains the name as text never counts: `ad`
 * is inside `assistant/assistant-admin`, which is another service.
 */
export function resolveProfileServiceName(
  entity: Pick<KgEntity, 'name' | 'namespace'>,
  labelValues: readonly string[] | undefined
): string {
  const values = labelValues ?? [];

  const exact = values.find((value) => value === entity.name);
  if (exact !== undefined) {
    return exact;
  }

  if (entity.namespace) {
    const qualified = `${entity.namespace}/${entity.name}`;
    const found = values.find((value) => value === qualified || value.endsWith(`/${qualified}`));
    if (found !== undefined) {
      return found;
    }
  }

  return values.find((value) => value.endsWith(`/${entity.name}`)) ?? entity.name;
}

/**
 * Adds the `service_name` filter to a resolved profiles target. It applies to Service entities only, and
 * leaves the target alone when the config already maps a `service_name` label, so a mapped value is never
 * overridden or duplicated. A target that is not resolved comes back unchanged. An instrumented service is
 * profiled under the workload it runs on, so with one the value is that workload's, and the cluster it runs in
 * narrows the selector to it.
 */
export function withProfileServiceName(
  target: SignalTarget,
  entity: Pick<KgEntity, 'name' | 'type' | 'namespace'>,
  labelValues: readonly string[] | undefined,
  workload?: KgWorkload
): SignalTarget {
  if (target.status !== 'resolved' || entity.type !== 'Service' || entity.name === '') {
    return target;
  }
  if (target.filters.some((filter) => filter.key === SERVICE_NAME_LABEL)) {
    return target;
  }
  const value = resolveProfileServiceName(workload ?? entity, labelValues);
  const cluster =
    workload?.cluster && !target.filters.some((filter) => filter.key === CLUSTER_LABEL)
      ? [{ key: CLUSTER_LABEL, value: workload.cluster, operator: '=' as const, kind: 'label' as const }]
      : [];
  return {
    ...target,
    filters: [...target.filters, { key: SERVICE_NAME_LABEL, value, operator: '=', kind: 'label' }, ...cluster],
  };
}
