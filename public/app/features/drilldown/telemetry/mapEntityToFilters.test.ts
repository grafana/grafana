import { mapEntityToFilters, mapEntityToRoledFilters, uniqueFilters } from './mapEntityToFilters';
import { type TelemetryConfig } from './telemetryTypes';

const entity = {
  name: 'banking',
  type: 'Service',
  env: 'prod',
  site: 'us-east',
  namespace: 'shop',
  properties: { service_type: 'backend', replicas: 0, empty: '' },
};

function config(labelMapping: Record<string, string>, fieldMapping: Record<string, string> = {}): TelemetryConfig {
  return {
    name: 'c',
    match: [],
    defaultConfig: false,
    dataSourceUid: 'u',
    priority: 1,
    labelMapping,
    fieldMapping,
  };
}

describe('mapEntityToFilters', () => {
  it('maps each entity property to its label as an equality filter', () => {
    const filters = mapEntityToFilters(
      config({ name: 'service_name', namespace: 'k8s_namespace_name', asserts_env: 'env', asserts_site: 'site' }),
      entity
    );

    expect(filters).toEqual([
      { key: 'service_name', value: 'banking', operator: '=', kind: 'label' },
      { key: 'k8s_namespace_name', value: 'shop', operator: '=', kind: 'label' },
      { key: 'env', value: 'prod', operator: '=', kind: 'label' },
      { key: 'site', value: 'us-east', operator: '=', kind: 'label' },
    ]);
  });

  it('lists label filters before field filters and tags field filters', () => {
    const filters = mapEntityToFilters(config({ name: 'app' }, { service_type: 'serviceType' }), entity);

    expect(filters).toEqual([
      { key: 'app', value: 'banking', operator: '=', kind: 'label' },
      { key: 'serviceType', value: 'backend', operator: '=', kind: 'field' },
    ]);
  });

  it('keeps a number property as text, including zero', () => {
    expect(mapEntityToFilters(config({ replicas: 'replica_count' }), entity)).toEqual([
      { key: 'replica_count', value: '0', operator: '=', kind: 'label' },
    ]);
  });

  it('skips a property the entity lacks or holds empty', () => {
    const filters = mapEntityToFilters(config({ missing: 'a', empty: 'b', name: 'service_name' }), entity);

    expect(filters).toEqual([{ key: 'service_name', value: 'banking', operator: '=', kind: 'label' }]);
  });

  it('skips scope values the entity does not have', () => {
    const filters = mapEntityToFilters(
      config({ asserts_env: 'env', asserts_site: 'site', namespace: 'ns', name: 'svc' }),
      { name: 'banking', type: 'Service', properties: {} }
    );

    expect(filters).toEqual([{ key: 'svc', value: 'banking', operator: '=', kind: 'label' }]);
  });

  it('finds no value for asserts_namespace, as in the Knowledge Graph, which reads the namespace under namespace', () => {
    expect(mapEntityToFilters(config({ asserts_namespace: 'ns' }), entity)).toEqual([]);
  });

  it('lets the scope override a property of the same name', () => {
    const filters = mapEntityToFilters(config({ namespace: 'ns' }), {
      ...entity,
      properties: { namespace: 'from-property' },
    });

    expect(filters).toEqual([{ key: 'ns', value: 'shop', operator: '=', kind: 'label' }]);
  });

  it('returns no filters for an empty mapping', () => {
    expect(mapEntityToFilters(config({}), entity)).toEqual([]);
  });
});

describe('mapEntityToRoledFilters', () => {
  it('gives the service name, env and namespace filters their roles and the rest none', () => {
    const roled = mapEntityToRoledFilters(
      config({ name: 'service_name', asserts_env: 'cluster', namespace: 'namespace', asserts_site: 'site' }),
      entity
    );

    expect(roled.map(({ filter, role }) => [filter.key, role])).toEqual([
      ['service_name', 'service_name'],
      ['cluster', 'env'],
      ['namespace', 'namespace'],
      ['site', undefined],
    ]);
  });

  it('gives only the first filter on the service name that role', () => {
    const roled = mapEntityToRoledFilters(
      config({ otel_service: 'resource.service.name', name: 'span.service_name' }),
      { ...entity, properties: { otel_service: 'svc' } }
    );

    expect(roled.map(({ role }) => role)).toEqual(['service_name', undefined]);
  });

  it('gives a field filter no role, and returns the same filters as mapEntityToFilters', () => {
    const mapping = config({ name: 'service_name' }, { name: 'detected_service' });

    expect(mapEntityToRoledFilters(mapping, entity).map(({ role }) => role)).toEqual(['service_name', undefined]);
    expect(mapEntityToRoledFilters(mapping, entity).map(({ filter }) => filter)).toEqual(
      mapEntityToFilters(mapping, entity)
    );
  });
});

describe('uniqueFilters', () => {
  it('keeps each distinct filter once, in order', () => {
    const a = { key: 'cluster', value: 'ops', operator: '=' as const, kind: 'label' as const };
    const b = { key: 'x', value: '1', operator: '=' as const, kind: 'label' as const };

    expect(uniqueFilters([a, b, { ...a }])).toEqual([a, b]);
  });

  it('keeps filters that differ in operator, value or kind', () => {
    const a = { key: 'k', value: 'v', operator: '=' as const, kind: 'label' as const };

    expect(uniqueFilters([a, { ...a, operator: '!=' }, { ...a, value: 'w' }, { ...a, kind: 'field' }])).toHaveLength(4);
  });
});
