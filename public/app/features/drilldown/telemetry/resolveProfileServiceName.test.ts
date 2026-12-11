import { resolveProfileServiceName, withProfileServiceName } from './resolveProfileServiceName';
import { type SignalTarget } from './resolveSignalTargets';

describe('resolveProfileServiceName', () => {
  const entity = { name: 'banking', namespace: 'shop' };

  it('prefers an exact match over a qualified value and a value that ends with the name', () => {
    expect(resolveProfileServiceName(entity, ['ebpf/shop/banking', 'x/banking', 'banking'])).toBe('banking');
  });

  it('prefers the namespace-qualified value over another value that ends with the name', () => {
    expect(resolveProfileServiceName(entity, ['x/banking', 'ebpf/shop/banking'])).toBe('ebpf/shop/banking');
  });

  it('takes the namespace-qualified value without a prefix', () => {
    expect(resolveProfileServiceName(entity, ['x/banking', 'shop/banking'])).toBe('shop/banking');
  });

  it('requires the namespace to be a whole path segment of the qualified match', () => {
    expect(resolveProfileServiceName(entity, ['xshop/banking', 'ebpf/shop/banking'])).toBe('ebpf/shop/banking');
  });

  it('takes a value qualified with a different namespace when it ends with the name and nothing is qualified', () => {
    expect(resolveProfileServiceName(entity, ['ebpf/other/banking'])).toBe('ebpf/other/banking');
  });

  it('takes the first value whose last path segment is the name when no exact or qualified value exists', () => {
    expect(resolveProfileServiceName(entity, ['payments', 'a/banking', 'b/banking'])).toBe('a/banking');
  });

  it('never takes a value that only contains the name as text', () => {
    expect(resolveProfileServiceName(entity, ['payments', 'my-banking-api', 'banking-worker', 'shop/bankings'])).toBe(
      'banking'
    );
  });

  it('does not pick assistant/assistant-admin for a service named ad', () => {
    expect(
      resolveProfileServiceName({ name: 'ad', namespace: 'otel-demo' }, ['assistant/assistant-admin', 'x/readonly'])
    ).toBe('ad');
  });

  it('skips the namespace-qualified step when the entity has no namespace', () => {
    expect(resolveProfileServiceName({ name: 'banking', namespace: undefined }, ['banking-api', 'x/banking'])).toBe(
      'x/banking'
    );
  });

  it('falls back to the entity name when no value fits', () => {
    expect(resolveProfileServiceName(entity, ['payments', 'ledger'])).toBe('banking');
  });

  it('falls back to the entity name when Pyroscope returned no values or has not answered', () => {
    expect(resolveProfileServiceName(entity, [])).toBe('banking');
    expect(resolveProfileServiceName(entity, undefined)).toBe('banking');
  });
});

describe('withProfileServiceName', () => {
  const service = { name: 'banking', type: 'Service', namespace: 'shop' };

  function resolved(filters: Array<{ key: string; value: string }> = []): SignalTarget {
    return {
      status: 'resolved',
      configName: 'pyro',
      datasourceUid: 'pyro-1',
      filters: filters.map((f) => ({ ...f, operator: '=' as const, kind: 'label' as const })),
    };
  }

  it('appends the resolved service_name after the mapped filters', () => {
    const target = withProfileServiceName(resolved([{ key: 'namespace', value: 'shop' }]), service, [
      'ebpf/shop/banking',
    ]);

    expect(target).toEqual({
      status: 'resolved',
      configName: 'pyro',
      datasourceUid: 'pyro-1',
      filters: [
        { key: 'namespace', value: 'shop', operator: '=', kind: 'label' },
        { key: 'service_name', value: 'ebpf/shop/banking', operator: '=', kind: 'label' },
      ],
    });
  });

  it('keeps a service_name the config already maps, without a second one', () => {
    const mapped = resolved([{ key: 'service_name', value: 'from-mapping' }]);

    expect(withProfileServiceName(mapped, service, ['ebpf/shop/banking'])).toBe(mapped);
  });

  it('leaves the target alone for an entity that is not a Service', () => {
    const target = resolved();

    expect(withProfileServiceName(target, { ...service, type: 'Pod' }, ['banking'])).toBe(target);
  });

  it.each([
    { desc: 'not configured', target: { status: 'not-configured' } as SignalTarget },
    { desc: 'unknown', target: { status: 'unknown', message: 'no access' } as SignalTarget },
  ])('returns a $desc target unchanged', ({ target }) => {
    expect(withProfileServiceName(target, service, ['banking'])).toBe(target);
  });

  it('does not mutate the filters of the target it was given', () => {
    const target = resolved([{ key: 'namespace', value: 'shop' }]);

    withProfileServiceName(target, service, ['banking']);

    expect(target).toEqual(resolved([{ key: 'namespace', value: 'shop' }]));
  });
});

describe('withProfileServiceName for a service that runs on a workload', () => {
  const service = { name: 'grafana-router', type: 'Service', namespace: undefined };
  const workload = { name: 'router', namespace: 'grafana-router', cluster: 'ops-eu-south-0', container: 'router' };
  const resolved = (): SignalTarget => ({
    status: 'resolved',
    configName: 'pyro',
    datasourceUid: 'pyro-1',
    filters: [],
  });
  const values = ['grafana-router/operator', 'ebpf/grafana-router/grafana-operator', 'ebpf/grafana-router/router'];

  it('names the profiles by the workload, not by the service, and narrows them to its cluster', () => {
    expect(withProfileServiceName(resolved(), service, values, workload)).toEqual({
      status: 'resolved',
      configName: 'pyro',
      datasourceUid: 'pyro-1',
      filters: [
        { key: 'service_name', value: 'ebpf/grafana-router/router', operator: '=', kind: 'label' },
        { key: 'cluster', value: 'ops-eu-south-0', operator: '=', kind: 'label' },
      ],
    });
  });

  it('falls back to the workload name when Pyroscope holds no value for it', () => {
    expect(withProfileServiceName(resolved(), service, ['unrelated'], workload)).toMatchObject({
      filters: [{ key: 'service_name', value: 'router' }, { key: 'cluster' }],
    });
  });

  it('adds no cluster when the workload has none, or the config already maps one', () => {
    expect(withProfileServiceName(resolved(), service, values, { ...workload, cluster: undefined })).toMatchObject({
      filters: [{ key: 'service_name' }],
    });
    const mapped: SignalTarget = {
      ...resolved(),
      filters: [{ key: 'cluster', value: 'other', operator: '=', kind: 'label' }],
    } as SignalTarget;
    const result = withProfileServiceName(mapped, service, values, workload);
    expect(result.status === 'resolved' && result.filters.filter((f) => f.key === 'cluster')).toHaveLength(1);
  });

  it('still leaves a mapped service_name alone', () => {
    const mapped = {
      ...resolved(),
      filters: [{ key: 'service_name', value: 'mapped', operator: '=', kind: 'label' }],
    } as SignalTarget;

    expect(withProfileServiceName(mapped, service, values, workload)).toBe(mapped);
  });
});
