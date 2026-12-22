import { config } from '@grafana/runtime';

import {
  shouldLoadPluginInFrontendSandbox,
  setSandboxEnabledCheck,
  isPluginFrontendSandboxEnabled,
  isPluginFrontendSandboxEligible,
} from './sandboxPluginLoaderRegistry';

jest.mock('@grafana/runtime', () => ({
  config: {
    buildInfo: { env: 'production' },
    enableFrontendSandboxForPlugins: [],
  },
}));

/**
 * The Plugin Frontend Sandbox is deprecated and disabled. These tests pin
 * that contract so backports and future edits do not silently re-enable the
 * sandbox code path or re-expose the Enterprise toggle UI.
 */
describe('Sandbox plugin loader registry (disabled)', () => {
  beforeEach(() => {
    jest.clearAllMocks();
    setSandboxEnabledCheck(isPluginFrontendSandboxEnabled);
    config.enableFrontendSandboxForPlugins = [];
  });

  test('shouldLoadPluginInFrontendSandbox always returns false', async () => {
    config.enableFrontendSandboxForPlugins = ['test-plugin'];
    const result = await shouldLoadPluginInFrontendSandbox({ pluginId: 'test-plugin' });
    expect(result).toBe(false);
  });

  test('isPluginFrontendSandboxEligible always returns false (hides Enterprise toggle UI)', async () => {
    const result = await isPluginFrontendSandboxEligible({ pluginId: 'test-plugin' });
    expect(result).toBe(false);
  });

  test('a custom check registered via setSandboxEnabledCheck is never consulted', async () => {
    const customCheck = jest.fn().mockResolvedValue(true);
    setSandboxEnabledCheck(customCheck);
    const result = await shouldLoadPluginInFrontendSandbox({ pluginId: 'test-plugin' });
    expect(result).toBe(false);
    expect(customCheck).not.toHaveBeenCalled();
  });

  test('isPluginFrontendSandboxEnabled still reads the ini config list (preserved for API compatibility)', async () => {
    config.enableFrontendSandboxForPlugins = ['test-plugin'];
    expect(await isPluginFrontendSandboxEnabled({ pluginId: 'test-plugin' })).toBe(true);
    expect(await isPluginFrontendSandboxEnabled({ pluginId: 'other-plugin' })).toBe(false);
  });
});
