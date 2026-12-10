import { configureStore } from '@reduxjs/toolkit';
import { from, map } from 'rxjs';

import { AppEvents, type CurrentUserDTO, OrgRole } from '@grafana/data';
import {
  type BackendSrv,
  type BackendSrvRequest,
  config,
  getAPIGroup,
  invalidateAPIDiscovery,
  setBackendSrv,
} from '@grafana/runtime';
import { setAPIDiscoveryForTesting } from '@grafana/runtime/internal';
import { appEvents } from 'app/core/app_events';

import { installPlugin, uninstallPlugin } from '../api';
import { PluginStatus } from '../types';

import { install, uninstall } from './actions';

jest.mock('../api', () => ({
  ...jest.requireActual('../api'),
  installPlugin: jest.fn(),
  uninstallPlugin: jest.fn(),
}));

jest.mock('../../datasource_srv', () => ({
  getDatasourceSrv: () => ({ reload: jest.fn() }),
}));

jest.mock('@grafana/runtime/internal', () => ({
  ...jest.requireActual('@grafana/runtime/internal'),
  refetchPluginMetasAfterPluginChange: jest.fn(),
}));

const installPluginMock = jest.mocked(installPlugin);
const uninstallPluginMock = jest.mocked(uninstallPlugin);

function setup() {
  return configureStore({ reducer: (state = {}) => state });
}

describe('install thunk', () => {
  beforeEach(() => {
    jest.spyOn(console, 'error').mockImplementation(() => undefined);
  });

  afterEach(() => {
    jest.restoreAllMocks();
  });

  it('should reject with the id and message when the install fails with a plain error', async () => {
    installPluginMock.mockRejectedValue(
      new Error('Failed to install plugin myorg-test-panel 500:Internal Server Error')
    );

    const result = await setup().dispatch(install({ id: 'myorg-test-panel', version: '1.5.0' }));

    expect(result.payload).toEqual({
      id: 'myorg-test-panel',
      message: 'Failed to install plugin myorg-test-panel 500:Internal Server Error',
    });
  });

  it('should reject with a generic message when the failure is not an error', async () => {
    installPluginMock.mockRejectedValue('nope');

    const result = await setup().dispatch(install({ id: 'myorg-test-panel', version: '1.5.0' }));

    expect(result.payload).toBe('Unknown error.');
  });
});

describe('uninstall thunk', () => {
  beforeEach(() => {
    jest.spyOn(console, 'error').mockImplementation(() => undefined);
    jest.spyOn(appEvents, 'emit');
  });

  afterEach(() => {
    jest.restoreAllMocks();
  });

  it('should show an error alert when the uninstall fails with a plain error', async () => {
    uninstallPluginMock.mockRejectedValue(
      new Error('Failed to uninstall plugin myorg-test-panel 500:Internal Server Error')
    );

    const result = await setup().dispatch(uninstall('myorg-test-panel'));

    expect(result.payload).toBe('Unknown error.');
    expect(appEvents.emit).toHaveBeenCalledWith(AppEvents.alertError, [
      'Failed to uninstall plugin myorg-test-panel 500:Internal Server Error',
    ]);
  });

  it('should not add a second alert when the failure is a FetchError', async () => {
    uninstallPluginMock.mockRejectedValue({ status: 500, data: { message: 'boom' } });

    const result = await setup().dispatch(uninstall('myorg-test-panel'));

    expect(result.payload).toBe('Unknown error.');
    expect(appEvents.emit).not.toHaveBeenCalled();
  });
});

