import { throwError } from 'rxjs';
import { thunkTester } from 'test/core/thunk/thunkTester';

import {
  type AppPluginMeta,
  type CurrentUserDTO,
  type DataSourceSettings,
  OrgRole,
  type PluginMetaInfo,
  PluginType,
} from '@grafana/data';
import {
  type BackendSrv,
  config,
  type DataSourceSrv,
  type FetchError,
  HealthCheckError,
  invalidateAPIDiscovery,
  setBackendSrv,
} from '@grafana/runtime';
import { FlagKeys, setAPIDiscoveryForTesting, setDatasourcePluginMetas } from '@grafana/runtime/internal';
import { setTestFlags } from '@grafana/test-utils/unstable';
import { appEvents } from 'app/core/app_events';
import { type getBackendSrv } from 'app/core/services/backend_srv';
import { contextSrv } from 'app/core/services/context_srv';
import { type ThunkResult, type ThunkDispatch } from 'app/types/store';

import * as api from '../api';
import { DATASOURCES_ROUTES } from '../constants';
import { DataSourcePluginNotInstalledError } from '../errors';
import { getMockDataSource, getMockDataSourceMeta, getMockDataSources } from '../mocks/dataSourcesMocks';
import { trackDataSourceCreated, trackDataSourceTested } from '../tracking';
import { type GenericDataSourcePlugin } from '../types';

import {
  type InitDataSourceSettingDependencies,
  testDataSource,
  type TestDataSourceDependencies,
  initDataSourceSettings,
  loadDataSource,
  loadDataSources,
  addDataSource,
  updateDataSource,
} from './actions';
import {
  initDataSourceSettingsSucceeded,
  initDataSourceSettingsFailed,
  testDataSourceStarting,
  testDataSourceSucceeded,
  testDataSourceFailed,
  dataSourceLoaded,
  dataSourcesLoad,
  dataSourcesLoaded,
  dataSourcesLoadFailed,
} from './reducers';

jest.mock('../api');
jest.mock('app/core/services/backend_srv');
jest.mock('app/core/app_events', () => ({
  ...jest.requireActual('app/core/app_events'),
  appEvents: {
    publish: jest.fn(),
  },
}));
jest.mock('@grafana/runtime', () => ({
  ...jest.requireActual('@grafana/runtime'),
  getDataSourceSrv: jest.fn().mockReturnValue({ reload: jest.fn() }),
  getBackendSrv: jest.fn().mockReturnValue({ get: jest.fn() }),
}));
jest.mock('../tracking', () => ({
  trackDataSourceCreated: jest.fn(),
  trackDataSourceTested: jest.fn(),
}));

const getBackendSrvMock = () =>
  ({
    get: jest.fn().mockReturnValue({
      testDatasource: jest.fn().mockReturnValue({
        status: '',
        message: '',
      }),
    }),
    withNoBackendCache: jest.fn().mockImplementationOnce((cb) => cb()),
  }) as unknown as ReturnType<typeof getBackendSrv>;

const failDataSourceTest = async (error: object) => {
  const dependencies: TestDataSourceDependencies = {
    getDatasourceSrv: () =>
      ({
        get: jest.fn().mockReturnValue({
          testDatasource: jest.fn().mockImplementation(() => {
            throw error;
          }),
          meta: { id: 'azure-monitor' },
          uid: 'azM0nit0R',
        }),
      }) as Pick<DataSourceSrv, 'get'>,
    getBackendSrv: getBackendSrvMock,
  };
  const state = {
    testingStatus: {
      message: '',
      status: '',
    },
  };
  const dispatchedActions = await thunkTester(state)
    .givenThunk(testDataSource)
    .whenThunkIsDispatched('Azure Monitor', DATASOURCES_ROUTES.Edit, dependencies);

  return dispatchedActions;
};

