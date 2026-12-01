import { API_GROUP as DASHBOARD_API_GROUP } from '@grafana/api-clients/rtkq/dashboard/v0alpha1';
import { API_GROUP as FOLDER_API_GROUP } from '@grafana/api-clients/rtkq/folder/v1beta1';
import { API_GROUP as PLAYLIST_API_GROUP } from '@grafana/api-clients/rtkq/playlist/v1';
import { API_GROUP as PROVISIONING_API_GROUP } from '@grafana/api-clients/rtkq/provisioning/v0alpha1';
import { t } from '@grafana/i18n';
import { type CoreKindKey, type KindInfo, kindLabel, type KindRegistry } from '@grafana/runtime/unstable';
import { NOTEBOOKS_BASE_URL } from 'app/features/notebook/urls';
import { CONNECTIONS_URL, PROVISIONING_URL } from 'app/features/provisioning/constants';

// Every page path is built here, so the object name is encoded in one place
function page(base: string, suffix = '') {
  return (name: string) => `${base}/${encodeURIComponent(name)}${suffix}`;
}

/**
 * `searchKind` stays out of the `KindInfo` plugins get: only app code turns search hits into these
 * strings, so a plugin never holds one to look up.
 */
interface CoreKindInfo extends KindInfo {
  /** The kind string dashboard search rows carry. That index holds only dashboards and folders. */
  readonly searchKind?: 'dashboard' | 'folder';
}

/**
 * Kinds Grafana serves itself, each described once: what it is called, which icon it gets and where
 * its pages are, so that every list of mixed kinds shows a kind the same way. A feature that needs to
 * know more about a kind, such as how to list it, spreads the kind's row into an entry of its own.
 */
export const CORE_KINDS = {
  folder: {
    group: FOLDER_API_GROUP,
    kind: 'Folder',
    resource: 'folders',
    searchKind: 'folder',
    folderScoped: true,
    getLabel: kindLabel(() => t('core-kinds.folder.label', 'folder')),
    getPluralLabel: kindLabel(() => t('core-kinds.folder.label-plural', 'folders')),
    icon: 'folder',
    iconColor: 'semi-dark-blue',
    getRoute: page('/dashboards/f'),
  },
  dashboard: {
    group: DASHBOARD_API_GROUP,
    kind: 'Dashboard',
    resource: 'dashboards',
    searchKind: 'dashboard',
    folderScoped: true,
    getLabel: kindLabel(() => t('core-kinds.dashboard.label', 'dashboard')),
    getPluralLabel: kindLabel(() => t('core-kinds.dashboard.label-plural', 'dashboards')),
    icon: 'apps',
    iconColor: 'semi-dark-orange',
    getRoute: page('/d'),
  },
  notebook: {
    // Also served from the dashboards group, under its own plural
    group: DASHBOARD_API_GROUP,
    kind: 'Notebook',
    resource: 'notebooks',
    // The kind manifest scopes notebooks to folders, but storage refuses the folder annotation until
    // notebooks get folder permissions. Flip this together with `notebookStorageOpts` on the backend.
    folderScoped: false,
    getLabel: kindLabel(() => t('core-kinds.notebook.label', 'notebook')),
    getPluralLabel: kindLabel(() => t('core-kinds.notebook.label-plural', 'notebooks')),
    icon: 'gf-notebook',
    iconColor: 'semi-dark-purple',
    getRoute: page(NOTEBOOKS_BASE_URL),
  },
  playlist: {
    group: PLAYLIST_API_GROUP,
    kind: 'Playlist',
    resource: 'playlists',
    folderScoped: false,
    getLabel: kindLabel(() => t('core-kinds.playlist.label', 'playlist')),
    getPluralLabel: kindLabel(() => t('core-kinds.playlist.label-plural', 'playlists')),
    icon: 'presentation-play',
    iconColor: 'semi-dark-yellow',
    // The edit page, not /playlists/play, which starts the fullscreen slideshow at once
    getRoute: page('/playlists/edit'),
  },
  // No `getRoute`: a library panel has no page of its own, only its row on the collection page
  librarypanel: {
    // Served from the dashboards group, under its own plural
    group: DASHBOARD_API_GROUP,
    kind: 'LibraryPanel',
    resource: 'librarypanels',
    // In folders, although the dashboard browser lists them only on each folder's own tab
    folderScoped: true,
    getLabel: kindLabel(() => t('core-kinds.librarypanel.label', 'library panel')),
    getPluralLabel: kindLabel(() => t('core-kinds.librarypanel.label-plural', 'library panels')),
    icon: 'library-panel',
  },
  repository: {
    group: PROVISIONING_API_GROUP,
    kind: 'Repository',
    resource: 'repositories',
    folderScoped: false,
    getLabel: kindLabel(() => t('core-kinds.repository.label', 'repository')),
    getPluralLabel: kindLabel(() => t('core-kinds.repository.label-plural', 'repositories')),
    icon: 'code-branch',
    getRoute: page(PROVISIONING_URL),
  },
  connection: {
    group: PROVISIONING_API_GROUP,
    kind: 'Connection',
    resource: 'connections',
    folderScoped: false,
    getLabel: kindLabel(() => t('core-kinds.connection.label', 'connection')),
    getPluralLabel: kindLabel(() => t('core-kinds.connection.label-plural', 'connections')),
    icon: 'plug',
    getRoute: page(CONNECTIONS_URL, '/edit'),
  },
  datasource: {
    // No API serves this group. Each plugin has its own, like `prometheus.datasource.grafana.app`.
    // The backend still names the kind by this shared ending, so `group` holds it and
    // `collectionGroup` makes it match every plugin's group.
    group: 'datasource.grafana.app',
    collectionGroup: true,
    kind: 'DataSource',
    resource: 'datasources',
    folderScoped: false,
    getLabel: kindLabel(() => t('core-kinds.datasource.label', 'data source')),
    getPluralLabel: kindLabel(() => t('core-kinds.datasource.label-plural', 'data sources')),
    icon: 'database',
    getRoute: page('/connections/datasources/edit'),
  },
} as const satisfies Record<CoreKindKey, CoreKindInfo>;

