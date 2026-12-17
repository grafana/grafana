import {
  type DataSourceInstanceListItem,
  type DataSourceInstanceSettings,
  type DataSourceJsonData,
  type DataSourcePluginMeta,
} from '@grafana/data';

import { type DataSourceListSnapshot } from '../types';

import { type DataSourceConnection, type DataSourceResource } from './types';

const GRAFANA_BUILT_IN_UID = 'grafana';
const GRAFANA_BUILT_IN_ID = -1;
const DEPRECATED_INTERNAL_ID_LABEL = 'grafana.app/deprecatedInternalID';

export interface MappedListSnapshot {
  snapshot: DataSourceListSnapshot;
  /** Plugin types of the connections that were dropped because no plugin meta matched. */
  droppedTypes: string[];
}

function isDefaultConnection(connection: DataSourceConnection): boolean {
  return connection.labels?.default === 'true';
}

/** The plugin type stored on a connection. `plugin` is omitted when empty, so derive it from the group. */
function getConnectionPluginType(connection: DataSourceConnection): string {
  return connection.plugin || connection.group.replace(/\.datasource\.grafana\.app$/, '');
}

/**
 * The metas list only the plugins installed for the namespace, so a connection whose type
 * resolves to no meta is an orphan: its plugin is not installed.
 */
function indexMetasByType(metas: DataSourcePluginMeta[]): Map<string, DataSourcePluginMeta> {
  const metaByType = new Map<string, DataSourcePluginMeta>();
  for (const meta of metas) {
    for (const alias of meta.aliasIDs ?? []) {
      metaByType.set(alias, meta);
    }
  }
  // Plugin ids win over aliases.
  for (const meta of metas) {
    metaByType.set(meta.id, meta);
  }
  return metaByType;
}

/**
 * The API group of each connection, by uid, from the canonical plugin id: `connection.group` is built
 * from the stored type, so an alias points at a group nobody serves. Orphans are left out.
 */
export function getDataSourceGroupsByUid(
  connections: DataSourceConnection[],
  metas: DataSourcePluginMeta[]
): Map<string, string> {
  const metaByType = indexMetasByType(metas);
  const groups = new Map<string, string>();
  for (const connection of connections) {
    const meta = metaByType.get(getConnectionPluginType(connection));
    if (meta) {
      // The server registers one group per plugin, under its canonical id.
      groups.set(connection.name, `${meta.id}.datasource.grafana.app`);
    }
  }
  return groups;
}

export interface DataSourceConnectionWithMeta {
  uid: string;
  name: string;
  /** The plugin id, so aliased types are normalized. The stored type when the plugin is not installed. */
  type: string;
  isDefault: boolean;
  /** Unset when the plugin is not installed. */
  meta?: DataSourcePluginMeta;
}

/**
 * Join connections with plugin metas the way `/api/datasources` lists them: a connection whose
 * plugin is not installed is kept, without a meta. {@link toListSnapshot} drops it.
 */
export function joinConnectionsWithMetas(
  connections: DataSourceConnection[],
  metas: DataSourcePluginMeta[]
): DataSourceConnectionWithMeta[] {
  const metaByType = indexMetasByType(metas);
  return connections.map((connection) => {
    const pluginType = getConnectionPluginType(connection);
    const meta = metaByType.get(pluginType);
    return {
      uid: connection.name,
      name: connection.title,
      type: meta?.id ?? pluginType,
      isDefault: isDefaultConnection(connection),
      meta,
    };
  });
}

/**
 * Join connections with plugin metas into a list snapshot, the way boot data builds its list:
 * - a connection whose plugin has no meta is dropped
 * - `type` is the plugin id, so aliased types are normalized
 * - built-in data sources are synthesized from the metas flagged `builtIn`
 * - the default is the connection labelled `default`, else `-- Grafana --`
 */
