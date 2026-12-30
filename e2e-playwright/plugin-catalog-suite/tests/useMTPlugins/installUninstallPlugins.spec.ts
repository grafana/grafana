import { test } from '@grafana/plugin-e2e';

import { PLUGINS, assertInstallUninstallRoundtrip, loginWithOwnSession, resetInstalled } from '../utils';

// MT path: useMTPlugins on -> install/uninstall also hit the PluginMeta apiserver. openFeature is file-level.
// This project runs last, when the shared stored session gets rotated, so each test logs in on its own instead.
test.use({ openFeature: { flags: { 'plugins.useMTPlugins': true } }, storageState: { cookies: [], origins: [] } });

// Serial so afterEach (which uninstalls all plugins) can't race a peer test.
test.describe.configure({ mode: 'serial' });

test.beforeEach(async ({ page, grafanaAPICredentials }) => {
  await loginWithOwnSession(page, grafanaAPICredentials);
});

test.afterEach(async ({ page, namespace }) => {
  for (const plugin of PLUGINS) {
    await resetInstalled(page.request, plugin.id, namespace);
  }
});

test.describe('catalog install/uninstall (MT path)', { tag: ['@plugins', '@plugins.useMTPlugins'] }, () => {
  for (const plugin of PLUGINS) {
    test(`installs and uninstalls the ${plugin.label} plugin via the PluginMeta apiserver`, async ({ page }) => {
      await assertInstallUninstallRoundtrip(page, plugin.id, true);
    });
  }
});