describe('loadDataSources()', () => {
  let hasPermission: jest.SpyInstance;

  beforeEach(() => {
    hasPermission = jest.spyOn(contextSrv, 'hasPermission').mockReturnValue(true);
  });

  afterEach(() => {
    hasPermission.mockRestore();
  });

  it('should stop loading with the error when the data sources fail to load', async () => {
    // addDataSource() queues a value it doesn't always consume, which would leak in here.
    jest.mocked(api.getDataSources).mockReset().mockRejectedValueOnce(new Error('Network error'));

    const dispatchedActions = await thunkTester({}).givenThunk(loadDataSources).whenThunkIsDispatched();

    expect(dispatchedActions).toEqual([dataSourcesLoad(), dataSourcesLoadFailed('Network error')]);
  });

  it('should ignore an older request that fails after a newer one succeeded', async () => {
    const dataSources = getMockDataSources(1);
    let rejectOlder: (error: Error) => void = () => {};
    jest
      .mocked(api.getDataSources)
      .mockReset()
      .mockReturnValueOnce(new Promise((_, reject) => (rejectOlder = reject)))
      .mockResolvedValueOnce(dataSources);
    const dispatch = jest.fn();

    const older = loadDataSources()(dispatch, jest.fn(), undefined);
    await loadDataSources()(dispatch, jest.fn(), undefined);
    rejectOlder(new Error('Network error'));
    await older;

    expect(dispatch.mock.calls.map(([action]) => action)).toEqual([
      dataSourcesLoad(),
      dataSourcesLoad(),
      dataSourcesLoaded(dataSources),
    ]);
  });

  it('should ignore an older request that succeeds after a newer one failed', async () => {
    let resolveOlder: (dataSources: DataSourceSettings[]) => void = () => {};
    jest
      .mocked(api.getDataSources)
      .mockReset()
      .mockReturnValueOnce(new Promise((resolve) => (resolveOlder = resolve)))
      .mockRejectedValueOnce(new Error('Network error'));
    const dispatch = jest.fn();

    const older = loadDataSources()(dispatch, jest.fn(), undefined);
    await loadDataSources()(dispatch, jest.fn(), undefined);
    resolveOlder(getMockDataSources(1));
    await older;

    expect(dispatch.mock.calls.map(([action]) => action)).toEqual([
      dataSourcesLoad(),
      dataSourcesLoad(),
      dataSourcesLoadFailed('Network error'),
    ]);
  });
});

describe('loadDataSource()', () => {
  it('should resolve to a data-source if a UID was used for fetching', async () => {
    const dataSourceMock = getMockDataSource();
    const dispatch = jest.fn();
    const getState = jest.fn();

    (api.getDataSourceByUid as jest.Mock).mockResolvedValueOnce(dataSourceMock);

    const dataSource = await loadDataSource(dataSourceMock.uid)(dispatch, getState, undefined);

    expect(dispatch).toHaveBeenCalledTimes(1);
    expect(dispatch).toHaveBeenCalledWith(dataSourceLoaded(dataSource));
    expect(dataSource).toBe(dataSourceMock);
  });

  it('should resolve to an empty data-source if an ID (deprecated) was used for fetching', async () => {
    const id = 123;
    const uid = 'uid';
    const dataSourceMock = getMockDataSource({ id, uid });
    const dispatch = jest.fn();
    const getState = jest.fn();

    const win: typeof globalThis = window;
    // @ts-ignore
    delete win.location;
    win.location = {} as Location;

    (api.getDataSourceByUid as jest.Mock).mockResolvedValueOnce(dataSourceMock);

    // Fetch the datasource by ID
    const dataSource = await loadDataSource(id.toString())(dispatch, getState, undefined);

    expect(dataSource).toEqual({});
    expect(dispatch).toHaveBeenCalledTimes(1);
    expect(dispatch).toHaveBeenCalledWith(dataSourceLoaded({} as DataSourceSettings));
  });

  it('should redirect to a URL which uses the UID if an ID (deprecated) was used for fetching', async () => {
    const id = 123;
    const uid = 'uid';
    const dataSourceMock = getMockDataSource({ id, uid });
    const dispatch = jest.fn();
    const getState = jest.fn();

    const win: typeof globalThis = window;
    // @ts-ignore
    delete win.location;
    win.location = {} as Location;

    (api.getDataSourceByUid as jest.Mock).mockResolvedValueOnce(dataSourceMock);

    // Fetch the datasource by ID
    await loadDataSource(id.toString())(dispatch, getState, undefined);

    expect(window.location.href).toBe(`/datasources/edit/${uid}`);
  });
});

