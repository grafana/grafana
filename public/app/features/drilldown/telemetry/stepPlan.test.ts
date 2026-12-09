import { type FilterRole, type TargetFilter } from './mapEntityToFilters';
import { MAX_STEPS, planSteps, type RoledFilter, uniqueFilters } from './stepPlan';

const f = (key: string, value: string, role?: FilterRole, operator: TargetFilter['operator'] = '='): RoledFilter => ({
  filter: { key, value, operator, kind: 'label' },
  role,
});
const only = (items: RoledFilter[]) => items.map((item) => item.filter);
const text = (filters: TargetFilter[]) => filters.map((filter) => `${filter.key}${filter.operator}${filter.value}`);

describe('planSteps', () => {
  const service = f('service_name', 'api', 'service_name');
  const cluster = f('cluster', 'ops', 'cluster');
  const namespace = f('namespace', 'shop', 'namespace');

  it('makes the full label set step 0, exactly the filters it was given', () => {
    const [first] = planSteps('log', [service, cluster, namespace]);

    expect(first).toEqual({ meta: { kind: 'full', dropped: [] }, filters: only([service, cluster, namespace]) });
  });

  it('swaps one label field at a time in the order service_name, cluster, namespace, then leaves out one filter at a time', () => {
    const steps = planSteps('log', [namespace, service, cluster]);

    expect(steps.map((step) => step.meta.kind)).toEqual(['full', 'rename', 'rename', 'rename', 'drop', 'drop']);
    expect(steps.slice(1, 4).map((step) => [step.meta.role, step.meta.field])).toEqual([
      ['service_name', 'service'],
      ['cluster', 'k8s_cluster_name'],
      ['namespace', 'k8s_namespace_name'],
    ]);
    expect(text(steps[1].filters)).toEqual(['namespace=shop', 'service=api', 'cluster=ops']);
    expect(text(steps[4].filters)).toEqual(['service_name=api', 'cluster=ops']);
    expect(text(steps[5].filters)).toEqual(['namespace=shop', 'service_name=api']);
  });

  it('keeps every filter in a swap step, and never combines a swap with a left-out filter or with another swap', () => {
    const steps = planSteps('log', [service, cluster, namespace]);

    for (const step of steps.filter((one) => one.meta.kind === 'rename')) {
      expect(step.filters).toHaveLength(3);
      expect(
        step.filters.filter(
          (filter) => filter.key !== 'service_name' && filter.key !== 'cluster' && filter.key !== 'namespace'
        )
      ).toHaveLength(1);
    }
    for (const step of steps.filter((one) => one.meta.kind === 'drop')) {
      expect(step.filters.map((filter) => filter.key)).toEqual(
        expect.not.arrayContaining(['service', 'k8s_cluster_name', 'k8s_namespace_name'])
      );
    }
  });

  it('records the filter a left-out step omits', () => {
    const steps = planSteps('log', [service, namespace]);
    const drop = steps.find((step) => step.meta.kind === 'drop');

    expect(drop?.meta.dropped).toEqual(only([namespace]));
    expect(text(drop?.filters ?? [])).toEqual(['service_name=api']);
  });

  it('never leaves out the env, the filter that names the service, or a negative filter', () => {
    const steps = planSteps('metric', [
      f('job', 'shop/api'),
      f('service', '', 'service_name'),
      f('asserts_env', 'prod', 'env'),
      f('asserts_request_type', 'logger', undefined, '!='),
      namespace,
    ]);

    const left = steps
      .filter((step) => step.meta.kind === 'drop')
      .flatMap((step) => step.meta.dropped.map((x) => x.key));
    expect(left).toEqual(['namespace']);
  });

  it('keeps a filter that names the service when it leaves one out, so a step never reaches the whole namespace', () => {
    const steps = planSteps('log', [f('job', 'shop/api'), f('container', 'api'), namespace]);
    const left = steps.filter((step) => step.meta.kind === 'drop').map((step) => step.meta.dropped[0].key);

    expect(left).toEqual(['job', 'container', 'namespace']);
    for (const step of steps) {
      expect(step.filters.some((filter) => filter.key === 'job' || filter.key === 'container')).toBe(true);
    }
  });

  it('leaves a swap out when another filter already holds the field', () => {
    const steps = planSteps('trace', [
      f('resource.service.name', 'svc', 'service_name'),
      f('span.service_name', 'api'),
    ]);

    expect(steps.some((step) => step.meta.kind === 'rename')).toBe(false);
  });

  it('has only step 0 for profiles', () => {
    expect(planSteps('profile', [service, cluster, namespace])).toHaveLength(1);
  });

  it('has only step 0 when no positive filter names the service', () => {
    expect(planSteps('log', [namespace, cluster])).toHaveLength(1);
    expect(planSteps('log', [f('service_name', 'api', 'service_name', '!='), namespace])).toHaveLength(1);
  });

  it('uses the field table of each signal', () => {
    const traces = planSteps('trace', [
      f('resource.service.name', 'api', 'service_name'),
      f('span.cluster', 'ops', 'cluster'),
      f('span.namespace', 'shop', 'namespace'),
    ]);
    const metrics = planSteps('metric', [
      f('job', 'shop/api'),
      f('service', 'api', 'service_name'),
      f('service_cluster', 'ops', 'cluster'),
      f('namespace', 'shop', 'namespace'),
    ]);

    expect(traces.filter((step) => step.meta.kind === 'rename').map((step) => step.meta.field)).toEqual([
      'span.service_name',
      'resource.k8s.cluster.name',
      'resource.k8s.namespace.name',
    ]);
    // Metrics name the service one way and the namespace one way, so only the cluster has a swap.
    expect(metrics.filter((step) => step.meta.kind === 'rename').map((step) => step.meta.field)).toEqual(['cluster']);
  });

  it('removes a step that asks what an earlier step asked, and keeps at most eight', () => {
    const repeated = planSteps('log', [service, f('namespace', 'shop', 'namespace'), f('namespace', 'shop')]);
    expect(new Set(repeated.map((step) => text(step.filters).join('|'))).size).toBe(repeated.length);

    const many = planSteps('log', [
      service,
      cluster,
      namespace,
      ...Array.from({ length: 10 }, (_, n) => f(`extra${n}`, 'x')),
    ]);
    expect(many).toHaveLength(MAX_STEPS);
  });

  it('does not change the filters it was given', () => {
    const given = [service, cluster, namespace];
    const before = JSON.stringify(given);

    planSteps('log', given);

    expect(JSON.stringify(given)).toBe(before);
  });
});

describe('uniqueFilters', () => {
  it('keeps each distinct filter once, in order', () => {
    const a = f('cluster', 'ops').filter;
    expect(uniqueFilters([a, f('x', '1').filter, { ...a }])).toEqual([a, f('x', '1').filter]);
  });
});
