import { getBackendSrv } from '@grafana/runtime';
import { clearAppPluginMetas } from '@grafana/runtime/internal';
import { appPluginConfig, setupNavTestApps, setupNavTestState } from 'app/core/navtree/test-utils';
import { AccessControlAction } from 'app/types/accessControl';

import { CORE_SETTINGS_OWNER } from '../types';

import { hostedPathPredicate, preloadSettingsHub } from './preload';
import { getPreloadedDestinations, setPreloadedDestinations } from './preloaded';

jest.mock('@grafana/runtime', () => ({
  ...jest.requireActual('@grafana/runtime'),
  getBackendSrv: jest.fn(),
}));

const flagsOn = { 'grafana.navigationAdminSubNav': true, 'grafana.unifiedSettings': true };

describe('preloadSettingsHub', () => {
  const get = jest.fn();

  beforeEach(() => {
    jest.mocked(getBackendSrv).mockReturnValue({ get } as unknown as ReturnType<typeof getBackendSrv>);
  });

  afterEach(() => {
    setPreloadedDestinations([]);
    setupNavTestApps();
    clearAppPluginMetas();
    jest.restoreAllMocks();
    get.mockReset();
  });

  it('does nothing while the hub is off', async () => {
    setupNavTestState({ permissions: [AccessControlAction.PluginsWrite], openFeatureFlags: {} });
    setupNavTestApps([appPluginConfig('acme-app', 'Acme', [], { settings: { group: 'ai', form: true } })]);

    await preloadSettingsHub();

    expect(getPreloadedDestinations()).toEqual([]);
  });

  it('prepares destinations from the app metas and the manifest, with no request of its own', async () => {
    setupNavTestState({ permissions: [AccessControlAction.PluginsWrite], orgRole: 'Admin', openFeatureFlags: flagsOn });
    setupNavTestApps([
      appPluginConfig('grafana-k8s-app', 'Kubernetes', []),
      appPluginConfig('acme-app', 'Acme', [], {
        settings: {
          group: 'ai',
          title: 'Acme settings',
          form: true,
          pages: [{ id: 'tokens', title: 'Tokens', path: '/a/acme-app/tokens' }],
        },
      }),
    ]);

    await preloadSettingsHub();

    const ids = getPreloadedDestinations().map((destination) => destination.id);
    expect(ids).toEqual(expect.arrayContaining(['acme-app/settings', 'acme-app/tokens']));
    expect(ids.some((id) => id.startsWith('grafana-k8s-app/'))).toBe(true);
    expect(ids.some((id) => id.startsWith('grafana-llm-app/'))).toBe(false);
    expect(ids.some((id) => id.startsWith(`${CORE_SETTINGS_OWNER}/`))).toBe(true);
    expect(get).not.toHaveBeenCalled();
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
