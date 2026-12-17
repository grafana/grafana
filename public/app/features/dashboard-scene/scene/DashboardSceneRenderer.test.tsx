import { act, screen, waitFor } from '@testing-library/react';
import { render } from 'test/test-utils';

import { getPanelPlugin } from '@grafana/data/test';
import { config, setPluginImportUtils, setPluginLinksHook } from '@grafana/runtime';
import { FlagKeys } from '@grafana/runtime/internal';
import { CustomVariable, SceneVariableSet, VizPanel } from '@grafana/scenes';
import { setTestFlags } from '@grafana/test-utils/unstable';
import { contextSrv, RedirectToUrlKey } from 'app/core/services/context_srv';
import { getLoginSectionTitle } from 'app/core/services/loginSectionTitle';
import { pageHistorySrv } from 'app/core/services/pageHistory/pageHistorySrv';

import { DashboardScene } from './DashboardScene';
import { DashboardSceneRenderer } from './DashboardSceneRenderer';
import { AutoGridItem } from './layout-auto-grid/AutoGridItem';
import { AutoGridLayout } from './layout-auto-grid/AutoGridLayout';
import { AutoGridLayoutManager } from './layout-auto-grid/AutoGridLayoutManager';

setPluginLinksHook(() => ({ links: [], isLoading: false }));

describe('DashboardSceneRenderer browser title', () => {
  beforeAll(() => {
    const plugin = getPanelPlugin({ id: 'text', skipDataQuery: true }, () => <div>Panel content</div>);
    setPluginImportUtils({
      importPanelPlugin: () => Promise.resolve(plugin),
      getPanelPluginFromCache: () => plugin,
    });
  });

  function setup(items: AutoGridItem[], variables: CustomVariable[] = []) {
    const dashboard = new DashboardScene({
      uid: 'abc',
      title: 'System metrics',
      $variables: new SceneVariableSet({ variables }),
      body: new AutoGridLayoutManager({ layout: new AutoGridLayout({ children: items }) }),
    });

    render(<dashboard.Component model={dashboard} />, {
      historyOptions: { initialEntries: ['/d/abc/system-metrics'] },
      preloadedState: { navIndex: { 'dashboards/browse': { id: 'dashboards/browse', text: 'Dashboards' } } },
    });

    return dashboard;
  }

  it('uses the viewed panel name and restores the dashboard title when leaving panel view', async () => {
    const cpu = new AutoGridItem({ body: new VizPanel({ key: 'panel-1', title: 'CPU', pluginId: 'text' }) });
    const memory = new AutoGridItem({ body: new VizPanel({ key: 'panel-2', title: 'Memory', pluginId: 'text' }) });
    const dashboard = setup([cpu, memory]);
    expect(document.title).toBe('System metrics - Dashboards - Grafana');

    act(() => dashboard.urlSync?.updateFromUrl({ viewPanel: 'panel-1' }));
    expect(await screen.findByText('CPU')).toBeVisible();
    expect(document.title).toBe('View panel CPU - System metrics - Dashboards - Grafana');

    act(() => dashboard.urlSync?.updateFromUrl({ viewPanel: 'panel-2' }));
    expect(await screen.findByText('Memory')).toBeVisible();
    expect(document.title).toBe('View panel Memory - System metrics - Dashboards - Grafana');

    act(() => dashboard.urlSync?.updateFromUrl({ viewPanel: null }));
    expect(document.title).toBe('System metrics - Dashboards - Grafana');
  });

  it('reports the viewed panel title to page history once the panel has rendered it', async () => {
    const recordPanelTitle = jest.spyOn(pageHistorySrv, 'recordPanelTitle').mockImplementation(() => {});
    const cpu = new AutoGridItem({ body: new VizPanel({ key: 'panel-1', title: 'CPU', pluginId: 'text' }) });
    const dashboard = setup([cpu]);
    expect(recordPanelTitle).not.toHaveBeenCalled();

    act(() => dashboard.urlSync?.updateFromUrl({ viewPanel: 'panel-1' }));
    await waitFor(() => expect(recordPanelTitle).toHaveBeenCalledWith('abc', 'panel-1', 'CPU'));
    recordPanelTitle.mockRestore();
  });

  it('preserves special characters in the viewed panel browser title', async () => {
    const item = new AutoGridItem({
      body: new VizPanel({ key: 'panel-1', title: 'CPU & <Memory>', pluginId: 'text' }),
    });
    const dashboard = setup([item]);

    act(() => dashboard.urlSync?.updateFromUrl({ viewPanel: 'panel-1' }));
    await waitFor(() =>
      expect(document.title).toBe('View panel CPU & <Memory> - System metrics - Dashboards - Grafana')
    );
  });

  it('uses the repeated panel name and falls back when the repeat disappears', async () => {
    const server = new CustomVariable({ name: 'server', query: 'A,B', value: ['A', 'B'], isMulti: true });
    const repeatedItem = new AutoGridItem({
      body: new VizPanel({ key: 'panel-1', title: 'CPU $server', pluginId: 'text' }),
      variableName: 'server',
    });
    const dashboard = setup([repeatedItem], [server]);
    await screen.findByText('CPU B');
    const pathId = repeatedItem.state.repeatedPanels![0].getPathId();

    act(() => dashboard.urlSync?.updateFromUrl({ viewPanel: pathId }));
    await waitFor(() => expect(document.title).toBe('View panel CPU B - System metrics - Dashboards - Grafana'));

    act(() => server.changeValueTo(['A']));
    await waitFor(() => expect(document.title).toBe('View panel - System metrics - Dashboards - Grafana'));
  });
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
});
