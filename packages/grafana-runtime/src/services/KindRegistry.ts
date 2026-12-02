import { upperFirst } from 'lodash';

import { type IconName, type ThemeVizHue, type WithAccessControlMetadata } from '@grafana/data';

export interface KindLabelOptions {
  /**
   * Uppercases the first letter, as a title or a table cell shows the label. On by default; `false`
   * gives the label as it reads inside a sentence.
   */
  upperFirst?: boolean;
}

/**
 * Builds a kind's `getLabel` or `getPluralLabel` from the label as it reads inside a sentence:
 * `kindLabel(() => t('my-app.kinds.report', 'report'))`. A title uppercases only the first letter,
 * which is safe in every language. Lowercasing a title is not: German capitalizes every noun, so
 * "Ordner" would become the misspelled "ordner". `translate` runs on each read, so the label
 * translates at render, not when the kind is declared.
 */
export function kindLabel(translate: () => string): (options?: KindLabelOptions) => string {
  return ({ upperFirst: upper = true }: KindLabelOptions = {}) => (upper ? upperFirst(translate()) : translate());
}

/** What a caller knows about the object it wants to create. */
export interface KindCreateRouteOptions {
  /** The folder to create the object in. A kind whose create page takes no folder ignores it. */
  folderUid?: string;
  /**
   * What the current user may do in that folder, as the `access` subresource of the folders API
   * returns it: `general` names the root. With it the answer is for that folder, and without it for
   * any folder. A kind whose create page takes no folder ignores it.
   */
  folderAccess?: WithAccessControlMetadata;
}

/** How Grafana names, draws and links one kind of object. */
export interface KindInfo {
  /** API group the kind is named by, e.g. `dashboard.grafana.app`. */
  readonly group: string;
  /**
   * Set when no API serves `group` itself and each member serves a group inside it, such as
   * `{plugin}.datasource.grafana.app` for data sources.
   */
  readonly collectionGroup?: true;
  /** Kubernetes kind, e.g. `Dashboard`. */
  readonly kind: string;
  /** Plural resource name in API paths, e.g. `dashboards`. */
  readonly resource: string;
  /** Whether objects of this kind live in folders, carrying the folder annotation. */
  readonly folderScoped: boolean;
  /**
   * Translated name: "Dashboard", or "dashboard" as it reads inside a sentence with `upperFirst: false`.
   * Ask for the form you need instead of changing the case of a label. {@link kindLabel} builds one.
   */
  readonly getLabel: (options?: KindLabelOptions) => string;
  /** The plural of `getLabel`: "Dashboards". */
  readonly getPluralLabel: (options?: KindLabelOptions) => string;
  readonly icon: IconName;
  /**
   * Name of the visualization palette color for the kind's icon, e.g. `semi-dark-orange`.
   * `theme.visualization.getColorByName` resolves it. Absent when the kind has no color of its own.
   */
  readonly iconColor?: ThemeVizHue['shades'][number]['name'];
  /**
   * Builds the path of the page for one object from its `metadata.name`, without the app sub path.
   * `title` is the object's title where the caller knows it, for a kind whose paths carry one.
   * Absent when the kind has no page for a single object.
   */
  readonly getRoute?: (name: string, title?: string) => string;
  /**
   * Builds the path of the page that creates an object of this kind, without the app sub path.
   * Undefined when the current user cannot create one: Grafana does not serve the page, or the user
   * lacks the permission it asks for. A kind created in a folder checks the permission in the
   * folder whose `folderAccess` the caller passes, and in any folder without it. Absent when the
   * kind has no such page.
   */
  readonly getCreateRoute?: (options?: KindCreateRouteOptions) => string | undefined;
}

/** The key each of Grafana's own kinds has in {@link KindRegistry.coreKinds}. */
export type CoreKindKey =
  | 'folder'
  | 'dashboard'
  | 'notebook'
  | 'playlist'
  | 'librarypanel'
  | 'repository'
  | 'connection'
  | 'datasource';

/**
 * Grafana's description of the kinds it serves itself, with the lookups over it. A plugin reads it
 * through {@link getKindRegistry} to name, draw and link such a kind the way Grafana does.
 */
export interface KindRegistry {
  /** One row for each kind Grafana serves itself. */
  readonly coreKinds: Readonly<Record<CoreKindKey, KindInfo>>;
  /**
   * Whether `group` names this kind: its own group, or for a collection kind a group served inside
   * the collection, which is the group a single object carries.
   */
  readonly coversGroup: (kind: KindInfo, group: string) => boolean;
  /** The kind an object of this API group and Kubernetes kind belongs to, among core and app kinds. */
  readonly findKind: (group: string, kind: string) => KindInfo | undefined;
  /**
   * The kinds of app plugins, from their manifests and their modules. A kind that Grafana serves itself is never among
   * them.
   */
  readonly getAppKinds: () => KindInfo[];
  /**
   * Adds the kinds an app plugin serves. A kind that Grafana serves itself keeps its core row, and a kind from the
   * plugin's app manifest keeps its manifest row.
   */
  readonly addKinds: (kinds: KindInfo[]) => void;
}

let singletonInstance: KindRegistry | undefined;

/**
 * Used during startup by Grafana to set the KindRegistry so it is available
 * via {@link getKindRegistry} to the rest of the application.
 *
 * @internal
 */
export function setKindRegistry(instance: KindRegistry) {
  singletonInstance = instance;
}

/**
 * Used to retrieve the {@link KindRegistry}. Throws until Grafana has set it at startup.
 */
export function getKindRegistry(): KindRegistry {
  if (!singletonInstance) {
    throw new Error('KindRegistry is not set. Grafana sets it at startup; plugin tests mock getKindRegistry.');
  }
  return singletonInstance;
}
