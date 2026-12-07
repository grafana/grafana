import { cloneDeep } from 'lodash';

import {
  getPluginSettingsObject,
  loadAllSettingsSchemas,
  type PluginSettingsObject,
  type SettingsSchema,
} from '@grafana/runtime/internal';

import { parseSettingsSchema } from '../schema';
import { getIn, isEmptyValue, isObject, setIn, type Values } from '../schema/paths';
import { readProvenance } from '../schema/provenance';

import { isTransferable } from './transfer';
import {
  OMITTED_KEYS_ANNOTATION,
  REQUIRED_SECRETS_ANNOTATION,
  SETTINGS_API_VERSION,
  SETTINGS_KIND,
  SETTINGS_LIST_API_VERSION,
  SETTINGS_LIST_KIND,
  SETTINGS_OBJECT_NAME,
  type SettingsBundle,
  type SettingsBundleItem,
} from './types';

export interface ExportSource {
  item: SettingsSchema;
  settings: Pick<PluginSettingsObject, 'jsonData' | 'secureKeys' | 'annotations'>;
}

/**
 * Picks the declared, transferable values out of each plugin's current settings. Nothing is copied wholesale:
 * whatever else the settings object holds, a secret included, cannot reach the bundle. What the object's manager
 * set (`managed-keys`, `managed-secrets`) stays behind too: the target stack's own manager sets those. The keys
 * left out that way are named in `omitted-keys`, so the import leaves the target's values of them alone. Plugins
 * with nothing configured are left out, so importing the file never clears a plugin the source never set up.
 */
export function buildSettingsBundle(sources: ExportSource[]): SettingsBundle {
  const items: SettingsBundleItem[] = [];
  for (const { item, settings } of sources) {
    const model = parseSettingsSchema(item);
    const provenance = readProvenance(settings.annotations);
    const stored = isObject(settings.jsonData) ? settings.jsonData : {};
    let jsonData: Values = {};
    const omitted = new Set<string>();
    for (const field of model.fields.filter(isTransferable)) {
      if (provenance?.managedKeys.has(field.path[0])) {
        omitted.add(field.path[0]);
        continue;
      }
      const value = getIn(stored, field.path);
      if (!isEmptyValue(value)) {
        jsonData = setIn(jsonData, field.path, cloneDeep(value));
      }
    }
    const secrets = model.fields
      .filter(
        (field) => field.secret && settings.secureKeys.includes(field.key) && !provenance?.managedSecrets.has(field.key)
      )
      .map((field) => field.key);
    if (Object.keys(jsonData).length === 0 && secrets.length === 0) {
      continue;
    }
    const annotations: Record<string, string> = {};
    if (secrets.length > 0) {
      annotations[REQUIRED_SECRETS_ANNOTATION] = JSON.stringify(secrets);
    }
    if (omitted.size > 0) {
      annotations[OMITTED_KEYS_ANNOTATION] = JSON.stringify([...omitted]);
    }
    items.push({
      apiVersion: `${item.spec.pluginId}/${SETTINGS_API_VERSION}`,
      kind: SETTINGS_KIND,
      metadata: {
        name: SETTINGS_OBJECT_NAME,
        ...(Object.keys(annotations).length > 0 ? { annotations } : {}),
      },
      spec: { jsonData },
    });
  }
  return { apiVersion: SETTINGS_LIST_API_VERSION, kind: SETTINGS_LIST_KIND, metadata: {}, items };
}

export function bundleFileName(host: string, now: Date): string {
  const safeHost = host.replace(/[^a-zA-Z0-9.-]+/g, '-') || 'grafana';
  return `grafana-settings-${safeHost}-${now.toISOString().slice(0, 10)}.json`;
}

function download(fileName: string, content: string) {
  // A JSON type made headless Chromium open the blob in the tab instead of saving it
  const url = URL.createObjectURL(new Blob([content], { type: 'application/octet-stream' }));
  const anchor = document.createElement('a');
  anchor.href = url;
  anchor.download = fileName;
  document.body.appendChild(anchor);
  anchor.click();
  anchor.remove();
  // Revoked right after the click, Chromium saves the file under a random name: it reads the URL after this task
  setTimeout(() => URL.revokeObjectURL(url), 0);
}

export interface ExportResult {
  bundle: SettingsBundle;
  /** Plugins whose current settings could not be read, left out of the file */
  unreadable: string[];
  /** Some settings were read through the legacy endpoint, which has no provenance: what a manager set is included */
  legacyRead: boolean;
}

/**
 * Reads every schema-declared plugin into a bundle. Throws when the schemas cannot be listed: an empty bundle would
 * look like a stack with nothing to copy.
 */
export async function readSettingsBundle(): Promise<ExportResult> {
  const { items, error } = await loadAllSettingsSchemas();
  if (error) {
    throw error;
  }
  const read = await Promise.allSettled(items.map((item) => getPluginSettingsObject(item.spec.pluginId)));
  const sources: ExportSource[] = [];
  const unreadable: string[] = [];
  read.forEach((result, index) => {
    if (result.status === 'fulfilled') {
      sources.push({ item: items[index], settings: result.value });
    } else {
      unreadable.push(items[index].spec.pluginId);
    }
  });
  return {
    bundle: buildSettingsBundle(sources),
    unreadable,
    legacyRead: read.some((result) => result.status === 'fulfilled' && result.value.source === 'legacy'),
  };
}

/** Saves the bundle through the browser. No server round trip beyond the reads. */
export async function exportSettingsBundle(): Promise<ExportResult> {
  const result = await readSettingsBundle();
  download(bundleFileName(window.location.hostname, new Date()), JSON.stringify(result.bundle, null, 2));
  return result;
}
