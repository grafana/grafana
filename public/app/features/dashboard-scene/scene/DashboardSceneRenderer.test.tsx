import { act, screen, waitFor } from '@testing-library/react';
import { getGrafanaContextMock } from 'test/mocks/getGrafanaContextMock';
import { render } from 'test/test-utils';

import { getPanelPlugin } from '@grafana/data/test';
import { config, setPluginImportUtils, setPluginLinksHook } from '@grafana/runtime';
import { FlagKeys } from '@grafana/runtime/internal';
import { CustomVariable, SceneVariableSet, VizPanel } from '@grafana/scenes';
import { setTestFlags } from '@grafana/test-utils/unstable';
import { GrafanaContext } from 'app/core/context/GrafanaContext';
import { contextSrv, RedirectToUrlKey } from 'app/core/services/context_srv';
import { getLoginSectionTitle } from 'app/core/services/loginSectionTitle';
import { KioskMode } from 'app/types/dashboard';

import { ComposerSession } from '../composer/ComposerSession';

import { DashboardScene } from './DashboardScene';
import { DashboardSceneRenderer } from './DashboardSceneRenderer';
import { getDashboardMode } from './dashboardModes';
import { AutoGridItem } from './layout-auto-grid/AutoGridItem';
import { AutoGridLayout } from './layout-auto-grid/AutoGridLayout';
import { AutoGridLayoutManager } from './layout-auto-grid/AutoGridLayoutManager';

setPluginLinksHook(() => ({ links: [], isLoading: false }));

const textPlugin = getPanelPlugin({ id: 'text', skipDataQuery: true }, () => <div>Panel content</div>);
setPluginImportUtils({
  importPanelPlugin: () => Promise.resolve(textPlugin),
  getPanelPluginFromCache: () => textPlugin,
});

