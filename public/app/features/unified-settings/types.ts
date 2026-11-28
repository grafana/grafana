import { type IconName } from '@grafana/data';

/**
 * Contract between the three parts of unified settings. Keep this file small and stable:
 *
 *   server list  ->  hub (registry, nav, routes, overview)  ->  schema renderer
 *
 * Vocabulary reference for plugin authors: ./README.md
 */

// ---------------------------------------------------------------------------------------------
// Wire format: GET /api/plugins/settings-schemas, GET /api/plugins/:id/settings-schema
// ---------------------------------------------------------------------------------------------

/** A JSON Schema (OpenAPI 3.0 structural subset) node, with the closed `x-grafana-*` vocabulary. */
export type SettingsJsonSchema = Record<string, unknown>;

export interface SettingsSecureValue {
  key: string;
  description?: string;
  required?: boolean;
}

/** What the nav and the overview need, small enough to fetch at every admin boot */
export interface SettingsSchemaSummary {
  pluginId: string;
  /** Plugin display name, from plugin.json */
  name: string;
  version?: string;
  /**
   * The root `x-grafana-settings` annotation verbatim, with the schema's own title and description added. Plugin
   * authors write it by hand, so it is untrusted: read it through the hub, which keeps only what is well formed
   * (see SettingsPlacement for the intended shape).
   */
  placement: Record<string, unknown>;
}

/** A plugin's complete schema, fetched when its page opens or when search needs every field */
export interface SettingsSchemaItem extends SettingsSchemaSummary {
  schema: {
    /** Schema of `jsonData`. Root may carry `x-grafana-settings` and `x-grafana-sections`. */
    spec: SettingsJsonSchema;
    secureValues?: SettingsSecureValue[];
  };
}

/** GET /api/plugins/settings-schemas (summaries), or with `?include=schema` (full items) */
export interface SettingsSchemaList<Item = SettingsSchemaSummary> {
  items: Item[];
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
  /** The plugin's display name when the source knows it; the hub falls back to the app's nav entry */
  pluginName?: string;
  pageId: string;
  title: string;
  description?: string;
  keywords?: string[];
  icon?: IconName;
  group: SettingsGroupId;
  /** Lower first within a group */
  weight?: number;
  source: SettingsDestinationSource;
  /** Own-plugin URL prefixes, besides the source url, that belong to the page */
  paths?: string[];
  /** Id of the plugin section the page is listed under, when the plugin declares sections */
  section?: string;
  /** Title of that section, for the nav and the overview */
  sectionTitle?: string;
  /** Pushed by Grafana Cloud for the whole plugin; shown as a badge */
  managedByCloud?: boolean;
}

/** A heading that groups a plugin's pages in the nav, for plugins with many (an assistant with 19 pages) */
export interface SettingsSectionPlacement {
  id: string;
  title: string;
}

/** A page the plugin owns and wants listed in the hub, next to or instead of the form. */
export interface SettingsPagePlacement {
  /** Unique within the plugin; becomes the destination id `${pluginId}/${id}` */
  id: string;
  /** One of the placement's `sections`; pages without one are listed before the sections */
  section?: string;
  /** RBAC action(s) the user needs to see the page; a list means any one of them. Without it the page is not listed */
  requires?: string | string[];
  /** Only list the page on Grafana Cloud (`cloud`) or only elsewhere (`onprem`) */
  env?: 'cloud' | 'onprem';
  title: string;
  description?: string;
  /** Path inside the plugin's own routes: `/a/<pluginId>...` or `/plugins/<pluginId>...` */
  url: string;
  /** Up to 5 more own-plugin URL prefixes that belong to the page, so the nav marks it on them too */
  paths?: string[];
  icon?: IconName;
  weight?: number;
  keywords?: string[];
}

/** Root annotation on `spec`: how a schema-declared plugin shows up in the hub. */
export interface SettingsPlacement {
  group?: SettingsGroupId;
  title?: string;
  description?: string;
  icon?: IconName;
  weight?: number;
  keywords?: string[];
  /** `false`: the plugin has no form to render, it only lists `pages` */
  form?: boolean;
  sections?: SettingsSectionPlacement[];
  pages?: SettingsPagePlacement[];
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
