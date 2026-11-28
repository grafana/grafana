import { cloneDeep, isEqual } from 'lodash';

import { type SettingsField, type SettingsModel } from './model';
import { createRecord, getIn, getOwn, isEmptyValue, setIn, setOwn, type Values } from './paths';
import { isFieldVisible, type SecureState } from './validation';

/** What `GET /api/plugins/:id/settings` returns, reduced to what the form needs. */
export interface LoadedSettings {
  enabled: boolean;
  pinned: boolean;
  jsonData: Values;
  secureJsonFields: Record<string, boolean>;
}

/** Body of `POST /api/plugins/:id/settings`. */
export interface SettingsPayload {
  enabled: boolean;
  pinned: boolean;
  jsonData: Values;
  secureJsonData: Record<string, string>;
}

function coerceNumber(field: SettingsField, value: unknown): unknown {
  if ((field.valueType === 'integer' || field.valueType === 'number') && typeof value === 'string' && value.trim()) {
    const parsed = Number(value);
    if (Number.isFinite(parsed)) {
      return parsed;
    }
  }
  return value;
}

/**
 * Working copy of `jsonData`: the stored object, numbers that were stored as strings coerced, and schema defaults
 * for keys that are not stored yet. Keys the schema does not declare stay untouched.
 */
export function buildInitialValues(model: SettingsModel, jsonData: Values): Values {
  let values = cloneDeep(jsonData);
  for (const field of model.fields) {
    if (field.secret || field.kind === 'status') {
      continue;
    }
    const stored = getIn(values, field.path);
    if (stored !== undefined) {
      values = setIn(values, field.path, coerceNumber(field, stored));
    } else if (field.default !== undefined && !field.readOnly) {
      values = setIn(values, field.path, field.default);
    }
  }
  return values;
}

export function buildInitialSecureState(model: SettingsModel, secureJsonFields: Record<string, boolean>): SecureState {
  const state: SecureState = createRecord();
  for (const field of model.fields) {
    if (field.secret) {
      setOwn(state, field.key, { configured: Boolean(getOwn(secureJsonFields, field.key)) });
    }
  }
  return state;
}

export function isDirty(initial: Values, values: Values, secure: SecureState): boolean {
  return (
    !isEqual(initial, values) || Object.values(secure).some((state) => Boolean(state.value) || Boolean(state.reset))
  );
}

/**
 * The POST replaces `jsonData` wholesale, so the body starts from everything stored and overlays the edits. A
 * cleared optional field deletes its key. Fields that are hidden, locked or read only keep their stored value.
 * Secrets appear in `secureJsonData` only when typed (or reset, as an empty string that deletes the stored value).
 */
export function buildPayload(
  model: SettingsModel,
  loaded: LoadedSettings,
  values: Values,
  secure: SecureState,
  isEditable: (field: SettingsField) => boolean
): SettingsPayload {
  let jsonData = cloneDeep(loaded.jsonData);
  const secureJsonData: Record<string, string> = createRecord();

  for (const field of model.fields) {
    if (!isEditable(field) || field.readOnly || field.kind === 'status') {
      continue;
    }
    if (field.secret) {
      const state = getOwn(secure, field.key);
      if (state?.value) {
        setOwn(secureJsonData, field.key, state.value);
      } else if (state?.reset && state.configured && !field.required) {
        setOwn(secureJsonData, field.key, '');
      }
      continue;
    }
    if (!isFieldVisible(field, values)) {
      continue;
    }
    const value = getIn(values, field.path);
    jsonData = setIn(jsonData, field.path, isEmptyValue(value) ? undefined : value);
  }

  return { enabled: loaded.enabled, pinned: loaded.pinned, jsonData, secureJsonData };
}