describe('initDataSourceSettings', () => {
  describe('when pageId is missing', () => {
    it('then initDataSourceSettingsFailed should be dispatched', async () => {
      const dispatchedActions = await thunkTester({}).givenThunk(initDataSourceSettings).whenThunkIsDispatched('');

      expect(dispatchedActions).toEqual([initDataSourceSettingsFailed(new Error('Invalid UID'))]);
    });
  });

  describe('when pageId is a valid', () => {
    it('then initDataSourceSettingsSucceeded should be dispatched', async () => {
      const dataSource = { type: 'app' };
      const dataSourceMeta = { id: 'some id' };
      const dependencies: InitDataSourceSettingDependencies = {
        loadDataSource: jest.fn((): ThunkResult<void> => (dispatch: ThunkDispatch, getState) => dataSource) as any,
        loadDataSourceMeta: jest.fn((): ThunkResult<void> => (dispatch: ThunkDispatch, getState) => {}),
        getDataSource: jest.fn().mockReturnValue(dataSource),
        getDataSourceMeta: jest.fn().mockReturnValue(dataSourceMeta),
        importDataSourcePlugin: jest.fn().mockReturnValue({} as GenericDataSourcePlugin),
      };
      const state = {
        dataSourceSettings: {},
        dataSources: {},
      };
      const dispatchedActions = await thunkTester(state)
        .givenThunk(initDataSourceSettings)
        .whenThunkIsDispatched(256, dependencies);

      expect(dispatchedActions).toEqual([initDataSourceSettingsSucceeded({} as GenericDataSourcePlugin)]);
      expect(dependencies.loadDataSource).toHaveBeenCalledTimes(1);
      expect(dependencies.loadDataSource).toHaveBeenCalledWith(256);

      expect(dependencies.loadDataSourceMeta).toHaveBeenCalledTimes(1);
      expect(dependencies.loadDataSourceMeta).toHaveBeenCalledWith(dataSource);

      expect(dependencies.getDataSource).toHaveBeenCalledTimes(1);
      expect(dependencies.getDataSource).toHaveBeenCalledWith({}, 256);

      expect(dependencies.getDataSourceMeta).toHaveBeenCalledTimes(1);
      expect(dependencies.getDataSourceMeta).toHaveBeenCalledWith({}, 'app');

      expect(dependencies.importDataSourcePlugin).toHaveBeenCalledTimes(1);
      expect(dependencies.importDataSourcePlugin).toHaveBeenCalledWith(dataSourceMeta);
    });
  });

  describe('when plugin loading fails', () => {
    it('then initDataSourceSettingsFailed should be dispatched', async () => {
      const dataSource = { type: 'app' };
      const dependencies: InitDataSourceSettingDependencies = {
        loadDataSource: jest.fn((): ThunkResult<void> => (dispatch: ThunkDispatch, getState) => dataSource) as any,
        loadDataSourceMeta: jest.fn().mockImplementation(() => {
          throw new Error('Error loading plugin');
        }),
        getDataSource: jest.fn(),
        getDataSourceMeta: jest.fn(),
        importDataSourcePlugin: jest.fn(),
      };
      const state = {
        dataSourceSettings: {},
        dataSources: {},
      };
      const dispatchedActions = await thunkTester(state)
        .givenThunk(initDataSourceSettings)
        .whenThunkIsDispatched(301, dependencies);

      expect(dispatchedActions).toEqual([initDataSourceSettingsFailed(new Error('Error loading plugin'))]);
      expect(dependencies.loadDataSource).toHaveBeenCalledTimes(1);
      expect(dependencies.loadDataSource).toHaveBeenCalledWith(301);

      expect(dependencies.loadDataSourceMeta).toHaveBeenCalledTimes(1);
      expect(dependencies.loadDataSourceMeta).toHaveBeenCalledWith(dataSource);
    });
  });

  describe('when an older init finishes after a newer one', () => {
    it('then only the newer init reports its outcome', async () => {
      const plugin = {} as GenericDataSourcePlugin;
      let rejectOlder: (error: Error) => void = () => {};
      const olderLoad = new Promise<DataSourceSettings>((_, reject) => (rejectOlder = reject));
      const dependencies: InitDataSourceSettingDependencies = {
        loadDataSource: (uid: string) => async () => (uid === 'uid-orphan' ? olderLoad : getMockDataSource({ uid })),
        loadDataSourceMeta: () => async () => {},
        getDataSource: jest.fn().mockReturnValue(getMockDataSource()),
        getDataSourceMeta: jest.fn().mockReturnValue(getMockDataSourceMeta()),
        importDataSourcePlugin: jest.fn().mockResolvedValue(plugin),
      };
      const getState = jest.fn().mockReturnValue({ dataSources: {} });
      const dispatch: ThunkDispatch = jest.fn((action) =>
        typeof action === 'function' ? action(dispatch, getState, undefined) : action
      );

      const older = initDataSourceSettings('uid-orphan', dependencies)(dispatch, getState, undefined);
      await initDataSourceSettings('uid-current', dependencies)(dispatch, getState, undefined);
      rejectOlder(
        new DataSourcePluginNotInstalledError({ uid: 'uid-orphan', name: 'Orphan', pluginType: 'not-installed' })
      );
      await older;

      const settingsActions = jest
        .mocked(dispatch)
        .mock.calls.map(([action]) => action)
        .filter((action) => typeof action !== 'function');
      expect(settingsActions).toEqual([initDataSourceSettingsSucceeded(plugin)]);
    });
  });

  describe('when a step rejects with something other than an Error', () => {
    const notFound: FetchError = {
      status: 404,
      statusText: 'Not Found',
      data: { message: 'Data source not found' },
      config: { url: '/api/datasources/uid/abc' },
    };
    const forbidden: FetchError = {
      status: 403,
      statusText: 'Forbidden',
      data: {},
      config: { url: '/api/plugins/app/settings' },
    };
    const rejectingThunk = (reason: unknown) => () => async () => {
      throw reason;
    };

    it.each([
      {
        name: 'loadDataSource rejects with a FetchError',
        overrides: { loadDataSource: jest.fn(rejectingThunk(notFound)) },
        expectedMessage: 'Data source not found',
      },
      {
        name: 'loadDataSourceMeta rejects with a FetchError without a server message',
        overrides: { loadDataSourceMeta: jest.fn(rejectingThunk(forbidden)) },
        expectedMessage: 'Forbidden',
      },
      {
        name: 'importDataSourcePlugin rejects with a string',
        overrides: { importDataSourcePlugin: jest.fn().mockRejectedValue('Failed to fetch module') },
        expectedMessage: 'Failed to fetch module',
      },
    ])('dispatches initDataSourceSettingsFailed with an Error when $name', async ({ overrides, expectedMessage }) => {
      const dataSource = { type: 'app' };
      const dependencies = {
        loadDataSource: jest.fn(() => () => dataSource),
        loadDataSourceMeta: jest.fn(() => () => {}),
        getDataSource: jest.fn().mockReturnValue(dataSource),
        getDataSourceMeta: jest.fn().mockReturnValue({ id: 'app' }),
        importDataSourcePlugin: jest.fn().mockResolvedValue({}),
        ...overrides,
      } as unknown as InitDataSourceSettingDependencies;

      const dispatchedActions = await thunkTester({ dataSourceSettings: {}, dataSources: {} })
        .givenThunk(initDataSourceSettings)
        .whenThunkIsDispatched('abc', dependencies);

      expect(dispatchedActions).toEqual([initDataSourceSettingsFailed(new Error(expectedMessage))]);
      expect(dispatchedActions[0].payload).toBeInstanceOf(Error);
    });
  });

  describe('when the plugin of the data source is not installed', () => {
    it('passes the error on unchanged, so the edit page can explain it', async () => {
      const notInstalled = new DataSourcePluginNotInstalledError({
        uid: 'orphan',
        name: 'Orphan',
        pluginType: 'not-installed-datasource',
      });
      jest.mocked(api.getDataSourceByUid).mockRejectedValueOnce(notInstalled);
      const dependencies = {
        loadDataSource,
        loadDataSourceMeta: jest.fn(),
        getDataSource: jest.fn(),
        getDataSourceMeta: jest.fn(),
        importDataSourcePlugin: jest.fn(),
      } as unknown as InitDataSourceSettingDependencies;

      const dispatchedActions = await thunkTester({ dataSourceSettings: {}, dataSources: {} })
        .givenThunk(initDataSourceSettings)
        .whenThunkIsDispatched('orphan', dependencies);

      expect(dispatchedActions).toHaveLength(1);
      expect(dispatchedActions[0].type).toBe(initDataSourceSettingsFailed.type);
      expect(dispatchedActions[0].payload).toBe(notInstalled);
    });
  });
});

