import { type KgEntity } from '../kg/kgTypes';

import { findPinned, SERVICE_LIMIT, selectServices, toPin } from './selectServices';

function entity(id: number, name: string, overrides: Partial<KgEntity> = {}): KgEntity {
  return { id, name, type: 'Service', properties: {}, insights: [], ...overrides };
}

const names = (selected: { entities: KgEntity[] }) => selected.entities.map((e) => e.name);

describe('toPin', () => {
  it('keeps the name and the scope the entity was found in', () => {
    expect(
      toPin(entity(1, 'banking', { env: 'prod', site: 'us-east', namespace: 'shop', severity: 'critical' }))
    ).toEqual({
      name: 'banking',
      env: 'prod',
      site: 'us-east',
      namespace: 'shop',
    });
  });
});

describe('findPinned', () => {
  const prodEast = entity(1, 'banking', { env: 'prod', site: 'us-east', namespace: 'shop' });
  const prodWest = entity(2, 'banking', { env: 'prod', site: 'us-west', namespace: 'shop' });
  const staging = entity(3, 'banking', { env: 'staging', site: 'us-east', namespace: 'shop' });

  it('finds the entity with the same name and scope', () => {
    expect(
      findPinned([prodEast, prodWest, staging], { name: 'banking', env: 'prod', site: 'us-west', namespace: 'shop' })
    ).toBe(prodWest);
  });

  it('does not take the same name from another namespace', () => {
    expect(
      findPinned([prodEast], { name: 'banking', env: 'prod', site: 'us-east', namespace: 'other' })
    ).toBeUndefined();
  });

  it('lets a pin without an environment stand for any environment', () => {
    expect(findPinned([staging, prodEast], { name: 'banking' })).toBe(staging);
  });

  it('does not take the same name from another environment', () => {
    expect(
      findPinned([prodEast], { name: 'banking', env: 'staging', site: 'us-east', namespace: 'shop' })
    ).toBeUndefined();
  });

  it('lets a pin without a site stand for any site, taking the first, which is the most urgent', () => {
    expect(findPinned([prodWest, prodEast], { name: 'banking', env: 'prod', namespace: 'shop' })).toBe(prodWest);
  });

  it('matches by name alone when the pin has no scope', () => {
    expect(findPinned([prodEast, entity(4, 'payments')], { name: 'payments' })?.id).toBe(4);
  });

  it('finds nothing when the entity lacks a scope field the pin has', () => {
    expect(findPinned([entity(5, 'banking')], { name: 'banking', env: 'prod' })).toBeUndefined();
  });

  it('finds nothing for another name', () => {
    expect(findPinned([prodEast], { name: 'payments' })).toBeUndefined();
  });
});

describe('selectServices', () => {
  const all = [entity(1, 'a'), entity(2, 'b'), entity(3, 'c'), entity(4, 'd'), entity(5, 'e')];
  // More services than the limit, named a to l.
  const many = Array.from({ length: 12 }, (_, index) => entity(index + 1, String.fromCharCode(97 + index)));

  it('lists the most urgent services up to the limit when nothing is pinned or searched', () => {
    const selected = selectServices({ all: many });

    expect(names(selected)).toEqual(['a', 'b', 'c']);
    expect(selected.lastSearchedId).toBeUndefined();
    expect(SERVICE_LIMIT).toBe(3);
  });

  it('lists every service when there are fewer than the limit', () => {
    expect(names(selectServices({ all: all.slice(0, 2) }))).toEqual(['a', 'b']);
  });

  it('puts the pinned service first, even from far down the list, and marks it', () => {
    const selected = selectServices({ all: many, pin: { name: 'l' } });

    expect(names(selected)).toEqual(['l', 'a', 'b']);
    expect(selected.lastSearchedId).toBe(12);
  });

  it('lists the pinned service once when it is already among the most urgent', () => {
    const selected = selectServices({ all, pin: { name: 'b' } });

    expect(names(selected)).toEqual(['b', 'a', 'c']);
    expect(selected.lastSearchedId).toBe(2);
  });

  it('takes the pinned service from the lookup when the unnamed search did not return it', () => {
    const selected = selectServices({
      all,
      pin: { name: 'z', env: 'prod' },
      pinLookup: [entity(9, 'z', { env: 'prod' })],
    });

    expect(names(selected)).toEqual(['z', 'a', 'b']);
    expect(selected.lastSearchedId).toBe(9);
  });

  it('lists the most urgent services when the pin is nowhere to be found', () => {
    const selected = selectServices({ all, pin: { name: 'gone' } });

    expect(names(selected)).toEqual(['a', 'b', 'c']);
    expect(selected.lastSearchedId).toBeUndefined();
  });

  it('puts the matches of a search first and fills the rest with the most urgent services', () => {
    const selected = selectServices({ all, matches: [entity(8, 'x')], pin: { name: 'e' } });

    expect(names(selected)).toEqual(['x', 'a', 'b']);
    expect(selected.lastSearchedId).toBe(8);
  });

  it('lists every match of a search, up to the limit, and does not repeat a match that is also urgent', () => {
    const selected = selectServices({ all, matches: [all[1], entity(8, 'b', { env: 'staging' })] });

    expect(selected.entities.map((e) => e.id)).toEqual([2, 8, 1]);
    expect(selected.lastSearchedId).toBe(2);
  });

  it('lists nothing but the most urgent services when a search matched nothing, and marks none, even with a pin', () => {
    const selected = selectServices({ all, matches: [], pin: { name: 'e' } });

    expect(names(selected)).toEqual(['a', 'b', 'c']);
    expect(selected.lastSearchedId).toBeUndefined();
  });

  it('caps the matches at the limit', () => {
    const matches = Array.from({ length: 12 }, (_, index) => entity(11 + index, 'm'));

    expect(selectServices({ all, matches }).entities.map((e) => e.id)).toEqual([11, 12, 13]);
  });

  it('copes with an empty list', () => {
    expect(selectServices({ all: [] })).toEqual({ entities: [], lastSearchedId: undefined });
  });
});

describe('selectServices with a scope', () => {
  const prodShop = entity(1, 'a', { env: 'prod', namespace: 'shop' });
  const prodBank = entity(2, 'b', { env: 'prod', namespace: 'bank' });
  const stagingShop = entity(3, 'c', { env: 'staging', namespace: 'shop' });
  const all = [prodShop, prodBank, stagingShop];

  it('lists only the services found in the chosen cluster and namespace', () => {
    expect(names(selectServices({ all, scope: { cluster: 'prod' } }))).toEqual(['a', 'b']);
    expect(names(selectServices({ all, scope: { namespace: 'shop' } }))).toEqual(['a', 'c']);
    expect(names(selectServices({ all, scope: { cluster: 'prod', namespace: 'bank' } }))).toEqual(['b']);
  });

  it('leaves out a pinned service that is outside the scope', () => {
    const selected = selectServices({ all, pin: toPin(stagingShop), scope: { cluster: 'prod' } });

    expect(names(selected)).toEqual(['a', 'b']);
    expect(selected.lastSearchedId).toBeUndefined();
  });

  it('leaves out a search match that is outside the scope', () => {
    expect(names(selectServices({ all, matches: [stagingShop], scope: { cluster: 'prod' } }))).toEqual(['a', 'b']);
  });

  it('finds the pin through the lookup when it is in scope', () => {
    const far = entity(9, 'far', { env: 'prod', namespace: 'shop' });

    expect(names(selectServices({ all, pinLookup: [far], pin: toPin(far), scope: { cluster: 'prod' } }))[0]).toBe(
      'far'
    );
  });
});
