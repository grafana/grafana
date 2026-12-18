import { type KgEntity } from '../kg/kgTypes';
import { type TargetFilter } from '../telemetry/mapEntityToFilters';

import { type PrometheusSetting } from './metricsClient';
import { DEFAULT_METRICS_DATASOURCE_UID, resolveMetricsTarget } from './resolveMetricsTarget';

type Entity = Pick<KgEntity, 'type' | 'env' | 'site' | 'namespace' | 'properties'>;

// An OTel service reports a service label, a Kubernetes workload has only its job.
const instrumented: Entity = {
  type: 'Service',
  env: 'prod',
  site: 'us-east',
  namespace: 'shop',
  properties: { job: 'shop/banking', service: 'banking', otel_service: 'banking' },
};
const kubernetes: Entity = { ...instrumented, properties: { job: 'shop/banking', container: 'banking' } };

const named: PrometheusSetting = { status: 'ok', name: 'demo-prom' };
const datasources = { 'demo-prom': { uid: 'prom-demo' }, 'grafanacloud-prom': { uid: DEFAULT_METRICS_DATASOURCE_UID } };

const label = (key: string, operator: TargetFilter['operator'], value: string): TargetFilter => ({
  key,
  value,
  operator,
  kind: 'label',
});
const notServiceTraffic = [
  label('asserts_request_type', '!=', 'client_connections'),
  label('asserts_request_type', '!=', 'logger'),
];

function filtersOf(entity: Entity) {
  const result = resolveMetricsTarget(named, datasources, entity);
  return result.status === 'resolved' ? result.filters : result;
}

describe('resolveMetricsTarget', () => {
  it('uses the named Prometheus datasource', () => {
    expect(resolveMetricsTarget(named, datasources, instrumented)).toMatchObject({
      status: 'resolved',
      datasourceUid: 'prom-demo',
    });
  });

  it('selects an instrumented service by its job, its service label or none, its scope, and its own traffic', () => {
    expect(filtersOf(instrumented)).toEqual([
      label('job', '=', 'shop/banking'),
      label('service', '=~', '|banking'),
      label('asserts_env', '=', 'prod'),
      label('asserts_site', '=', 'us-east'),
      label('namespace', '=', 'shop'),
      ...notServiceTraffic,
    ]);
  });

  it('adds the chosen cluster in the service_cluster label, which metrics name the cluster by', () => {
    expect(resolveMetricsTarget(named, datasources, instrumented, { cluster: 'prod' })).toMatchObject({
      filters: expect.arrayContaining([label('service_cluster', '=', 'prod')]),
    });
  });

  it('sends the cluster once when the chosen cluster repeats a filter of the service', () => {
    const target = resolveMetricsTarget(named, datasources, instrumented, { cluster: 'prod', namespace: 'shop' });

    expect(target.status === 'resolved' ? target.filters.filter((one) => one.key === 'namespace') : []).toHaveLength(1);
  });

  it('selects a Kubernetes workload, which has no service property, by an empty service label', () => {
    expect(filtersOf(kubernetes)).toEqual([
      label('job', '=', 'shop/banking'),
      label('service', '=', ''),
      label('asserts_env', '=', 'prod'),
      label('asserts_site', '=', 'us-east'),
      label('namespace', '=', 'shop'),
      ...notServiceTraffic,
    ]);
  });

  it('escapes the characters of a service name that a regular expression reads', () => {
    expect(filtersOf({ ...instrumented, properties: { job: 'j', service: 'query.grafana+app' } })).toContainEqual(
      label('service', '=~', '|query\\.grafana\\+app')
    );
  });

  it('treats a blank service property as none', () => {
    expect(filtersOf({ ...instrumented, properties: { job: 'shop/banking', service: '  ' } })).toContainEqual(
      label('service', '=', '')
    );
  });

  it('trims the job and reads a numeric job as text', () => {
    expect(filtersOf({ ...kubernetes, properties: { job: '  shop/banking ' } })).toContainEqual(
      label('job', '=', 'shop/banking')
    );
    expect(filtersOf({ ...kubernetes, properties: { job: 42 } })).toContainEqual(label('job', '=', '42'));
  });

  it('leaves out the scope labels the service does not have', () => {
    expect(filtersOf({ ...instrumented, env: undefined, site: '', namespace: undefined })).toEqual([
      label('job', '=', 'shop/banking'),
      label('service', '=~', '|banking'),
      ...notServiceTraffic,
    ]);
  });

  it.each<{ desc: string; properties: Entity['properties'] }>([
    { desc: 'no job', properties: { service: 'banking' } },
    { desc: 'a blank job', properties: { job: '  ', service: 'banking' } },
    { desc: 'an empty job', properties: { job: '' } },
  ])('is not configured for a service with $desc, because nothing selects it', ({ properties }) => {
    expect(resolveMetricsTarget(named, datasources, { ...instrumented, properties })).toEqual({
      status: 'not-configured',
    });
  });

  it.each([
    { desc: 'the stack names no datasource', setting: { status: 'ok' } as PrometheusSetting },
    { desc: 'the named datasource is not in the list', setting: { status: 'ok', name: 'gone' } as PrometheusSetting },
    { desc: 'the setting failed to load', setting: { status: 'error', message: 'no access' } as PrometheusSetting },
  ])('falls back to the default datasource when $desc', ({ setting }) => {
    expect(resolveMetricsTarget(setting, datasources, instrumented)).toMatchObject({
      status: 'resolved',
      datasourceUid: 'grafanacloud-prom',
    });
  });

  it('is not configured when no datasource is named and the default does not exist', () => {
    expect(resolveMetricsTarget({ status: 'ok' }, { other: { uid: 'x' } }, instrumented)).toEqual({
      status: 'not-configured',
    });
  });

  it('is unknown, with the message, when the setting failed to load and the default does not exist', () => {
    expect(resolveMetricsTarget({ status: 'error', message: 'no access' }, {}, instrumented)).toEqual({
      status: 'unknown',
      message: 'no access',
    });
  });

  it('is not configured for an entity that is not a Service', () => {
    expect(resolveMetricsTarget(named, datasources, { ...instrumented, type: 'Pod' })).toEqual({
      status: 'not-configured',
    });
  });
});
