import { applyPatch, type Operation } from 'fast-json-patch';
import { of } from 'rxjs';

import { type CurrentUserDTO, OrgRole, type PluginMeta } from '@grafana/data';
import { setTestFlags } from '@grafana/test-utils/unstable';

import { config } from '../../config';
import { FlagKeys } from '../../internal/openFeature/openfeature.gen';
import { invalidateCachedPromisesCache, getCachedPromise } from '../../utils/getCachedPromise';
import { type MonitoringLogger } from '../../utils/logging';
import { getAPIGroup, invalidateAPIDiscovery, setAPIDiscoveryForTesting } from '../apiDiscovery/discovery';
import { type BackendSrv, setBackendSrv } from '../backendSrv';
import { setLogger, initializeLoggersRegistry } from '../logging/registry';
import { getPluginMetaFromCache, refetchPluginMeta } from '../pluginMeta/plugins';
import { clockPanelMetaOnPrem, myOrgTestAppMeta, v0alpha1Response } from '../pluginMeta/test-fixtures/v0alpha1Response';
import { getCacheKey } from '../pluginUtils';

import { getPluginSettings } from './getPluginSettings';
import { legacyMyOrgTestAppSettings } from './test-fixtures/legacy.settings';
import { clockPanelOnPremPluginMeta, myOrgTestAppSettings, testdataPluginMeta } from './test-fixtures/v0alpha1Response';
import { type Settings as v0alpha1Settings } from './types';
import { updateAppPluginSettings } from './updateAppPluginSettings';

jest.mock('../pluginMeta/plugins', () => ({
  ...jest.requireActual('../pluginMeta/plugins'),
  getPluginMetaFromCache: jest.fn(),
  refetchPluginMeta: jest.fn(),
}));

const getPluginMetaFromCacheMock = jest.mocked(getPluginMetaFromCache);
const refetchPluginMetaMock = jest.mocked(refetchPluginMeta);
const testdata = v0alpha1Response.items.find((i) => i.spec.pluginJson.id === 'grafana-testdata-datasource')!;

