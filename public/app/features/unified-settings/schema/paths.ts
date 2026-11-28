import { isRecord } from 'app/core/utils/isRecord';

export type Values = Record<string, unknown>;

/** A JSON object: unlike the shared `isRecord`, arrays do not qualify. */
export function isObject(value: unknown): value is Record<string, unknown> {
  return isRecord(value) && !Array.isArray(value);
}

/**
 * Keys come from plugin schemas, so `__proto__`, `constructor` and `toString` must behave like any other name:
 * reads only see own properties and writes define own properties instead of reaching the prototype.
 */
export function getOwn<T>(record: Record<string, T> | undefined, key: string): T | undefined {
  return record && Object.hasOwn(record, key) ? record[key] : undefined;
}

export function setOwn<T>(record: Record<string, T>, key: string, value: T): void {
  Object.defineProperty(record, key, { value, enumerable: true, writable: true, configurable: true });
}

/** A lookup table keyed by schema-controlled names, free of inherited properties */
export function createRecord<T>(): Record<string, T> {
  return Object.create(null);
}

/** A deep copy that cannot be changed, for handing form data to plugin code */
export function frozenCopy<T>(value: T): T;
export function frozenCopy(value: unknown): unknown {
  if (Array.isArray(value)) {
    return Object.freeze(value.map((item) => frozenCopy(item)));
  }
  if (isObject(value)) {
    const copy: Values = {};
    for (const [key, item] of Object.entries(value)) {
      setOwn<unknown>(copy, key, frozenCopy(item));
    }
    return Object.freeze(copy);
  }
  return value;
}

export function getIn(values: unknown, path: string[]): unknown {
  let current: unknown = values;
  for (const segment of path) {
    if (!isObject(current)) {
      return undefined;
    }
    current = getOwn(current, segment);
  }
  return current;
}

/** Immutable set. `undefined` deletes the key (and prunes objects that become empty). */
export function setIn(values: Values, path: string[], value: unknown): Values {
  if (path.length === 0) {
    return values;
  }
  const [head, ...rest] = path;
  const next: Values = { ...values };
  if (rest.length === 0) {
    if (value === undefined) {
      delete next[head];
    } else {
      setOwn<unknown>(next, head, value);
    }
    return next;
  }
  const existing = getOwn(next, head);
  const child = isObject(existing) ? existing : {};
  const updated = setIn(child, rest, value);
  if (Object.keys(updated).length === 0 && value === undefined) {
    delete next[head];
  } else {
    setOwn<unknown>(next, head, updated);
  }
  return next;
}

export function isEmptyValue(value: unknown): boolean {
  if (value === undefined || value === null || value === '') {
    return true;
  }
  if (Array.isArray(value)) {
    return value.length === 0;
  }
  if (isObject(value)) {
    return Object.keys(value).length === 0;
  }
  return false;
}
