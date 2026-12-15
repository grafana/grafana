import { of, throwError } from 'rxjs';

import {
  type CurrentUserDTO,
  type DataSourceInstanceSettings,
  type DataSourcePluginMeta,
  type DataSourceSettings,
  OrgRole,
} from '@grafana/data';
import {
  config,
  type BackendSrv as RuntimeBackendSrv,
  type BackendSrvRequest,
  type FetchError,
  type FetchResponse,
  invalidateAPIDiscovery,
  setBackendSrv,
} from '@grafana/runtime';
import {
  areAllInstalledDatasourcePluginsKnown,
  FlagKeys,
  getDataSourceConnections,
  getFeatureFlagClient,
  isMTDataSourceFillEnabled,
  setAPIDiscoveryForTesting,
  setDataSourceInstanceSettings,
  setDatasourcePluginMetas,
} from '@grafana/runtime/internal';
import { type BackendSrv, getBackendSrv } from 'app/core/services/backend_srv';
import icnDatasourceSvg from 'img/icn-datasource.svg';

import {
  getDataSources,
  getDataSourceByUid,
  createDataSourceWithK8sAPI,
  deleteDataSource,
  convertK8sDatasourceSettingsToLegacyDatasourceSettings,
  convertLegacyDatasourceSettingsToK8sDatasourceSettings,
  updateDataSource,
  type DataSourceSettingsK8s,
  type K8sMetadata,
  type DatasourceInstanceK8sSpec,
} from './api';
import { DataSourcePluginNotInstalledError } from './errors';
import { getMockDataSourceMeta } from './mocks/dataSourcesMocks';

jest.mock('app/core/services/backend_srv');
jest.mock('@grafana/runtime', () => ({
  ...jest.requireActual('@grafana/runtime'),
  getBackendSrv: jest.fn(),
}));
jest.mock('@grafana/runtime/internal', () => ({
  ...jest.requireActual('@grafana/runtime/internal'),
  areAllInstalledDatasourcePluginsKnown: jest.fn(),
  getFeatureFlagClient: jest.fn(),
  isMTDataSourceFillEnabled: jest.fn(),
  getDataSourceConnections: jest.fn(),
}));

const mockGetFeatureFlagClient = jest.mocked(getFeatureFlagClient);
const mockIsMTDataSourceFillEnabled = jest.mocked(isMTDataSourceFillEnabled);
const mockGetDataSourceConnections = jest.mocked(getDataSourceConnections);
const mockAreAllInstalledDatasourcePluginsKnown = jest.mocked(areAllInstalledDatasourcePluginsKnown);
const orphanConnection = {
  uid: 'orphan',
  name: 'Orphan',
  type: 'not-installed',
  isDefault: false,
};
const getBooleanValueFn = jest.fn();

// stubCRUDApisEnabled toggles only the new-CRUD-APIs flag; any other flag key
// falls through to the default the caller supplied.
function stubCRUDApisEnabled(enabled: boolean) {
  getBooleanValueFn.mockImplementation((key: string, defaultValue: boolean) =>
    key === FlagKeys.DatasourcesConfigUiUseNewDatasourceCRUDAPIs ? enabled : defaultValue
  );
}

const marvinSettings = {
  id: 42,
  uid: 'abc123',
  name: 'Marvin',
  type: 'marvin',
  access: 'proxy',
  jsonData: {},
  readOnly: false,
  meta: { id: 'marvin' },
} as DataSourceInstanceSettings;

// getDataSourceInstanceList appends -- Grafana -- to most results, so the group
// lookup has to keep excluding built-ins itself.
const grafanaSettings = {
  id: 1,
  uid: '-- Grafana --',
  name: '-- Grafana --',
  type: 'grafana',
  access: 'proxy',
  jsonData: {},
  readOnly: true,
  meta: { id: 'grafana' },
} as DataSourceInstanceSettings;

const mockResponse = (response: Partial<FetchResponse>) => {
  (getBackendSrv as jest.Mock).mockReturnValueOnce({
    fetch: (options: BackendSrvRequest) => {
      return of(response as FetchResponse);
    },
  });
};

