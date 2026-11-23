import { isString } from 'lodash';
import { lastValueFrom } from 'rxjs';

import { type DataSourceSettings, type DataSourceJsonData } from '@grafana/data';
import { config, getDataSourceInstanceList, isFetchError } from '@grafana/runtime';
import {
  type DataSourceConnectionWithMeta,
  FlagKeys,
  getDataSourceConnections,
  getFeatureFlagClient,
  isMTDataSourceFillEnabled,
} from '@grafana/runtime/internal';
import { getBackendSrv } from 'app/core/services/backend_srv';
import { accessControlQueryParam } from 'app/core/utils/accessControl';
import { getMessageFromError } from 'app/core/utils/errors';
import icnDatasourceSvg from 'img/icn-datasource.svg';

import { DeprecatedInternalId } from '../apiserver/types';

import { resolveDataSourceAPI } from './apiVersion';
import { DataSourcePluginNotInstalledError } from './errors';

export const getDataSources = async (): Promise<DataSourceSettings[]> => {
  if (isMTDataSourceFillEnabled()) {
    const connections = await getDataSourceConnections();
    return connections.map(toListDataSourceSettings);
  }
  return await getBackendSrv().get('/api/datasources');
};

// The version saves used before they asked discovery, so it stands in when discovery can't answer.
const LEGACY_DATASOURCE_API_VERSION = 'v0alpha1';

// A connection has no URL, so the list shows none.
function toListDataSourceSettings(connection: DataSourceConnectionWithMeta): DataSourceSettings {
  const { uid, name, type, isDefault, meta } = connection;
  return {
    id: 0,
    uid,
    orgId: 0,
    name,
    type,
    typeName: meta?.name ?? type,
    typeLogoUrl: meta?.info?.logos?.small ?? icnDatasourceSvg,
    access: '',
    url: '',
    user: '',
    database: '',
    basicAuth: false,
    basicAuthUser: '',
    isDefault,
    jsonData: {},
    secureJsonFields: {},
    readOnly: false,
    withCredentials: false,
  };
}

const getApiGroupNotFoundError = (uid: string) => new Error(`Could not find data source group with uid: "${uid}"`);

// The cache drops data sources whose plugin is not installed. Only the MT plugin metas list every
// installed plugin; the boot data ones cover only the plugins of data sources the user can query.
async function getDataSourceLoadError(uid: string): Promise<Error> {
  if (!getFeatureFlagClient().getBooleanValue(FlagKeys.PluginsUseMTPlugins, false)) {
    return getApiGroupNotFoundError(uid);
  }
  const connection = await getDataSourceConnections().then(
    (connections) => connections.find((c) => c.uid === uid),
    () => undefined
  );
  if (connection && !connection.meta) {
    return new DataSourcePluginNotInstalledError({ uid, name: connection.name, pluginType: connection.type });
  }
  return getApiGroupNotFoundError(uid);
}

// From pkg/storage/unified/apistore/secure.go
const LEGACY_DATASOURCE_SECURE_VALUE_NAME_PREFIX = 'lds-sv-';

export interface K8sMetadata {
  namespace: string;
  name: string; // Equivalent to legacy UID
  generateName?: string; // only valid for create
  uid?: string; // do not confuse this with legacy UID
  resourceVersion: string;
  generation?: number; // increments when the spec changes
  creationTimestamp?: string;
  labels: { [key: string]: string };
  annotations: { [key: string]: string };
}

export interface DatasourceInstanceK8sSpec {
  access: string;
  // Omitted by the apiserver when empty (`json:"jsonData,omitzero"`), so it is not
  // guaranteed to be present on responses.
  jsonData?: DataSourceJsonData;
  title: string;
  url: string;
  user: string;
  database: string;
  basicAuth: boolean;
  basicAuthUser: string;
  isDefault?: boolean;
  readOnly?: boolean;
}

interface DatasourceAccessK8s {
  kind: string;
  apiVersion: string;
  Permissions: Record<string, boolean>;
}

export interface DataSourceSettingsK8s {
  kind: string;
  apiVersion: string;
  metadata: Partial<K8sMetadata>;
  spec: DatasourceInstanceK8sSpec;
  secure?: Record<string, Record<string, string>>;
}