describe('DashboardSceneRenderer browser title', () => {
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

describe('DashboardSceneRenderer Composer', () => {
  beforeEach(() => {
    setTestFlags({
      dashboardNewLayouts: true,
      'grafana.dashboardPreviewMode': true,
      'grafana.dashboardComposer': true,
    });
  });

  afterEach(() => act(() => setTestFlags({})));

  function setup(items: AutoGridItem[] = []) {
    const dashboard = new DashboardScene({
      uid: 'abc',
      title: 'System metrics',
      editable: true,
      meta: { canEdit: true, canSave: true },
      body: new AutoGridLayoutManager({ layout: new AutoGridLayout({ children: items }) }),
    });
    render(<dashboard.Component model={dashboard} />, {
      historyOptions: { initialEntries: ['/d/abc/system-metrics'] },
      preloadedState: { navIndex: { 'dashboards/browse': { id: 'dashboards/browse', text: 'Dashboards' } } },
    });
    return dashboard;
  }

  it('shows the Composer overlay over Viewing for as long as a session with no tool is open', async () => {
    const dashboard = setup();
    expect(screen.queryByTestId('dashboard-composer-overlay')).not.toBeInTheDocument();

    let session: ComposerSession | undefined;
    act(() => {
      session = ComposerSession.enter(dashboard, { optionalTool: true });
    });

    expect(await screen.findByTestId('dashboard-composer-overlay')).toBeInTheDocument();
    expect(getDashboardMode(dashboard.state)).toBe('view');

    act(() => {
      session?.exit();
    });
    expect(screen.queryByTestId('dashboard-composer-overlay')).not.toBeInTheDocument();
  });

  it('keeps the Composer overlay over an expanded panel, where its tools work too', async () => {
    const dashboard = setup([
      new AutoGridItem({ body: new VizPanel({ key: 'panel-1', title: 'CPU', pluginId: 'text' }) }),
    ]);
    let session: ComposerSession | undefined;
    act(() => {
      session = ComposerSession.enter(dashboard, { optionalTool: true });
    });
    expect(await screen.findByTestId('dashboard-composer-overlay')).toBeInTheDocument();

    act(() => dashboard.urlSync?.updateFromUrl({ viewPanel: 'panel-1' }));
    await waitFor(() => expect(dashboard.state.viewPanel).toBe('panel-1'));
    expect(screen.getByTestId('dashboard-composer-overlay')).toBeInTheDocument();
    expect(dashboard.getComposerSession()).toBe(session);
  });

  it('keeps a selected tool and its waiting pick while a panel is expanded', async () => {
    const dashboard = setup([
      new AutoGridItem({ body: new VizPanel({ key: 'panel-1', title: 'CPU', pluginId: 'text' }) }),
    ]);
    let session!: ComposerSession;
    act(() => {
      session = ComposerSession.enter(dashboard, { optionalTool: true });
    });
    expect(await screen.findByTestId('dashboard-composer-overlay')).toBeInTheDocument();
    act(() => session.setTool('select'));
    expect(getDashboardMode(dashboard.state)).toBe('composer');
    const resolved = jest.fn();
    act(() => {
      void session.pickElement(new AbortController().signal).then(resolved);
    });

    await act(async () => dashboard.urlSync?.updateFromUrl({ viewPanel: 'panel-1' }));
    await waitFor(() => expect(dashboard.state.viewPanel).toBe('panel-1'));
    expect(screen.getByTestId('dashboard-composer-overlay')).toBeInTheDocument();
    expect(getDashboardMode(dashboard.state)).toBe('composer');
    expect(session.tool).toBe('select');
    expect(session.getOverlayState().picking).toBe(true);

    await act(async () => dashboard.urlSync?.updateFromUrl({ viewPanel: null }));
    expect(screen.getByTestId('dashboard-composer-overlay')).toBeInTheDocument();
    expect(getDashboardMode(dashboard.state)).toBe('composer');
    expect(session.getOverlayState().picking).toBe(true);
    expect(resolved).not.toHaveBeenCalled();
  });
});

describe('DashboardSceneRenderer a11y heading', () => {
  it('renders the dashboard title as the single h1 when the dashboard has panels', async () => {
    const dashboard = new DashboardScene({
      uid: 'abc',
      title: 'Accessible Dashboard',
      body: new AutoGridLayoutManager({
        layout: new AutoGridLayout({
          children: [new AutoGridItem({ body: new VizPanel({ key: 'panel-1', title: 'CPU', pluginId: 'text' }) })],
        }),
      }),
    });

    render(<DashboardSceneRenderer model={dashboard} />, {
      historyOptions: { initialEntries: ['/d/abc/accessible-dashboard'] },
      preloadedState: { navIndex: { 'dashboards/browse': { id: 'dashboards/browse', text: 'Dashboards' } } },
    });

    const heading = await screen.findByRole('heading', { level: 1, name: 'Accessible Dashboard' });
    expect(heading).toBeInTheDocument();
    expect(await screen.findByRole('heading', { level: 2, name: 'CPU' })).toBeInTheDocument();
    expect(screen.getAllByRole('heading', { level: 1 })).toHaveLength(1);
  });

  it('keeps the dashboard title as the single h1 on an empty dashboard', async () => {
    const dashboard = new DashboardScene({
      uid: 'abc',
      title: 'Accessible Dashboard',
      meta: { canEdit: true },
    });

    render(<DashboardSceneRenderer model={dashboard} />, {
      historyOptions: { initialEntries: ['/d/abc/accessible-dashboard'] },
      preloadedState: { navIndex: { 'dashboards/browse': { id: 'dashboards/browse', text: 'Dashboards' } } },
    });

    const heading = await screen.findByRole('heading', { level: 1, name: 'Accessible Dashboard' });
    expect(heading).toBeInTheDocument();
    expect(await screen.findByRole('heading', { level: 2, name: 'New dashboard' })).toBeInTheDocument();
    expect(screen.getAllByRole('heading', { level: 1 })).toHaveLength(1);
  });

  it('keeps the h1 for screen readers but hides it visually in kiosk mode', async () => {
    const grafanaContext = getGrafanaContextMock();
    grafanaContext.chrome.update({ kioskMode: KioskMode.Full });
    const dashboard = new DashboardScene({ uid: 'abc', title: 'Accessible Dashboard' });

    render(
      <GrafanaContext.Provider value={grafanaContext}>
        <DashboardSceneRenderer model={dashboard} />
      </GrafanaContext.Provider>,
      {
        historyOptions: { initialEntries: ['/d/abc/accessible-dashboard?kiosk'] },
        preloadedState: { navIndex: { 'dashboards/browse': { id: 'dashboards/browse', text: 'Dashboards' } } },
      }
    );

    const heading = await screen.findByRole('heading', { level: 1, name: 'Accessible Dashboard' });
    expect(heading).toHaveClass('sr-only');
    expect(screen.getAllByRole('heading', { level: 1 })).toHaveLength(1);
  });
});
