/**
 * "Copy config to another stack": the file that `Export settings` writes and `Import settings` reads. It is a
 * Kubernetes `List` of plugin `Settings` objects, so it reads like what the settings API serves. It carries the
 * values of schema-declared plugin settings and nothing else. Secrets are never in it, only the names of the ones
 * that were configured at the source, so that the importing admin knows what is left to enter.
 */

import { SETTINGS_HUB_ROOT } from '../types';

export const SETTINGS_LIST_API_VERSION = 'v1';
export const SETTINGS_LIST_KIND = 'List';
export const SETTINGS_KIND = 'Settings';
export const SETTINGS_API_VERSION = 'v0alpha1';
/** The per-plugin settings API has exactly one object */
export const SETTINGS_OBJECT_NAME = 'instance';
/** JSON array of the secret keys that were configured at the source */
export const REQUIRED_SECRETS_ANNOTATION = 'settings.grafana.app/required-secrets';
/**
 * JSON array of the top-level `jsonData` keys the source's manager set, which the file leaves out. An import keeps
 * the target's values of those keys as they are, instead of reading their absence as "clear it".
 */
export const OMITTED_KEYS_ANNOTATION = 'settings.grafana.app/omitted-keys';

/** The page of the old stack that sends its bundle to the Copy dialog of the new one */
export const SEND_PAGE_PATH = `${SETTINGS_HUB_ROOT}/send`;
/** `type` of the message that carries the bundle from the send page */
export const BUNDLE_MESSAGE_TYPE = 'grafana-settings-bundle';

export interface SettingsBundleItem {
  /** `<pluginId>/v0alpha1` */
  apiVersion: string;
  kind: typeof SETTINGS_KIND;
  metadata: { name: typeof SETTINGS_OBJECT_NAME; annotations?: Record<string, string> };
  spec: {
    /** Only keys the plugin's schema declares that are not secret, read only, status or set by the object's manager */
    jsonData: Record<string, unknown>;
  };
}

export interface SettingsBundle {
  apiVersion: typeof SETTINGS_LIST_API_VERSION;
  kind: typeof SETTINGS_LIST_KIND;
  metadata: Record<string, never>;
  items: SettingsBundleItem[];
}

/** One item of a file that passed the shape checks */
export interface SettingsBundlePlugin {
  pluginId: string;
  jsonData: Record<string, unknown>;
  /** Names of the secrets that were configured at the source. Names only, never values. */
  secrets: string[];
  /** Top-level keys the file leaves out on purpose; never planned as removed */
  omittedKeys: string[];
}

export interface ParsedSettingsBundle {
  plugins: SettingsBundlePlugin[];
}

export interface FieldChange {
  /** Dotted key inside `jsonData` */
  key: string;
  label: string;
  kind: 'added' | 'changed' | 'removed';
  before?: unknown;
  after?: unknown;
  /** The field is managed here but editable: the import takes it over from this manager */
  takesOverFrom?: string;
  /** The tags search shows for the field: the plugin's name, then the schema's `x-grafana-tags` */
  tags: string[];
}

export type PluginImportStatus =
  /** The plugin has no settings schema here: skipped */
  | 'not-installed'
  /** Declared values already match */
  | 'unchanged'
  /** Has changes and passes validation; applied on the real run */
  | 'ready'
  /** The merged result does not validate here or on the server's dry run: skipped */
  | 'invalid'
  /** The current settings could not be read: skipped */
  | 'load-failed'
  | 'applied'
  | 'failed';

export interface PluginImportReport {
  pluginId: string;
  /** Plugin display name, the plugin id when it is not installed here */
  title: string;
  status: PluginImportStatus;
  changes: FieldChange[];
  /** Secrets configured at the source and not configured here */
  secretsToEnter: string[];
  /** Required here and not set. Only a copy lists them, to ask for them; a file import fails the plugin instead */
  missingSecrets: string[];
  /** Keys in the file that the schema here does not let an import change */
  ignoredKeys: string[];
  /** Keys in the file that this stack's manager sets and locks here: left as they are, not an error */
  managedHere: string[];
  /** Validation errors, a server rejection or a read failure; one line each */
  errors: string[];
  /** The server validated the changes in a dry run; false where plugin settings cannot dry run */
  serverChecked: boolean;
  /** Titles of the fields named in the report, by key; keys without a field here are shown as they are */
  fieldTitles: Record<string, string>;
}

export interface ImportReport {
  plugins: PluginImportReport[];
  /** The settings schemas could not be read, so nothing could be compared */
  loadError?: string;
}