const getDataSourceK8sGroup = async (uid: string): Promise<string> => {
  const instances = await getDataSourceInstanceList({ all: true });
  for (const ds of instances) {
    // Built-in data sources (-- Grafana --, -- Mixed --, -- Dashboard --) have no k8s group.
    if (ds.name.startsWith('--')) {
      continue;
    }
    if (ds.uid === uid) {
      return ds.type + '.datasource.grafana.app';
    }
  }
  return '';
};

const convertLegacyDatasourceSettingsPartialToK8sDatasourceSettings = (
  dsSettings: Partial<DataSourceSettings>,
  version: string
): Partial<DataSourceSettingsK8s> => {
  let k8sSpec: DatasourceInstanceK8sSpec = {
    access: dsSettings.access ? dsSettings.access : '',
    jsonData: dsSettings.jsonData ? dsSettings.jsonData : {},
    title: dsSettings.name ? dsSettings.name : '',
    url: dsSettings.url ? dsSettings.url : '',
    basicAuth: dsSettings.basicAuth ? dsSettings.basicAuth : false,
    basicAuthUser: dsSettings.basicAuthUser ? dsSettings.basicAuthUser : '',
    user: dsSettings.user ? dsSettings.user : '',
    database: dsSettings.database ? dsSettings.database : '',
  };
  const dsK8sSettings: Partial<DataSourceSettingsK8s> = {
    spec: k8sSpec,
    apiVersion: dsSettings.type + '.datasource.grafana.app/' + version,
  };
  if (dsSettings.isDefault) {
    dsK8sSettings.metadata = { labels: { default: 'true' } };
  }
  return dsK8sSettings;
};

export const convertLegacyDatasourceSettingsToK8sDatasourceSettings = (
  dsSettings: DataSourceSettings,
  namespace: string,
  apiVersion: string
): DataSourceSettingsK8s => {
  let k8sMetadata: K8sMetadata = {
    name: dsSettings.uid,
    namespace: namespace,
    resourceVersion: dsSettings.version ? dsSettings.version.toString() : '',
    labels: { 'grafana.app/deprecatedInternalID': dsSettings.id.toString() },
    annotations: {},
  };
  if (dsSettings.isDefault) {
    k8sMetadata.labels['default'] = 'true';
  }
  let k8sSpec: DatasourceInstanceK8sSpec = {
    access: dsSettings.access,
    jsonData: dsSettings.jsonData ?? {},
    title: dsSettings.name,
    url: dsSettings.url,
    basicAuth: dsSettings.basicAuth,
    basicAuthUser: dsSettings.basicAuthUser,
    readOnly: dsSettings.readOnly,
    user: dsSettings.user ? dsSettings.user : '',
    database: dsSettings.database ? dsSettings.database : '',
  };
  let dsK8sSettings: DataSourceSettingsK8s = {
    kind: 'DataSource',
    metadata: k8sMetadata,
    spec: k8sSpec,
    apiVersion,
  };
  return dsK8sSettings;
};

function isRecordOfString(value: unknown): value is Record<string, string> {
  if (value === null) {
    return false;
  }
  if (typeof value !== 'object' || Array.isArray(value)) {
    return false;
  }
  return true;
}

