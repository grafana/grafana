import { type KgEntity } from '../kg/kgTypes';

import { buildMatchData, matchesMatcher, selectTelemetryConfig } from './matchConfig';
import { type TelemetryConfig } from './telemetryTypes';

const entity: Pick<KgEntity, 'name' | 'type' | 'env' | 'site' | 'namespace' | 'properties'> = {
  name: 'banking',
  type: 'Service',
  env: 'prod',
  site: 'us-east',
  namespace: 'shop',
  properties: { service_type: 'backend', replicas: 3, empty: '' },
};

function config(name: string, priority: number, overrides: Partial<TelemetryConfig> = {}): TelemetryConfig {
  return {
    name,
    match: [],
    defaultConfig: false,
    dataSourceUid: `${name}-uid`,
    priority,
    labelMapping: {},
    fieldMapping: {},
    ...overrides,
  };
}

describe('buildMatchData', () => {
  it('adds the derived keys to the entity properties', () => {
    expect(buildMatchData(entity)).toEqual({
      service_type: 'backend',
      replicas: 3,
      empty: '',
      name: 'banking',
      type: 'Service',
      asserts_entity_type: 'Service',
      asserts_env: 'prod',
      asserts_site: 'us-east',
      asserts_namespace: 'shop',
    });
  });

  it('uses empty strings for a missing scope and lets derived keys override properties of the same name', () => {
    const data = buildMatchData({ name: 'svc', type: 'Service', properties: { name: 'other', asserts_env: 'x' } });

    expect(data).toEqual({
      name: 'svc',
      type: 'Service',
      asserts_entity_type: 'Service',
      asserts_env: '',
      asserts_site: '',
      asserts_namespace: '',
    });
  });
});

describe('matchesMatcher', () => {
  const data = buildMatchData(entity);

  it.each([
    { op: '=', property: 'asserts_env', values: ['prod'], expected: true },
    { op: '=', property: 'asserts_env', values: ['staging', 'prod'], expected: true },
    { op: '=', property: 'asserts_env', values: ['staging'], expected: false },
    { op: '=', property: 'replicas', values: ['3'], expected: true },
    { op: '=', property: 'asserts_env', values: [], expected: false },
    { op: '=', property: 'asserts_env', values: undefined, expected: false },
    { op: '=', property: 'missing', values: ['prod'], expected: false },
    { op: '<>', property: 'asserts_env', values: ['staging'], expected: true },
    { op: '<>', property: 'asserts_env', values: ['staging', 'prod'], expected: false },
    { op: '<>', property: 'asserts_env', values: [], expected: true },
    { op: '<>', property: 'missing', values: ['prod'], expected: true },
    { op: 'CONTAINS', property: 'name', values: ['ank'], expected: true },
    { op: 'CONTAINS', property: 'name', values: ['zzz', 'nki'], expected: true },
    { op: 'CONTAINS', property: 'name', values: ['zzz'], expected: false },
    { op: 'CONTAINS', property: 'name', values: [], expected: false },
    { op: 'CONTAINS', property: 'missing', values: ['a'], expected: false },
    { op: 'STARTS WITH', property: 'name', values: ['ban'], expected: true },
    { op: 'STARTS WITH', property: 'name', values: ['ing'], expected: false },
    { op: 'STARTS WITH', property: 'name', values: undefined, expected: false },
    { op: 'IS NOT NULL', property: 'service_type', values: undefined, expected: true },
    { op: 'IS NOT NULL', property: 'empty', values: undefined, expected: false },
    { op: 'IS NOT NULL', property: 'missing', values: undefined, expected: false },
    { op: 'IS NULL', property: 'missing', values: undefined, expected: true },
    { op: 'IS NULL', property: 'empty', values: undefined, expected: true },
    { op: 'IS NULL', property: 'service_type', values: undefined, expected: false },
    { op: '>', property: 'replicas', values: ['2'], expected: true },
    { op: '>', property: 'replicas', values: ['3'], expected: false },
    { op: '>=', property: 'replicas', values: ['3'], expected: true },
    { op: '<', property: 'replicas', values: ['4'], expected: true },
    { op: '<', property: 'replicas', values: ['3'], expected: false },
    { op: '<=', property: 'replicas', values: ['3'], expected: true },
    { op: '<=', property: 'replicas', values: ['2'], expected: false },
    { op: '>', property: 'replicas', values: ['2', '99'], expected: true },
    { op: '>', property: 'replicas', values: [], expected: false },
    { op: '>', property: 'service_type', values: ['2'], expected: false },
    { op: '>', property: 'empty', values: ['-1'], expected: false },
    { op: '>', property: 'missing', values: ['-1'], expected: false },
    { op: '>', property: 'replicas', values: ['abc'], expected: false },
    { op: 'REGEX', property: 'name', values: ['.*'], expected: false },
  ])('$op on $property with $values is $expected', ({ op, property, values, expected }) => {
    expect(matchesMatcher(data, { property, op, values })).toBe(expected);
  });
});

describe('selectTelemetryConfig', () => {
  it('returns undefined when there are no configs', () => {
    expect(selectTelemetryConfig([], entity)).toBeUndefined();
  });

  it('returns the matching config with the lowest priority number', () => {
    const configs = [config('low', 9999), config('high', 9998), config('mid', 9998.5)];

    expect(selectTelemetryConfig(configs, entity)?.name).toBe('high');
  });

  it('treats a config with no matchers as matching every entity', () => {
    expect(selectTelemetryConfig([config('any', 1)], entity)?.name).toBe('any');
  });

  it('skips a config when one of its matchers fails', () => {
    const configs = [
      config('prod-only', 1, {
        match: [
          { property: 'asserts_env', op: '=', values: ['prod'] },
          { property: 'asserts_namespace', op: '=', values: ['other'] },
        ],
      }),
      config('fallback', 2),
    ];

    expect(selectTelemetryConfig(configs, entity)?.name).toBe('fallback');
  });

  it('selects by the entity site', () => {
    const configs = [
      config('east', 2, { match: [{ property: 'asserts_site', op: '=', values: ['us-east'] }] }),
      config('west', 1, { match: [{ property: 'asserts_site', op: '=', values: ['eu-west'] }] }),
    ];

    expect(selectTelemetryConfig(configs, entity)?.name).toBe('east');
  });

  it('returns the first listed config when priorities tie', () => {
    expect(selectTelemetryConfig([config('first', 5), config('second', 5)], entity)?.name).toBe('first');
  });

  it('does not apply a default config whose matchers fail', () => {
    const configs = [
      config('default', 1, { defaultConfig: true, match: [{ property: 'asserts_env', op: '=', values: ['staging'] }] }),
    ];

    expect(selectTelemetryConfig(configs, entity)).toBeUndefined();
  });

  it('lets a matching non-default config with a lower number beat a matching default config', () => {
    const configs = [config('default', 9999, { defaultConfig: true }), config('specific', 10)];

    expect(selectTelemetryConfig(configs, entity)?.name).toBe('specific');
  });
});