describe('testDataSource', () => {
  describe('when a datasource is tested', () => {
    it('then testDataSourceStarting and testDataSourceSucceeded should be dispatched', async () => {
      const dependencies: TestDataSourceDependencies = {
        getDatasourceSrv: () =>
          ({
            get: jest.fn().mockReturnValue({
              testDatasource: jest.fn().mockReturnValue({
                status: 'success',
                message: '',
              }),
              meta: { id: 'cloudwatch' },
              uid: 'CW1234',
            }),
          }) as Pick<DataSourceSrv, 'get'>,
        getBackendSrv: getBackendSrvMock,
      };
      const state = {
        testingStatus: {
          status: 'success',
          message: '',
          details: {},
        },
      };
      const dispatchedActions = await thunkTester(state)
        .givenThunk(testDataSource)
        .whenThunkIsDispatched('CloudWatch', DATASOURCES_ROUTES.Edit, dependencies);

      expect(dispatchedActions).toEqual([testDataSourceStarting(), testDataSourceSucceeded(state.testingStatus)]);
      expect(trackDataSourceTested).toHaveBeenCalledWith({
        plugin_id: 'cloudwatch',
        datasource_uid: 'CW1234',
        grafana_version: '1.0',
        success: true,
        path: '/datasources/edit/CloudWatch',
      });
    });

    it('then testDataSourceFailed should be dispatched', async () => {
      const dependencies: TestDataSourceDependencies = {
        getDatasourceSrv: () =>
          ({
            get: jest.fn().mockReturnValue({
              testDatasource: jest.fn().mockImplementation(() => {
                throw new Error('Error testing datasource');
              }),
              meta: { id: 'azure-monitor' },
              uid: 'azM0nit0R',
            }),
          }) as Pick<DataSourceSrv, 'get'>,
        getBackendSrv: getBackendSrvMock,
      };
      const result = {
        message: 'Error testing datasource',
      };
      const state = {
        testingStatus: {
          message: '',
          status: '',
        },
      };
      const dispatchedActions = await thunkTester(state)
        .givenThunk(testDataSource)
        .whenThunkIsDispatched('Azure Monitor', DATASOURCES_ROUTES.Edit, dependencies);

      expect(dispatchedActions).toEqual([testDataSourceStarting(), testDataSourceFailed(result)]);
      expect(trackDataSourceTested).toHaveBeenCalledWith({
        plugin_id: 'azure-monitor',
        datasource_uid: 'azM0nit0R',
        grafana_version: '1.0',
        success: false,
        path: '/datasources/edit/Azure Monitor',
      });
    });

    it('then testDataSourceFailed should be dispatched with response error message', async () => {
      const result = {
        message: 'Response error message',
      };
      const error: FetchError = {
        config: {
          url: '',
        },
        data: { message: 'Response error message' },
        status: 400,
        statusText: 'Bad Request',
      };
      const dispatchedActions = await failDataSourceTest(error);
      expect(dispatchedActions).toEqual([testDataSourceStarting(), testDataSourceFailed(result)]);
    });

    it('then testDataSourceFailed should be dispatched with response data message', async () => {
      const result = {
        message: 'Response error message',
      };
      const error: FetchError = {
        config: {
          url: '',
        },
        data: { message: 'Response error message' },
        status: 400,
        statusText: 'Bad Request',
      };
      const dispatchedActions = await failDataSourceTest(error);
      expect(dispatchedActions).toEqual([testDataSourceStarting(), testDataSourceFailed(result)]);
    });

    it('then testDataSourceFailed should be dispatched with response statusText', async () => {
      const result = {
        message: 'HTTP error Bad Request',
      };
      const error: FetchError = {
        config: {
          url: '',
        },
        data: {},
        statusText: 'Bad Request',
        status: 400,
      };
      const dispatchedActions = await failDataSourceTest(error);
      expect(dispatchedActions).toEqual([testDataSourceStarting(), testDataSourceFailed(result)]);
    });

    it('then testDataSourceFailed should be dispatched with HealthCheckError message and details', async () => {
      const result = {
        message: 'Health check failed',
        details: { message: 'Connection timed out', verboseMessage: 'stack trace' },
      };
      const error = {
        error: new HealthCheckError('Health check failed', {
          message: 'Connection timed out',
          verboseMessage: 'stack trace',
        }),
      };
      const dispatchedActions = await failDataSourceTest(error);
      expect(dispatchedActions).toEqual([testDataSourceStarting(), testDataSourceFailed(result)]);
    });

    it('publishes an app event when the test succeeds', async () => {
      const dependencies: TestDataSourceDependencies = {
        getDatasourceSrv: () => ({
          get: jest.fn().mockReturnValue({
            testDatasource: jest.fn().mockReturnValue({
              status: 'success',
              message: '',
            }),
            meta: { id: 'cloudwatch' },
            uid: 'CW1234',
          }),
        }),
        getBackendSrv: getBackendSrvMock,
      };
      await thunkTester({})
        .givenThunk(testDataSource)
        .whenThunkIsDispatched('CloudWatch', DATASOURCES_ROUTES.Edit, dependencies);
      expect(appEvents.publish).toHaveBeenCalledWith({ type: 'datasource-test-succeeded' });
    });

    it('publishes an app event when the test fails', async () => {
      const error: FetchError = {
        config: {
          url: '',
        },
        data: {},
        statusText: 'Bad Request',
        status: 400,
      };
      await failDataSourceTest(error);
      expect(appEvents.publish).toHaveBeenCalledWith({ type: 'datasource-test-failed' });
    });

    it('tracks the specific plugin id for Prometheus-based datasources on success', async () => {
      // Prometheus subclasses (e.g. Amazon Managed Prometheus, Azure Prometheus) override
      // this.type = 'prometheus' in their constructor, so dsApi.type is always 'prometheus'.
      // We must use dsApi.meta.id to get the actual plugin identifier.
      const dependencies: TestDataSourceDependencies = {
        getDatasourceSrv: () =>
          ({
            get: jest.fn().mockReturnValue({
              testDatasource: jest.fn().mockReturnValue({
                status: 'success',
                message: '',
              }),
              type: 'prometheus', // simulates the class-level override
              meta: { id: 'grafana-amazon-prometheus-datasource' },
              uid: 'amp-uid-1',
            }),
          }) as Pick<DataSourceSrv, 'get'>,
        getBackendSrv: getBackendSrvMock,
      };
      await thunkTester({})
        .givenThunk(testDataSource)
        .whenThunkIsDispatched('Amazon Prometheus', DATASOURCES_ROUTES.Edit, dependencies);

      expect(trackDataSourceTested).toHaveBeenCalledWith(
        expect.objectContaining({
          plugin_id: 'grafana-amazon-prometheus-datasource',
          datasource_uid: 'amp-uid-1',
          success: true,
        })
      );
    });

    it('tracks the specific plugin id for Prometheus-based datasources on failure', async () => {
      const dependencies: TestDataSourceDependencies = {
        getDatasourceSrv: () =>
          ({
            get: jest.fn().mockReturnValue({
              testDatasource: jest.fn().mockImplementation(() => {
                throw new Error('connection refused');
              }),
              type: 'prometheus', // simulates the class-level override
              meta: { id: 'grafana-azure-prometheus-datasource' },
              uid: 'azprom-uid-1',
            }),
          }) as Pick<DataSourceSrv, 'get'>,
        getBackendSrv: getBackendSrvMock,
      };
      await thunkTester({})
        .givenThunk(testDataSource)
        .whenThunkIsDispatched('Azure Prometheus', DATASOURCES_ROUTES.Edit, dependencies);

      expect(trackDataSourceTested).toHaveBeenCalledWith(
        expect.objectContaining({
          plugin_id: 'grafana-azure-prometheus-datasource',
          datasource_uid: 'azprom-uid-1',
          success: false,
        })
      );
    });
  });
});

