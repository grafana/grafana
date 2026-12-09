import { type TargetFilter } from './mapEntityToFilters';
import { serviceIdentityFilters, workloadLogFilters } from './serviceIdentity';

const label = (key: string, value: string): TargetFilter => ({ key, value, operator: '=', kind: 'label' });

const otel = { name: 'chatops-slack-gateway', type: 'Service', properties: { otel_service: 'chatops-gw', job: 'x' } };
const kubernetes = {
  name: 'chatops-slack-gateway',
  type: 'Service',
  properties: { job: 'chatops/chatops-slack-gateway', container: 'chatops-slack-gateway' },
};

describe('serviceIdentityFilters', () => {
  it('names an instrumented service by its otel_service in logs and in traces', () => {
    expect(serviceIdentityFilters('log', otel)).toEqual([[label('service_name', 'chatops-gw')]]);
    expect(serviceIdentityFilters('trace', otel)).toEqual([[label('resource.service.name', 'chatops-gw')]]);
  });

  it('names a Kubernetes service by its entity name in logs and gives traces no alternative', () => {
    expect(serviceIdentityFilters('log', kubernetes)).toEqual([[label('service_name', 'chatops-slack-gateway')]]);
    expect(serviceIdentityFilters('trace', kubernetes)).toEqual([]);
  });

  it('trims the whitespace around an otel_service', () => {
    expect(serviceIdentityFilters('trace', { ...otel, properties: { otel_service: '  chatops-gw ' } })).toEqual([
      [label('resource.service.name', 'chatops-gw')],
    ]);
  });

  it('reads a numeric otel_service as text', () => {
    expect(serviceIdentityFilters('log', { ...otel, properties: { otel_service: 42 } })).toEqual([
      [label('service_name', '42')],
    ]);
  });

  it.each([
    { desc: 'blank', properties: { otel_service: '  ' } },
    { desc: 'empty', properties: { otel_service: '' } },
  ])('falls back to the name when otel_service is $desc, and gives traces nothing', ({ properties }) => {
    const entity = { ...otel, properties };

    expect(serviceIdentityFilters('log', entity)).toEqual([[label('service_name', 'chatops-slack-gateway')]]);
    expect(serviceIdentityFilters('trace', entity)).toEqual([]);
  });

  it('has no logs alternative for a service with neither an otel_service nor a name', () => {
    expect(serviceIdentityFilters('log', { name: ' ', type: 'Service', properties: {} })).toEqual([]);
  });

  it.each(['profile', 'metric'] as const)('has no %s alternative', (signal) => {
    expect(serviceIdentityFilters(signal, otel)).toEqual([]);
  });

  it.each(['log', 'trace'] as const)('has no %s alternative for an entity that is not a Service', (signal) => {
    expect(serviceIdentityFilters(signal, { ...otel, type: 'Pod' })).toEqual([]);
  });
});

describe('workloadLogFilters', () => {
  const workload = { name: 'router', namespace: 'grafana-router', cluster: 'ops-eu-south-0', container: 'router' };

  it('selects the stream of the workload by its cluster, namespace and container', () => {
    expect(workloadLogFilters(workload)).toEqual([
      [label('cluster', 'ops-eu-south-0'), label('namespace', 'grafana-router'), label('container', 'router')],
    ]);
  });

  it('leaves the cluster out when the workload has none', () => {
    expect(workloadLogFilters({ ...workload, cluster: undefined })).toEqual([
      [label('namespace', 'grafana-router'), label('container', 'router')],
    ]);
  });

  it.each([
    { desc: 'namespace', workload: { ...workload, namespace: undefined } },
    { desc: 'container', workload: { ...workload, container: ' ' } },
  ])('gives none without a $desc, because the selector would reach other workloads', ({ workload: partial }) => {
    expect(workloadLogFilters(partial)).toEqual([]);
  });
});
