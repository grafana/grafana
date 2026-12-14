import { type KgEntity } from '../kg/kgTypes';

import { resolveSignalTargets } from './resolveSignalTargets';
import { type AllSignalConfigs, type SignalConfigs, type TelemetryConfig } from './telemetryTypes';

const entity: KgEntity = {
  id: 1,
  name: 'banking',
  type: 'Service',
  env: 'prod',
  site: 'us-east',
  namespace: 'shop',
  properties: {},
  insights: [],
};

function config(name: string, dataSourceUid: string, overrides: Partial<TelemetryConfig> = {}): TelemetryConfig {
  return {
    name,
    match: [],
    defaultConfig: false,
    dataSourceUid,
    priority: 1,
    labelMapping: { name: 'service_name' },
    fieldMapping: {},
    ...overrides,
  };
}

const none: SignalConfigs = { status: 'ok', configs: [] };

function all(overrides: Partial<AllSignalConfigs>): AllSignalConfigs {
  return { log: none, trace: none, profile: none, metric: none, ...overrides };
}

describe('resolveSignalTargets', () => {
  it('resolves each signal to the datasource and filters of its matching config', () => {
    const targets = resolveSignalTargets(
      all({
        log: { status: 'ok', configs: [config('loki', 'loki-1', { labelMapping: { name: 'app' } })] },
        trace: {
          status: 'ok',
          configs: [config('tempo', 'tempo-1', { labelMapping: { name: 'resource.service.name' } })],
        },
        profile: { status: 'ok', configs: [config('pyro', 'pyro-1', { labelMapping: { namespace: 'namespace' } })] },
      }),
      entity
    );

    const named = (key: string, value = 'banking') => ({ key, value, operator: '=', kind: 'label' });
    expect(targets.log).toMatchObject({
      status: 'resolved',
      configName: 'loki',
      datasourceUid: 'loki-1',
      filters: [named('app')],
      alternatives: [[named('service_name')], [named('service')]],
    });
    expect(targets.trace).toMatchObject({
      status: 'resolved',
      configName: 'tempo',
      datasourceUid: 'tempo-1',
      filters: [named('resource.service.name')],
      alternatives: [[named('span.service_name')]],
    });
    expect(targets.profile).toMatchObject({
      status: 'resolved',
      configName: 'pyro',
      datasourceUid: 'pyro-1',
      filters: [named('namespace', 'shop')],
    });
    // Profiles run the full label set only.
    expect(targets.profile).not.toHaveProperty('alternatives');
  });

  it('marks a signal not configured when no loaded config applies to the entity', () => {
    const targets = resolveSignalTargets(
      all({
        log: {
          status: 'ok',
          configs: [
            config('staging-only', 'loki-1', { match: [{ property: 'asserts_env', op: '=', values: ['staging'] }] }),
          ],
        },
      }),
      entity
    );

    expect(targets.log).toEqual({ status: 'not-configured' });
    expect(targets.trace).toEqual({ status: 'not-configured' });
  });

  it('marks a signal unknown when its configs failed to load, without affecting the others', () => {
    const targets = resolveSignalTargets(
      all({
        log: { status: 'error', message: 'no access', httpStatus: 403 },
        trace: { status: 'ok', configs: [config('tempo', 'tempo-1')] },
      }),
      entity
    );

    expect(targets.log).toEqual({ status: 'unknown', message: 'no access' });
    expect(targets.trace.status).toBe('resolved');
  });

  it('picks the lowest priority config for the entity site', () => {
    const targets = resolveSignalTargets(
      all({
        log: {
          status: 'ok',
          configs: [
            config('west', 'loki-west', {
              priority: 1,
              match: [{ property: 'asserts_site', op: '=', values: ['eu-west'] }],
            }),
            config('east', 'loki-east', {
              priority: 5,
              match: [{ property: 'asserts_site', op: '=', values: ['us-east'] }],
            }),
          ],
        },
      }),
      entity
    );

    expect(targets.log).toMatchObject({ status: 'resolved', configName: 'east', datasourceUid: 'loki-east' });
  });

  describe('steps', () => {
    const label = (key: string, value: string) => ({ key, value, operator: '=' as const, kind: 'label' as const });
    const instrumented: KgEntity = { ...entity, properties: { otel_service: 'banking-svc', job: 'banking' } };
    const mappedAll = all({
      log: { status: 'ok', configs: [config('loki', 'loki-1', { labelMapping: { job: 'job' } })] },
      trace: {
        status: 'ok',
        configs: [
          config('tempo', 'tempo-1', {
            labelMapping: { otel_service: 'resource.service.name', name: 'span.service_name' },
          }),
        ],
      },
      profile: { status: 'ok', configs: [config('pyro', 'pyro-1', { labelMapping: { name: 'service_name' } })] },
    });
    const kinds = (target: { steps?: Array<{ kind: string }> }) => target.steps?.map((step) => step.kind);

    it('tries the service identity labels its apps open it on after the steps of the full label set', () => {
      const targets = resolveSignalTargets(mappedAll, instrumented);

      expect(targets.log).toMatchObject({ alternatives: [[label('service_name', 'banking-svc')]] });
      expect(kinds(targets.log as { steps: Array<{ kind: string }> })).toEqual(['full', 'identity']);
    });

    describe('what the service identity step keeps', () => {
      const withNames: KgEntity = { ...entity, properties: { otel_service: 'banking-svc', job: 'banking' } };

      it('keeps the env, so a service of the same name in another environment cannot answer', () => {
        const targets = resolveSignalTargets(
          all({
            log: {
              status: 'ok',
              configs: [config('loki', 'loki-1', { labelMapping: { job: 'job', asserts_env: 'cluster' } })],
            },
            trace: {
              status: 'ok',
              configs: [
                config('tempo', 'tempo-1', {
                  labelMapping: { name: 'span.service_name', asserts_env: 'span.cluster' },
                }),
              ],
            },
          }),
          withNames
        );

        expect(targets.log).toMatchObject({
          alternatives: expect.arrayContaining([[label('service_name', 'banking-svc'), label('cluster', 'prod')]]),
          keep: [label('cluster', 'prod')],
        });
        expect(targets.trace).toMatchObject({
          alternatives: expect.arrayContaining([
            [label('resource.service.name', 'banking-svc'), label('span.cluster', 'prod')],
          ]),
        });
      });

      it('keeps the cluster and namespace the user chose', () => {
        const targets = resolveSignalTargets(
          all({ log: { status: 'ok', configs: [config('loki', 'loki-1', { labelMapping: { job: 'job' } })] } }),
          withNames,
          { cluster: 'eu', namespace: 'bank' }
        );

        expect(targets.log).toMatchObject({
          alternatives: expect.arrayContaining([
            [label('service_name', 'banking-svc'), label('cluster', 'eu'), label('namespace', 'bank')],
          ]),
        });
      });

      it('leaves out the chosen cluster when the config maps the env to another label, because the env holds it', () => {
        const targets = resolveSignalTargets(
          all({
            log: {
              status: 'ok',
              configs: [config('loki', 'loki-1', { labelMapping: { job: 'job', asserts_env: 'k8s_cluster_name' } })],
            },
            trace: {
              status: 'ok',
              configs: [
                config('tempo', 'tempo-1', {
                  labelMapping: { name: 'span.service_name', asserts_env: 'resource.k8s.cluster.name' },
                }),
              ],
            },
          }),
          withNames,
          { cluster: 'prod' }
        );

        expect(targets.log).toMatchObject({
          alternatives: expect.arrayContaining([
            [label('service_name', 'banking-svc'), label('k8s_cluster_name', 'prod')],
          ]),
          keep: [label('k8s_cluster_name', 'prod')],
        });
        expect(targets.trace).toMatchObject({
          alternatives: expect.arrayContaining([
            [label('resource.service.name', 'banking-svc'), label('resource.k8s.cluster.name', 'prod')],
          ]),
          keep: [label('resource.k8s.cluster.name', 'prod')],
        });
      });

      it('leaves out a namespace the config maps and the user did not choose, and the env a service lacks', () => {
        const targets = resolveSignalTargets(
          all({
            log: {
              status: 'ok',
              configs: [config('loki', 'loki-1', { labelMapping: { job: 'job', namespace: 'namespace' } })],
            },
          }),
          { ...withNames, env: undefined }
        );

        expect(targets.log).toMatchObject({
          alternatives: expect.arrayContaining([[label('service_name', 'banking-svc')]]),
        });
        expect(targets.log).not.toHaveProperty('keep');
      });
    });

    it('does not swap a field another filter holds, because the two would ask for different values', () => {
      const { trace } = resolveSignalTargets(mappedAll, instrumented);

      // resource.service.name holds the otel name and span.service_name holds the entity name, so neither is swapped
      // for the other. Leaving out span.service_name is the step.
      expect(trace).toMatchObject({
        filters: [label('resource.service.name', 'banking-svc'), label('span.service_name', 'banking')],
        alternatives: [[label('resource.service.name', 'banking-svc')]],
      });
    });

    it('gives a Kubernetes service a logs step with its name and a traces step with the other trace field', () => {
      const targets = resolveSignalTargets(mappedAll, { ...entity, properties: { job: 'shop/banking' } });

      expect(targets.log).toMatchObject({ alternatives: [[label('service_name', 'banking')]] });
      expect(targets.trace).toMatchObject({ alternatives: [[label('resource.service.name', 'banking')]] });
    });

    it('never gives profiles a step after the full label set', () => {
      expect(resolveSignalTargets(mappedAll, instrumented).profile).not.toHaveProperty('alternatives');
    });

    it('swaps a mapped field, then leaves out one filter at a time, for a Kubernetes service', () => {
      const targets = resolveSignalTargets(
        all({
          log: {
            status: 'ok',
            configs: [
              config('loki', 'loki-1', {
                labelMapping: { asserts_env: 'cluster', namespace: 'namespace', job: 'job', container: 'container' },
              }),
            ],
          },
        }),
        { ...entity, env: 'prod', properties: { job: 'shop/banking', container: 'banking' } }
      );
      const cluster = label('cluster', 'prod');
      const job = label('job', 'shop/banking');
      const container = label('container', 'banking');

      expect(targets.log).toMatchObject({
        filters: [cluster, label('namespace', 'shop'), job, container],
        alternatives: [
          [cluster, label('k8s_namespace_name', 'shop'), job, container],
          [cluster, job, container],
          [cluster, label('namespace', 'shop'), container],
          [cluster, label('namespace', 'shop'), job],
          [label('service_name', 'banking'), cluster],
        ],
      });
      expect(kinds(targets.log as { steps: Array<{ kind: string }> })).toEqual([
        'full',
        'rename',
        'drop',
        'drop',
        'drop',
        'identity',
      ]);
    });

    it('names the filters a step leaves out', () => {
      const targets = resolveSignalTargets(
        all({
          log: {
            status: 'ok',
            configs: [
              config('loki', 'loki-1', {
                labelMapping: { namespace: 'namespace', job: 'job', container: 'container' },
              }),
            ],
          },
        }),
        { ...entity, properties: { job: 'shop/banking', container: 'banking' } }
      );

      expect((targets.log as { steps: Array<{ dropped: unknown[] }> }).steps[2].dropped).toEqual([
        label('namespace', 'shop'),
      ]);
    });

    it('leaves out a step that repeats what an earlier step selects', () => {
      const targets = resolveSignalTargets(
        all({ log: { status: 'ok', configs: [config('loki', 'loki-1', { labelMapping: { name: 'service_name' } })] } }),
        entity
      );

      // service_name is already the field, so only the other field is a step.
      expect(targets.log).toMatchObject({ alternatives: [[label('service', 'banking')]] });
    });

    it('gives no step to a signal that is not configured, unknown, or of an entity that is not a Service', () => {
      const failed = resolveSignalTargets(all({ log: { status: 'error', message: 'no access' } }), instrumented);
      const unmatched = resolveSignalTargets(all({}), instrumented);
      const pod = resolveSignalTargets(mappedAll, { ...instrumented, type: 'Pod' });

      expect(failed.log).toEqual({ status: 'unknown', message: 'no access' });
      expect(unmatched.log).toEqual({ status: 'not-configured' });
      expect(pod.log).not.toHaveProperty('alternatives');
      expect(pod.trace).not.toHaveProperty('alternatives');
    });
  });

  it('does not read metric configs', () => {
    const targets = resolveSignalTargets(
      all({ metric: { status: 'ok', configs: [config('prom', 'prom-1')] } }),
      entity
    );

    expect(Object.keys(targets)).toEqual(['log', 'trace', 'profile']);
  });
});

