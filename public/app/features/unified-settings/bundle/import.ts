import { cloneDeep, isEqual } from 'lodash';

import { type PluginMeta } from '@grafana/data';
import { t } from '@grafana/i18n';
import { getPluginSettings, updateAppPluginSettings } from '@grafana/runtime';

import { loadAllSettingsSchemas } from '../hub/api';
import { mapServerErrors, parseSettingsSchema, validateSettings, type SettingsModel } from '../schema';
import { buildInitialSecureState, buildInitialValues } from '../schema/formState';
import { getIn, isEmptyValue, isObject, setIn, type Values } from '../schema/paths';
import { type SettingsSchemaItem } from '../types';

import { isImportable } from './transfer';
import {
  SETTINGS_BUNDLE_KIND,
  type FieldChange,
  type ImportReport,
  type PluginImportReport,
  type SettingsBundle,
  type SettingsBundlePlugin,
} from './types';

const MAX_VALUE_LENGTH = 80;

/** The file is not a bundle this version understands. The message is meant for the admin who picked it. */
export class BundleFormatError extends Error {}

function fail(message: string): never {
  throw new BundleFormatError(message);
}

function parsePlugin(pluginId: string, value: unknown): SettingsBundlePlugin {
  if (!isObject(value) || !isObject(value.jsonData)) {
    return fail(
      t('unified-settings.bundle.error-plugin', 'The entry for "{{pluginId}}" has no "jsonData" object.', { pluginId })
    );
  }
  const { version, secrets } = value;
  if (version !== undefined && typeof version !== 'string') {
    return fail(
      t('unified-settings.bundle.error-version-type', 'The version of "{{pluginId}}" must be a string.', { pluginId })
    );
  }
  if (secrets !== undefined && (!Array.isArray(secrets) || secrets.some((name) => typeof name !== 'string'))) {
    return fail(
      t('unified-settings.bundle.error-secrets-type', 'The secrets of "{{pluginId}}" must be a list of names.', {
        pluginId,
      })
    );
  }
  return {
    ...(version !== undefined ? { version } : {}),
    jsonData: value.jsonData,
    ...(secrets !== undefined ? { secrets } : {}),
  };
}

/** Validates the shape of a parsed file. Throws BundleFormatError with a message fit for the admin. */
export function parseSettingsBundle(input: unknown): SettingsBundle {
  if (!isObject(input)) {
    return fail(t('unified-settings.bundle.error-not-object', 'This file is not a settings bundle.'));
  }
  const { kind, exportedAt, plugins } = input;
  if (kind !== SETTINGS_BUNDLE_KIND) {
    if (typeof kind === 'string' && kind.startsWith('grafana.settings-bundle/')) {
      return fail(
        t(
          'unified-settings.bundle.error-version',
          'This bundle uses format "{{found}}", but this Grafana reads "{{expected}}".',
          { found: kind, expected: SETTINGS_BUNDLE_KIND }
        )
      );
    }
    return fail(
      t('unified-settings.bundle.error-kind', 'This file is not a settings bundle (expected kind "{{expected}}").', {
        expected: SETTINGS_BUNDLE_KIND,
      })
    );
  }
  if (!isObject(plugins)) {
    return fail(t('unified-settings.bundle.error-plugins', 'The bundle has no "plugins" object.'));
  }
  const parsed: Record<string, SettingsBundlePlugin> = {};
  for (const [pluginId, value] of Object.entries(plugins)) {
    parsed[pluginId] = parsePlugin(pluginId, value);
  }
  return {
    kind: SETTINGS_BUNDLE_KIND,
    exportedAt: typeof exportedAt === 'string' ? exportedAt : '',
    plugins: parsed,
  };
}

