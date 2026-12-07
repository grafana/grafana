import { setTestFlags } from '@grafana/test-utils/unstable';

import { FlagKeys } from '../../internal/openFeature/openfeature.gen';
import { getCachedPromise, invalidateCachedPromisesCache } from '../../utils/getCachedPromise';
import { type BackendSrv, setBackendSrv } from '../backendSrv';
import { getLogger, initializeLoggersRegistry, setLogger } from '../logging/registry';
import { getPluginMetaFromCache } from '../pluginMeta/plugins';
import { clockPanelMetaOnPrem, myOrgTestAppMeta } from '../pluginMeta/test-fixtures/v0alpha1Response';
import { getCacheKey } from '../pluginUtils';

import { getPluginResourcesBaseUrl, getPluginSettingsObject, updatePluginSettingsObject } from './settingsObject';
import { legacyMyOrgTestAppSettings } from './test-fixtures/legacy.settings';
import { myOrgTestAppSettings } from './test-fixtures/v0alpha1Response';
import { type Settings as v0alpha1Settings } from './types';

jest.mock('../pluginMeta/plugins', () => ({
  ...jest.requireActual('../pluginMeta/plugins'),
  getPluginMetaFromCache: jest.fn(),
}));

const getPluginMetaFromCacheMock = jest.mocked(getPluginMetaFromCache);
const URL = '/apis/myorg-test-app/v0alpha1/namespaces/default/app/instance';

const stored: v0alpha1Settings = {
  ...myOrgTestAppSettings,
  metadata: {
    ...myOrgTestAppSettings.metadata,
    resourceVersion: '7',
    annotations: { 'grafana.app/managedBy': 'file-provisioning', 'grafana.app/managerId': 'apps.yaml' },
  },
};

