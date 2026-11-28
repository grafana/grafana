import { cloneDeep, isEqual } from 'lodash';

import { t } from '@grafana/i18n';
import {
  getAppPluginMeta,
  getPluginSettingsObject,
  loadAllSettingsSchemas,
  type PluginSettingsObject,
  type SettingsSchema,
  updatePluginSettingsObject,
} from '@grafana/runtime/internal';

import {
  mapServerErrors,
  parseSettingsSchema,
  validateSettings,
  type SettingsField,
  type SettingsModel,
} from '../schema';
import { buildInitialSecureState, buildInitialValues, fromSettingsObject } from '../schema/formState';
import { createRecord, getIn, getOwn, isEmptyValue, isObject, setIn, setOwn, type Values } from '../schema/paths';
import { buildFieldManagement, readProvenance } from '../schema/provenance';

import { isImportable } from './transfer';
import {
  OMITTED_KEYS_ANNOTATION,
  REQUIRED_SECRETS_ANNOTATION,
  SETTINGS_API_VERSION,
  SETTINGS_KIND,
  SETTINGS_LIST_KIND,
  SETTINGS_OBJECT_NAME,
  type FieldChange,
  type ImportReport,
  type ParsedSettingsBundle,
  type PluginImportReport,
  type SettingsBundlePlugin,
} from './types';

const MAX_VALUE_LENGTH = 80;
const PLUGIN_ID = /^[a-zA-Z0-9_-]+$/;

/** The file is not a bundle this version understands. The message is meant for the admin who picked it. */
export class BundleFormatError extends Error {}

function fail(message: string): never {
  throw new BundleFormatError(message);
}

/** An annotation that holds a JSON list of names; absent is empty */
function parseNameList(pluginId: string, annotations: unknown, annotation: string): string[] {
  const raw = isObject(annotations) ? annotations[annotation] : undefined;
  if (raw === undefined) {
    return [];
  }
  let names: unknown;
  try {
    names = typeof raw === 'string' ? JSON.parse(raw) : undefined;
  } catch {
    names = undefined;
  }
  if (!Array.isArray(names) || names.some((name) => typeof name !== 'string')) {
    return fail(
      t(
        'unified-settings.bundle.error-secrets-type',
        'The annotation {{annotation}} of "{{pluginId}}" must be a JSON list of names.',
        { annotation, pluginId }
      )
    );
  }
  return names;
}

function parseItem(value: unknown, index: number): SettingsBundlePlugin {
  const position = index + 1;
  if (!isObject(value) || value.kind !== SETTINGS_KIND || typeof value.apiVersion !== 'string') {
    return fail(
      t('unified-settings.bundle.error-item-kind', 'Item {{position}} is not a plugin Settings object.', { position })
    );
  }
  const [pluginId, version, ...rest] = value.apiVersion.split('/');
  if (rest.length > 0 || !PLUGIN_ID.test(pluginId ?? '') || version !== SETTINGS_API_VERSION) {
    return fail(
      t(
        'unified-settings.bundle.error-item-api-version',
        'Item {{position}} has apiVersion "{{apiVersion}}"; expected "<plugin id>/{{version}}".',
        { position, apiVersion: value.apiVersion, version: SETTINGS_API_VERSION }
      )
    );
  }
  const metadata = value.metadata;
  if (!isObject(metadata) || metadata.name !== SETTINGS_OBJECT_NAME) {
    return fail(
      t('unified-settings.bundle.error-item-name', 'The settings of "{{pluginId}}" must be named "{{name}}".', {
        pluginId,
        name: SETTINGS_OBJECT_NAME,
      })
    );
  }
  if (!isObject(value.spec) || !isObject(value.spec.jsonData)) {
    return fail(
      t('unified-settings.bundle.error-plugin', 'The settings of "{{pluginId}}" have no "spec.jsonData" object.', {
        pluginId,
      })
    );
  }
  return {
    pluginId,
    jsonData: value.spec.jsonData,
    secrets: parseNameList(pluginId, metadata.annotations, REQUIRED_SECRETS_ANNOTATION),
    omittedKeys: parseNameList(pluginId, metadata.annotations, OMITTED_KEYS_ANNOTATION),
  };
}

/** Validates the shape of a parsed file. Throws BundleFormatError with a message fit for the admin. */
export function parseSettingsBundle(input: unknown): ParsedSettingsBundle {
  if (!isObject(input) || input.kind !== SETTINGS_LIST_KIND || !Array.isArray(input.items)) {
    return fail(
      t(
        'unified-settings.bundle.error-kind',
        'This file is not a settings export (expected a "{{kind}}" of plugin Settings objects).',
        { kind: SETTINGS_LIST_KIND }
      )
    );
  }
  const plugins = input.items.map(parseItem);
  const seen = new Set<string>();
  for (const { pluginId } of plugins) {
    if (seen.has(pluginId)) {
      return fail(
        t('unified-settings.bundle.error-duplicate', 'The file has the settings of "{{pluginId}}" more than once.', {
          pluginId,
        })
      );
    }
    seen.add(pluginId);
  }
  return { plugins };
}