const kinds: CoreKindInfo[] = Object.values(CORE_KINDS);
const appKinds = new Map<string, KindInfo>();
const manifestKindKeys = new Set<string>();
const appKindListeners = new Set<() => void>();

/**
 * Whether `group` names this kind: its own group, or for a collection kind a group served inside the
 * collection, which is the group a single object carries.
 */
export function coversGroup(kind: KindInfo, group: string): boolean {
  return kind.group === group || (kind.collectionGroup === true && group.endsWith(`.${kind.group}`));
}

/** Every kind: the ones Grafana serves itself, then the app kinds. */
export function getKinds(): KindInfo[] {
  return [...kinds, ...appKinds.values()];
}

/**
 * The kind an object of this API group and Kubernetes kind belongs to, among core and app kinds. Undefined when
 * either is missing.
 */
export function findKind(group?: string, kind?: string): KindInfo | undefined {
  if (!group || !kind) {
    return undefined;
  }
  return getKinds().find((row) => row.kind === kind && coversGroup(row, group));
}

/**
 * The kind an object of this API group and plural resource name belongs to, among core and app kinds. Undefined
 * when either is missing.
 */
export function findKindByResource(group?: string, resource?: string): KindInfo | undefined {
  if (!group || !resource) {
    return undefined;
  }
  return getKinds().find((row) => row.resource === resource && coversGroup(row, group));
}

export function isSameKind(a: Pick<KindInfo, 'group' | 'kind'>, b: Pick<KindInfo, 'group' | 'kind'>): boolean {
  return a.group === b.group && a.kind === b.kind;
}

/** The kinds of app plugins, from their manifests and their modules. */
export function getAppKinds(): KindInfo[] {
  return [...appKinds.values()];
}

/**
 * Adds the kinds an app plugin serves. A kind that Grafana serves itself keeps its core row, and a kind from an app
 * manifest keeps its manifest row.
 */
export function addKinds(added: KindInfo[]) {
  setAppKinds(added.filter((kind) => !manifestKindKeys.has(appKindKey(kind))));
}

/** Adds the kinds of the app manifests. Each replaces the row a plugin added for the same group and kind. */
export function addManifestKinds(added: KindInfo[]) {
  added.forEach((kind) => manifestKindKeys.add(appKindKey(kind)));
  setAppKinds(added);
}

export function appKindKey({ group, kind }: Pick<KindInfo, 'group' | 'kind'>): string {
  return `${group}/${kind}`;
}

function setAppKinds(added: KindInfo[]) {
  let changed = false;
  for (const kind of added) {
    if (!kinds.some((row) => row.kind === kind.kind && coversGroup(row, kind.group))) {
      appKinds.set(appKindKey(kind), kind);
      changed = true;
    }
  }
  if (changed) {
    appKindListeners.forEach((listener) => listener());
  }
}

/**
 * Calls `listener` each time app kinds are added, and returns the function that stops it. They come from the app
 * manifests, loaded at startup, and from a plugin's module when it loads. Both can be after a view that lists kinds
 * first rendered.
 */
export function subscribeToAppKinds(listener: () => void): () => void {
  appKindListeners.add(listener);
  return () => {
    appKindListeners.delete(listener);
  };
}

/** The kind behind a dashboard search row's kind string; undefined for rows such as panels. */
export function findKindBySearchKind(searchKind: string): KindInfo | undefined {
  return kinds.find((row) => row.searchKind === searchKind);
}

/** This table and its lookups as the `KindRegistry` that `@grafana/runtime` defines for plugins. */
export const kindRegistry: KindRegistry = { coreKinds: CORE_KINDS, coversGroup, findKind, getAppKinds, addKinds };
