import { type IconName } from '@grafana/data';

/**
 * Contract between the three parts of unified settings. Keep this file small and stable:
 *
 *   server list  ->  hub (registry, nav, routes, overview)  ->  schema renderer
 *
 * Vocabulary reference for plugin authors: ./README.md
 */

// ---------------------------------------------------------------------------------------------
// Wire format: GET /api/plugins/settings-schemas
// ---------------------------------------------------------------------------------------------

/** A JSON Schema (OpenAPI 3.0 structural subset) node, with the closed `x-grafana-*` vocabulary. */
export type SettingsJsonSchema = Record<string, unknown>;

export interface SettingsSecureValue {
  key: string;
  description?: string;
  required?: boolean;
}

export interface SettingsSchemaItem {
  pluginId: string;
  /** Plugin display name, from plugin.json */
  name: string;
  version?: string;
  schema: {
    /** Schema of `jsonData`. Root may carry `x-grafana-settings` and `x-grafana-sections`. */
    spec: SettingsJsonSchema;
    secureValues?: SettingsSecureValue[];
  };
}

export interface SettingsSchemaList {
  items: SettingsSchemaItem[];
}

// ---------------------------------------------------------------------------------------------
// Hub: destinations (what the section nav, overview and search list)
// ---------------------------------------------------------------------------------------------

/** Topic groups. Topics span plugins; they are not one group per plugin. Order is the nav order. */
export const SETTINGS_GROUPS = [
  { id: 'ai' },
  { id: 'observability' },
  { id: 'cost' },
  { id: 'incident' },
  { id: 'security' },
  { id: 'apps' },
] as const;

export type SettingsGroupId = (typeof SETTINGS_GROUPS)[number]['id'];

export type SettingsDestinationSource =
  /** Rendered by the schema renderer from the plugin's declared schema. */
  | { kind: 'schema' }
  /** The plugin's `addConfigPage` body, hosted in the shared layout. */
  | { kind: 'configPage'; configPageId: string }
  /** The plugin's own page. The side panel stays; the plugin owns the frame. */
  | { kind: 'link'; url: string };

export interface SettingsDestination {
  /** `${pluginId}/${pageId}`; unique */
  id: string;
  pluginId: string;
  pageId: string;
  title: string;
  description?: string;
  keywords?: string[];
  icon?: IconName;
  group: SettingsGroupId;
  /** Lower first within a group */
  weight?: number;
  source: SettingsDestinationSource;
  /** Pushed by Grafana Cloud for the whole plugin; shown as a badge */
  managedByCloud?: boolean;
}

/** Root annotation on `spec`: how a schema-declared plugin shows up in the hub. */
export interface SettingsPlacement {
  group?: SettingsGroupId;
  title?: string;
  description?: string;
  icon?: IconName;
  weight?: number;
  keywords?: string[];
}

export const SETTINGS_HUB_ROOT = '/admin/plugin-settings';

export function settingsHubUrl(pluginId: string, pageId?: string): string {
  return pageId ? `${SETTINGS_HUB_ROOT}/${pluginId}/${pageId}` : `${SETTINGS_HUB_ROOT}/${pluginId}`;
}

// ---------------------------------------------------------------------------------------------
// Renderer: search entries (the overview indexes fields without rendering them)
// ---------------------------------------------------------------------------------------------

export interface SettingsSearchEntry {
  pluginId: string;
  /** Field label, or the section title for a section entry */
  label: string;
  description?: string;
  sectionTitle?: string;
  keywords?: string[];
  /** Where it lives, for linking: the hub URL of the owning destination plus `#fieldKey` */
  fieldKey: string;
}
