import { act } from '@testing-library/react';
import { render, waitFor } from 'test/test-utils';

import { getPanelPlugin } from '@grafana/data/test';
import { config, setPluginImportUtils, setPluginLinksHook } from '@grafana/runtime';
import { FlagKeys } from '@grafana/runtime/internal';
import { SceneGridLayout, SceneVariableSet, TestVariable, VizPanel } from '@grafana/scenes';
import { setTestFlags } from '@grafana/test-utils/unstable';
import { contextSrv, RedirectToUrlKey } from 'app/core/services/context_srv';
import { getLoginSectionTitle } from 'app/core/services/loginSectionTitle';

import { DashboardScene } from './DashboardScene';
import { DashboardSceneRenderer } from './DashboardSceneRenderer';
import { DashboardGridItem } from './layout-default/DashboardGridItem';
import { DefaultGridLayoutManager } from './layout-default/DefaultGridLayoutManager';

setPluginLinksHook(() => ({ links: [], isLoading: false }));
setPluginImportUtils({
  importPanelPlugin: () => Promise.resolve(getPanelPlugin({})),
  getPanelPluginFromCache: () => undefined,
});

describe('DashboardSceneRenderer login title', () => {
  const originalSignedIn = contextSrv.user.isSignedIn;
  const originalSubUrl = config.appSubUrl;

  beforeEach(() => {
    contextSrv.user.isSignedIn = true;
    config.appSubUrl = '';
    sessionStorage.clear();
    setTestFlags({
      [FlagKeys.GrafanaPreserveLoginTabTitle]: true,
      [FlagKeys.GrafanaPreserveDashboardLoginTabTitle]: true,
    });
  });

  afterEach(() => {
    contextSrv.user.isSignedIn = originalSignedIn;
    config.appSubUrl = originalSubUrl;
    sessionStorage.clear();
    act(() => setTestFlags({}));
  });

  function setup() {
    const dashboard = new DashboardScene({ uid: 'abc', title: 'Mimir / Writes' });
    const node = { id: 'dashboards/browse', text: 'Dashboards' };
    render(<DashboardSceneRenderer model={dashboard} />, {
      historyOptions: { initialEntries: ['/d/abc/writes'] },
      preloadedState: { navIndex: { 'dashboards/browse': node } },
    });
    sessionStorage.setItem(RedirectToUrlKey, encodeURIComponent('/d/abc/writes'));
    return dashboard;
  }

  it('remembers a renamed title without remounting the dashboard', () => {
    const dashboard = setup();
    expect(getLoginSectionTitle()).toBe('Mimir / Writes');

    act(() => dashboard.setState({ title: 'Mimir / Reads' }));

    expect(getLoginSectionTitle()).toBe('Mimir / Reads');
  });

  it('remembers the dashboard title when the original flag becomes enabled', async () => {
    setTestFlags({
      [FlagKeys.GrafanaPreserveLoginTabTitle]: false,
      [FlagKeys.GrafanaPreserveDashboardLoginTabTitle]: true,
    });
    setup();
    expect(sessionStorage.getItem('grafana.loginSection')).toBeNull();

    await act(async () =>
      setTestFlags({
        [FlagKeys.GrafanaPreserveLoginTabTitle]: true,
        [FlagKeys.GrafanaPreserveDashboardLoginTabTitle]: true,
      })
    );

    expect(getLoginSectionTitle()).toBe('Mimir / Writes');
  });

  it('updates the viewed panel page title when a variable changes', async () => {
    const variable = new TestVariable(
      {
        name: 'server',
        query: 'server.*',
        value: 'web-1',
        text: 'web-1',
        options: [],
        delayMs: 0,
      },
      true
    );
    const panel = new VizPanel({
      key: 'panel-1',
      pluginId: 'table',
      title: 'CPU usage for $server',
    });
    const dashboard = new DashboardScene({
      uid: 'abc',
      title: 'Mimir / Writes',
      $variables: new SceneVariableSet({ variables: [variable] }),
      body: new DefaultGridLayoutManager({
        grid: new SceneGridLayout({ children: [new DashboardGridItem({ body: panel })] }),
      }),
    });
    const viewPanel = panel.getPathId();
    dashboard.setState({ viewPanel });
    const node = { id: 'dashboards/browse', text: 'Dashboards' };
    let deactivate: () => void = () => {};

    await act(async () => {
      deactivate = dashboard.activate();
      render(<DashboardSceneRenderer model={dashboard} />, {
        historyOptions: { initialEntries: [`/d/abc/writes?viewPanel=${encodeURIComponent(viewPanel)}`] },
        preloadedState: { navIndex: { 'dashboards/browse': node } },
      });
    });

    await waitFor(() => {
      expect(document.title).toBe('View panel CPU usage for web-1 - Mimir / Writes - Dashboards - Grafana');
    });

    act(() => variable.changeValueTo('web-2', 'web-2'));

    await waitFor(() => {
      expect(document.title).toBe('View panel CPU usage for web-2 - Mimir / Writes - Dashboards - Grafana');
    });

    deactivate();
  });
});
