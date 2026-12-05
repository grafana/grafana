import { type CurrentUserDTO, OrgRole } from '@grafana/data';
import { setTestFlags } from '@grafana/test-utils/unstable';

import { config } from '../../config';
import { FlagKeys } from '../../internal/openFeature/openfeature.gen';
import { TracedError } from '../../utils/TracedError';
import { invalidateCachedPromisesCache } from '../../utils/getCachedPromise';
import { type BackendSrv, type BackendSrvRequest, type FetchError, setBackendSrv } from '../backendSrv';
import { getLogger, setLogger } from '../logging/registry';

import {
  getPluginMetaFromCache,
  getPluginMetasUrl,
  initPluginMetas,
  installPluginMeta,
  refetchPluginMeta,
  refetchPluginMetas,
  uninstallPluginMeta,
} from './plugins';
import { v0alpha1Meta } from './test-fixtures/v0alpha1Response';

const originalFetch = global.fetch;
const originalUser = config.bootData.user;
const metasUrl = 'apis/plugins.grafana.app/v0alpha1/namespaces/default/metas';
const backendGet = jest.fn<
  Promise<unknown>,
  [string, unknown, string | undefined, Partial<BackendSrvRequest> | undefined]
>();

function fetchError(status: number, statusText: string): FetchError {
  return { status, statusText, data: {}, config: { url: metasUrl }, traceId: 'trace-id' };
}

function setBootUser(user: Partial<CurrentUserDTO> | undefined) {
  // eslint-disable-next-line @typescript-eslint/consistent-type-assertions
  config.bootData.user = user as CurrentUserDTO;
}

function metasResponse() {
  return Promise.resolve({ items: [v0alpha1Meta] });
}

function failMetasWith(status: number, statusText: string) {
  return Promise.reject(fetchError(status, statusText));
}

beforeEach(() => {
  jest.clearAllMocks();
  backendGet.mockReset();
  setBackendSrv({ get: backendGet } as unknown as BackendSrv);
  setBootUser({ isSignedIn: true, orgRole: OrgRole.Viewer });
  invalidateCachedPromisesCache();
  // can't use mockLogger here because that would cause a circular dependency between @grafana/runtime and @grafana/test-utils
  setLogger('grafana/runtime.utils.getCachedPromise', {
    logDebug: jest.fn(),
    logError: jest.fn(),
    logInfo: jest.fn(),
    logMeasurement: jest.fn(),
    logWarning: jest.fn(),
  });
  setLogger('grafana/runtime.plugins.meta', {
    logDebug: jest.fn(),
    logError: jest.fn(),
    logInfo: jest.fn(),
    logMeasurement: jest.fn(),
    logWarning: jest.fn(),
  });
});

afterEach(() => {
  global.fetch = originalFetch;
});

afterAll(() => {
  config.bootData.user = originalUser;
});