/** Parses the text of a picked file, then validates it. */
export function parseSettingsBundleText(text: string): ParsedSettingsBundle {
  try {
    return parseSettingsBundle(JSON.parse(text));
  } catch (error) {
    if (error instanceof SyntaxError) {
      return fail(t('unified-settings.bundle.error-json', 'This file is not valid JSON.'));
    }
    throw error;
  }
}

/** An empty value and an absent one are the same setting: the form deletes the key when it is cleared. */
function normalize(value: unknown): unknown {
  return isEmptyValue(value) ? undefined : value;
}

/** Leaf keys in the file that no importable field covers: undeclared, secret, read only or locked here */
function findIgnoredKeys(model: SettingsModel, jsonData: Values): string[] {
  const ignored: string[] = [];
  const walk = (values: Values, prefix: string) => {
    for (const [name, value] of Object.entries(values)) {
      const key = prefix + name;
      const field = getOwn(model.fieldsByKey, key);
      if (field) {
        if (!isImportable(field)) {
          ignored.push(key);
        }
      } else if (isObject(value) && model.fields.some((other) => other.key.startsWith(`${key}.`))) {
        walk(value, `${key}.`);
      } else {
        ignored.push(key);
      }
    }
  };
  walk(jsonData, '');
  return ignored;
}

/** Titles of the report's keys that are fields here, so the drawer names fields like the form does */
function fieldTitles(model: SettingsModel, keys: string[]): Record<string, string> {
  const titles = createRecord<string>();
  for (const key of keys) {
    const field = getOwn(model.fieldsByKey, key);
    if (field) {
      setOwn(titles, key, field.title);
    }
  }
  return titles;
}

function emptyReport(pluginId: string, title: string, status: PluginImportReport['status']): PluginImportReport {
  return {
    pluginId,
    title,
    status,
    changes: [],
    secretsToEnter: [],
    ignoredKeys: [],
    managedHere: [],
    errors: [],
    serverChecked: false,
    fieldTitles: {},
  };
}

interface Plan {
  report: PluginImportReport;
  /** Everything to write, undeclared keys included; only set when the report is `ready` */
  jsonData?: Values;
}

function planPlugin(
  model: SettingsModel,
  title: string,
  source: SettingsBundlePlugin,
  settings: PluginSettingsObject
): Plan {
  const current: Values = isObject(settings.jsonData) ? settings.jsonData : {};
  const { secureJsonFields } = fromSettingsObject(settings);
  // This stack's manager owns what it locks here; writing it would be rejected, so it is left out and reported
  const management = buildFieldManagement(model, readProvenance(settings.annotations));
  const lockedHere = (field: SettingsField) => Boolean(getOwn(management, field.key)?.locked);
  const writable = (field: SettingsField) => isImportable(field) && !lockedHere(field);
  // The source's manager set these, so the file has no value for them: absent there is not "cleared"
  const omitted = new Set(source.omittedKeys);
  const changes: FieldChange[] = [];
  const managedHere: string[] = [];
  let merged = cloneDeep(current);

  for (const field of model.fields.filter(isImportable)) {
    if (omitted.has(field.path[0])) {
      continue;
    }
    const before = normalize(getIn(current, field.path));
    const after = normalize(getIn(source.jsonData, field.path));
    if (isEqual(before, after)) {
      continue;
    }
    if (lockedHere(field)) {
      managedHere.push(field.key);
      continue;
    }
    merged = setIn(merged, field.path, cloneDeep(after));
    changes.push({
      key: field.key,
      label: field.title,
      kind: before === undefined ? 'added' : after === undefined ? 'removed' : 'changed',
      before,
      after,
      // Editable but managed here: writing it moves the value away from the manager (cloud-optional)
      takesOverFrom: getOwn(management, field.key)?.manager,
    });
  }

  const secretsToEnter = source.secrets.filter((key) => {
    const field = getOwn(model.fieldsByKey, key);
    return field?.secret && !getOwn(secureJsonFields, key) && !lockedHere(field);
  });
  const ignoredKeys = findIgnoredKeys(model, source.jsonData);
  const report: PluginImportReport = {
    ...emptyReport(source.pluginId, title, changes.length > 0 ? 'ready' : 'unchanged'),
    changes,
    secretsToEnter,
    ignoredKeys,
    managedHere,
    fieldTitles: fieldTitles(model, [...secretsToEnter, ...ignoredKeys, ...managedHere]),
  };
  if (changes.length === 0) {
    return { report };
  }

  const errors = validateSettings(
    model,
    buildInitialValues(model, merged),
    buildInitialSecureState(model, secureJsonFields),
    { isEditable: writable }
  );
  const messages = Object.entries(errors).map(
    ([key, message]) => `${getOwn(model.fieldsByKey, key)?.title ?? key}: ${message}`
  );
  if (messages.length > 0) {
    return { report: { ...report, status: 'invalid', errors: messages } };
  }
  return { report, jsonData: merged };
}