// The k8s read path issues two requests (the resource and its /access subresource),
// so responses are picked by URL rather than by call order.
// Failures are plain FetchError objects, matching how backendSrv.fetch rejects non-2xx responses.
const mockResponsesByUrl = (
  responses: Record<string, Partial<FetchResponse>>,
  failures: Record<string, FetchError> = {}
) => {
  const fetch = jest.fn((options: BackendSrvRequest) =>
    options.url in failures ? throwError(() => failures[options.url]) : of(responses[options.url] as FetchResponse)
  );
  (getBackendSrv as jest.Mock).mockReturnValue({ fetch });
  return fetch;
};

const originalNamespace = config.namespace;

describe('Datasources / API', () => {
  beforeEach(() => {
    jest.clearAllMocks();
    // clearAllMocks keeps queued mockReturnValueOnce values, which would leak into the next test.
    jest.mocked(getBackendSrv).mockReset();
    mockGetFeatureFlagClient.mockReturnValue({ getBooleanValue: getBooleanValueFn } as unknown as ReturnType<
      typeof getFeatureFlagClient
    >);
    stubCRUDApisEnabled(false);
    mockIsMTDataSourceFillEnabled.mockReturnValue(false);
    mockGetDataSourceConnections.mockResolvedValue([]);
    mockAreAllInstalledDatasourcePluginsKnown.mockResolvedValue(true);
    setDataSourceInstanceSettings({ Marvin: marvinSettings, '-- Grafana --': grafanaSettings }, 'Marvin');
    config.namespace = 'default';
  });

  afterAll(() => {
    config.namespace = originalNamespace;
  });

  describe('getDataSources()', () => {
    it('should list from the legacy API when the MT fill is disabled', async () => {
      const legacy = [{ uid: 'abc123' }];
      const get = jest.fn().mockResolvedValue(legacy);
      (getBackendSrv as jest.Mock).mockReturnValueOnce({ get });

      expect(await getDataSources()).toBe(legacy);
      expect(get).toHaveBeenCalledWith('/api/datasources');
      expect(mockGetDataSourceConnections).not.toHaveBeenCalled();
    });

    it('should list every connection, including those whose plugin is not installed, when the MT fill is enabled', async () => {
      mockIsMTDataSourceFillEnabled.mockReturnValue(true);
      const marvinMeta = { id: 'marvin', name: 'Marvin plugin', info: { logos: { small: 'marvin.svg' } } };
      mockGetDataSourceConnections.mockResolvedValue([
        {
          uid: 'abc123',
          name: 'Marvin',
          type: 'marvin',
          isDefault: true,
          meta: marvinMeta as DataSourcePluginMeta,
        },
        orphanConnection,
      ]);

      const result = await getDataSources();

      expect(getBackendSrv).not.toHaveBeenCalled();
      expect(result).toEqual([
        expect.objectContaining({
          uid: 'abc123',
          name: 'Marvin',
          type: 'marvin',
          typeName: 'Marvin plugin',
          typeLogoUrl: 'marvin.svg',
          url: '',
          isDefault: true,
        }),
        expect.objectContaining({
          uid: 'orphan',
          name: 'Orphan',
          type: 'not-installed',
          typeName: 'not-installed',
          typeLogoUrl: icnDatasourceSvg,
          url: '',
          isDefault: false,
        }),
      ]);
    });
  });

  describe('getDataSourceByUid()', () => {
    it('should resolve to the datasource object in case it is fetched using a UID', async () => {
      const response = {
        ok: true,
        data: {
          id: 111,
          uid: 'abcdefg',
        },
      };
      mockResponse(response);

      expect(await getDataSourceByUid(response.data.uid)).toBe(response.data);
    });

    it('should derive the k8s group from the instance settings when the new CRUD APIs are enabled', async () => {
      stubCRUDApisEnabled(true);
      const base = '/apis/marvin.datasource.grafana.app/v0alpha1/namespaces/default/datasources/abc123';
      const fetch = mockResponsesByUrl({
        [base]: {
          ok: true,
          data: {
            kind: 'DataSource',
            apiVersion: 'marvin.datasource.grafana.app/v0alpha1',
            metadata: { name: 'abc123', resourceVersion: '2' },
            spec: { title: 'Marvin' },
          },
        },
        [`${base}/access`]: { ok: true, data: { Permissions: { 'datasources:read': true } } },
      });

      const result = await getDataSourceByUid('abc123');

      expect(fetch).toHaveBeenCalledWith(expect.objectContaining({ url: base }));
      expect(fetch).toHaveBeenCalledWith(expect.objectContaining({ url: `${base}/access` }));
      expect(result.uid).toBe('abc123');
      expect(result.type).toBe('marvin');
      expect(result.accessControl).toEqual({ 'datasources:read': true });
    });

    it('should reject when the uid is unknown and the new CRUD APIs are enabled', async () => {
      stubCRUDApisEnabled(true);

      await expect(getDataSourceByUid('nope')).rejects.toThrow('Could not find data source group with uid: "nope"');
    });

    it('should reject with DataSourcePluginNotInstalledError when the plugin of the data source is not installed', async () => {
      stubCRUDApisEnabled(true);
      mockGetDataSourceConnections.mockResolvedValue([orphanConnection]);

      const error = await getDataSourceByUid('orphan').catch((e) => e);

      expect(error).toBeInstanceOf(DataSourcePluginNotInstalledError);
      expect(error.dataSource).toEqual({ uid: 'orphan', name: 'Orphan', pluginType: 'not-installed' });
    });

    it('should reject as unknown when the installed plugins are not all known', async () => {
      stubCRUDApisEnabled(true);
      mockAreAllInstalledDatasourcePluginsKnown.mockResolvedValue(false);
      mockGetDataSourceConnections.mockResolvedValue([orphanConnection]);

      await expect(getDataSourceByUid('orphan')).rejects.toThrow('Could not find data source group with uid: "orphan"');
      expect(mockGetDataSourceConnections).not.toHaveBeenCalled();
    });

    it('should reject as unknown when the installed plugins cannot be loaded', async () => {
      stubCRUDApisEnabled(true);
      mockAreAllInstalledDatasourcePluginsKnown.mockRejectedValue(new Error('Plugin metas failed to load'));
      mockGetDataSourceConnections.mockResolvedValue([orphanConnection]);

      await expect(getDataSourceByUid('orphan')).rejects.toThrow('Could not find data source group with uid: "orphan"');
    });

    it('should reject as unknown when the connections cannot be listed', async () => {
      stubCRUDApisEnabled(true);
      mockGetDataSourceConnections.mockRejectedValue(new Error('connections disabled'));

      await expect(getDataSourceByUid('orphan')).rejects.toThrow('Could not find data source group with uid: "orphan"');
    });

    describe('when a k8s request fails and the new CRUD APIs are enabled', () => {
      const base = '/apis/marvin.datasource.grafana.app/v0alpha1/namespaces/default/datasources/abc123';
      const resource = {
        ok: true,
        data: {
          kind: 'DataSource',
          apiVersion: 'marvin.datasource.grafana.app/v0alpha1',
          metadata: { name: 'abc123', resourceVersion: '2' },
          spec: { title: 'Marvin' },
        },
      };
      const k8sStatusError = (status: number, statusText: string, message?: string): FetchError => ({
        status,
        statusText,
        data: message ? { kind: 'Status', status: 'Failure', message, code: status } : '',
        config: { url: '' },
      });

      beforeEach(() => {
        stubCRUDApisEnabled(true);
      });

      it('rejects with an Error naming the /access request and the server message when /access returns 404', async () => {
        mockResponsesByUrl(
          { [base]: resource },
          { [`${base}/access`]: k8sStatusError(404, 'Not Found', 'the server could not find the requested resource') }
        );

        const error = await getDataSourceByUid('abc123').catch((e: unknown) => e);

        expect(error).toBeInstanceOf(Error);
        expect(error).toHaveProperty(
          'message',
          'Could not load access information for data source "abc123": the server could not find the requested resource'
        );
      });

      it('falls back to the status text when the failed /access response has no server message', async () => {
        mockResponsesByUrl({ [base]: resource }, { [`${base}/access`]: k8sStatusError(500, 'Internal Server Error') });

        await expect(getDataSourceByUid('abc123')).rejects.toThrow(
          new Error('Could not load access information for data source "abc123": Internal Server Error')
        );
      });

      it('rejects with an Error naming the data source request and skips /access when the resource request fails', async () => {
        const fetch = mockResponsesByUrl(
          {},
          { [base]: k8sStatusError(404, 'Not Found', 'datasources.marvin.datasource.grafana.app "abc123" not found') }
        );

        const error = await getDataSourceByUid('abc123').catch((e: unknown) => e);

        expect(error).toBeInstanceOf(Error);
        expect(error).toHaveProperty(
          'message',
          'Could not load data source "abc123": datasources.marvin.datasource.grafana.app "abc123" not found'
        );
        expect(fetch).toHaveBeenCalledTimes(1);
      });
    });
  });
  describe('convertK8sDatasourceSettingsToLegacyDatasourceSettings()', () => {
    it('should convert k8s datasource to legacy datasource', () => {
      let dsLegacySettings: DataSourceSettings = {
        id: 42,
        uid: 'fortytwo',
        orgId: 1,
        name: 'slartybartfast',
        typeLogoUrl: '',
        type: 'marvin',
        typeName: '',
        access: 'all areas',
        url: 'example.com',
        user: 'zaphod',
        database: 'universe',
        basicAuth: true,
        basicAuthUser: 'zaphod',
        isDefault: true,
        jsonData: { authType: 'bar' },
        secureJsonFields: {
          basicAuthPassword: true,
        },
        readOnly: true,
        withCredentials: false,
        version: 2,
      };

      let k8sMetadata: K8sMetadata = {
        name: 'fortytwo',
        namespace: 'default',
        uid: 'fortytwo',
        resourceVersion: '2',
        generation: 42,
        creationTimestamp: '1234',
        labels: { 'grafana.app/deprecatedInternalID': '42' },
        annotations: {},
      };
      let k8sSpec: DatasourceInstanceK8sSpec = {
        access: 'all areas',
        jsonData: { authType: 'bar' },
        title: 'slartybartfast',
        url: 'example.com',
        basicAuth: true,
        basicAuthUser: 'zaphod',
        user: 'zaphod',
        database: 'universe',
        isDefault: true,
        readOnly: true,
      };
      let dsK8sSettings: DataSourceSettingsK8s = {
        kind: 'DataSource',
        metadata: k8sMetadata,
        spec: k8sSpec,
        apiVersion: 'marvin.datasource.grafana.app/v0alpha1',
        secure: { basicAuthPassword: { foo: 'bar' } },
      };
      expect(convertK8sDatasourceSettingsToLegacyDatasourceSettings(dsK8sSettings)).toEqual(dsLegacySettings);
    });

    it.each([
      { name: 'legacy spec', isDefault: true, labels: undefined, expected: true },
      { name: 'default label', isDefault: undefined, labels: { default: 'true' }, expected: true },
      { name: 'label with a false spec', isDefault: false, labels: { default: 'true' }, expected: true },
      { name: 'spec with a false label', isDefault: true, labels: { default: 'false' }, expected: true },
      { name: 'false label', isDefault: undefined, labels: { default: 'false' }, expected: false },
      { name: 'missing default', isDefault: undefined, labels: undefined, expected: false },
    ])('reads default status from $name', ({ isDefault, labels, expected }) => {
      const result = convertK8sDatasourceSettingsToLegacyDatasourceSettings({
        kind: 'DataSource',
        apiVersion: 'marvin.datasource.grafana.app/v0alpha1',
        metadata: { name: 'abc123', labels },
        spec: {
          title: 'Marvin',
          access: 'proxy',
          url: '',
          user: '',
          database: '',
          basicAuth: false,
          basicAuthUser: '',
          isDefault,
        },
      });

      expect(result.isDefault).toBe(expected);
    });

    it('should default jsonData to an empty object when the apiserver omits it', () => {
      const dsK8sSettings: DataSourceSettingsK8s = {
        kind: 'DataSource',
        metadata: {
          name: 'fortytwo',
          namespace: 'default',
          resourceVersion: '2',
          labels: { 'grafana.app/deprecatedInternalID': '42' },
        },
        spec: {
          access: 'all areas',
          title: 'slartybartfast',
          url: 'example.com',
          basicAuth: false,
          basicAuthUser: '',
          user: '',
          database: '',
        },
        apiVersion: 'marvin.datasource.grafana.app/v0alpha1',
      };

      expect(convertK8sDatasourceSettingsToLegacyDatasourceSettings(dsK8sSettings).jsonData).toEqual({});
    });
  });

  describe('createDataSourceWithK8sAPI()', () => {
    it.each([
      { isDefault: true, metadata: { generateName: 'g', labels: { default: 'true' } } },
      { isDefault: false, metadata: { generateName: 'g' } },
      { isDefault: undefined, metadata: { generateName: 'g' } },
    ])('writes default status $isDefault to labels only', async ({ isDefault, metadata }) => {
      const post = jest.fn().mockResolvedValue({});
      jest.mocked(getBackendSrv).mockReturnValueOnce({ post } as unknown as BackendSrv);

      await createDataSourceWithK8sAPI({ type: 'marvin', name: 'Marvin', isDefault });

      expect(post).toHaveBeenCalledWith('/apis/marvin.datasource.grafana.app/v0alpha1/namespaces/default/datasources', {
        apiVersion: 'marvin.datasource.grafana.app/v0alpha1',
        metadata,
        spec: {
          title: 'Marvin',
          access: '',
          jsonData: {},
          url: '',
          basicAuth: false,
          basicAuthUser: '',
          user: '',
          database: '',
        },
      });
    });
  });

  describe('updateDataSource()', () => {
    const originalUser = config.bootData.user;
    const marvin = {
      id: 42,
      uid: 'abc123',
      version: 2,
      name: 'Marvin',
      type: 'marvin',
      access: 'proxy',
      url: '',
      basicAuth: false,
      basicAuthUser: '',
      jsonData: {},
      readOnly: false,
    } as DataSourceSettings;

    async function savedURL(dataSource = marvin): Promise<string> {
      const put = jest.fn().mockResolvedValue({
        kind: 'DataSource',
        apiVersion: 'marvin.datasource.grafana.app/v1',
        metadata: { name: 'abc123' },
        spec: { title: 'Marvin' },
      });
      jest.mocked(getBackendSrv).mockReturnValueOnce({ put } as unknown as BackendSrv);

      await updateDataSource(dataSource);

      expect(put).toHaveBeenCalledTimes(1);
      const [url, body] = put.mock.calls[0];
      expect(url).toBe(`/apis/${body.apiVersion}/namespaces/default/datasources/abc123`);
      return url;
    }

    beforeEach(() => {
      stubCRUDApisEnabled(true);
    });

    afterEach(() => {
      config.bootData.user = originalUser;
      invalidateAPIDiscovery();
    });

    it('saves through the version the plugin group prefers', async () => {
      setAPIDiscoveryForTesting([
        { group: 'marvin.datasource.grafana.app', versions: ['v1', 'v0alpha1'], preferredVersion: 'v1' },
      ]);

      expect(await savedURL()).toBe('/apis/marvin.datasource.grafana.app/v1/namespaces/default/datasources/abc123');
    });

    it('saves an alias type through the canonical plugin group', async () => {
      setDatasourcePluginMetas({
        'grafana-postgresql-datasource': getMockDataSourceMeta({
          id: 'grafana-postgresql-datasource',
          aliasIDs: ['postgres'],
        }),
      });
      setAPIDiscoveryForTesting([
        { group: 'grafana-postgresql-datasource.datasource.grafana.app', versions: ['v1'], preferredVersion: 'v1' },
      ]);

      expect(await savedURL({ ...marvin, type: 'postgres' })).toBe(
        '/apis/grafana-postgresql-datasource.datasource.grafana.app/v1/namespaces/default/datasources/abc123'
      );
    });

    it('saves through v0alpha1 when discovery cannot answer', async () => {
      invalidateAPIDiscovery();
      // Discovery asks the server only with a user session, so the failed request is what leaves the answer unknown.
      config.bootData.user = { isSignedIn: true, orgRole: OrgRole.Admin } as CurrentUserDTO;
      setBackendSrv({ fetch: () => throwError(() => new Error('Network error')) } as unknown as RuntimeBackendSrv);

      expect(await savedURL()).toBe(
        '/apis/marvin.datasource.grafana.app/v0alpha1/namespaces/default/datasources/abc123'
      );
    });
  });

  describe('deleteDataSource()', () => {
    it('should return the result of the delete request', async () => {
      const deleteResult = { message: 'Data source deleted' };
      const deleteFn = jest.fn().mockResolvedValue(deleteResult);
      (getBackendSrv as jest.Mock).mockReturnValueOnce({ delete: deleteFn });

      const result = await deleteDataSource('abc123');

      expect(deleteFn).toHaveBeenCalledWith('/api/datasources/uid/abc123');
      expect(result).toEqual(deleteResult);
    });

    it('should delete through the k8s API when the new CRUD APIs are enabled', async () => {
      stubCRUDApisEnabled(true);
      const deleteFn = jest.fn().mockResolvedValue({});
      (getBackendSrv as jest.Mock).mockReturnValueOnce({ delete: deleteFn });

      await deleteDataSource('abc123');

      expect(deleteFn).toHaveBeenCalledWith(
        '/apis/marvin.datasource.grafana.app/v0alpha1/namespaces/default/datasources/abc123'
      );
    });

    it('should reject rather than issue a request with an empty group when the uid is unknown', async () => {
      stubCRUDApisEnabled(true);
      const deleteFn = jest.fn();
      (getBackendSrv as jest.Mock).mockReturnValueOnce({ delete: deleteFn });

      await expect(deleteDataSource('nope')).rejects.toThrow('Could not find data source group with uid: "nope"');
      expect(deleteFn).not.toHaveBeenCalled();
    });

    // A non-uid match would build a k8s URL for the wrong data source.
    it.each([
      ['a name rather than a uid', 'Marvin'],
      ['an id rather than a uid', '42'],
      ['the literal "default"', 'default'],
      ['a built-in data source', '-- Grafana --'],
    ])('should reject when given %s', async (_, uid) => {
      stubCRUDApisEnabled(true);
      const deleteFn = jest.fn();
      (getBackendSrv as jest.Mock).mockReturnValueOnce({ delete: deleteFn });

      await expect(deleteDataSource(uid)).rejects.toThrow(`Could not find data source group with uid: "${uid}"`);
      expect(deleteFn).not.toHaveBeenCalled();
    });
  });

  describe('convertLegacyDatasourceSettingsToK8sDatasourceSettings()', () => {
    it('should convert legacy datasource to k8s datasource', () => {
      let dsLegacySettings: DataSourceSettings = {
        id: 42,
        version: 2,
        uid: 'fortytwo',
        orgId: 1,
        name: 'slartybartfast',
        typeLogoUrl: '',
        type: 'marvin',
        typeName: '',
        access: 'all areas',
        url: 'example.com',
        user: 'zaphod',
        database: 'universe',
        basicAuth: true,
        basicAuthUser: 'zaphod',
        isDefault: true,
        jsonData: { authType: 'bar' },
        secureJsonFields: {},
        readOnly: true,
        withCredentials: false,
      };
      let k8sMetadata: K8sMetadata = {
        name: 'fortytwo',
        namespace: 'default',
        resourceVersion: '2',
        labels: { 'grafana.app/deprecatedInternalID': '42', default: 'true' },
        annotations: {},
      };
      let k8sSpec: DatasourceInstanceK8sSpec = {
        access: 'all areas',
        jsonData: { authType: 'bar' },
        title: 'slartybartfast',
        url: 'example.com',
        basicAuth: true,
        basicAuthUser: 'zaphod',
        user: 'zaphod',
        database: 'universe',
        readOnly: true,
      };
      let dsK8sSettings: DataSourceSettingsK8s = {
        kind: 'DataSource',
        metadata: k8sMetadata,
        spec: k8sSpec,
        apiVersion: 'marvin.datasource.grafana.app/v0alpha1',
      };
      let k8sNamespace = 'default';
      let k8sAPIVersion = 'marvin.datasource.grafana.app/v0alpha1';
      expect(
        convertLegacyDatasourceSettingsToK8sDatasourceSettings(dsLegacySettings, k8sNamespace, k8sAPIVersion)
      ).toEqual(dsK8sSettings);

      const nonDefault = convertLegacyDatasourceSettingsToK8sDatasourceSettings(
        { ...dsLegacySettings, isDefault: false },
        k8sNamespace,
        k8sAPIVersion
      );
      expect(nonDefault.metadata.labels).toEqual({ 'grafana.app/deprecatedInternalID': '42' });
      expect(nonDefault.spec).not.toHaveProperty('isDefault');
    });
  });
});