describe('plugin settings object', () => {
  let backendSrv: BackendSrv;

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
    setLogger('grafana/runtime.plugins.settings', {
      logDebug: jest.fn(),
      logError: jest.fn(),
      logInfo: jest.fn(),
      logMeasurement: jest.fn(),
      logWarning: jest.fn(),
    });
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
      backendSrv.get = jest.fn().mockResolvedValue(stored);
    });

    it('reads the settings object with annotations, version and secure key names', async () => {
      const settings = await getPluginSettingsObject('myorg-test-app');

      expect(backendSrv.get).toHaveBeenCalledWith(URL, undefined, undefined, expect.anything());
      expect(settings).toEqual({
        pluginId: 'myorg-test-app',
        source: 'app-platform',
        namespace: 'default',
        resourceVersion: '7',
        annotations: { 'grafana.app/managedBy': 'file-provisioning', 'grafana.app/managerId': 'apps.yaml' },
        enabled: true,
        pinned: false,
        jsonData: { apiUrl: 'http://api-url.com' },
        secureKeys: ['apiKey', 'password'],
      });
    });

    it('always refetches, so the version is current', async () => {
      await getPluginSettingsObject('myorg-test-app');
      await getPluginSettingsObject('myorg-test-app');

      expect(backendSrv.get).toHaveBeenCalledTimes(2);
    });

    it('counts secrets still in the legacy row as configured', async () => {
      backendSrv.get = jest.fn().mockResolvedValue({
        ...stored,
        metadata: {
          ...stored.metadata,
          annotations: { 'settings.grafana.app/legacy-secrets': JSON.stringify(['openAIKey', 'apiKey', 3]) },
        },
      });

      const settings = await getPluginSettingsObject('myorg-test-app');

      expect(settings.secureKeys).toEqual(['apiKey', 'password', 'openAIKey']);
    });

    it('ignores a malformed legacy-secrets annotation', async () => {
      backendSrv.get = jest.fn().mockResolvedValue({
        ...stored,
        metadata: { ...stored.metadata, annotations: { 'settings.grafana.app/legacy-secrets': '[oops' } },
      });

      expect((await getPluginSettingsObject('myorg-test-app')).secureKeys).toEqual(['apiKey', 'password']);
    });

    it('routes plugin resources through the settings API subresource', async () => {
      expect(await getPluginResourcesBaseUrl('myorg-test-app')).toBe(`${URL}/resources`);
    });

    it('keeps plugin resources of non-app plugins on the legacy endpoint', async () => {
      getPluginMetaFromCacheMock.mockResolvedValue(clockPanelMetaOnPrem);

      expect(await getPluginResourcesBaseUrl('grafana-clock-panel')).toBe('/api/plugins/grafana-clock-panel/resources');
    });

    it('patches with a version test, creates and removes secrets, and replaces the cache', async () => {
      const updated = { ...stored, spec: { ...stored.spec, jsonData: { apiUrl: 'https://new.example.com' } } };
      backendSrv.patch = jest.fn().mockResolvedValue(updated);

      const result = await updatePluginSettingsObject('myorg-test-app', {
        jsonData: { apiUrl: 'https://new.example.com' },
        secure: { apiKey: 'new key', password: null, unknown: null },
      });

      expect(backendSrv.patch).toHaveBeenCalledWith(
        URL,
        [
          { op: 'test', path: '/metadata/resourceVersion', value: '7' },
          { op: 'remove', path: '/secure/password/name' },
          { op: 'add', path: '/secure/password/remove', value: true },
          { op: 'remove', path: '/secure/apiKey/name' },
          { op: 'add', path: '/secure/apiKey/create', value: 'new key' },
          { op: 'replace', path: '/spec/jsonData/apiUrl', value: 'https://new.example.com' },
        ],
        expect.objectContaining({
          params: undefined,
          headers: { 'Content-Type': 'application/json-patch+json' },
        })
      );
      expect(result).toMatchObject({ dryRun: false, dryRunSupported: true });
      expect(result.settings?.jsonData).toEqual({ apiUrl: 'https://new.example.com' });
      await expect(
        getCachedPromise(() => Promise.resolve(), { cacheKey: getCacheKey('myorg-test-app') })
      ).resolves.toBe(updated);
    });

    it('sends a dry run without touching the cache', async () => {
      backendSrv.patch = jest.fn().mockResolvedValue(stored);
      await getPluginSettingsObject('myorg-test-app');

      const result = await updatePluginSettingsObject('myorg-test-app', { enabled: false }, { dryRun: true });

      expect(backendSrv.patch).toHaveBeenCalledWith(
        URL,
        [
          { op: 'test', path: '/metadata/resourceVersion', value: '7' },
          { op: 'replace', path: '/spec/enabled', value: false },
        ],
        expect.objectContaining({ params: { dryRun: 'All' } })
      );
      expect(result).toMatchObject({ dryRun: true, dryRunSupported: true, settings: { resourceVersion: '7' } });
    });

    it('writes the caller version so the server rejects edits of an older object', async () => {
      backendSrv.patch = jest.fn().mockResolvedValue(stored);

      await updatePluginSettingsObject('myorg-test-app', { pinned: true }, { resourceVersion: '5' });

      expect(jest.mocked(backendSrv.patch).mock.calls[0][1]).toEqual([
        { op: 'test', path: '/metadata/resourceVersion', value: '7' },
        { op: 'replace', path: '/metadata/resourceVersion', value: '5' },
        { op: 'replace', path: '/spec/pinned', value: true },
      ]);
    });

    it('adds the note to an object that has no annotations yet', async () => {
      backendSrv.get = jest
        .fn()
        .mockResolvedValue({ ...stored, metadata: { ...stored.metadata, annotations: undefined } });
      backendSrv.patch = jest.fn().mockResolvedValue(stored);

      await updatePluginSettingsObject('myorg-test-app', { pinned: true }, { message: 'Copied from a.example.com' });

      expect(jest.mocked(backendSrv.patch).mock.calls[0][1]).toContainEqual({
        op: 'add',
        path: '/metadata/annotations',
        value: { 'grafana.app/message': 'Copied from a.example.com' },
      });
    });

    it('passes server errors through unchanged, and logs them without the request', async () => {
      const error = { status: 422, data: { kind: 'Status', details: { causes: [] } }, config: { data: 'new key' } };
      backendSrv.patch = jest.fn().mockRejectedValue(error);

      await expect(updatePluginSettingsObject('myorg-test-app', { pinned: true })).rejects.toBe(error);
      const [[logged]] = jest.mocked(getLogger('grafana/runtime.plugins.settings').logError).mock.calls;
      expect(JSON.stringify(logged.cause)).not.toContain('new key');
    });

    it('uses the legacy endpoint for plugins that are not apps', async () => {
      getPluginMetaFromCacheMock.mockResolvedValue(clockPanelMetaOnPrem);
      backendSrv.get = jest.fn().mockResolvedValue(legacyMyOrgTestAppSettings);

      const settings = await getPluginSettingsObject('grafana-clock-panel');

      expect(backendSrv.get).toHaveBeenCalledWith(
        '/api/plugins/grafana-clock-panel/settings',
        undefined,
        undefined,
        expect.anything()
      );
      expect(settings.source).toBe('legacy');
    });
  });

  describe('when plugins.useMTPluginSettings flag is disabled', () => {
    beforeEach(() => {
      backendSrv.get = jest.fn().mockResolvedValue(legacyMyOrgTestAppSettings);
    });

    it('reads the legacy settings without annotations or version', async () => {
      const settings = await getPluginSettingsObject('myorg-test-app');

      expect(getPluginMetaFromCacheMock).not.toHaveBeenCalled();
      expect(settings).toEqual({
        pluginId: 'myorg-test-app',
        source: 'legacy',
        namespace: 'default',
        annotations: {},
        enabled: legacyMyOrgTestAppSettings.enabled,
        pinned: legacyMyOrgTestAppSettings.pinned,
        jsonData: { apiUrl: 'http://api-url.com' },
        secureKeys: ['apiKey', 'password'],
      });
    });

    it('routes plugin resources to the legacy endpoint', async () => {
      expect(await getPluginResourcesBaseUrl('myorg-test-app')).toBe('/api/plugins/myorg-test-app/resources');
    });

    it('posts the full row with secrets to set or clear', async () => {
      backendSrv.post = jest.fn().mockResolvedValue(undefined);

      const result = await updatePluginSettingsObject('myorg-test-app', {
        jsonData: { apiUrl: 'https://new.example.com' },
        secure: { apiKey: 'new key', password: null },
      });

      expect(backendSrv.post).toHaveBeenCalledWith(
        '/api/plugins/myorg-test-app/settings',
        {
          enabled: legacyMyOrgTestAppSettings.enabled,
          pinned: legacyMyOrgTestAppSettings.pinned,
          jsonData: { apiUrl: 'https://new.example.com' },
          secureJsonData: { apiKey: 'new key', password: '' },
        },
        expect.anything()
      );
      expect(backendSrv.get).toHaveBeenCalledTimes(2);
      expect(result).toMatchObject({ dryRun: false, dryRunSupported: true, settings: { source: 'legacy' } });
    });

    it('passes a failed write through unchanged, and logs it without the request', async () => {
      const error = { status: 400, data: {}, config: { data: { secureJsonData: { apiKey: 'new key' } } } };
      backendSrv.post = jest.fn().mockRejectedValue(error);

      await expect(updatePluginSettingsObject('myorg-test-app', { secure: { apiKey: 'new key' } })).rejects.toBe(error);
      const [[logged]] = jest.mocked(getLogger('grafana/runtime.plugins.settings').logError).mock.calls;
      expect(JSON.stringify(logged.cause)).not.toContain('new key');
    });

    it('reports that a dry run is unsupported and sends nothing', async () => {
      const result = await updatePluginSettingsObject('myorg-test-app', { enabled: false }, { dryRun: true });

      expect(result).toEqual({ dryRun: true, dryRunSupported: false });
      expect(backendSrv.post).not.toHaveBeenCalled();
      expect(backendSrv.get).not.toHaveBeenCalled();
    });
  });
});