describe('settings', () => {
  let backendSrv: BackendSrv;
  let logger: MonitoringLogger;

  beforeAll(() => {
    initializeLoggersRegistry();
  });

  beforeEach(() => {
    jest.clearAllMocks();
    invalidateCachedPromisesCache();
    backendSrv = {
      chunked: jest.fn(),
      delete: jest.fn(),
      fetch: jest.fn(),
      get: jest.fn(),
      patch: jest.fn(),
      post: jest.fn(),
      put: jest.fn(),
      datasourceRequest: jest.fn(),
      request: jest.fn(),
    };
    setBackendSrv(backendSrv);
    logger = {
      logDebug: jest.fn(),
      logError: jest.fn(),
      logInfo: jest.fn(),
      logMeasurement: jest.fn(),
      logWarning: jest.fn(),
    };
    setLogger('grafana/runtime.plugins.settings', logger);
  });

  describe('when plugins.useMTPluginSettings flag is enabled', () => {
    beforeAll(() => {
      setTestFlags({ [FlagKeys.PluginsUseMTPluginSettings]: true });
    });

    afterAll(() => {
      setTestFlags({});
    });

    beforeEach(() => {
      getPluginMetaFromCacheMock.mockResolvedValue(myOrgTestAppMeta);
      refetchPluginMetaMock.mockResolvedValue(myOrgTestAppMeta);
      backendSrv.get = jest.fn().mockResolvedValue(myOrgTestAppSettings);
    });

    describe('updateAppPluginSettings', () => {
      it.each([
        {
          name: 'flat settings',
          spec: { apiUrl: 'https://old.example.com' },
          expectedSpec: { apiUrl: 'https://example.com' },
        },
        { name: 'empty settings', spec: {}, expectedSpec: { apiUrl: 'https://example.com' } },
        {
          name: 'flat settings with a boolean enabled field',
          spec: { enabled: false, apiUrl: 'https://old.example.com' },
          expectedSpec: { apiUrl: 'https://example.com' },
        },
        {
          name: 'wrapped settings without jsonData',
          spec: { enabled: false },
          expectedSpec: { enabled: true, jsonData: { apiUrl: 'https://example.com' } },
        },
        {
          name: 'wrapped settings',
          spec: { enabled: false, jsonData: { apiUrl: 'https://old.example.com' } },
          expectedSpec: { enabled: true, jsonData: { apiUrl: 'https://example.com' } },
        },
      ])('preserves the read format when updating $name and caches the response', async ({ spec, expectedSpec }) => {
        const stored = {
          ...myOrgTestAppSettings,
          spec,
        };
        backendSrv.get = jest.fn().mockResolvedValue(stored);
        backendSrv.patch = jest.fn().mockImplementation(async (_url: string, patch: Operation[]) => {
          expect(patch[0]).toEqual({ op: 'test', path: '/metadata/resourceVersion', value: '' });
          const updated = applyPatch(stored, patch, true, false).newDocument;
          expect(updated).toEqual({
            ...stored,
            spec: expectedSpec,
          });
          return updated;
        });

        const response = await updateAppPluginSettings(myOrgTestAppSettings.metadata.name, {
          enabled: true,
          pinned: true,
          jsonData: { apiUrl: 'https://example.com' },
        });

        expect(backendSrv.patch).toHaveBeenCalledWith(
          '/apis/myorg-test-app/v0alpha1/namespaces/default/app/instance',
          expect.any(Array),
          { validatePath: true, headers: { 'Content-Type': 'application/json-patch+json' } }
        );
        expect(response.enabled).toBe(true);
        expect(response.jsonData).toStrictEqual({ apiUrl: 'https://example.com' });
        expect(await getPluginSettings(myOrgTestAppSettings.metadata.name)).toEqual(response);
      });

      it.each([
        { name: 'enabling an app', data: { enabled: true }, expectedSpec: { enabled: true } },
        {
          name: 'configuring an app',
          data: { jsonData: { apiUrl: 'https://example.com' } },
          expectedSpec: { enabled: false, jsonData: { apiUrl: 'https://example.com' } },
        },
        { name: 'preserving empty data', data: { jsonData: {} }, expectedSpec: { enabled: false } },
      ])('preserves the wrapped format when $name without jsonData', async ({ data, expectedSpec }) => {
        const stored = { ...myOrgTestAppSettings, spec: { enabled: false } };
        backendSrv.get = jest.fn().mockResolvedValue(stored);
        backendSrv.patch = jest.fn().mockImplementation(async (_url: string, patch: Operation[]) => {
          const updated = applyPatch(stored, patch, true, false).newDocument;
          expect(updated).toEqual({ ...stored, spec: expectedSpec });
          return updated;
        });

        const response = await updateAppPluginSettings(myOrgTestAppSettings.metadata.name, data);

        expect(backendSrv.patch).toHaveBeenCalledTimes(1);
        expect(response.enabled).toBe(expectedSpec.enabled);
        expect(response.jsonData).toEqual(expectedSpec.jsonData ?? {});
      });

      describe('when the settings are flat', () => {
        const flat = { ...myOrgTestAppSettings, spec: { apiUrl: 'https://example.com', enabled: 'plugin setting' } };

        beforeEach(() => {
          backendSrv.get = jest.fn().mockResolvedValue(flat);
          backendSrv.delete = jest.fn().mockResolvedValue({});
        });

        it.each([
          { name: 'omitted jsonData', data: { enabled: false } },
          { name: 'empty jsonData', data: { enabled: false, jsonData: {} } },
        ])('deletes the settings when disabling with $name', async ({ data }) => {
          const response = await updateAppPluginSettings(myOrgTestAppSettings.metadata.name, data);

          expect(backendSrv.delete).toHaveBeenCalledWith(
            '/apis/myorg-test-app/v0alpha1/namespaces/default/app/instance'
          );
          expect(backendSrv.patch).not.toHaveBeenCalled();
          expect(response.enabled).toBe(false);
          expect(response.jsonData).toEqual({});
        });

        it('reads the settings as disabled after they are deleted', async () => {
          await updateAppPluginSettings(myOrgTestAppSettings.metadata.name, { enabled: false });

          const response = await getPluginSettings(myOrgTestAppSettings.metadata.name);
          expect(response.enabled).toBe(false);
          expect(backendSrv.get).toHaveBeenCalledTimes(1);
        });

        it('does not delete the settings of an auto-enabled app', async () => {
          const autoEnabled = { ...myOrgTestAppMeta, spec: { ...myOrgTestAppMeta.spec } };
          autoEnabled.spec.pluginJson = { ...myOrgTestAppMeta.spec.pluginJson, autoEnabled: true };
          refetchPluginMetaMock.mockResolvedValue(autoEnabled);
          backendSrv.patch = jest.fn().mockImplementation(async (_url: string, patch: Operation[]) => {
            return applyPatch(flat, patch, true, false).newDocument;
          });

          const response = await updateAppPluginSettings(myOrgTestAppSettings.metadata.name, { enabled: false });

          expect(backendSrv.delete).not.toHaveBeenCalled();
          expect(response.enabled).toBe(true);
          expect(response.jsonData).toEqual({ apiUrl: 'https://example.com', enabled: 'plugin setting' });
        });
      });

      describe('when the settings do not exist', () => {
        const notFound = { status: 404, data: { message: 'not found' } };

        beforeEach(() => {
          backendSrv.get = jest.fn().mockRejectedValue(notFound);
        });

        it('creates the settings, which enables the app', async () => {
          backendSrv.post = jest.fn().mockImplementation(async (_url: string, body: v0alpha1Settings) => ({
            ...body,
            metadata: { ...body.metadata, resourceVersion: '1' },
          }));

          const response = await updateAppPluginSettings(myOrgTestAppSettings.metadata.name, {
            jsonData: { apiUrl: 'https://example.com' },
            secureJsonData: { apiKey: 'new-key' },
          });

          expect(backendSrv.post).toHaveBeenCalledWith('/apis/myorg-test-app/v0alpha1/namespaces/default/app', {
            apiVersion: 'myorg-test-app/v0alpha1',
            kind: 'Settings',
            metadata: { name: 'instance' },
            spec: { apiUrl: 'https://example.com' },
            secure: { apiKey: { create: 'new-key' } },
          });
          expect(response.enabled).toBe(true);
          expect(response.jsonData).toEqual({ apiUrl: 'https://example.com' });
        });

        it('does nothing when disabling', async () => {
          const response = await updateAppPluginSettings(myOrgTestAppSettings.metadata.name, { enabled: false });

          expect(backendSrv.post).not.toHaveBeenCalled();
          expect(backendSrv.delete).not.toHaveBeenCalled();
          expect(backendSrv.patch).not.toHaveBeenCalled();
          expect(response.enabled).toBe(false);
        });
      });

      it('updates secure values without changing the flat spec', async () => {
        const stored = { ...myOrgTestAppSettings, spec: { jsonData: { pluginSetting: true } } };
        backendSrv.get = jest.fn().mockResolvedValue(stored);
        backendSrv.patch = jest.fn().mockImplementation(async (_url: string, patch: Operation[]) => {
          const updated = applyPatch(stored, patch, true, false).newDocument;
          expect(updated).toEqual({
            ...stored,
            secure: { ...stored.secure, apiKey: { create: 'new-key' } },
          });
          return updated;
        });

        const response = await updateAppPluginSettings(myOrgTestAppSettings.metadata.name, {
          secureJsonData: { apiKey: 'new-key' },
        });

        expect(backendSrv.patch).toHaveBeenCalledTimes(1);
        expect(response.jsonData).toEqual({ jsonData: { pluginSetting: true } });
      });

      it('should update settings from new apis', async () => {
        // stored value
        backendSrv.get = jest.fn().mockResolvedValue({
          ...myOrgTestAppSettings,
          spec: { enabled: true, jsonData: { apiUrl: 'https://www.grafana.com/' } },
          secure: {
            apiKey: { name: 'some-secret-apiKey' },
            password: { name: 'some-secret-password' },
          },
        });

        // value after patch
        backendSrv.patch = jest.fn().mockResolvedValue({
          ...myOrgTestAppSettings,
          spec: { enabled: false, jsonData: { apiUrl: 'https://grafana.com/' } },
          secure: {
            apiKey: { name: 'some-secret-apiKey' },
            newKey: { name: 'some-secret-newKey' },
          },
        });

        const response = await updateAppPluginSettings(myOrgTestAppSettings.metadata.name, {
          enabled: false,
          pinned: false,
          jsonData: { apiUrl: 'https://grafana.com/' },
          secureJsonData: { apiKey: 'the api key', newKey: 'the new key' },
          secureJsonFields: { apiKey: true, password: false },
        });

        expect(response).toMatchObject({
          ...legacyMyOrgTestAppSettings,
          enabled: false,
          jsonData: { apiUrl: 'https://grafana.com/' },
          secureJsonFields: { apiKey: true, newKey: true },
        });
        expect(refetchPluginMetaMock).toHaveBeenCalledTimes(1);
        expect(backendSrv.patch).toHaveBeenCalledTimes(1);
        expect(backendSrv.patch).toHaveBeenCalledWith(
          '/apis/myorg-test-app/v0alpha1/namespaces/default/app/instance',
          [
            { op: 'test', path: '/metadata/resourceVersion', value: '' },
            { op: 'remove', path: '/secure/password/name' },
            {
              op: 'add',
              path: '/secure/password/remove',
              value: true,
            },
            { op: 'remove', path: '/secure/apiKey/name' },
            {
              op: 'add',
              path: '/secure/apiKey/create',
              value: 'the api key',
            },
            {
              op: 'add',
              path: '/secure/newKey',
              value: {
                create: 'the new key',
              },
            },
            {
              op: 'replace',
              path: '/spec/jsonData/apiUrl',
              value: 'https://grafana.com/',
            },
            {
              op: 'replace',
              path: '/spec/enabled',
              value: false,
            },
          ],
          { validatePath: true, headers: { 'Content-Type': 'application/json-patch+json' } }
        );
        expect(backendSrv.get).toHaveBeenCalledTimes(1);
        expect(backendSrv.get).toHaveBeenCalledWith(
          '/apis/myorg-test-app/v0alpha1/namespaces/default/app/instance',
          undefined,
          undefined,
          { showErrorAlert: false, validatePath: true }
        );
      });

      describe('when the caller passes a partial update', () => {
        const stored = {
          ...myOrgTestAppSettings,
          metadata: { ...myOrgTestAppSettings.metadata, resourceVersion: '42' },
          spec: { enabled: true, jsonData: { a: 1, b: 2 } },
          secure: { k1: { name: 'sv-k1' }, k2: { name: 'sv-k2' } },
        };

        beforeEach(() => {
          backendSrv.get = jest.fn().mockResolvedValue(stored);
          backendSrv.patch = jest.fn().mockResolvedValue(stored);
        });

        it.each<{ desc: string; data: Partial<PluginMeta>; ops: Operation[] }>([
          {
            desc: 'replaces jsonData and keeps enabled and secure values when only jsonData is passed',
            data: { jsonData: { a: 2 } },
            ops: [
              { op: 'remove', path: '/spec/jsonData/b' },
              { op: 'replace', path: '/spec/jsonData/a', value: 2 },
            ],
          },
          {
            desc: 'keeps jsonData when only enabled is passed',
            data: { enabled: false },
            ops: [{ op: 'replace', path: '/spec/enabled', value: false }],
          },
          { desc: 'sends no changes when only pinned is passed', data: { pinned: true }, ops: [] },
          { desc: 'keeps the stored jsonData when jsonData is empty', data: { jsonData: {} }, ops: [] },
          {
            desc: 'keeps the stored jsonData when jsonData only has undefined values',
            data: { jsonData: { optional: undefined } },
            ops: [],
          },
          {
            desc: 'creates only the passed secret and keeps the others',
            data: { secureJsonData: { k1: 'new' } },
            ops: [
              { op: 'remove', path: '/secure/k1/name' },
              { op: 'add', path: '/secure/k1/create', value: 'new' },
            ],
          },
          {
            desc: 'removes a secret reset to an empty string',
            data: { secureJsonData: { k1: '' } },
            ops: [
              { op: 'remove', path: '/secure/k1/name' },
              { op: 'add', path: '/secure/k1/remove', value: true },
            ],
          },
          {
            desc: 'removes a secret marked false in secureJsonFields',
            data: { secureJsonFields: { k1: false } },
            ops: [
              { op: 'remove', path: '/secure/k1/name' },
              { op: 'add', path: '/secure/k1/remove', value: true },
            ],
          },
          {
            desc: 'creates a secret entered after a reset that is still marked false in secureJsonFields',
            data: { secureJsonData: { k1: 'new' }, secureJsonFields: { k1: false } },
            ops: [
              { op: 'remove', path: '/secure/k1/name' },
              { op: 'add', path: '/secure/k1/create', value: 'new' },
            ],
          },
          {
            desc: 'sends no secure changes for a config page save without secureJsonData',
            data: { enabled: true, pinned: true, jsonData: { a: 3, b: 2 }, secureJsonFields: { k1: true, k2: true } },
            ops: [{ op: 'replace', path: '/spec/jsonData/a', value: 3 }],
          },
        ])('$desc', async ({ data, ops }) => {
          await updateAppPluginSettings(myOrgTestAppSettings.metadata.name, data);

          expect(backendSrv.patch).toHaveBeenCalledTimes(1);
          expect(backendSrv.patch).toHaveBeenCalledWith(
            '/apis/myorg-test-app/v0alpha1/namespaces/default/app/instance',
            [{ op: 'test', path: '/metadata/resourceVersion', value: '42' }, ...ops],
            { validatePath: true, headers: { 'Content-Type': 'application/json-patch+json' } }
          );
        });
      });

      it('should cache updated settings from new apis', async () => {
        // stored value
        backendSrv.get = jest.fn().mockResolvedValue({
          ...myOrgTestAppSettings,
          spec: { enabled: true, jsonData: { apiUrl: 'https://www.grafana.com/' } },
          secure: {
            apiKey: { name: 'some-secret-apiKey' },
            password: { name: 'some-secret-password' },
          },
        });

        // value after patch
        backendSrv.patch = jest.fn().mockResolvedValue({
          ...myOrgTestAppSettings,
          spec: { enabled: false, jsonData: { apiUrl: 'https://grafana.com/' } },
          secure: {
            apiKey: { name: 'some-secret-apiKey' },
            newKey: { name: 'some-secret-newKey' },
          },
        });

        const before = await getCachedPromise(async () => {}, { cacheKey: 'getAppPluginSettings-myorg-test-app' });
        const response = await updateAppPluginSettings(myOrgTestAppSettings.metadata.name, {
          enabled: false,
          pinned: false,
          jsonData: { apiUrl: 'https://grafana.com/' },
          secureJsonData: { apiKey: 'the api key', newKey: 'the new key' },
          secureJsonFields: { apiKey: true, password: false },
        });
        const cached = await getCachedPromise(async () => ({}) as v0alpha1Settings, {
          cacheKey: getCacheKey('myorg-test-app'),
        });

        expect(before).not.toBe(cached);
        expect(response?.enabled).toBe(cached.spec.enabled);
        expect(response?.jsonData).toBe(cached.spec.jsonData);
        expect(cached?.secure).toEqual({
          apiKey: { name: 'some-secret-apiKey' },
          newKey: { name: 'some-secret-newKey' },
        });
      });

      it('should just map panel plugins', async () => {
        refetchPluginMetaMock.mockResolvedValue(clockPanelMetaOnPrem);

        const result = await updateAppPluginSettings(clockPanelMetaOnPrem.spec.pluginJson.id, {});

        expect(result).toEqual(clockPanelOnPremPluginMeta);
        expect(backendSrv.post).not.toHaveBeenCalled();
        expect(backendSrv.get).not.toHaveBeenCalled();
      });

      it('should just map data source plugins', async () => {
        refetchPluginMetaMock.mockResolvedValue(testdata);

        const result = await updateAppPluginSettings(testdata.spec.pluginJson.id, {});

        expect(result).toEqual(testdataPluginMeta);
        expect(backendSrv.post).not.toHaveBeenCalled();
        expect(backendSrv.get).not.toHaveBeenCalled();
      });

      it('should throw when meta is null', async () => {
        refetchPluginMetaMock.mockResolvedValue(null);
        backendSrv.post = jest.fn().mockResolvedValue(undefined);
        backendSrv.get = jest.fn().mockResolvedValue(legacyMyOrgTestAppSettings);

        const response = await updateAppPluginSettings(legacyMyOrgTestAppSettings.id, { enabled: true });

        expect(response).toEqual(legacyMyOrgTestAppSettings);
        expect(backendSrv.get).toHaveBeenCalledTimes(1);
        expect(backendSrv.get).toHaveBeenCalledWith('/api/plugins/myorg-test-app/settings', undefined, undefined, {
          showErrorAlert: false,
          validatePath: true,
        });
        expect(backendSrv.post).toHaveBeenCalledTimes(1);
        expect(backendSrv.post).toHaveBeenCalledWith(
          '/api/plugins/myorg-test-app/settings',
          { enabled: true },
          { validatePath: true }
        );
      });

      it('should reject invalid plugin IDs without making a request', async () => {
        await expect(updateAppPluginSettings('text/secret?x=', { enabled: true })).rejects.toThrow(
          'Invalid plugin ID \"text/secret?x=\"'
        );

        expect(backendSrv.get).not.toHaveBeenCalled();
        expect(getPluginMetaFromCacheMock).not.toHaveBeenCalled();
      });
    });
  });

  describe('when plugins.useMTPluginSettings flag is disabled', () => {
    beforeAll(() => {
      setTestFlags({ [FlagKeys.PluginsUseMTPluginSettings]: false });
    });

    afterAll(() => {
      setTestFlags({});
    });

    beforeEach(() => {
      backendSrv.get = jest.fn().mockResolvedValue(legacyMyOrgTestAppSettings);
    });

    describe('updateAppPluginSettings', () => {
      it('always sends wrapped settings to the legacy API', async () => {
        backendSrv.post = jest.fn().mockResolvedValue(undefined);

        const response = await updateAppPluginSettings(myOrgTestAppSettings.metadata.name, {
          enabled: false,
          pinned: false,
          jsonData: { apiUrl: 'https://grafana.com/' },
          secureJsonData: { apiKey: 'the api key', password: 'the password', newKey: 'the new key' },
          secureJsonFields: { apiKey: true, password: false },
        });

        expect(response).toMatchObject(legacyMyOrgTestAppSettings);
        expect(backendSrv.post).toHaveBeenCalledTimes(1);
        expect(backendSrv.post).toHaveBeenCalledWith(
          '/api/plugins/myorg-test-app/settings',
          {
            enabled: false,
            pinned: false,
            jsonData: { apiUrl: 'https://grafana.com/' },
            secureJsonData: { apiKey: 'the api key', password: 'the password', newKey: 'the new key' },
            secureJsonFields: { apiKey: true, password: false },
          },
          { validatePath: true }
        );
        expect(backendSrv.get).toHaveBeenCalledTimes(1);
        expect(backendSrv.get).toHaveBeenCalledWith('/api/plugins/myorg-test-app/settings', undefined, undefined, {
          showErrorAlert: false,
          validatePath: true,
        });
      });

      it('should reject invalid plugin IDs without making a request', async () => {
        await expect(updateAppPluginSettings('text/secret?x=', { enabled: true })).rejects.toThrow(
          'Invalid plugin ID \"text/secret?x=\"'
        );

        expect(backendSrv.get).not.toHaveBeenCalled();
        expect(getPluginMetaFromCacheMock).not.toHaveBeenCalled();
      });
    });
  });

  describe('API discovery', () => {
    const originalUser = config.bootData.user;
    const cachedGroup = { group: 'myorg-test-app', versions: ['v0alpha1'], preferredVersion: 'v0alpha1' };
    const serverGroupList = {
      groups: [
        {
          name: 'myorg-test-app',
          versions: [{ groupVersion: 'myorg-test-app/v1', version: 'v1' }],
          preferredVersion: { groupVersion: 'myorg-test-app/v1', version: 'v1' },
        },
      ],
    };

    // The cache and the server disagree on the preferred version, so the answer shows which one discovery used.
    async function discoveredPreferredVersion(): Promise<string | undefined> {
      backendSrv.fetch = jest.fn().mockReturnValue(of({ data: serverGroupList }));
      return (await getAPIGroup(cachedGroup.group))?.preferredVersion;
    }

    beforeEach(() => {
      // eslint-disable-next-line @typescript-eslint/consistent-type-assertions
      config.bootData.user = { isSignedIn: true, orgRole: OrgRole.Admin } as CurrentUserDTO;
      setAPIDiscoveryForTesting([cachedGroup]);
    });

    afterEach(() => {
      config.bootData.user = originalUser;
      invalidateAPIDiscovery();
    });

    describe('when plugins.useMTPluginSettings flag is enabled', () => {
      const storedSettings = { ...myOrgTestAppSettings, spec: { ...myOrgTestAppSettings.spec, enabled: true } };

      beforeAll(() => {
        setTestFlags({ [FlagKeys.PluginsUseMTPluginSettings]: true });
      });

      afterAll(() => {
        setTestFlags({});
      });

      beforeEach(() => {
        refetchPluginMetaMock.mockResolvedValue(myOrgTestAppMeta);
        backendSrv.get = jest.fn().mockResolvedValue(storedSettings);
        backendSrv.patch = jest.fn().mockResolvedValue(storedSettings);
      });

      it('asks the server again after the update disables the app', async () => {
        await updateAppPluginSettings(cachedGroup.group, { enabled: false });

        await expect(discoveredPreferredVersion()).resolves.toBe('v1');
      });

      it('asks the server again after enabling wrapped settings without jsonData', async () => {
        backendSrv.get = jest.fn().mockResolvedValue({ ...storedSettings, spec: { enabled: false } });

        await updateAppPluginSettings(cachedGroup.group, { enabled: true });

        await expect(discoveredPreferredVersion()).resolves.toBe('v1');
      });

      it('keeps the cached answer when the update sets the stored enabled value', async () => {
        await updateAppPluginSettings(cachedGroup.group, { enabled: true });

        await expect(discoveredPreferredVersion()).resolves.toBe('v0alpha1');
      });

      it('asks the server again after disabling flat settings deletes them', async () => {
        backendSrv.get = jest.fn().mockResolvedValue({ ...storedSettings, spec: { apiUrl: 'https://example.com' } });
        backendSrv.delete = jest.fn().mockResolvedValue({});

        await updateAppPluginSettings(cachedGroup.group, { enabled: false });

        await expect(discoveredPreferredVersion()).resolves.toBe('v1');
      });

      it('keeps the cached answer when the update omits enabled', async () => {
        await updateAppPluginSettings(cachedGroup.group, { jsonData: { apiUrl: 'https://grafana.com/' } });

        await expect(discoveredPreferredVersion()).resolves.toBe('v0alpha1');
      });

      it('keeps the cached answer when the update fails', async () => {
        const failure = new Error('update failed');
        backendSrv.patch = jest.fn().mockRejectedValue(failure);

        await expect(updateAppPluginSettings(cachedGroup.group, { enabled: false })).rejects.toBe(failure);

        await expect(discoveredPreferredVersion()).resolves.toBe('v0alpha1');
      });
    });

    describe('when the update goes to the legacy API', () => {
      beforeEach(() => {
        backendSrv.get = jest.fn().mockResolvedValue(legacyMyOrgTestAppSettings);
        backendSrv.post = jest.fn().mockResolvedValue(undefined);
      });

      describe('because plugins.useMTPluginSettings flag is disabled', () => {
        beforeAll(() => {
          setTestFlags({ [FlagKeys.PluginsUseMTPluginSettings]: false });
        });

        afterAll(() => {
          setTestFlags({});
        });

        it.each([true, false])('asks the server again after setting enabled to %s', async (enabled) => {
          await updateAppPluginSettings(cachedGroup.group, { enabled });

          await expect(discoveredPreferredVersion()).resolves.toBe('v1');
        });

        // The legacy endpoint stores an omitted `enabled` as false, so this update disables the app.
        it('asks the server again after the update omits enabled', async () => {
          await updateAppPluginSettings(cachedGroup.group, { jsonData: { apiUrl: 'https://grafana.com/' } });

          await expect(discoveredPreferredVersion()).resolves.toBe('v1');
        });

        it('keeps the cached answer when the update fails', async () => {
          const failure = new Error('update failed');
          backendSrv.post = jest.fn().mockRejectedValue(failure);

          await expect(updateAppPluginSettings(cachedGroup.group, { enabled: true })).rejects.toBe(failure);

          await expect(discoveredPreferredVersion()).resolves.toBe('v0alpha1');
        });
      });

      describe('because the plugin meta is missing', () => {
        beforeAll(() => {
          setTestFlags({ [FlagKeys.PluginsUseMTPluginSettings]: true });
        });

        afterAll(() => {
          setTestFlags({});
        });

        it('asks the server again after the update omits enabled', async () => {
          refetchPluginMetaMock.mockResolvedValue(null);

          await updateAppPluginSettings(cachedGroup.group, { jsonData: { apiUrl: 'https://grafana.com/' } });

          await expect(discoveredPreferredVersion()).resolves.toBe('v1');
        });
      });
    });
  });
});
