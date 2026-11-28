import { isEqual } from 'lodash';

import { t } from '@grafana/i18n';

import { evaluateWhen } from './conditions';
import { type SettingsField, type SettingsModel } from './model';
import { createRecord, getIn, getOwn, isEmptyValue, isObject, setOwn, type Values } from './paths';

/** Local state of one secret, the only place where a typed secret lives. */
export interface SecureFieldState {
  /** The server reports a value stored for this key */
  configured: boolean;
  /** The user clicked Reset: the stored value goes away unless a new one is typed */
  reset?: boolean;
  /** A newly typed value. Never initialised from the server. */
  value?: string;
}

export type SecureState = Record<string, SecureFieldState>;

/** Error message per field key (dotted path, or the secret key). */
export type SettingsErrors = Record<string, string>;

export interface ValidateOptions {
  /** Fields the user cannot change (locked, no permission) are not validated */
  isEditable?: (field: SettingsField) => boolean;
}

const DURATION = /^(\d+(\.\d+)?(ns|us|µs|ms|s|m|h|d|w))+$/;
const EMAIL = /^[^\s@]+@[^\s@]+\.[^\s@]+$/;
const URI = /^[a-z][a-z0-9+.-]*:\/\/[^\s/?#][^\s]*$/i;

// Patterns come from plugins and run in a backtracking engine in the browser. Groups are what make a pattern
// catastrophic (`^(a+)+$`), so only group-free patterns are checked here; the server (RE2) decides on the rest.
const MAX_PATTERN_LENGTH = 256;
const MAX_PATTERN_INPUT_LENGTH = 1024;

export function isFieldVisible(field: SettingsField, values: Values): boolean {
  return evaluateWhen(field.when, values);
}

export function hasSecretValue(state: SecureFieldState | undefined): boolean {
  return Boolean(state?.value) || Boolean(state?.configured && !state.reset);
}

function hasValueInside(field: SettingsField, model: SettingsModel, values: Values): boolean {
  const prefix = `${field.optionalAncestor}.`;
  return model.fields.some(
    (other) =>
      other.key.startsWith(prefix) && !other.secret && !isEmptyValue(getIn(values, other.path)) && other !== field
  );
}

function checkFormat(field: SettingsField, value: string): string | undefined {
  switch (field.constraints.format) {
    case 'uri':
      return URI.test(value)
        ? undefined
        : t('unified-settings.validation.uri', 'Enter a valid URL, for example https://example.com');
    case 'email':
      return EMAIL.test(value) ? undefined : t('unified-settings.validation.email', 'Enter a valid email address');
    case 'duration':
      return DURATION.test(value)
        ? undefined
        : t('unified-settings.validation.duration', 'Enter a duration such as 30s, 5m or 1h30m');
    default:
      return undefined;
  }
}

function checkScalar(field: SettingsField, value: unknown): string | undefined {
  const { constraints } = field;
  if (field.valueType === 'string') {
    if (typeof value !== 'string') {
      return t('unified-settings.validation.type-string', 'Enter text');
    }
    if (constraints.minLength !== undefined && value.length < constraints.minLength) {
      return t('unified-settings.validation.min-length', '', {
        count: constraints.minLength,
        defaultValue_one: 'Use at least {{count}} character',
        defaultValue_other: 'Use at least {{count}} characters',
      });
    }
    if (constraints.maxLength !== undefined && value.length > constraints.maxLength) {
      return t('unified-settings.validation.max-length', '', {
        count: constraints.maxLength,
        defaultValue_one: 'Use at most {{count}} character',
        defaultValue_other: 'Use at most {{count}} characters',
      });
    }
    if (
      constraints.pattern &&
      constraints.pattern.length <= MAX_PATTERN_LENGTH &&
      !constraints.pattern.includes('(') &&
      value.length <= MAX_PATTERN_INPUT_LENGTH &&
      !new RegExp(constraints.pattern).test(value)
    ) {
      return t('unified-settings.validation.pattern', 'Does not match the expected format');
    }
    return checkFormat(field, value);
  }
  if (field.valueType === 'number' || field.valueType === 'integer') {
    if (typeof value !== 'number' || !Number.isFinite(value)) {
      return t('unified-settings.validation.type-number', 'Enter a number');
    }
    if (field.valueType === 'integer' && !Number.isInteger(value)) {
      return t('unified-settings.validation.type-integer', 'Enter a whole number');
    }
    if (constraints.minimum !== undefined && value < constraints.minimum) {
      return t('unified-settings.validation.minimum', 'Must be at least {{min}}', { min: constraints.minimum });
    }
    if (constraints.maximum !== undefined && value > constraints.maximum) {
      return t('unified-settings.validation.maximum', 'Must be at most {{max}}', { max: constraints.maximum });
    }
    return undefined;
  }
  if (field.valueType === 'boolean' && typeof value !== 'boolean') {
    return t('unified-settings.validation.type-boolean', 'Must be on or off');
  }
  return undefined;
}

function validateField(field: SettingsField, value: unknown): string | undefined {
  if (field.valueType === 'array') {
    if (!Array.isArray(value)) {
      return t('unified-settings.validation.type-list', 'Must be a list');
    }
    if (field.options && !value.every((item) => field.options?.some((option) => option.value === item))) {
      return t('unified-settings.validation.enum', 'Choose from the available options');
    }
    return undefined;
  }
  if (field.valueType === 'object') {
    return isObject(value)
      ? undefined
      : t('unified-settings.validation.type-object', 'Must be a set of key and value pairs');
  }
  // A dashboard picker offers its choices beside the dashboards, so any UID is a valid value
  if (
    field.options &&
    field.kind !== 'dashboard-picker' &&
    !field.options.some((option) => isEqual(option.value, value))
  ) {
    return t('unified-settings.validation.enum', 'Choose from the available options');
  }
  return checkScalar(field, value);
}

/**
 * Client side mirror of the server validation: required, type, enum/oneOf, bounds, length, pattern, format.
 * Hidden (x-grafana-when), read only, status and escape fields are skipped; secrets are checked against
 * `secureState` and never against `values`.
 */
export function validateSettings(
  model: SettingsModel,
  values: Values,
  secureState: SecureState,
  options: ValidateOptions = {}
): SettingsErrors {
  const errors: SettingsErrors = createRecord();
  const requiredMessage = t('unified-settings.validation.required', 'This field is required');

  for (const field of model.fields) {
    if (field.readOnly || field.kind === 'status' || (options.isEditable && !options.isEditable(field))) {
      continue;
    }
    if (!isFieldVisible(field, values)) {
      continue;
    }

    if (field.secret) {
      const state = getOwn(secureState, field.key);
      if (state?.value) {
        const problem = checkScalar(field, state.value);
        if (problem) {
          setOwn(errors, field.key, problem);
        }
      } else if (field.required && !hasSecretValue(state)) {
        setOwn(errors, field.key, requiredMessage);
      }
      continue;
    }

    const value = getIn(values, field.path);
    if (isEmptyValue(value)) {
      if (field.required && (!field.optionalAncestor || hasValueInside(field, model, values))) {
        setOwn(errors, field.key, requiredMessage);
      }
      continue;
    }
    if (field.kind === 'escape') {
      continue;
    }
    const problem = validateField(field, value);
    if (problem) {
      setOwn(errors, field.key, problem);
    }
  }
  return errors;
}

export interface MappedServerErrors {
  /** The overall message of the response, when there is one */
  message?: string;
  /** Errors that landed on a known field, by field key */
  errors: SettingsErrors;
  /** Errors for paths that are not a rendered field (hidden by the schema, unknown, array indexes) */
  unmatched: string[];
  /** 409: the object changed since it was loaded, so the edits apply to a stale copy */
  conflict: boolean;
}

/** Where plugin settings errors point: the settings API (`spec.jsonData`, `secure`) and the legacy endpoint */
export const PLUGIN_SETTINGS_ERROR_PREFIXES = ['spec.jsonData.', 'secure.', 'jsonData.', 'secureJsonData.'];

interface ServerError {
  path: string;
  message: string;
}

/**
 * Kubernetes field errors start with their type, and an invalid one with the rejected value. The field is shown
 * beside the message, the type says nothing a user can act on, and the value may be one they should not see again.
 */
const CAUSE_PREFIX = /^(?:Invalid value: (?:"(?:[^"\\]|\\.)*": )?|Forbidden: )/;

function causeMessage(message: string): string {
  const stripped = message.replace(CAUSE_PREFIX, '');
  return stripped || message;
}

/** `{errors: [{path, message}]}` from the legacy endpoint, or a Kubernetes Status with `details.causes[]` */
function listErrors(body: Record<string, unknown>): ServerError[] {
  const list: ServerError[] = [];
  for (const entry of Array.isArray(body.errors) ? body.errors : []) {
    if (isObject(entry) && typeof entry.path === 'string' && typeof entry.message === 'string') {
      list.push({ path: entry.path, message: entry.message });
    }
  }
  const causes = isObject(body.details) && Array.isArray(body.details.causes) ? body.details.causes : [];
  for (const cause of causes) {
    if (isObject(cause) && typeof cause.message === 'string') {
      list.push({ path: typeof cause.field === 'string' ? cause.field : '', message: causeMessage(cause.message) });
    }
  }
  return list;
}

function toFieldKey(path: string, prefixes: string[]): string {
  const prefix = prefixes.find((candidate) => path.startsWith(candidate));
  return (prefix ? path.slice(prefix.length) : path).replace(/\[(\d+)\]/g, '.$1').replace(/^\./, '');
}

/**
 * Maps a rejected write onto field keys: the legacy 422 body `{message, errors: [{path: 'jsonData.url' |
 * 'secureJsonData.apiKey', message}]}` or the settings API's Kubernetes Status with `details.causes[].field`
 * (`spec.jsonData.url`, `secure.apiKey`). Accepts the fetch error from `getBackendSrv()` or the body itself. With
 * a model, a path below a field (`jsonData.headers.X-Org`) lands on that field; everything else is reported as
 * unmatched. `prefixes` are stripped from paths; an App Platform resource passes `['spec.']`.
 */
export function mapServerErrors(
  err: unknown,
  model?: SettingsModel,
  prefixes: string[] = PLUGIN_SETTINGS_ERROR_PREFIXES
): MappedServerErrors {
  const body = isObject(err) && isObject(err.data) ? err.data : err;
  const status = isObject(err) && typeof err.status === 'number' ? err.status : undefined;
  const result: MappedServerErrors = {
    errors: createRecord(),
    unmatched: [],
    conflict: status === 409 || (isObject(body) && body.code === 409),
  };
  if (!isObject(body)) {
    return result;
  }
  if (typeof body.message === 'string' && body.message) {
    result.message = body.message;
  }
  for (const entry of listErrors(body)) {
    const segments = toFieldKey(entry.path, prefixes).split('.').filter(Boolean);
    let key = segments.join('.');
    if (model) {
      let depth = segments.length;
      while (depth > 0 && !getOwn(model.fieldsByKey, segments.slice(0, depth).join('.'))) {
        depth--;
      }
      key = depth > 0 ? segments.slice(0, depth).join('.') : '';
    }
    if (!key) {
      result.unmatched.push(entry.path ? `${entry.path}: ${entry.message}` : entry.message);
    } else if (!Object.hasOwn(result.errors, key)) {
      setOwn(result.errors, key, entry.message);
    }
  }
  return result;
}
