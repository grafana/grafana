import { deepFreeze } from './deepFreeze';

describe('deepFreeze', () => {
  it('freezes the value in place and returns it', () => {
    const value = { name: 'dashboard.grafana.app' };

    expect(deepFreeze(value)).toBe(value);
    expect(Object.isFrozen(value)).toBe(true);
  });

  it('freezes nested objects and arrays', () => {
    const value = { items: [{ versions: ['v1beta1'], preferred: { version: 'v1beta1' } }] };

    deepFreeze(value);

    expect(Object.isFrozen(value.items)).toBe(true);
    expect(Object.isFrozen(value.items[0])).toBe(true);
    expect(Object.isFrozen(value.items[0].versions)).toBe(true);
    expect(Object.isFrozen(value.items[0].preferred)).toBe(true);
  });

  it('makes changes throw in strict mode instead of failing silently', () => {
    const value = deepFreeze({ versions: ['v1beta1', 'v0alpha1'], preferredVersion: 'v1beta1' });
    // eslint-disable-next-line @typescript-eslint/consistent-type-assertions
    const mutable = value as { versions: string[]; preferredVersion: string };

    expect(() => mutable.versions.reverse()).toThrow(TypeError);
    expect(() => {
      mutable.preferredVersion = 'v0alpha1';
    }).toThrow(TypeError);
    expect(value).toEqual({ versions: ['v1beta1', 'v0alpha1'], preferredVersion: 'v1beta1' });
  });

  it('freezes the children of an object that is already frozen', () => {
    const child = { version: 'v1' };
    const value = Object.freeze({ child });

    deepFreeze(value);

    expect(Object.isFrozen(child)).toBe(true);
  });

  it('handles cycles', () => {
    const value: { self?: unknown } = {};
    value.self = value;

    expect(() => deepFreeze(value)).not.toThrow();
    expect(Object.isFrozen(value)).toBe(true);
  });

  it.each([undefined, null, 'v1', 1, true])('returns %p as it is', (value) => {
    expect(deepFreeze(value)).toBe(value);
  });
});