/** Parses the text of a picked file, then validates it. */
export function parseSettingsBundleText(text: string): SettingsBundle {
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
      const field = model.fieldsByKey[key];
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

interface Plan {
  report: PluginImportReport;
  /** Everything to POST, undeclared keys included; only set when the report is `ready` */
  jsonData?: Values;
}

function planPlugin(item: SettingsSchemaItem, source: SettingsBundlePlugin, settings: Partial<PluginMeta>): Plan {
  const model = parseSettingsSchema(item);
  const current: Values = isObject(settings.jsonData) ? settings.jsonData : {};
  const secureFields = settings.secureJsonFields ?? {};
  const changes: FieldChange[] = [];
  let merged = cloneDeep(current);

  for (const field of model.fields.filter(isImportable)) {
    const before = normalize(getIn(current, field.path));
    const after = normalize(getIn(source.jsonData, field.path));
    if (isEqual(before, after)) {
      continue;
    }
    merged = setIn(merged, field.path, cloneDeep(after));
    changes.push({
      key: field.key,
      label: field.title,
      kind: before === undefined ? 'added' : after === undefined ? 'removed' : 'changed',
      before,
      after,
    });
  }

  const report: PluginImportReport = {
    pluginId: item.pluginId,
    title: model.title ?? item.name,
    status: changes.length > 0 ? 'ready' : 'unchanged',
    changes,
    secretsToEnter: (source.secrets ?? []).filter((key) => model.fieldsByKey[key]?.secret && !secureFields[key]),
    ignoredKeys: findIgnoredKeys(model, source.jsonData),
    errors: [],
    sourceVersion: source.version,
    localVersion: item.version,
  };
  if (changes.length === 0) {
    return { report };
  }

  const errors = validateSettings(
    model,
    buildInitialValues(model, merged),
    buildInitialSecureState(model, secureFields),
    { isEditable: isImportable }
  );
  const messages = Object.entries(errors).map(
    ([key, message]) => `${model.fieldsByKey[key]?.title ?? key}: ${message}`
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
    ([key, message]) => `${model.fieldsByKey[key]?.title ?? key}: ${message}`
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

async function importPlugin(
  item: SettingsSchemaItem,
  source: SettingsBundlePlugin,
  dryRun: boolean
): Promise<PluginImportReport> {
  let settings: PluginMeta;
  try {
    settings = await getPluginSettings(item.pluginId);
  } catch (error) {
    return {
      pluginId: item.pluginId,
      title: item.name,
      status: 'load-failed',
      changes: [],
      secretsToEnter: [],
      ignoredKeys: [],
      errors: [
        t('unified-settings.bundle.error-read', 'The current settings could not be read: {{message}}', {
          message: error instanceof Error ? error.message : String(error),
        }),
      ],
    };
  }

  const { report, jsonData } = planPlugin(item, source, settings);
  if (dryRun || report.status !== 'ready' || !jsonData) {
    return report;
  }
  try {
    // The settings API replaces jsonData as a whole and keeps stored secrets when none are sent
    await updateAppPluginSettings(item.pluginId, {
      enabled: settings.enabled ?? true,
      pinned: settings.pinned ?? false,
      jsonData,
      secureJsonData: {},
    });
    return { ...report, status: 'applied' };
  } catch (error) {
    return { ...report, status: 'failed', errors: describeError(error, parseSettingsSchema(item)) };
  }
}

/**
 * Compares a bundle with what is stored here, plugin by plugin. With `dryRun` nothing is written. Without, each
 * plugin with changes and no validation errors is read again, merged and saved on its own, so one plugin failing
 * (a server rejection, say) does not stop the others; the report says what happened to each.
 */
export async function importSettingsBundle(
  bundle: SettingsBundle,
  { dryRun }: { dryRun: boolean }
): Promise<ImportReport> {
  const items = await loadAllSettingsSchemas();
  const byId = new Map(items.map((item) => [item.pluginId, item]));
  const plugins = await Promise.all(
    Object.entries(bundle.plugins).map(async ([pluginId, source]): Promise<PluginImportReport> => {
      const item = byId.get(pluginId);
      if (!item) {
        return {
          pluginId,
          title: pluginId,
          status: 'not-installed',
          changes: [],
          secretsToEnter: [],
          ignoredKeys: [],
          errors: [],
          sourceVersion: source.version,
        };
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
