import { cloneDeep } from 'lodash';

import { type PluginMeta } from '@grafana/data';
import { getPluginSettings } from '@grafana/runtime';

import { loadAllSettingsSchemas } from '../hub/api';
import { parseSettingsSchema } from '../schema';
import { getIn, isEmptyValue, isObject, setIn, type Values } from '../schema/paths';
import { type SettingsSchemaItem } from '../types';

import { isTransferable } from './transfer';
import { SETTINGS_BUNDLE_KIND, type SettingsBundle } from './types';

export interface ExportSource {
  item: SettingsSchemaItem;
  settings: Pick<PluginMeta, 'jsonData' | 'secureJsonFields'>;
}

/**
 * Picks the declared, transferable values out of each plugin's current settings. Nothing is copied wholesale:
 * whatever else the settings payload holds, a secret included, cannot reach the bundle. Plugins with nothing
 * configured are left out, so importing the file never clears a plugin the source never set up.
 */
export function buildSettingsBundle(sources: ExportSource[], now: Date): SettingsBundle {
  const bundle: SettingsBundle = { kind: SETTINGS_BUNDLE_KIND, exportedAt: now.toISOString(), plugins: {} };
  for (const { item, settings } of sources) {
    const model = parseSettingsSchema(item);
    const stored = isObject(settings.jsonData) ? settings.jsonData : {};
    let jsonData: Values = {};
    for (const field of model.fields.filter(isTransferable)) {
      const value = getIn(stored, field.path);
      if (!isEmptyValue(value)) {
        jsonData = setIn(jsonData, field.path, cloneDeep(value));
      }
    }
    const secrets = model.fields
      .filter((field) => field.secret && settings.secureJsonFields?.[field.key])
      .map((field) => field.key);
    if (Object.keys(jsonData).length === 0 && secrets.length === 0) {
      continue;
    }
    bundle.plugins[item.pluginId] = {
      ...(item.version ? { version: item.version } : {}),
      jsonData,
      ...(secrets.length > 0 ? { secrets } : {}),
    };
  }
  return bundle;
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
  URL.revokeObjectURL(url);
}

export interface ExportResult {
  bundle: SettingsBundle;
  /** Plugins whose current settings could not be read, left out of the file */
  unreadable: string[];
}

/** Reads every schema-declared plugin, then saves the bundle through the browser. No server round trip beyond the reads. */
export async function exportSettingsBundle(): Promise<ExportResult> {
  const items = await loadAllSettingsSchemas();
  const read = await Promise.allSettled(items.map((item) => getPluginSettings(item.pluginId)));
  const sources: ExportSource[] = [];
  const unreadable: string[] = [];
  read.forEach((result, index) => {
    if (result.status === 'fulfilled') {
      sources.push({ item: items[index], settings: result.value });
    } else {
      unreadable.push(items[index].pluginId);
    }
  });
  const now = new Date();
  const bundle = buildSettingsBundle(sources, now);
  download(bundleFileName(window.location.hostname, now), JSON.stringify(bundle, null, 2));
  return { bundle, unreadable };
}
