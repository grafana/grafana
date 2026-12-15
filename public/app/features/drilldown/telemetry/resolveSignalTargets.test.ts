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
    });
    expect(targets.trace).toMatchObject({
      status: 'resolved',
      configName: 'tempo',
      datasourceUid: 'tempo-1',
      filters: [named('resource.service.name')],
    });
    expect(targets.profile).toMatchObject({
      status: 'resolved',
      configName: 'pyro',
      datasourceUid: 'pyro-1',
      filters: [named('namespace', 'shop')],
    });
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

  it('marks a signal unknown or not configured, and gives a Pod the same targets as a Service', () => {
    const mapped = all({
      log: { status: 'ok', configs: [config('loki', 'loki-1', { labelMapping: { job: 'job' } })] },
    });
    const pod = { ...entity, type: 'Pod', properties: { job: 'banking' } };

    expect(resolveSignalTargets(all({ log: { status: 'error', message: 'no access' } }), entity).log).toEqual({
      status: 'unknown',
      message: 'no access',
    });
    expect(resolveSignalTargets(all({}), entity).log).toEqual({ status: 'not-configured' });
    expect(resolveSignalTargets(mapped, pod).log).toMatchObject({
      status: 'resolved',
      filters: [{ key: 'job', value: 'banking' }],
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

  it('sends the env filter of the config and the chosen cluster once when they are the same', () => {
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