describe('when plugins.useMTPlugins flag is enabled', () => {
  beforeAll(() => {
    setTestFlags({ [FlagKeys.PluginsUseMTPlugins]: true });
  });

  afterAll(() => {
    setTestFlags({});
  });

  describe('and cache is not initialized', () => {
    it('initPluginMetas should call loadPluginMetas and return correct result if response is ok', async () => {
      backendGet.mockImplementation(metasResponse);
      global.fetch = jest.fn();

      const response = await initPluginMetas();

      expect(response).not.toBeNull();
      expect(response?.items).toHaveLength(1);
      expect(response?.items[0]).toBe(v0alpha1Meta);
      expect(backendGet).toHaveBeenCalledTimes(1);
      expect(global.fetch).not.toHaveBeenCalled();
    });

    it('initPluginMetas should request the metas through backendSrv without an error alert', async () => {
      backendGet.mockImplementation(metasResponse);

      await initPluginMetas();

      expect(backendGet).toHaveBeenCalledWith(metasUrl, undefined, undefined, { showErrorAlert: false });
    });
  });

  describe('and cache is initialized', () => {
    it('initPluginMetas should call loadPluginMetas once', async () => {
      backendGet.mockImplementation(metasResponse);

      await initPluginMetas();
      await initPluginMetas();
      await initPluginMetas();

      expect(backendGet).toHaveBeenCalledTimes(1);
      expect(backendGet).toHaveBeenCalledWith(metasUrl, undefined, undefined, expect.any(Object));
    });

    it('initPluginMetas should call loadPluginMetas again if refetchPluginMetas is called', async () => {
      backendGet.mockImplementation(metasResponse);

      await initPluginMetas();
      await refetchPluginMetas();
      await initPluginMetas();

      expect(backendGet).toHaveBeenCalledTimes(2);
      expect(backendGet).toHaveBeenCalledWith(metasUrl, undefined, undefined, expect.any(Object));
    });
  });

  describe('and errors occur', () => {
    const cachedPromiseKey = expect.stringMatching(/^loadPluginMetas:-?\d+$/);

    it('initPluginMetas should log once and resolve to null when the request fails', async () => {
      backendGet
        .mockImplementationOnce(() => failMetasWith(500, 'Internal Server Error'))
        .mockImplementation(metasResponse);

      const first = await initPluginMetas();
      const second = await initPluginMetas();
      const third = await initPluginMetas();

      expect(first).toBeNull();
      expect(second).toStrictEqual({ items: [v0alpha1Meta] });
      expect(third).toStrictEqual({ items: [v0alpha1Meta] });
      expect(backendGet).toHaveBeenCalledTimes(2); // first + second (because first throws), third is cached
      const logErrorMock = getLogger('grafana/runtime.utils.getCachedPromise').logError as jest.Mock;
      expect(logErrorMock).toHaveBeenCalledTimes(1);
      const [loggedError, context] = logErrorMock.mock.calls[0];
      expect(loggedError).toBeInstanceOf(TracedError);
      expect(loggedError.message).toBe('getCachedPromise: Something failed while resolving a cached promise');
      expect(loggedError.cause).toBeInstanceOf(Error);
      expect(loggedError.cause.message).toBe('Failed to load plugin metas 500:Internal Server Error');
      expect(loggedError.cause.cause).toStrictEqual(fetchError(500, 'Internal Server Error'));
      expect(context).toEqual({ key: cachedPromiseKey });
    });

    it('initPluginMetas should leave the logging to getCachedPromise and not log the failure a second time', async () => {
      backendGet.mockImplementation(() => failMetasWith(500, 'Internal Server Error'));

      await initPluginMetas();

      const metaLogger = getLogger('grafana/runtime.plugins.meta');
      expect(metaLogger.logError).not.toHaveBeenCalled();
      expect(metaLogger.logWarning).not.toHaveBeenCalled();
    });

    it.each([
      ['an empty body', ''],
      ['an html page', '<!DOCTYPE html><html><body>Login</body></html>'],
      ['a null body', null],
      ['an object without items', {}],
      ['items that is not an array', { items: 'nope' }],
    ])(
      'initPluginMetas should log, not cache, and resolve to null for a successful response with %s',
      async (_, body) => {
        backendGet.mockResolvedValueOnce(body).mockImplementation(metasResponse);

        const first = await initPluginMetas();
        const second = await initPluginMetas();

        expect(first).toBeNull();
        expect(second).toStrictEqual({ items: [v0alpha1Meta] });
        expect(backendGet).toHaveBeenCalledTimes(2); // the bad body is not cached, so the second call fetches again
        const logErrorMock = getLogger('grafana/runtime.utils.getCachedPromise').logError as jest.Mock;
        expect(logErrorMock).toHaveBeenCalledTimes(1);
        const [loggedError, context] = logErrorMock.mock.calls[0];
        expect(loggedError).toBeInstanceOf(TracedError);
        expect(loggedError.cause).toStrictEqual(new Error('Failed to load plugin metas: unexpected response body'));
        expect(context).toEqual({ key: cachedPromiseKey });
      }
    );

    it('initPluginMetas should log and resolve to null when the request rejects with a network error', async () => {
      backendGet
        .mockImplementationOnce(() => Promise.reject(new Error('Network Error')))
        .mockImplementation(metasResponse);

      const first = await initPluginMetas();
      const second = await initPluginMetas();
      const third = await initPluginMetas();

      expect(first).toBeNull();
      expect(second).toStrictEqual({ items: [v0alpha1Meta] });
      expect(third).toStrictEqual({ items: [v0alpha1Meta] });
      expect(backendGet).toHaveBeenCalledTimes(2); // first + second (because first throws), third is cached
      const logErrorMock = getLogger('grafana/runtime.utils.getCachedPromise').logError as jest.Mock;
      expect(logErrorMock).toHaveBeenCalledTimes(1);
      const [loggedError, context] = logErrorMock.mock.calls[0];
      expect(loggedError).toBeInstanceOf(TracedError);
      expect(loggedError.message).toBe('getCachedPromise: Something failed while resolving a cached promise');
      expect(loggedError.cause).toStrictEqual(new Error('Network Error'));
      expect(context).toEqual({ key: cachedPromiseKey });
      expect(getLogger('grafana/runtime.plugins.meta').logError).not.toHaveBeenCalled();
    });

    it.each([
      [401, 'Unauthorized'],
      [403, 'Forbidden'],
    ])('initPluginMetas should resolve to null and only log at debug level for a %s', async (status, statusText) => {
      backendGet.mockImplementation(() => failMetasWith(status, statusText));

      const response = await initPluginMetas();

      expect(response).toBeNull();
      expect(backendGet).toHaveBeenCalledTimes(1);
      const cachedPromiseLogger = getLogger('grafana/runtime.utils.getCachedPromise');
      expect(cachedPromiseLogger.logError).not.toHaveBeenCalled();
      expect(cachedPromiseLogger.logDebug).toHaveBeenCalledWith(
        'getCachedPromise: Handled error while resolving a cached promise',
        expect.objectContaining({
          key: cachedPromiseKey,
          status: String(status),
          statusText,
          traceId: 'trace-id',
          originMessage: `Failed to load plugin metas ${status}:${statusText}`,
        })
      );
      const metaLogger = getLogger('grafana/runtime.plugins.meta');
      expect(metaLogger.logError).not.toHaveBeenCalled();
    });

    it.each([
      ['there is no boot user', undefined],
      ['the boot user has no org role', { isSignedIn: false, orgRole: '' as const }],
    ])('initPluginMetas should not send a request and resolve to null when %s', async (_, user) => {
      setBootUser(user);
      backendGet.mockImplementation(metasResponse);

      const response = await initPluginMetas();

      expect(response).toBeNull();
      expect(backendGet).not.toHaveBeenCalled();
      const cachedPromiseLogger = getLogger('grafana/runtime.utils.getCachedPromise');
      expect(cachedPromiseLogger.logError).not.toHaveBeenCalled();
      expect(cachedPromiseLogger.logDebug).toHaveBeenCalledWith(
        'getCachedPromise: Handled error while resolving a cached promise',
        expect.objectContaining({ key: cachedPromiseKey })
      );
      expect(getLogger('grafana/runtime.plugins.meta').logError).not.toHaveBeenCalled();
    });

    it('initPluginMetas should send a request for an anonymous user that has an org role', async () => {
      setBootUser({ isSignedIn: false, orgRole: OrgRole.Viewer });
      backendGet.mockImplementation(metasResponse);

      const response = await initPluginMetas();

      expect(response).toStrictEqual({ items: [v0alpha1Meta] });
      expect(backendGet).toHaveBeenCalledTimes(1);
    });

    it('refetchPluginMetas should resolve to null when the request fails', async () => {
      backendGet.mockImplementation(() => failMetasWith(500, 'Internal Server Error'));

      const response = await refetchPluginMetas();

      expect(response).toBeNull();
      expect(backendGet).toHaveBeenCalledTimes(1);
    });

    it('initPluginMetas should resolve to empty items when the API returns empty items', async () => {
      backendGet.mockResolvedValue({ items: [] });

      const response = await initPluginMetas();

      expect(response).toStrictEqual({ items: [] });
    });

    it('getPluginMetaFromCache should return null when the request fails', async () => {
      backendGet.mockImplementation(() => failMetasWith(500, 'Internal Server Error'));

      const response = await getPluginMetaFromCache(v0alpha1Meta.spec.pluginJson.id);

      expect(response).toBeNull();
      expect(backendGet).toHaveBeenCalledTimes(1);
    });

    it('refetchPluginMeta should return null when the request fails', async () => {
      backendGet.mockImplementation(() => failMetasWith(500, 'Internal Server Error'));

      const response = await refetchPluginMeta(v0alpha1Meta.spec.pluginJson.id);

      expect(response).toBeNull();
      expect(backendGet).toHaveBeenCalledTimes(1);
    });
  });

  describe('installPluginMeta', () => {
    const pluginUrl = 'apis/plugins.grafana.app/v0alpha1/namespaces/default/plugins/myorg-test-panel';
    const existing = {
      apiVersion: 'plugins.grafana.app/v0alpha1',
      kind: 'Plugin',
      metadata: { name: 'myorg-test-panel', namespace: 'default', resourceVersion: '42' },
      spec: { id: 'myorg-test-panel', version: '1.0.0' },
      status: {},
    };

    it('should create the plugin when it does not exist', async () => {
      global.fetch = jest
        .fn()
        .mockResolvedValueOnce({ ok: false, status: 404, statusText: 'Not Found' })
        .mockResolvedValueOnce({ ok: true, status: 201 });

      await installPluginMeta('myorg-test-panel', '1.5.0', { updateExisting: true });

      expect(global.fetch).toHaveBeenCalledTimes(2);
      expect(global.fetch).toHaveBeenNthCalledWith(1, pluginUrl);
      expect(global.fetch).toHaveBeenNthCalledWith(2, 'apis/plugins.grafana.app/v0alpha1/namespaces/default/plugins', {
        body: JSON.stringify({
          apiVersion: 'plugins.grafana.app/v0alpha1',
          kind: 'Plugin',
          metadata: {
            name: 'myorg-test-panel',
            namespace: 'default',
          },
          spec: {
            id: 'myorg-test-panel',
            version: '1.5.0',
          },
          status: {},
        }),
        headers: { 'content-type': 'application/json' },
        method: 'POST',
      });
    });

    it('should update the version of the plugin when it already exists with another version', async () => {
      global.fetch = jest
        .fn()
        .mockResolvedValueOnce({ ok: true, status: 200, json: async () => existing })
        .mockResolvedValueOnce({ ok: true, status: 200 });

      await installPluginMeta('myorg-test-panel', '1.5.0', { updateExisting: true });

      expect(global.fetch).toHaveBeenCalledTimes(2);
      expect(global.fetch).toHaveBeenNthCalledWith(2, pluginUrl, {
        body: JSON.stringify({ ...existing, spec: { id: 'myorg-test-panel', version: '1.5.0' } }),
        headers: { 'content-type': 'application/json' },
        method: 'PUT',
      });
    });

    it('should write again when the plugin already has the requested version so a retry can repair grafana.com', async () => {
      global.fetch = jest
        .fn()
        .mockResolvedValueOnce({ ok: true, status: 200, json: async () => existing })
        .mockResolvedValueOnce({ ok: true, status: 200 });

      await installPluginMeta('myorg-test-panel', '1.0.0', { updateExisting: true });

      expect(global.fetch).toHaveBeenCalledTimes(2);
      expect(global.fetch).toHaveBeenNthCalledWith(2, pluginUrl, {
        body: JSON.stringify(existing),
        headers: { 'content-type': 'application/json' },
        method: 'PUT',
      });
    });

    it('should throw an error if creating the plugin fails', async () => {
      global.fetch = jest
        .fn()
        .mockResolvedValueOnce({ ok: false, status: 404, statusText: 'Not Found' })
        .mockResolvedValueOnce({ ok: false, status: 500, statusText: 'Internal Server Error' });

      await expect(installPluginMeta('myorg-test-panel', '1.5.0', { updateExisting: true })).rejects.toThrow(
        'Failed to install plugin myorg-test-panel 500:Internal Server Error'
      );
    });

    it('should throw an error if updating the plugin fails', async () => {
      global.fetch = jest
        .fn()
        .mockResolvedValueOnce({ ok: true, status: 200, json: async () => existing })
        .mockResolvedValueOnce({ ok: false, status: 500, statusText: 'Internal Server Error' });

      await expect(installPluginMeta('myorg-test-panel', '1.5.0', { updateExisting: true })).rejects.toThrow(
        'Failed to install plugin myorg-test-panel 500:Internal Server Error'
      );
    });

    it('should throw an error if looking up the plugin fails with an unexpected status', async () => {
      global.fetch = jest.fn().mockResolvedValue({ ok: false, status: 500, statusText: 'Internal Server Error' });

      await expect(installPluginMeta('myorg-test-panel', '1.5.0', { updateExisting: true })).rejects.toThrow(
        'Failed to install plugin myorg-test-panel 500:Internal Server Error'
      );
      expect(global.fetch).toHaveBeenCalledTimes(1);
    });

    it('should only create the plugin by default', async () => {
      global.fetch = jest.fn().mockResolvedValue({ ok: true, status: 201 });

      await installPluginMeta('myorg-test-panel', '1.5.0');

      expect(global.fetch).toHaveBeenCalledTimes(1);
      expect(global.fetch).toHaveBeenCalledWith('apis/plugins.grafana.app/v0alpha1/namespaces/default/plugins', {
        body: JSON.stringify({
          apiVersion: 'plugins.grafana.app/v0alpha1',
          kind: 'Plugin',
          metadata: {
            name: 'myorg-test-panel',
            namespace: 'default',
          },
          spec: {
            id: 'myorg-test-panel',
            version: '1.5.0',
          },
          status: {},
        }),
        headers: { 'content-type': 'application/json' },
        method: 'POST',
      });
    });

    it('should throw by default when the plugin already exists', async () => {
      global.fetch = jest.fn().mockResolvedValue({ ok: false, status: 409, statusText: 'Conflict' });

      await expect(installPluginMeta('myorg-test-panel', '1.5.0')).rejects.toThrow(
        'Failed to install plugin myorg-test-panel 409:Conflict'
      );
      expect(global.fetch).toHaveBeenCalledTimes(1);
    });

    it('should throw an error if fetch throws', async () => {
      global.fetch = jest.fn().mockRejectedValueOnce(new Error('Network Error'));

      await expect(installPluginMeta('myorg-test-panel', '1.5.0', { updateExisting: true })).rejects.toThrow(
        'Network Error'
      );
    });

    it('should reject invalid plugin IDs without making a request', async () => {
      global.fetch = jest.fn().mockResolvedValue({ ok: true, status: 200 });

      await expect(installPluginMeta('text/secret?x=', '1.5.0')).rejects.toThrow(
        'Invalid plugin ID \"text/secret?x=\"'
      );

      expect(global.fetch).not.toHaveBeenCalled();
    });
  });

  describe('uninstallPluginMeta', () => {
    it('should post correct body, headers and method to the correct url', async () => {
      global.fetch = jest.fn().mockResolvedValue({
        ok: true,
        status: 200,
      });

      await uninstallPluginMeta('myorg-test-panel');

      expect(global.fetch).toHaveBeenCalledTimes(1);
      expect(global.fetch).toHaveBeenCalledWith(
        'apis/plugins.grafana.app/v0alpha1/namespaces/default/plugins/myorg-test-panel',
        { method: 'DELETE' }
      );
    });

    it('should throw when the plugin resource does not exist so callers can fall back', async () => {
      global.fetch = jest.fn().mockResolvedValue({ ok: false, status: 404, statusText: 'Not Found' });

      await expect(uninstallPluginMeta('myorg-test-panel')).rejects.toThrow(
        'Failed to uninstall plugin myorg-test-panel 404:Not Found'
      );
    });

    it('should throw an error if response is not ok', async () => {
      global.fetch = jest.fn().mockResolvedValue({
        ok: false,
        statusText: 'Internal Server Error',
        status: 500,
      });

      await expect(uninstallPluginMeta('myorg-test-panel')).rejects.toThrow(
        'Failed to uninstall plugin myorg-test-panel 500:Internal Server Error'
      );
    });

    it('should throw an error if fetch throws', async () => {
      global.fetch = jest.fn().mockRejectedValueOnce(new Error('Network Error'));

      await expect(uninstallPluginMeta('myorg-test-panel')).rejects.toThrow('Network Error');
    });

    it('should reject invalid plugin IDs without making a request', async () => {
      global.fetch = jest.fn().mockResolvedValue({ ok: true, status: 200 });

      await expect(uninstallPluginMeta('text/secret?x=')).rejects.toThrow('Invalid plugin ID \"text/secret?x=\"');

      expect(global.fetch).not.toHaveBeenCalled();
    });
  });

  describe('getPluginMetaFromCache', () => {
    it('should get meta from cache if that exists', async () => {
      backendGet.mockImplementation(metasResponse);

      await initPluginMetas();
      const response = await getPluginMetaFromCache(v0alpha1Meta.spec.pluginJson.id);

      expect(response).toStrictEqual(v0alpha1Meta);
      expect(backendGet).toHaveBeenCalledTimes(1);
      expect(backendGet).toHaveBeenCalledWith(metasUrl, undefined, undefined, expect.any(Object));
    });

    it('should not get meta from cache if that does not exist', async () => {
      backendGet.mockImplementation(metasResponse);

      const response = await getPluginMetaFromCache(v0alpha1Meta.spec.pluginJson.id);

      expect(response).toStrictEqual(v0alpha1Meta);
      expect(backendGet).toHaveBeenCalledTimes(1);
      expect(backendGet).toHaveBeenCalledWith(metasUrl, undefined, undefined, expect.any(Object));
    });

    it('should return null if plugin id does not exist', async () => {
      backendGet.mockImplementation(metasResponse);

      const response = await getPluginMetaFromCache('grafana-clock-panel');

      expect(response).toStrictEqual(null);
      expect(backendGet).toHaveBeenCalledTimes(1);
      expect(backendGet).toHaveBeenCalledWith(metasUrl, undefined, undefined, expect.any(Object));
    });
  });

  describe('refetchPluginMeta', () => {
    it('should always refetch meta even if cache exists', async () => {
      backendGet.mockImplementation(metasResponse);

      await initPluginMetas();
      const response = await refetchPluginMeta(v0alpha1Meta.spec.pluginJson.id);

      expect(response).toStrictEqual(v0alpha1Meta);
      expect(backendGet).toHaveBeenCalledTimes(2);
      expect(backendGet).toHaveBeenCalledWith(metasUrl, undefined, undefined, expect.any(Object));
    });

    it('should return null if plugin id does not exist', async () => {
      backendGet.mockImplementation(metasResponse);

      const response = await refetchPluginMeta('grafana-clock-panel');

      expect(response).toStrictEqual(null);
      expect(backendGet).toHaveBeenCalledTimes(1);
      expect(backendGet).toHaveBeenCalledWith(metasUrl, undefined, undefined, expect.any(Object));
    });
  });
});

