import { isRecord } from 'app/core/utils/isRecord';

export type Values = Record<string, unknown>;

/** A JSON object: unlike the shared `isRecord`, arrays do not qualify. */
export function isObject(value: unknown): value is Record<string, unknown> {
  return isRecord(value) && !Array.isArray(value);
}

export function getIn(values: unknown, path: string[]): unknown {
  let current: unknown = values;
  for (const segment of path) {
    if (!isObject(current)) {
      return undefined;
    }
    current = current[segment];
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
      next[head] = value;
    }
    return next;
  }
  const child = isObject(next[head]) ? next[head] : {};
  const updated = setIn(child, rest, value);
  if (Object.keys(updated).length === 0 && value === undefined) {
    delete next[head];
  } else {
    next[head] = updated;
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