describe('API discovery after plugin changes', () => {
  const originalUser = config.bootData.user;
  const pluginId = 'myorg-test-app';
  const cachedGroup = { group: pluginId, versions: ['v0alpha1'], preferredVersion: 'v0alpha1' };
  const serverGroupList = {
    groups: [
      {
        name: pluginId,
        versions: [{ groupVersion: `${pluginId}/v1`, version: 'v1' }],
        preferredVersion: { groupVersion: `${pluginId}/v1`, version: 'v1' },
      },
    ],
  };

  type Routes = Record<string, () => Promise<unknown>>;

  const defaultRoutes: Routes = {
    '/api/frontend/settings': () => Promise.resolve({}),
    '/apis': () => Promise.resolve(serverGroupList),
  };

  const backendGet = jest.fn();
  const backendFetch = jest.fn();

  // The thunks read the frontend settings with `get`, while discovery requests with `fetch`.
  function respondTo(overrides: Routes = {}) {
    const routes = { ...defaultRoutes, ...overrides };
    const respond = (url: string) => routes[url]?.() ?? Promise.reject(new Error(`unexpected request to ${url}`));
    backendGet.mockImplementation(respond);
    backendFetch.mockImplementation(({ url }: BackendSrvRequest) => from(respond(url)).pipe(map((data) => ({ data }))));
  }

  // The cache and the server disagree on the preferred version, so the answer shows which one discovery used.
  async function discoveredPreferredVersion(): Promise<string | undefined> {
    return (await getAPIGroup(pluginId))?.preferredVersion;
  }

  beforeEach(() => {
    jest.clearAllMocks();
    jest.spyOn(console, 'error').mockImplementation(() => undefined);
    // eslint-disable-next-line @typescript-eslint/consistent-type-assertions
    config.bootData.user = { isSignedIn: true, orgRole: OrgRole.Admin } as CurrentUserDTO;
    // eslint-disable-next-line @typescript-eslint/consistent-type-assertions
    setBackendSrv({ get: backendGet, fetch: backendFetch } as unknown as BackendSrv);
    respondTo();
    installPluginMock.mockResolvedValue(undefined);
    uninstallPluginMock.mockResolvedValue(undefined);
    setAPIDiscoveryForTesting([cachedGroup]);
  });

  afterEach(() => {
    jest.restoreAllMocks();
    invalidateAPIDiscovery();
  });

  afterAll(() => {
    config.bootData.user = originalUser;
  });

  describe.each([PluginStatus.INSTALL, PluginStatus.UPDATE, PluginStatus.DOWNGRADE])('install (%s)', (installType) => {
    const runInstall = () => setup().dispatch(install({ id: pluginId, version: '1.0.0', installType }));

    it('asks the server again after it succeeds', async () => {
      const action = await runInstall();

      expect(action.type).toBe(install.fulfilled.type);
      await expect(discoveredPreferredVersion()).resolves.toBe('v1');
    });

    it('asks the server again when refreshing after it fails', async () => {
      respondTo({ '/api/frontend/settings': () => Promise.reject(new Error('settings failed')) });

      const action = await runInstall();

      expect(action.type).toBe(install.fulfilled.type);
      await expect(discoveredPreferredVersion()).resolves.toBe('v1');
    });

    it('keeps the cached answer when it fails', async () => {
      installPluginMock.mockRejectedValue(new Error('install failed'));

      const action = await runInstall();

      expect(action.type).toBe(install.rejected.type);
      await expect(discoveredPreferredVersion()).resolves.toBe('v0alpha1');
    });
  });

  describe('uninstall', () => {
    const runUninstall = () => setup().dispatch(uninstall(pluginId));

    it('asks the server again after it succeeds', async () => {
      const action = await runUninstall();

      expect(action.type).toBe(uninstall.fulfilled.type);
      await expect(discoveredPreferredVersion()).resolves.toBe('v1');
    });

    it('asks the server again when refreshing after it fails', async () => {
      respondTo({ '/api/frontend/settings': () => Promise.reject(new Error('settings failed')) });

      const action = await runUninstall();

      expect(action.type).toBe(uninstall.fulfilled.type);
      await expect(discoveredPreferredVersion()).resolves.toBe('v1');
    });

    it('keeps the cached answer when it fails', async () => {
      uninstallPluginMock.mockRejectedValue(new Error('uninstall failed'));

      const action = await runUninstall();

      expect(action.type).toBe(uninstall.rejected.type);
      await expect(discoveredPreferredVersion()).resolves.toBe('v0alpha1');
    });
  });
});