export function toListSnapshot(connections: DataSourceConnection[], metas: DataSourcePluginMeta[]): MappedListSnapshot {
  const items: DataSourceInstanceListItem[] = [];
  const droppedTypes: string[] = [];
  let defaultUid: string | undefined;

  for (const { uid, name, type, isDefault, meta } of joinConnectionsWithMetas(connections, metas)) {
    if (!meta) {
      droppedTypes.push(type);
      continue;
    }
    if (isDefault && defaultUid === undefined) {
      defaultUid = uid;
    }
    items.push({ uid, name, type, meta });
  }

  const settings: Record<string, DataSourceInstanceSettings> = {};
  const uidById: Record<string, string> = {};
  for (const meta of metas) {
    if (!meta.builtIn) {
      continue;
    }
    const builtIn = toBuiltInSettings(meta);
    items.push({ uid: builtIn.uid, name: builtIn.name, type: builtIn.type, meta });
    settings[builtIn.uid] = builtIn;
    if (builtIn.id) {
      uidById[String(builtIn.id)] = builtIn.uid;
    }
  }

  if (defaultUid === undefined && settings[GRAFANA_BUILT_IN_UID]) {
    defaultUid = GRAFANA_BUILT_IN_UID;
  }

  return { snapshot: { items, uidById, defaultUid, settings }, droppedTypes };
}

// Mirrors the built-in entries boot data adds: only -- Grafana -- has an id and a uid; the
// others get their name as uid, as the boot data cache does for entries without one.
function toBuiltInSettings(meta: DataSourcePluginMeta): DataSourceInstanceSettings {
  const isGrafana = meta.id === 'grafana';
  // Boot data built-ins carry no `access`, which the type requires; match boot data, not the type.
  // eslint-disable-next-line @typescript-eslint/consistent-type-assertions
  const settings = {
    uid: isGrafana ? GRAFANA_BUILT_IN_UID : meta.name,
    name: meta.name,
    type: 'datasource',
    meta,
    jsonData: {},
    readOnly: false,
    isDefault: false,
  } as DataSourceInstanceSettings;
  if (isGrafana) {
    settings.id = GRAFANA_BUILT_IN_ID;
  }
  return settings;
}

export interface MappedSettings {
  settings: DataSourceInstanceSettings;
  isDirectAccess: boolean;
}

/**
 * Map a per-uid resource to instance settings, matching what boot data sends:
 * the proxy URL instead of the upstream one, no credentials, and the same per-type tweaks.
 */
export function toInstanceSettings(
  resource: DataSourceResource,
  item: DataSourceInstanceListItem,
  connection: DataSourceConnection,
  apiVersion: string
): MappedSettings {
  // The settings load from whichever version the plugin's group prefers. These reads and the per-type
  // tweaks rely on every version keeping the core envelope; only jsonData is versioned by the plugin.
  const { spec, metadata } = resource;
  const uid = metadata.name;
  const access = spec.access === 'direct' ? 'direct' : 'proxy';
  const jsonData: DataSourceJsonData & Record<string, unknown> = structuredClone(spec.jsonData ?? {});

  const settings: DataSourceInstanceSettings = {
    uid,
    name: spec.title,
    type: item.type,
    apiVersion,
    meta: item.meta,
    isDefault: isDefaultConnection(connection),
    access,
    readOnly: spec.readOnly ?? false,
    jsonData,
    url: access === 'proxy' ? `/api/datasources/proxy/uid/${uid}` : spec.url,
  };

  const id = Number(metadata.labels?.[DEPRECATED_INTERNAL_ID_LABEL]);
  if (id) {
    settings.id = id;
  }
  // The MT APIs never expose credentials, so a direct-access data source gets no basic auth header,
  // username or password here, unlike in boot data.
  if (access === 'direct' && spec.withCredentials) {
    settings.withCredentials = true;
  }

  applyPerTypeTweaks(settings, jsonData, spec, getConnectionPluginType(connection));

  return { settings, isDirectAccess: access === 'direct' };
}

// Mirrors the per-type tweaks in getFSDataSources (pkg/api/bootdata.go). Boot data matches on the
// stored type, before alias normalization, so this does too.
function applyPerTypeTweaks(
  settings: DataSourceInstanceSettings,
  jsonData: Record<string, unknown>,
  spec: DataSourceResource['spec'],
  storedType: string
): void {
  switch (storedType) {
    case 'mssql':
    case 'mysql':
    case 'grafana-postgresql-datasource':
      if (jsonData.database == null || jsonData.database === '') {
        jsonData.database = spec.database ?? '';
      }
      break;
    case 'influxdb':
    case 'elasticsearch':
      // Boot data omits an empty database.
      if (spec.database) {
        settings.database = spec.database;
      }
      break;
    case 'prometheus':
    case 'grafana-amazonprometheus-datasource':
    case 'grafana-azureprometheus-datasource':
      jsonData.directUrl = spec.url ?? '';
      break;
  }
}
