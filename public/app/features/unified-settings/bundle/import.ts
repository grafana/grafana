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

import { uniqueTags } from '../hub/searchIndex';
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

import { canEnterSecret, isImportable } from './transfer';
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
    missingSecrets: [],
    ignoredKeys: [],
    managedHere: [],
    errors: [],
    serverChecked: false,
    fieldTitles: {},
  };
}

interface PluginNames {
  title: string;
  /** The name search tags each of the plugin's settings with */
  name: string;
}

interface Plan {
  report: PluginImportReport;
  /** Everything to write, undeclared keys included; only set when the report is `ready` */
  jsonData?: Values;
}

function planPlugin(
  model: SettingsModel,
  { title, name }: PluginNames,
  source: SettingsBundlePlugin,
  settings: PluginSettingsObject,
  secrets?: Record<string, string>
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
      tags: uniqueTags([name, ...field.tags]) ?? [],
    });
  }

  const secretsToEnter = source.secrets.filter((key) => {
    const field = getOwn(model.fieldsByKey, key);
    // A copy asks only for the ones the form lets this user enter; a file import names them all
    return (
      field?.secret &&
      !getOwn(secureJsonFields, key) &&
      !lockedHere(field) &&
      (!secrets || canEnterSecret(field)) &&
      !getOwn(secrets, key)
    );
  });
  // Required and not set here, which the server refuses whatever the conditions say. A copy asks for them; a file
  // import has nowhere to enter them, so the server's dry run fails the plugin.
  const missingSecrets = secrets
    ? model.fields
        .filter(
          (field) =>
            field.secret &&
            field.required &&
            !lockedHere(field) &&
            canEnterSecret(field) &&
            !getOwn(secureJsonFields, field.key) &&
            !getOwn(secrets, field.key)
        )
        .map((field) => field.key)
    : [];
  const ignoredKeys = findIgnoredKeys(model, source.jsonData);

  // A typed secret is a write of its own, even when every value already matches
  const writes = changes.length > 0 || Object.keys(secrets ?? {}).length > 0;
  const errors = writes
    ? validateSettings(model, buildInitialValues(model, merged), buildInitialSecureState(model, secureJsonFields), {
        isEditable: writable,
      })
    : {};
  const messages = Object.entries(errors).map(
    ([key, message]) => `${getOwn(model.fieldsByKey, key)?.title ?? key}: ${message}`
  );
  const report: PluginImportReport = {
    ...emptyReport(source.pluginId, title, !writes ? 'unchanged' : messages.length > 0 ? 'invalid' : 'ready'),
    changes,
    secretsToEnter,
    missingSecrets,
    ignoredKeys,
    managedHere,
    errors: messages,
    fieldTitles: fieldTitles(model, [...secretsToEnter, ...missingSecrets, ...ignoredKeys, ...managedHere]),
  };
  return report.status === 'ready' ? { report, jsonData: merged } : { report };
}

/** `skipped`: fields the caller asks the admin for instead, left out of the lines */
function describeError(error: unknown, model: SettingsModel, skipped: string[] = []): string[] {
  const cause = error instanceof Error && error.cause ? error.cause : error;
  const mapped = mapServerErrors(cause, model);
  const fields = Object.entries(mapped.errors);
  const lines = fields
    .filter(([key]) => !skipped.includes(key))
    .map(([key, message]) => `${getOwn(model.fieldsByKey, key)?.title ?? key}: ${message}`);
  lines.push(...mapped.unmatched);
  if (fields.length === 0 && lines.length === 0) {
    lines.push(
      mapped.message ??
        (error instanceof Error && error.message
          ? error.message
          : t('unified-settings.bundle.error-unknown', 'The settings could not be saved.'))
    );
  }
  return lines;
}

async function pluginNames(model: SettingsModel, pluginId: string): Promise<PluginNames> {
  const meta = await getAppPluginMeta(pluginId).catch(() => null);
  const name = meta?.settings?.title ?? meta?.name ?? pluginId;
  return { title: model.title || name, name };
}

/**
 * Preview: plans the merge, then asks the server to validate it in a dry run where plugin settings can. Apply:
 * plans again on freshly read settings and writes `jsonData` and only the secrets typed for a copy, so stored
 * secrets stay as they are.
 */
async function importPlugin(
  item: SettingsSchema,
  source: SettingsBundlePlugin,
  { dryRun, secrets, message }: ImportOptions
): Promise<PluginImportReport> {
  const model = parseSettingsSchema(item);
  const names = await pluginNames(model, source.pluginId);
  let settings: PluginSettingsObject;
  try {
    settings = await getPluginSettingsObject(source.pluginId);
  } catch (error) {
    return {
      ...emptyReport(source.pluginId, names.title, 'load-failed'),
      errors: [
        t('unified-settings.bundle.error-read', 'The current settings could not be read: {{message}}', {
          message: error instanceof Error ? error.message : String(error),
        }),
      ],
    };
  }

  // Set for a copy, even when nothing was typed for this plugin
  const typed = secrets && (getOwn(secrets, source.pluginId) ?? {});
  const { report, jsonData } = planPlugin(model, names, source, settings, typed);
  if (report.status !== 'ready' || !jsonData) {
    return report;
  }
  try {
    const result = await updatePluginSettingsObject(
      source.pluginId,
      { jsonData, ...(typed && Object.keys(typed).length > 0 && { secure: typed }) },
      { dryRun, resourceVersion: settings.resourceVersion, message }
    );
    if (dryRun) {
      return { ...report, serverChecked: result.dryRunSupported };
    }
    return { ...report, status: 'applied' };
  } catch (error) {
    // The server's dry run fails on the missing secrets too; the copy has them entered before it applies
    const errors = describeError(error, model, dryRun ? report.missingSecrets : []);
    if (dryRun && errors.length === 0) {
      return { ...report, serverChecked: true };
    }
    return {
      ...report,
      status: dryRun ? 'invalid' : 'failed',
      serverChecked: dryRun,
      errors,
    };
  }
}

export interface ImportOptions {
  dryRun: boolean;
  /**
   * Set for a copy: the secrets typed for each plugin. A required secret that is not set here is then listed in
   * `missingSecrets` instead of failing the plugin.
   */
  secrets?: Record<string, Record<string, string>>;
  /** The change note of each write */
  message?: string;
}

/**
 * Compares a bundle with what is stored here, plugin by plugin. With `dryRun` nothing is written. Without, each
 * plugin with changes and no validation errors is read again, merged and saved on its own, so one plugin failing
 * (a server rejection, say) does not stop the others; the report says what happened to each. When the schemas
 * cannot be listed nothing is compared: without them every plugin would look not installed.
 */
export async function importSettingsBundle(
  bundle: ParsedSettingsBundle,
  options: ImportOptions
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
      return importPlugin(item, source, options);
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
