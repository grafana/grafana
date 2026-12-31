import { isEqual } from 'lodash';

import { type ExploreUrlVariable } from '@grafana/data';
import { CustomVariable, type SceneVariable, type SceneVariableSet, type VariableValueOption } from '@grafana/scenes';
import {
  RESERVED_GLOBAL_VARIABLE_NAME_REGEX,
  WORD_CHARACTERS_REGEX,
} from 'app/features/dashboard-scene/settings/variables/utils';
import { VariableNameConstraints } from 'app/features/variables/editor/types';

export const MAX_EXPLORE_URL_VARIABLES = 20;
export const MAX_EXPLORE_URL_VARIABLE_QUERY_LENGTH = 4096;

const PERSISTED_VARIABLE_KEYS = [
  'name',
  'label',
  'description',
  'query',
  'valuesFormat',
  'isMulti',
  'includeAll',
  'allValue',
  'allowCustomValue',
  'value',
  'text',
] as const;

function isRecord(value: unknown): value is Record<string, unknown> {
  return typeof value === 'object' && value !== null && !Array.isArray(value);
}

function isStringOrStringArray(value: unknown): value is string | string[] {
  return typeof value === 'string' || (Array.isArray(value) && value.every((item) => typeof item === 'string'));
}

function toNonEmptyStringOrArray(value: unknown): string | string[] | undefined {
  if (typeof value === 'string') {
    return value.length > 0 ? value : undefined;
  }
  if (Array.isArray(value)) {
    const normalized = value.map(String);
    return normalized.length > 0 ? normalized : undefined;
  }
  if (value !== undefined && value !== null && value !== '') {
    return String(value);
  }
  return undefined;
}

function isValidUrlVariableName(name: unknown): name is string {
  return (
    typeof name === 'string' &&
    name.length > 0 &&
    name.length <= VariableNameConstraints.MaxSize &&
    RESERVED_GLOBAL_VARIABLE_NAME_REGEX.test(name) &&
    WORD_CHARACTERS_REGEX.test(name)
  );
}

/**
 * Validates and canonicalizes a single variable entry at the URL boundary.
 * Returns undefined if any field has an invalid type, violates variable name constraints,
 * or exceeds size limits so malformed entries can be skipped safely.
 */
export function parseUrlVariable(input: unknown): ExploreUrlVariable | undefined {
  if (!isRecord(input)) {
    return undefined;
  }

  const {
    name,
    query,
    label,
    description,
    valuesFormat,
    isMulti,
    includeAll,
    allValue,
    allowCustomValue,
    value,
    text,
  } = input;

  if (!isValidUrlVariableName(name)) {
    return undefined;
  }
  if (typeof query !== 'string' || query.length > MAX_EXPLORE_URL_VARIABLE_QUERY_LENGTH) {
    return undefined;
  }
  if (label !== undefined && typeof label !== 'string') {
    return undefined;
  }
  if (description !== undefined && typeof description !== 'string') {
    return undefined;
  }
  if (valuesFormat !== undefined && valuesFormat !== 'csv' && valuesFormat !== 'json') {
    return undefined;
  }
  if (isMulti !== undefined && typeof isMulti !== 'boolean') {
    return undefined;
  }
  if (includeAll !== undefined && typeof includeAll !== 'boolean') {
    return undefined;
  }
  if (allValue !== undefined && typeof allValue !== 'string') {
    return undefined;
  }
  if (allowCustomValue !== undefined && typeof allowCustomValue !== 'boolean') {
    return undefined;
  }
  if (value !== undefined && !isStringOrStringArray(value)) {
    return undefined;
  }
  if (text !== undefined && !isStringOrStringArray(text)) {
    return undefined;
  }

  const sanitized: ExploreUrlVariable = {
    name,
    query,
  };

  if (label) {
    sanitized.label = label;
  }
  if (description) {
    sanitized.description = description;
  }
  if (valuesFormat === 'json') {
    sanitized.valuesFormat = 'json';
  }
  if (isMulti === true) {
    sanitized.isMulti = true;
  }
  if (includeAll === true) {
    sanitized.includeAll = true;
  }
  if (allValue) {
    sanitized.allValue = allValue;
  }
  if (allowCustomValue === false) {
    sanitized.allowCustomValue = false;
  }

  const normalizedValue = toNonEmptyStringOrArray(value);
  if (normalizedValue !== undefined) {
    sanitized.value = normalizedValue;
  }

  const normalizedText = toNonEmptyStringOrArray(text);
  if (normalizedText !== undefined) {
    sanitized.text = normalizedText;
  }

  return sanitized;
}

