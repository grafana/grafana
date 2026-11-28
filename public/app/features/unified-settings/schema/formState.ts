import { cloneDeep, isEqual } from 'lodash';

import { type PluginSettingsObject, type PluginSettingsObjectUpdate } from '@grafana/runtime/internal';

import { type SettingsField, type SettingsModel } from './model';
import { createRecord, frozenCopy, getIn, getOwn, isEmptyValue, setIn, setOwn, type Values } from './paths';
import { isFieldVisible, type SecureState } from './validation';

/** The stored settings object, reduced to what the form needs. */
export interface LoadedSettings {
  jsonData: Values;
  secureJsonFields: Record<string, boolean>;
  /** Guards the save against changes made since the form loaded; undefined for the legacy endpoint */
  resourceVersion?: string;
  annotations: Record<string, string>;
}

export function fromSettingsObject(settings: PluginSettingsObject): LoadedSettings {
  const secureJsonFields = createRecord<boolean>();
  for (const key of settings.secureKeys) {
    setOwn(secureJsonFields, key, true);
  }
  return {
    jsonData: cloneDeep(settings.jsonData),
    secureJsonFields,
    resourceVersion: settings.resourceVersion,
    annotations: settings.annotations,
  };
}

/** What a save changes: the whole `jsonData`, and the secrets that were typed or reset. */
export interface SettingsPayload extends PluginSettingsObjectUpdate {
  jsonData: Values;
  secure: Record<string, string | null>;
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

/**
 * The form's values as plugin components see them (`SettingsFieldComponentProps.values`): unsaved edits included,
 * frozen so plugin code cannot change form state behind the form's back. Secrets live in `SecureState`, not here;
 * a stray `jsonData` key named like a secret is left out all the same.
 */
export function valuesForPlugins(model: SettingsModel, values: Values): Readonly<Values> {
  const visible: Values = {};
  for (const [key, value] of Object.entries(values)) {
    if (!getOwn(model.fieldsByKey, key)?.secret) {
      setOwn<unknown>(visible, key, value);
    }
  }
  return frozenCopy(visible);
}

export function isDirty(initial: Values, values: Values, secure: SecureState): boolean {
  return (
    !isEqual(initial, values) || Object.values(secure).some((state) => Boolean(state.value) || Boolean(state.reset))
  );
}

/**
 * The write replaces `jsonData` wholesale, so the body starts from everything stored and overlays the edits. A
 * cleared optional field deletes its key, and so does a stored `""` or `null` of an optional field the user may
 * change: those mean "not set" and are left out instead of sent. Fields that are hidden, locked or read only keep
 * their stored value otherwise. Secrets appear in `secure` only when typed, or as `null` when reset.
 */
export function buildPayload(
  model: SettingsModel,
  loaded: LoadedSettings,
  values: Values,
  secure: SecureState,
  isEditable: (field: SettingsField) => boolean
): SettingsPayload {
  let jsonData = cloneDeep(loaded.jsonData);
  const secureValues: Record<string, string | null> = createRecord();

  for (const field of model.fields) {
    if (!isEditable(field) || field.readOnly || field.kind === 'status') {
      continue;
    }
    if (field.secret) {
      const state = getOwn(secure, field.key);
      if (state?.value) {
        setOwn(secureValues, field.key, state.value);
      } else if (state?.reset && state.configured && !field.required) {
        setOwn(secureValues, field.key, null);
      }
      continue;
    }
    if (!isFieldVisible(field, values)) {
      const stored = getIn(jsonData, field.path);
      if (!field.required && (stored === '' || stored === null)) {
        jsonData = setIn(jsonData, field.path, undefined);
      }
      continue;
    }
    const value = getIn(values, field.path);
    jsonData = setIn(jsonData, field.path, isEmptyValue(value) ? undefined : value);
  }

  return { jsonData, secure: secureValues };
}