describe('resolveSignalTargets with a scope', () => {
  const label = (key: string, value: string) => ({ key, value, operator: '=' as const, kind: 'label' as const });
  const service: KgEntity = { ...entity, properties: { job: 'shop/banking' } };
  const mapped = all({
    log: { status: 'ok', configs: [config('loki', 'loki-1', { labelMapping: { job: 'job' } })] },
    trace: {
      status: 'ok',
      configs: [config('tempo', 'tempo-1', { labelMapping: { name: 'resource.service.name' } })],
    },
    profile: { status: 'ok', configs: [config('pyro', 'pyro-1', { labelMapping: { name: 'service_name' } })] },
  });
  const scope = { cluster: 'prod', namespace: 'shop' };

  it('leaves the targets as they are with no scope', () => {
    expect(resolveSignalTargets(mapped, service, {})).toEqual(resolveSignalTargets(mapped, service));
  });

  it('adds the chosen cluster and namespace to the log and trace selectors, in the first field of each signal', () => {
    const targets = resolveSignalTargets(mapped, service, scope);

    expect(targets.log).toMatchObject({
      filters: [label('job', 'shop/banking'), label('cluster', 'prod'), label('namespace', 'shop')],
    });
    expect(targets.trace).toMatchObject({
      filters: [
        label('resource.service.name', 'banking'),
        label('span.cluster', 'prod'),
        label('span.namespace', 'shop'),
      ],
    });
  });

  it('turns on the steps that swap the cluster and namespace fields, and the step without the namespace', () => {
    const { log } = resolveSignalTargets(mapped, service, scope);
    const job = label('job', 'shop/banking');
    const cluster = label('cluster', 'prod');
    const namespace = label('namespace', 'shop');

    expect(log).toMatchObject({
      alternatives: expect.arrayContaining([
        [job, label('k8s_cluster_name', 'prod'), namespace],
        [job, cluster, label('k8s_namespace_name', 'shop')],
        [job, cluster],
      ]),
    });
  });

  it('gives none of those steps without the scope', () => {
    const { log } = resolveSignalTargets(mapped, service);

    expect(log).toMatchObject({ alternatives: [[label('service_name', 'banking')]] });
  });

  it('keeps the env filter of the config when the chosen cluster is the same, and sends it once', () => {
    const { log } = resolveSignalTargets(
      all({
        log: {
          status: 'ok',
          configs: [config('loki', 'loki-1', { labelMapping: { job: 'job', asserts_env: 'cluster' } })],
        },
      }),
      service,
      { cluster: 'prod' }
    );

    expect(log).toMatchObject({ filters: [label('job', 'shop/banking'), label('cluster', 'prod')] });
    // Swapping the chosen cluster's field keeps the env filter, so the data stays in the service's cluster.
    expect(log).toMatchObject({
      alternatives: expect.arrayContaining([
        [label('job', 'shop/banking'), label('cluster', 'prod'), label('k8s_cluster_name', 'prod')],
      ]),
    });
  });

  it('does not add a namespace the config already maps', () => {
    const targets = resolveSignalTargets(
      all({
        log: {
          status: 'ok',
          configs: [config('loki', 'loki-1', { labelMapping: { job: 'job', namespace: 'k8s_ns' } })],
        },
      }),
      service,
      scope
    );

    expect(targets.log).toMatchObject({
      filters: [label('job', 'shop/banking'), label('k8s_ns', 'shop'), label('cluster', 'prod')],
    });
  });

  it('adds only the part of the scope that was chosen', () => {
    const targets = resolveSignalTargets(mapped, service, { namespace: 'shop' });

    expect(targets.log).toMatchObject({ filters: [label('job', 'shop/banking'), label('namespace', 'shop')] });
  });

  it('leaves profiles and a signal that is not configured alone, and a non-Service entity', () => {
    const targets = resolveSignalTargets(mapped, service, scope);
    expect(targets.profile).toEqual(resolveSignalTargets(mapped, service).profile);

    const pod = resolveSignalTargets(mapped, { ...service, type: 'Pod' }, scope);
    expect(pod.log).toEqual(resolveSignalTargets(mapped, { ...service, type: 'Pod' }).log);

    expect(resolveSignalTargets(all({}), service, scope).log).toEqual({ status: 'not-configured' });
  });
});
