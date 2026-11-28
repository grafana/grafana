import { isEqual } from 'lodash';

import { getOwn, isObject } from './paths';

/** Deeper fragments are treated as unsupported: nobody writes them by hand and they exhaust the stack */
const MAX_DEPTH = 32;

/** A JSON Schema fragment. Supported keywords: see SUPPORTED_KEYWORDS. */
export type SettingsFragment = Record<string, unknown>;

/** The value of `x-grafana-when`. */
export interface SettingsWhen {
  visible?: SettingsFragment;
}

const SUPPORTED_KEYWORDS = [
  'properties',
  'const',
  'enum',
  'required',
  'not',
  'anyOf',
  'allOf',
  'type',
  'title',
  'description',
];

/** Returns the first keyword outside the supported language, or undefined when the fragment is fine. */
export function findUnsupportedKeyword(fragment: unknown, path = '', depth = 0): string | undefined {
  if (depth > MAX_DEPTH) {
    return `${path}nesting deeper than ${MAX_DEPTH} levels`;
  }
  if (!isObject(fragment)) {
    return `${path || 'fragment'} is not an object`;
  }
  for (const [keyword, value] of Object.entries(fragment)) {
    if (!SUPPORTED_KEYWORDS.includes(keyword)) {
      return `${path}${keyword}`;
    }
    if (keyword === 'properties') {
      if (!isObject(value)) {
        return `${path}properties is not an object`;
      }
      for (const [name, sub] of Object.entries(value)) {
        const problem = findUnsupportedKeyword(sub, `${path}properties.${name}.`, depth + 1);
        if (problem) {
          return problem;
        }
      }
    } else if (keyword === 'not') {
      const problem = findUnsupportedKeyword(value, `${path}not.`, depth + 1);
      if (problem) {
        return problem;
      }
    } else if (keyword === 'anyOf' || keyword === 'allOf') {
      if (!Array.isArray(value)) {
        return `${path}${keyword} is not an array`;
      }
      for (const [i, sub] of value.entries()) {
        const problem = findUnsupportedKeyword(sub, `${path}${keyword}[${i}].`, depth + 1);
        if (problem) {
          return problem;
        }
      }
    } else if (keyword === 'required' && !(Array.isArray(value) && value.every((v) => typeof v === 'string'))) {
      return `${path}required is not a list of names`;
    } else if (keyword === 'enum' && !Array.isArray(value)) {
      return `${path}enum is not an array`;
    }
  }
  return undefined;
}

function matchesType(type: unknown, value: unknown): boolean {
  switch (type) {
    case 'string':
      return typeof value === 'string';
    case 'number':
      return typeof value === 'number' && Number.isFinite(value);
    case 'integer':
      return typeof value === 'number' && Number.isInteger(value);
    case 'boolean':
      return typeof value === 'boolean';
    case 'array':
      return Array.isArray(value);
    case 'object':
      return isObject(value);
    case 'null':
      return value === null;
    default:
      return false;
  }
}

/**
 * Does `value` satisfy `fragment`? JSON Schema semantics: `properties` only constrains the properties that are
 * present, so combine it with `required` to demand presence.
 */
export function evaluateFragment(fragment: SettingsFragment, value: unknown, depth = 0): boolean {
  if (depth > MAX_DEPTH) {
    return false;
  }
  if ('type' in fragment && !matchesType(fragment.type, value)) {
    return false;
  }
  if ('const' in fragment && !isEqual(fragment.const, value)) {
    return false;
  }
  if (Array.isArray(fragment.enum) && !fragment.enum.some((candidate) => isEqual(candidate, value))) {
    return false;
  }
  if (Array.isArray(fragment.required)) {
    if (!isObject(value)) {
      return false;
    }
    for (const name of fragment.required) {
      const present = getOwn(value, String(name));
      if (present === undefined || present === null) {
        return false;
      }
    }
  }
  if (isObject(fragment.properties) && isObject(value)) {
    for (const [name, sub] of Object.entries(fragment.properties)) {
      const present = getOwn(value, name);
      if (present !== undefined && isObject(sub) && !evaluateFragment(sub, present, depth + 1)) {
        return false;
      }
    }
  }
  if (isObject(fragment.not) && evaluateFragment(fragment.not, value, depth + 1)) {
    return false;
  }
  if (
    Array.isArray(fragment.allOf) &&
    !fragment.allOf.every((sub) => isObject(sub) && evaluateFragment(sub, value, depth + 1))
  ) {
    return false;
  }
  if (
    Array.isArray(fragment.anyOf) &&
    !fragment.anyOf.some((sub) => isObject(sub) && evaluateFragment(sub, value, depth + 1))
  ) {
    return false;
  }
  return true;
}

/**
 * `x-grafana-when` evaluation. `values` is the whole `jsonData` object, also for nested fields, so a nested field
 * can depend on a root-level setting. No `when`, or no `visible`, means visible.
 */
export function evaluateWhen(when: SettingsWhen | undefined, values: Record<string, unknown>): boolean {
  if (!when?.visible) {
    return true;
  }
  return evaluateFragment(when.visible, values);
}
