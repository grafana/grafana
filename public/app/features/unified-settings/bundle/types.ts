/**
 * "Copy config to another stack": the file that `Export settings` writes and `Import settings` reads. It carries
 * the values of schema-declared plugin settings and nothing else. Secrets are never in it, only the names of the
 * ones that were configured at the source, so that the importing admin knows what is left to enter.
 */

export const SETTINGS_BUNDLE_KIND = 'grafana.settings-bundle/v0alpha1';

export interface SettingsBundlePlugin {
  /** Plugin version at the source, informational */
  version?: string;
  /** Only keys the plugin's schema declares and that are not secret, read only, status or cloud managed */
  jsonData: Record<string, unknown>;
  /** Names of the secrets that were configured at the source. Names only, never values. */
  secrets?: string[];
}

export interface SettingsBundle {
  kind: typeof SETTINGS_BUNDLE_KIND;
  exportedAt: string;
  plugins: Record<string, SettingsBundlePlugin>;
}

export interface FieldChange {
  /** Dotted key inside `jsonData` */
  key: string;
  label: string;
  kind: 'added' | 'changed' | 'removed';
  before?: unknown;
  after?: unknown;
}

export type PluginImportStatus =
  /** The plugin has no settings schema here: skipped */
  | 'not-installed'
  /** Declared values already match */
  | 'unchanged'
  /** Has changes and passes validation; applied on the real run */
  | 'ready'
  /** The merged result does not validate: skipped */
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
  /** Keys in the file that the schema here does not let an import change */
  ignoredKeys: string[];
  /** Validation errors, a server rejection or a read failure; one line each */
  errors: string[];
  sourceVersion?: string;
  localVersion?: string;
}

export interface ImportReport {
  plugins: PluginImportReport[];
}