/**
 * Validates a URL variables array, skipping malformed or duplicate entries.
 * Returns undefined when no valid variables remain so URL representation matches serializeVariableSet.
 */
export function parseUrlVariables(input: unknown): ExploreUrlVariable[] | undefined {
  if (!Array.isArray(input)) {
    return undefined;
  }

  const seen = new Set<string>();
  const parsed: ExploreUrlVariable[] = [];

  for (const entry of input) {
    if (parsed.length >= MAX_EXPLORE_URL_VARIABLES) {
      break;
    }
    const valid = parseUrlVariable(entry);
    if (valid && !seen.has(valid.name)) {
      seen.add(valid.name);
      parsed.push(valid);
    }
  }

  return parsed.length > 0 ? parsed : undefined;
}

export function serializeVariableSet(variableSet: SceneVariableSet | undefined): ExploreUrlVariable[] | undefined {
  const variables = variableSet?.state.variables ?? [];
  if (variables.length === 0) {
    return undefined;
  }

  const serializedVariables = variables.flatMap<ExploreUrlVariable>((variable) => {
    if (!(variable instanceof CustomVariable)) {
      return [];
    }

    const state = variable.state;
    const serialized: ExploreUrlVariable = {
      name: state.name,
      query: typeof state.query === 'string' ? state.query : '',
    };

    if (state.label) {
      serialized.label = state.label;
    }
    if (state.description) {
      serialized.description = state.description;
    }
    if (state.valuesFormat === 'json') {
      serialized.valuesFormat = 'json';
    }
    if (state.isMulti === true) {
      serialized.isMulti = true;
    }
    if (state.includeAll === true) {
      serialized.includeAll = true;
    }
    if (state.allValue) {
      serialized.allValue = state.allValue;
    }
    if (state.allowCustomValue === false) {
      serialized.allowCustomValue = false;
    }

    const normalizedValue = toNonEmptyStringOrArray(state.value);
    if (normalizedValue !== undefined) {
      serialized.value = normalizedValue;
    }

    const normalizedText = toNonEmptyStringOrArray(state.text);
    if (normalizedText !== undefined) {
      serialized.text = normalizedText;
    }

    return [serialized];
  });

  return serializedVariables.length > 0 ? serializedVariables : undefined;
}

export function deserializeVariables(urlVars: ExploreUrlVariable[]): SceneVariable[] {
  const validVars = parseUrlVariables(urlVars) ?? [];

  return validVars.map((v) => {
    const valuesFormat = v.valuesFormat ?? 'csv';
    const isMulti = v.isMulti ?? false;
    const variable = new CustomVariable({
      name: v.name,
      label: v.label,
      description: v.description,
      query: v.query,
      valuesFormat,
      isMulti,
      includeAll: v.includeAll ?? false,
      allValue: v.allValue,
      allowCustomValue: v.allowCustomValue ?? true,
      value: v.value ?? (isMulti ? [] : ''),
      text: v.text ?? (isMulti ? [] : ''),
    });

    let options: VariableValueOption[] = [];
    let error: string | undefined;
    try {
      options =
        valuesFormat === 'json'
          ? variable.transformJsonToOptions(v.query)
          : variable.transformCsvStringToOptions(v.query, false);
    } catch (err) {
      options = [];
      error = err instanceof Error ? err.message : String(err);
    }

    variable.setState({ options, ...(error ? { error } : {}) });

    if (v.value !== undefined) {
      // Preserve explicit URL values (including custom values) during initial SceneVariableSet activation.
      variable.skipNextValidation = true;
      if (v.text === undefined) {
        const labelForValue = (val: string) => {
          if (val === '$__all') {
            return 'All';
          }
          return options.find((o) => String(o.value) === val)?.label ?? val;
        };
        const derivedText = Array.isArray(v.value) ? v.value.map(labelForValue) : labelForValue(v.value);
        variable.setState({ text: derivedText });
      }
    } else if (options.length > 0) {
      variable.setState({
        value: isMulti ? [options[0].value] : options[0].value,
        text: isMulti ? [options[0].label] : options[0].label,
      });
    }

    return variable;
  });
}

export function hasPersistedVariableStateChanged(prevState: unknown, newState: unknown): boolean {
  if (!isRecord(prevState) || !isRecord(newState)) {
    return false;
  }

  return PERSISTED_VARIABLE_KEYS.some((key) => !isEqual(prevState[key], newState[key]));
}
