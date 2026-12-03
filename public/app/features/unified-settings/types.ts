import { type IconName } from '@grafana/data';

/**
 * Contract between the three parts of unified settings. Keep this file small and stable:
 *
 *   plugin.json `settings` (app metas)  ->  hub (registry, nav, routes, overview)  ->  form renderers
 *   SettingsSchema kind (lazily)        ->  schema renderer and field search
 *
 * Vocabulary reference for plugin authors: ./README.md
 */

// ---------------------------------------------------------------------------------------------
// Wire format: plugins.grafana.app/v0alpha1 SettingsSchema. The object types are the generated ones, loaded
// through @grafana/runtime/internal (`loadSettingsSchema`, `loadAllSettingsSchemas`, `SettingsSchema`)
// ---------------------------------------------------------------------------------------------

/** A JSON Schema (OpenAPI 3.0 structural subset) node, with the closed `x-grafana-*` vocabulary. */
export type SettingsJsonSchema = Record<string, unknown>;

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

/** An App Platform object the core form renders from its kind's OpenAPI */
export interface SettingsResourceRef {
  group: string;
  version: string;
  resource: string;
  name: string;
  /** The object lives in the caller's namespace; cluster-scoped objects omit it */
  namespaced?: true;
}

/**
 * Presentation of a resource form. The data shape and validation stay with the kind's OpenAPI; this only changes how
 * fields are shown and may narrow their choices.
 */
export interface SettingsResourceUi {
  /**
   * Per top-level `spec` property: `title`, `description`, `examples`, `oneOf`/`enum` (narrowing only) and
   * `x-grafana-*` annotations, merged over the OpenAPI node
   */
  fields?: Record<string, SettingsJsonSchema>;
  /** Display order. When given, properties neither listed here nor in `fields` are not shown */
  order?: string[];
  /** Not shown; their stored values are left as they are */
  hidden?: string[];
}

export type SettingsDestinationSource =
  /** Rendered by the schema renderer from the plugin's SettingsSchema. */
  | { kind: 'schema' }
  /** The plugin's `addConfigPage` body, hosted in the shared layout. */
  | { kind: 'configPage'; configPageId: string }
  /** The plugin's own page. The side panel stays; the plugin owns the frame. */
  | { kind: 'link'; url: string }
  /** An App Platform object, rendered by the core resource form in the shared layout. */
  | ({ kind: 'resource'; ui?: SettingsResourceUi } & SettingsResourceRef);

export interface SettingsDestination {
  /** `${pluginId}/${pageId}`; unique */
  id: string;
  /** The owning plugin, or CORE_SETTINGS_OWNER for Grafana's own destinations */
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
}

/** Owner id of the destinations Grafana itself contributes; no plugin can be installed under it */
export const CORE_SETTINGS_OWNER = 'grafana';

/**
 * The organization's App Platform preferences. When listed it is Administration's "Default preferences": the nav
 * leads there instead of to the legacy page, which keeps only the organization name.
 */
export const ORG_PREFERENCES_DESTINATION_ID = `${CORE_SETTINGS_OWNER}/org-preferences`;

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
  tags?: string[];
  /** Where it lives, for linking: the hub URL of the owning destination plus `#fieldKey` */
  fieldKey: string;
}