describe('addDataSource', () => {
  it('it creates a datasource and calls trackDataSourceCreated ', async () => {
    const meta: AppPluginMeta = {
      id: 'azure-monitor',
      module: '',
      baseUrl: 'xxx',
      info: { version: '1.2.3' } as PluginMetaInfo,
      type: PluginType.datasource,
      name: 'test DS',
    };
    const dataSourceMock = { datasource: { uid: 'azure23' }, meta };
    (api.createDataSource as jest.Mock).mockResolvedValueOnce(dataSourceMock);
    (api.getDataSources as jest.Mock).mockResolvedValueOnce([]);

    await thunkTester({}).givenThunk(addDataSource).whenThunkIsDispatched(meta);

    expect(trackDataSourceCreated).toHaveBeenCalledWith({
      plugin_id: 'azure-monitor',
      plugin_version: '1.2.3',
      datasource_uid: 'azure23',
      grafana_version: '1.0',
      path: window.location.pathname,
    });
  });
});

describe('updateDataSource', () => {
  const originalToggle = config.featureToggles.grafanaAPIServerWithExperimentalAPIs;
  const originalUser = config.bootData.user;

  const served = (group: string, versions: string[]) => ({ group, versions, preferredVersion: versions[0] });

  async function savedAPIVersion(dataSource: DataSourceSettings): Promise<string | undefined> {
    await updateDataSource(dataSource)(jest.fn());
    return jest.mocked(api.updateDataSource).mock.calls[0][0].apiVersion;
  }

  beforeEach(() => {
    jest.clearAllMocks();
    config.featureToggles.grafanaAPIServerWithExperimentalAPIs = true;
    setDatasourcePluginMetas({
      cloudwatch: getMockDataSourceMeta({ id: 'cloudwatch' }),
      'grafana-postgresql-datasource': getMockDataSourceMeta({
        id: 'grafana-postgresql-datasource',
        aliasIDs: ['postgres'],
      }),
    });
  });

  afterEach(() => {
    config.featureToggles.grafanaAPIServerWithExperimentalAPIs = originalToggle;
    config.bootData.user = originalUser;
    invalidateAPIDiscovery();
    setTestFlags({});
  });

  it('saves in the version the plugin group prefers', async () => {
    setAPIDiscoveryForTesting([served('cloudwatch.datasource.grafana.app', ['v1', 'v0alpha1'])]);

    expect(await savedAPIVersion(getMockDataSource({ type: 'cloudwatch' }))).toBe('v1');
  });

  it('saves an aliased type in the version its canonical plugin group prefers', async () => {
    setAPIDiscoveryForTesting([
      served('postgres.datasource.grafana.app', ['v0alpha1']),
      served('grafana-postgresql-datasource.datasource.grafana.app', ['v1', 'v0alpha1']),
    ]);

    expect(await savedAPIVersion(getMockDataSource({ type: 'postgres' }))).toBe('v1');
  });

  it('does not take the version of the connections group for a type named after it', async () => {
    setAPIDiscoveryForTesting([served('datasource.grafana.app', ['v1'])]);

    expect(await savedAPIVersion(getMockDataSource({ type: 'datasource' }))).toBeUndefined();
  });

  it('saves without an API version when the plugin group is not served', async () => {
    setAPIDiscoveryForTesting([served('prometheus.datasource.grafana.app', ['v1'])]);

    expect(await savedAPIVersion(getMockDataSource({ type: 'cloudwatch' }))).toBeUndefined();
  });

  it('saves without an API version when discovery cannot answer', async () => {
    invalidateAPIDiscovery();
    // Discovery asks the server only with a user session, so the failed request is what leaves the answer unknown.
    config.bootData.user = { isSignedIn: true, orgRole: OrgRole.Admin } as CurrentUserDTO;
    setBackendSrv({ fetch: () => throwError(() => new Error('Network error')) } as unknown as BackendSrv);

    expect(await savedAPIVersion(getMockDataSource({ type: 'cloudwatch' }))).toBeUndefined();
    expect(api.updateDataSource).toHaveBeenCalledTimes(1);
  });

  it('leaves the version to the API layer when the new CRUD APIs save', async () => {
    setTestFlags({ [FlagKeys.DatasourcesConfigUiUseNewDatasourceCRUDAPIs]: true });
    setAPIDiscoveryForTesting([served('cloudwatch.datasource.grafana.app', ['v1'])]);

    expect(await savedAPIVersion(getMockDataSource({ type: 'cloudwatch' }))).toBeUndefined();
  });

  it('leaves the API version alone when the experimental APIs are off', async () => {
    config.featureToggles.grafanaAPIServerWithExperimentalAPIs = false;
    setAPIDiscoveryForTesting([served('cloudwatch.datasource.grafana.app', ['v1'])]);

    expect(await savedAPIVersion(getMockDataSource({ type: 'cloudwatch', apiVersion: 'v0alpha1' }))).toBe('v0alpha1');
  });
});