describe('when plugins.useMTPlugins flag is disabled', () => {
  beforeAll(() => {
    setTestFlags({ [FlagKeys.PluginsUseMTPlugins]: false });
  });

  afterAll(() => {
    setTestFlags({});
  });

  describe('and cache is not initialized', () => {
    beforeEach(() => {
      backendGet.mockImplementation(metasResponse);
    });

    it('initPluginMetas should call loadPluginMetas and return correct result if response is ok', async () => {
      const response = await initPluginMetas();

      expect(response).toStrictEqual({ items: [] });
      expect(backendGet).not.toHaveBeenCalled();
    });
  });

  describe('and cache is initialized', () => {
    beforeEach(() => {
      backendGet.mockImplementation(metasResponse);
    });

    it('initPluginMetas should return cache', async () => {
      const original = await initPluginMetas();
      const cached = await initPluginMetas();

      expect(original).toBe(cached);
      expect(backendGet).not.toHaveBeenCalled();
    });
  });

  describe('getPluginMetaFromCache', () => {
    it('should always return null', async () => {
      backendGet.mockImplementation(metasResponse);

      const response = await getPluginMetaFromCache(v0alpha1Meta.spec.pluginJson.id);

      expect(response).toStrictEqual(null);
      expect(backendGet).not.toHaveBeenCalled();
    });
  });

  describe('refetchPluginMeta', () => {
    it('should always return null', async () => {
      backendGet.mockImplementation(metasResponse);

      const response = await refetchPluginMeta(v0alpha1Meta.spec.pluginJson.id);

      expect(response).toStrictEqual(null);
      expect(backendGet).not.toHaveBeenCalled();
    });
  });
});

describe('getPluginMetasUrl', () => {
  it('should build the metas request url from api version and namespace', async () => {
    const url = await getPluginMetasUrl();

    expect(url).toBe('apis/plugins.grafana.app/v0alpha1/namespaces/default/metas');
  });
});
