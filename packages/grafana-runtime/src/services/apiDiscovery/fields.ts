import { isObject } from '@grafana/data';

export function field(value: unknown, key: string): unknown {
  return isObject(value) ? Reflect.get(value, key) : undefined;
}

export function entries<T>(value: unknown, toEntry: (entry: unknown) => T | undefined): T[] | undefined {
  if (!Array.isArray(value)) {
    return undefined;
  }
  const mapped = value.map(toEntry);
  return mapped.every((entry): entry is T => entry !== undefined) ? mapped : undefined;
}

export function isOptionalString(value: unknown): value is string | undefined {
  return value === undefined || typeof value === 'string';
}

export function hasList<K extends string>(key: K) {
  return (value: unknown): value is Record<K, unknown[]> => Array.isArray(field(value, key));
}
