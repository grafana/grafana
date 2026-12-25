import { PluginLoadingStrategy } from '@grafana/data';

import { SystemJS } from '../loader/systemjs';
import * as sandboxRegistry from '../sandbox/sandboxPluginLoaderRegistry';

import { importPluginModule } from './importPluginModule';

const mockLogError = jest.fn();
jest.mock('@grafana/runtime/unstable', () => ({
  ...jest.requireActual('@grafana/runtime/unstable'),
  getLogger: () => ({ logError: mockLogError }),
}));

jest.mock('../sandbox/sandboxPluginLoaderRegistry', () => ({
  shouldLoadPluginInFrontendSandbox: jest.fn().mockResolvedValue(false),
}));

const backendGet = jest.fn();
jest.mock('@grafana/runtime', () => ({
  ...jest.requireActual('@grafana/runtime'),
  getBackendSrv: () => ({ get: backendGet }),
}));

const baseInfo = {
  path: 'public/plugins/test-plugin/module.js',
  pluginId: 'test-plugin',
  pluginName: 'Test Plugin',
  loadingStrategy: PluginLoadingStrategy.script,
};

describe('importPluginModule integrity registration', () => {
  let addImportMap: jest.SpyInstance;
  let integrity: Record<string, string> | undefined;

  beforeEach(() => {
    integrity = {};
    jest.mocked(sandboxRegistry.shouldLoadPluginInFrontendSandbox).mockResolvedValue(false);
    jest.spyOn(System, 'resolve').mockImplementation((id: string) => new URL(id, window.location.href).href);
    jest.spyOn(System, 'getImportMap').mockImplementation(() => ({ imports: {}, scopes: {}, integrity }));
    addImportMap = jest.spyOn(SystemJS, 'addImportMap').mockImplementation(() => {});
    jest.spyOn(SystemJS, 'import').mockResolvedValue({ plugin: 'loaded' });
  });

  afterEach(() => {
    jest.restoreAllMocks();
  });

  it('registers the module hash for the resolved module path', async () => {
    await importPluginModule({ ...baseInfo, moduleHash: 'sha256-abc' });

    expect(addImportMap).toHaveBeenCalledTimes(1);
    expect(addImportMap).toHaveBeenCalledWith({
      integrity: { 'http://localhost/public/plugins/test-plugin/module.js': 'sha256-abc' },
    });
  });

  it('does not overwrite an existing integrity entry', async () => {
    integrity = { 'http://localhost/public/plugins/test-plugin/module.js': 'sha256-existing' };

    await expect(importPluginModule({ ...baseInfo, moduleHash: 'sha256-abc' })).resolves.toEqual({ plugin: 'loaded' });

    expect(addImportMap).not.toHaveBeenCalled();
  });

  it('does not log the access token of a private CDN plugin that fails to load', async () => {
    const path =
      'http://cdn.example.com/_s/hg-1.1767225600.abc123/test-plugin/1.0.0/public/plugins/test-plugin/module.js';
    const message = `Error loading ${path}`;
    jest.spyOn(SystemJS, 'import').mockRejectedValue({ originalErr: { message, stack: message } });
    jest.spyOn(console, 'error').mockImplementation(() => {});

    await expect(importPluginModule({ ...baseInfo, path })).rejects.toThrow('Could not load plugin');

    const redactedPath = 'http://cdn.example.com/_s/REDACTED/test-plugin/1.0.0/public/plugins/test-plugin/module.js';
    expect(mockLogError).toHaveBeenCalledWith(
      expect.any(Error),
      expect.objectContaining({
        path: redactedPath,
        originalErrorMessage: `Error loading ${redactedPath}`,
        originalErrorStack: `Error loading ${redactedPath}`,
        systemJSOriginalErr: `Error loading ${redactedPath}`,
      })
    );
  });

  it('does not register anything when there is no module hash', async () => {
    await expect(importPluginModule(baseInfo)).resolves.toEqual({ plugin: 'loaded' });

    expect(addImportMap).not.toHaveBeenCalled();
  });
});

describe('importPluginModule load failure', () => {
  beforeEach(() => {
    jest.mocked(sandboxRegistry.shouldLoadPluginInFrontendSandbox).mockResolvedValue(false);
    jest.spyOn(System, 'resolve').mockImplementation((id: string) => new URL(id, window.location.href).href);
    jest.spyOn(System, 'getImportMap').mockImplementation(() => ({ imports: {}, scopes: {}, integrity: {} }));
    jest.spyOn(SystemJS, 'import').mockRejectedValue(new Error('module failed'));
    jest.spyOn(console, 'error').mockImplementation(() => {});
  });

  afterEach(() => {
    jest.restoreAllMocks();
    backendGet.mockReset();
  });

  it('suggests updating when the plugin list reports an update', async () => {
    backendGet.mockResolvedValue([
      { id: 'other-plugin', hasUpdate: false },
      { id: 'test-plugin', hasUpdate: true },
    ]);

    await expect(importPluginModule(baseInfo)).rejects.toThrow(
      'Could not load plugin. Updating the "Test Plugin" plugin to the latest version may fix the problem.'
    );
  });

  it('uses the generic message when no update is reported', async () => {
    backendGet.mockResolvedValue([{ id: 'test-plugin', hasUpdate: false }]);

    await expect(importPluginModule(baseInfo)).rejects.toThrow(/^Could not load plugin$/);
  });

  it('uses the generic message when the plugin list cannot be read', async () => {
    backendGet.mockRejectedValue(new Error('forbidden'));

    await expect(importPluginModule(baseInfo)).rejects.toThrow(/^Could not load plugin$/);
  });
});
