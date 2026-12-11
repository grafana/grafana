import { cloneDeep, isPlainObject, set, sortBy } from 'lodash';

const unsetOptionsKey = '__grafanaUnsetOptions';

/** Restores explicit clears without exposing persistence metadata to panel plugins. */
export function restorePanelOptions(options: Record<string, unknown>): Record<string, unknown> {
  if (!Object.hasOwn(options, unsetOptionsKey)) {
    return options;
  }

  const result = cloneDeep(options);
  const paths = result[unsetOptionsKey];
  delete result[unsetOptionsKey];

  if (Array.isArray(paths)) {
    for (const path of paths) {
      if (
        Array.isArray(path) &&
        path.length > 0 &&
        path[0] !== unsetOptionsKey &&
        path.every((key) => typeof key === 'string')
      ) {
        set(result, path, undefined);
      }
    }
  }

  return result;
}

/**
 * JSON drops undefined properties, so cleared options need a separate list of paths to prevent
 * plugin defaults from restoring them on reload. Null remains available as a plugin option value.
 * @internal
 */
export function serializePanelOptions(options: Record<string, unknown>): Record<string, unknown> {
  const unsetPaths: string[][] = [];

  const serialize = (value: unknown, path: string[]): unknown => {
    if (value === undefined) {
      unsetPaths.push(path);
      return undefined;
    }
    if (Array.isArray(value)) {
      return value.map((item, index) => serialize(item, [...path, String(index)]));
    }
    if (isPlainObject(value)) {
      return Object.fromEntries(
        Object.entries(value as Record<string, unknown>).map(([key, item]) => [key, serialize(item, [...path, key])])
      );
    }
    return value;
  };

  const result = serialize(restorePanelOptions(options), []) as Record<string, unknown>;
  if (unsetPaths.length > 0) {
    result[unsetOptionsKey] = sortBy(unsetPaths, (path) => JSON.stringify(path));
  }
  return result;
}
