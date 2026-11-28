import { getBackendSrv } from '@grafana/runtime';
import { clearAppPluginMetas } from '@grafana/runtime/internal';
import { appPluginConfig, setupNavTestApps, setupNavTestState } from 'app/core/navtree/test-utils';
import { AccessControlAction } from 'app/types/accessControl';

import { resetSettingsApiCacheForTests } from './api';
import { hostedPathPredicate, preloadSettingsHub } from './preload';
import { getPreloadedDestinations, setPreloadedDestinations } from './preloaded';

jest.mock('@grafana/runtime', () => ({
  ...jest.requireActual('@grafana/runtime'),
  getBackendSrv: jest.fn(),
}));

const flagsOn = { 'grafana.navigationAdminSubNav': true, 'grafana.unifiedSettings': true };

function mockSummaries(get: jest.Mock) {
  jest.mocked(getBackendSrv).mockReturnValue({ get } as unknown as ReturnType<typeof getBackendSrv>);
}

describe('preloadSettingsHub', () => {
  afterEach(() => {
    resetSettingsApiCacheForTests();
    setPreloadedDestinations([]);
    setupNavTestApps();
    clearAppPluginMetas();
    jest.restoreAllMocks();
  });

  it('does nothing, and asks for nothing, while the hub is off', async () => {
    setupNavTestState({ permissions: [AccessControlAction.PluginsWrite], openFeatureFlags: {} });
    const get = jest.fn();
    mockSummaries(get);

    await preloadSettingsHub();

    expect(get).not.toHaveBeenCalled();
    expect(getPreloadedDestinations()).toEqual([]);
  });

  it('prepares destinations from the manifest of installed plugins and the plugins that declare settings', async () => {
    setupNavTestState({ permissions: [AccessControlAction.PluginsWrite], openFeatureFlags: flagsOn });
    setupNavTestApps([appPluginConfig('grafana-k8s-app', 'Kubernetes', []), appPluginConfig('acme-app', 'Acme', [])]);
    mockSummaries(
      jest.fn().mockResolvedValue({
        items: [{ pluginId: 'acme-app', name: 'Acme', placement: { group: 'ai', title: 'Acme settings' } }],
      })
    );

    await preloadSettingsHub();

    const ids = getPreloadedDestinations().map((destination) => destination.id);
    expect(ids).toContain('acme-app/settings');
    expect(ids.some((id) => id.startsWith('grafana-k8s-app/'))).toBe(true);
    expect(ids.some((id) => id.startsWith('grafana-llm-app/'))).toBe(false);
  });

  it('falls back to the manifest when the schema list fails, and does not fail boot', async () => {
    setupNavTestState({ permissions: [AccessControlAction.PluginsWrite], openFeatureFlags: flagsOn });
    setupNavTestApps([appPluginConfig('grafana-k8s-app', 'Kubernetes', [])]);
    mockSummaries(jest.fn().mockRejectedValue(new Error('boom')));
    jest.spyOn(console, 'warn').mockImplementation();

    await expect(preloadSettingsHub()).resolves.toBeUndefined();

    expect(getPreloadedDestinations().some((destination) => destination.pluginId === 'grafana-k8s-app')).toBe(true);
  });
});

describe('hostedPathPredicate', () => {
  const link = (url: string) => ({
    id: `p/${url}`,
    pluginId: 'p',
    pageId: url,
    title: url,
    group: 'apps' as const,
    source: { kind: 'link' as const, url },
  });
  const isHosted = hostedPathPredicate([
    link('/a/p/settings'),
    link('/a/q/page?tab=1#top'),
    { ...link('x'), source: { kind: 'schema' as const } },
  ]);

  it('matches the page and what is under it, on a path boundary', () => {
    expect(isHosted('/a/p/settings')).toBe(true);
    expect(isHosted('/a/p/settings/x')).toBe(true);
    expect(isHosted('/a/p/settings-other')).toBe(false);
    expect(isHosted('/a/p')).toBe(false);
  });

  it('also matches the other paths of a page', () => {
    const hosted = hostedPathPredicate([
      { ...link('/a/p/settings/skills'), paths: ['/a/p/settings/agent-skills?x=1'] },
    ]);
    expect(hosted('/a/p/settings/agent-skills/edit')).toBe(true);
    expect(hosted('/a/p/settings/agent-skills-other')).toBe(false);
  });

  it('ignores query and hash of the destination, and destinations that are not links', () => {
    expect(isHosted('/a/q/page/deep')).toBe(true);
    expect(isHosted('/admin/plugin-settings/p')).toBe(false);
  });
});