export const convertK8sDatasourceSettingsToLegacyDatasourceSettings = (
  dsK8sSettings: DataSourceSettingsK8s
): DataSourceSettings => {
  // TODO: remove this once we figure out what code is using the deprecated
  // id field.
  let id = parseInt(dsK8sSettings.metadata.labels?.[DeprecatedInternalId] || '', 10);
  let version = 0;
  if (dsK8sSettings.metadata.resourceVersion) {
    version = parseInt(dsK8sSettings.metadata.resourceVersion, 10);
  }
  let dsSettings: DataSourceSettings = {
    id: id,
    uid: dsK8sSettings.metadata.name!,
    orgId: 1,
    name: dsK8sSettings.spec.title,
    typeLogoUrl: '',
    type: dsK8sSettings.apiVersion.replace(/\.datasource\.grafana\.app\/[a-z0-9]+$/, ''),
    version: version,
    typeName: '',
    access: dsK8sSettings.spec.access,
    url: dsK8sSettings.spec.url,
    user: dsK8sSettings.spec.user,
    database: dsK8sSettings.spec.database,
    basicAuth: dsK8sSettings.spec.basicAuth,
    basicAuthUser: dsK8sSettings.spec.basicAuthUser,
    isDefault: dsK8sSettings.spec.isDefault === true || dsK8sSettings.metadata.labels?.default === 'true',
    // DataSourceSettings.jsonData is non-optional and consumers (e.g. the
    // grafana/datasources/config extension point) dereference it without guarding.
    jsonData: dsK8sSettings.spec.jsonData ?? {},
    secureJsonFields: {},
    readOnly: dsK8sSettings.spec.readOnly ? dsK8sSettings.spec.readOnly : false,
    withCredentials: false,
  };
  if (dsK8sSettings.secure) {
    for (let k of Object.keys(dsK8sSettings.secure)) {
      dsSettings.secureJsonFields[k] = true;
    }
  }
  return dsSettings;
};

const getSecretDigest = (fieldName: string): Promise<ArrayBuffer> => {
  return crypto.subtle.digest('SHA-256', new TextEncoder().encode(fieldName));
};

// This function produces the same is based on datasources.GetLegacySecureValueName in
// grafana/pkg/registry/apis/datasource/converter.go
const getSecretName = async (datasourceUid: string, fieldName: string): Promise<string> => {
  const fieldAndUid = datasourceUid + '|' + fieldName;
  const digestBuffer = await getSecretDigest(fieldAndUid).then((value) => {
    return value;
  });
  const hashArray = Array.from(new Uint8Array(digestBuffer));
  const hexString = hashArray.map((b) => b.toString(16).padStart(2, '0')).join('');
  return `${LEGACY_DATASOURCE_SECURE_VALUE_NAME_PREFIX}${hexString}`;
};

// The server message alone (e.g. "the server could not find the requested resource") doesn't say
// which request failed, so the error is rethrown with that context.
const fetchK8sResource = async <T>(url: string, failureMessage: string): Promise<T> => {
  try {
    const response = await lastValueFrom(getBackendSrv().fetch<T>({ method: 'GET', url, showErrorAlert: false }));
    return response.data;
  } catch (err) {
    const reason = isFetchError(err) ? err.data?.message || err.statusText : getMessageFromError(err);
    throw new Error(reason ? `${failureMessage}: ${reason}` : failureMessage);
  }
};

const getDataSourceFromK8sAPI = async (k8sName: string, namespace: string) => {
  // TODO: read this from backend.
  let k8sVersion = 'v0alpha1';
  let k8sGroup = await getDataSourceK8sGroup(k8sName);
  if (k8sGroup === '') {
    throw await getDataSourceLoadError(k8sName);
  }

  const url = `/apis/${k8sGroup}/${k8sVersion}/namespaces/${namespace}/datasources/${k8sName}`;
  const resource = await fetchK8sResource<DataSourceSettingsK8s>(url, `Could not load data source "${k8sName}"`);
  const dsSettings = convertK8sDatasourceSettingsToLegacyDatasourceSettings(resource);
  const access = await fetchK8sResource<DatasourceAccessK8s>(
    `${url}/access`,
    `Could not load access information for data source "${k8sName}"`
  );
  dsSettings.accessControl = access.Permissions;
  return dsSettings;
};

export const getDataSourceByUid = async (uid: string) => {
  if (getFeatureFlagClient().getBooleanValue(FlagKeys.DatasourcesConfigUiUseNewDatasourceCRUDAPIs, false)) {
    return getDataSourceFromK8sAPI(uid, config.namespace);
  }

  const response = await lastValueFrom(
    getBackendSrv().fetch<DataSourceSettings>({
      method: 'GET',
      url: `/api/datasources/uid/${uid}`,
      params: accessControlQueryParam(),
      showErrorAlert: false,
    })
  );

  if (response.ok) {
    return response.data;
  }

  throw Error(`Could not find data source by UID: "${uid}"`);
};

