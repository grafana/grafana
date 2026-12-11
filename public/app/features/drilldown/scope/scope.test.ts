import { filterByScope, hasScope, matchesScope, NO_SCOPE, scopeOptions } from './scope';

const svc = (env?: string, namespace?: string) => ({ env, namespace });
const entities = [
  svc('prod', 'shop'),
  svc('prod', 'bank'),
  svc('staging', 'shop'),
  svc('staging', 'qa'),
  svc(undefined, undefined),
];

describe('scope', () => {
  it('has no scope until a cluster or namespace is chosen', () => {
    expect(hasScope(NO_SCOPE)).toBe(false);
    expect(hasScope({ cluster: 'prod' })).toBe(true);
    expect(hasScope({ namespace: 'shop' })).toBe(true);
  });

  it('matches every service when nothing is chosen, including one with no scope', () => {
    expect(filterByScope(entities, NO_SCOPE)).toEqual(entities);
  });

  it('matches on the cluster, which is the env', () => {
    expect(filterByScope(entities, { cluster: 'prod' })).toEqual([svc('prod', 'shop'), svc('prod', 'bank')]);
  });

  it('matches on the namespace in any cluster', () => {
    expect(filterByScope(entities, { namespace: 'shop' })).toEqual([svc('prod', 'shop'), svc('staging', 'shop')]);
  });

  it('needs both when both are chosen, and leaves out a service that has no value for one', () => {
    expect(filterByScope(entities, { cluster: 'staging', namespace: 'shop' })).toEqual([svc('staging', 'shop')]);
    expect(matchesScope(svc('prod', undefined), { cluster: 'prod', namespace: 'shop' })).toBe(false);
  });

  it('offers every cluster, and the namespaces of the chosen cluster', () => {
    expect(scopeOptions(entities, NO_SCOPE)).toEqual({
      clusters: ['prod', 'staging'],
      namespaces: ['bank', 'qa', 'shop'],
    });
    expect(scopeOptions(entities, { cluster: 'staging' })).toEqual({
      clusters: ['prod', 'staging'],
      namespaces: ['qa', 'shop'],
    });
  });

  it('does not change the list it was given', () => {
    const before = JSON.stringify(entities);
    filterByScope(entities, { cluster: 'prod' });
    scopeOptions(entities, { cluster: 'prod' });
    expect(JSON.stringify(entities)).toBe(before);
  });
});