function describeError(error: unknown, model: SettingsModel): string[] {
  const cause = error instanceof Error && error.cause ? error.cause : error;
  const mapped = mapServerErrors(cause, model);
  const lines = Object.entries(mapped.errors).map(
    ([key, message]) => `${getOwn(model.fieldsByKey, key)?.title ?? key}: ${message}`
  );
  lines.push(...mapped.unmatched);
  if (lines.length === 0) {
    lines.push(
      mapped.message ??
        (error instanceof Error && error.message
          ? error.message
          : t('unified-settings.bundle.error-unknown', 'The settings could not be saved.'))
    );
  }
  return lines;
}

async function pluginTitle(model: SettingsModel, pluginId: string): Promise<string> {
  if (model.title) {
    return model.title;
  }
  const meta = await getAppPluginMeta(pluginId).catch(() => null);
  return meta?.settings?.title ?? meta?.name ?? pluginId;
}

/**
 * Preview: plans the merge, then asks the server to validate it in a dry run where plugin settings can. Apply:
 * plans again on freshly read settings and writes only `jsonData`, so stored secrets stay as they are.
 */
async function importPlugin(
  item: SettingsSchema,
  source: SettingsBundlePlugin,
  dryRun: boolean
): Promise<PluginImportReport> {
  const model = parseSettingsSchema(item);
  const title = await pluginTitle(model, source.pluginId);
  let settings: PluginSettingsObject;
  try {
    settings = await getPluginSettingsObject(source.pluginId);
  } catch (error) {
    return {
      ...emptyReport(source.pluginId, title, 'load-failed'),
      errors: [
        t('unified-settings.bundle.error-read', 'The current settings could not be read: {{message}}', {
          message: error instanceof Error ? error.message : String(error),
        }),
      ],
    };
  }

  const { report, jsonData } = planPlugin(model, title, source, settings);
  if (report.status !== 'ready' || !jsonData) {
    return report;
  }
  try {
    const result = await updatePluginSettingsObject(
      source.pluginId,
      { jsonData },
      { dryRun, resourceVersion: settings.resourceVersion }
    );
    if (dryRun) {
      return { ...report, serverChecked: result.dryRunSupported };
    }
    return { ...report, status: 'applied' };
  } catch (error) {
    return {
      ...report,
      status: dryRun ? 'invalid' : 'failed',
      serverChecked: dryRun,
      errors: describeError(error, model),
    };
  }
}

/**
 * Compares a bundle with what is stored here, plugin by plugin. With `dryRun` nothing is written. Without, each
 * plugin with changes and no validation errors is read again, merged and saved on its own, so one plugin failing
 * (a server rejection, say) does not stop the others; the report says what happened to each. When the schemas
 * cannot be listed nothing is compared: without them every plugin would look not installed.
 */
export async function importSettingsBundle(
  bundle: ParsedSettingsBundle,
  { dryRun }: { dryRun: boolean }
): Promise<ImportReport> {
  const { items, error } = await loadAllSettingsSchemas();
  if (error) {
    return {
      plugins: [],
      loadError: t('unified-settings.bundle.error-schemas', 'The settings schemas could not be read: {{message}}', {
        message: error.message,
      }),
    };
  }
  const byId = new Map(items.map((item) => [item.spec.pluginId, item]));
  const plugins = await Promise.all(
    bundle.plugins.map(async (source): Promise<PluginImportReport> => {
      const item = byId.get(source.pluginId);
      if (!item) {
        return emptyReport(source.pluginId, source.pluginId, 'not-installed');
      }
      return importPlugin(item, source, dryRun);
    })
  );
  return { plugins };
}

/** Short, single line text for a value in the preview. Secrets never get here: they are not in the bundle. */
export function formatSettingValue(value: unknown): string {
  if (value === undefined) {
    return '';
  }
  const text = typeof value === 'string' ? value : (JSON.stringify(value) ?? '');
  return text.length > MAX_VALUE_LENGTH ? `${text.slice(0, MAX_VALUE_LENGTH)}…` : text;
}