export const createDataSourceWithK8sAPI = async (dataSource: Partial<DataSourceSettings>) => {
  let k8sVersion = 'v0alpha1';
  let dsK8sSettings = convertLegacyDatasourceSettingsPartialToK8sDatasourceSettings(dataSource, k8sVersion);
  if (dataSource.secureJsonData) {
    dsK8sSettings.secure = {};
    for (let [k, v] of Object.entries(dataSource.secureJsonData)) {
      if (v !== '' && isString(v)) {
        dsK8sSettings.secure[k] = { create: v };
      }
    }
  }

  // K8s apis require an explicit name, or request to generate the name for POST
  if (!(dsK8sSettings.metadata?.name || dsK8sSettings.metadata?.generateName)) {
    dsK8sSettings.metadata = { ...dsK8sSettings.metadata, generateName: 'g' }; // prefix for server generated unique name
  }
  return getBackendSrv().post(
    `/apis/${dsK8sSettings.apiVersion}/namespaces/${config.namespace}/datasources`,
    dsK8sSettings
  );
};

export const createDataSource = (dataSource: Partial<DataSourceSettings>) =>
  getBackendSrv().post('/api/datasources', dataSource);

export const getDataSourcePlugins = () => getBackendSrv().get('/api/plugins', { enabled: 1, type: 'datasource' });

export const updateDataSource = async (dataSource: DataSourceSettings) => {
  if (getFeatureFlagClient().getBooleanValue(FlagKeys.DatasourcesConfigUiUseNewDatasourceCRUDAPIs, false)) {
    const { group, preferredVersion = LEGACY_DATASOURCE_API_VERSION } = await resolveDataSourceAPI(dataSource.type);
    let dsK8sSettings = convertLegacyDatasourceSettingsToK8sDatasourceSettings(
      dataSource,
      config.namespace,
      `${group}/${preferredVersion}`
    );

    if (dataSource.secureJsonData) {
      dsK8sSettings.secure = {};
      for (let [k, v] of Object.entries(dataSource.secureJsonData)) {
        if (v === '') {
          let value = {
            remove: true,
            name: await getSecretName(dataSource.uid, k).then((value) => {
              return value;
            }),
          };
          if (isRecordOfString(value)) {
            dsK8sSettings.secure[k] = value;
          }
        } else {
          let value = {
            create: v,
            name: await getSecretName(dataSource.uid, k).then((value) => {
              return value;
            }),
          };
          if (isRecordOfString(value)) {
            dsK8sSettings.secure[k] = value;
          }
        }
      }
    }
    return convertK8sDatasourceSettingsToLegacyDatasourceSettings(
      await getBackendSrv().put<DataSourceSettingsK8s>(
        `/apis/${dsK8sSettings.apiVersion}/namespaces/${config.namespace}/datasources/${dsK8sSettings.metadata.name}`,
        dsK8sSettings,
        {
          showErrorAlert: false,
          showSuccessAlert: false,
          validatePath: true,
        }
      )
    );
  }

  // we're setting showErrorAlert and showSuccessAlert to false to suppress the popover notifications. Request result will now be
  // handled by the data source config page
  return getBackendSrv()
    .put<{ datasource: DataSourceSettings }>(`/api/datasources/uid/${dataSource.uid}`, dataSource, {
      showErrorAlert: false,
      showSuccessAlert: false,
      validatePath: true,
    })
    .then((response) => response.datasource);
};

export const deleteDataSource = async (uid: string) => {
  let deleteUrl = `/api/datasources/uid/${uid}`;
  if (getFeatureFlagClient().getBooleanValue(FlagKeys.DatasourcesConfigUiUseNewDatasourceCRUDAPIs, false)) {
    let namespace = config.namespace;
    let k8sGroup = await getDataSourceK8sGroup(uid);
    if (k8sGroup === '') {
      throw getApiGroupNotFoundError(uid);
    }
    let apiVersion = `${k8sGroup}/v0alpha1`;
    deleteUrl = `/apis/${apiVersion}/namespaces/${namespace}/datasources/${uid}`;
  }
  return getBackendSrv().delete(deleteUrl);
};
