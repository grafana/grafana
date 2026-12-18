import { act, cleanup, screen, waitFor } from '@testing-library/react';
import { render } from 'test/test-utils';

import { useAssistant } from '@grafana/assistant';
import { getPanelPlugin } from '@grafana/data/test';
import { selectors } from '@grafana/e2e-selectors';
import { config, setPluginImportUtils, setPluginLinksHook } from '@grafana/runtime';
import { SceneGridLayout, SceneTimeRange, SceneVariableSet, VizPanel } from '@grafana/scenes';
import { setTestFlags } from '@grafana/test-utils/feature-flags';
import { contextSrv } from 'app/core/services/context_srv';

import { DashboardScene } from '../../scene/DashboardScene';
import { DashboardGridItem } from '../../scene/layout-default/DashboardGridItem';
import { DefaultGridLayoutManager } from '../../scene/layout-default/DefaultGridLayoutManager';
import { type DashboardSceneState } from '../../scene/types/dashboard';
import { activateFullSceneTree } from '../../utils/test-utils';
import { DashboardSidebarSplitter } from '../DashboardSidebarSplitter';

import { PAGES_CREATE_ACTION } from './types';

setPluginImportUtils({
  importPanelPlugin: () => Promise.resolve(getPanelPlugin({})),
  getPanelPluginFromCache: () => undefined,
});

setPluginLinksHook(() => ({ links: [], isLoading: false }));

jest.mock('app/core/hooks/useMediaQueryMinWidth', () => ({
  useMediaQueryMinWidth: () => true,
}));

jest.mock('@grafana/runtime', () => ({
  ...jest.requireActual('@grafana/runtime'),
  useChromeHeaderHeight: jest.fn().mockReturnValue(80),
}));

// The Assistant plugin does not run in unit tests, so its availability is stubbed, and a context item is the type and
// params it was made from.
jest.mock('@grafana/assistant', () => ({
  createAssistantContextItem: jest.fn((type, params) => ({ type, params })),
  useAssistant: jest.fn(),
}));

jest.mock('app/core/components/AppChrome/ExtensionSidebar/ExtensionSidebarProvider', () => ({
  useExtensionSidebarContext: jest.fn().mockReturnValue({
    isOpen: false,
    dockedComponentId: undefined,
    setDockedComponentId: jest.fn(),
    availableComponents: new Map(),
    extensionSidebarWidth: 400,
    setExtensionSidebarWidth: jest.fn(),
  }),
}));

const mockUseAssistant = jest.mocked(useAssistant);
const openAssistant = jest.fn();

function buildPanels() {
  return [
    new DashboardGridItem({ body: new VizPanel({ key: 'panel-1', title: 'Latency', pluginId: 'timeseries' }) }),
    new DashboardGridItem({ body: new VizPanel({ key: 'panel-2', title: 'Errors', pluginId: 'stat' }) }),
  ];
}

function buildScene({
  panels = buildPanels(),
  ...state
}: Partial<DashboardSceneState> & { panels?: DashboardGridItem[] } = {}) {
  return new DashboardScene({
    uid: 'dash-uid',
    title: 'Checkout',
    $variables: new SceneVariableSet({ variables: [] }),
    $timeRange: new SceneTimeRange({ from: 'now-6h', to: 'now' }),
    body: new DefaultGridLayoutManager({
      grid: new SceneGridLayout({ children: panels }),
    }),
    ...state,
  });
}

function renderSidebar(state?: Parameters<typeof buildScene>[0]) {
  const scene = buildScene(state);
  act(() => activateFullSceneTree(scene));
  return { scene, ...render(<DashboardSidebarSplitter dashboard={scene} />) };
}

const originalAppUrl = config.appUrl;

beforeEach(() => {
  window.localStorage.clear();
  config.appUrl = 'https://grafana.example/';
  mockUseAssistant.mockReturnValue({
    isLoading: false,
    isAvailable: true,
    openAssistant,
    closeAssistant: jest.fn(),
    toggleAssistant: jest.fn(),
  });
  jest.replaceProperty(contextSrv, 'isSignedIn', true);
  jest.spyOn(contextSrv, 'hasPermission').mockImplementation((action) => action === PAGES_CREATE_ACTION);
});

afterEach(() => {
  // Unmount before the flags change, so the flag update doesn't re-render outside act.
  cleanup();
  jest.restoreAllMocks();
  openAssistant.mockReset();
  config.appUrl = originalAppUrl;
  setTestFlags({});
  window.localStorage.clear();
});

describe('DashboardCreatePageButton', () => {
  beforeEach(() => {
    setTestFlags({ 'dashboard.createPage': true });
  });

  it('opens the Assistant with a presentation prompt and the dashboard as it is on screen', async () => {
    const { scene, user } = renderSidebar();
    act(() => scene.state.body.getVizPanels()[1].setState({ title: 'Errors (edited)' }));

    await user.click(await screen.findByRole('button', { name: 'Page' }));
    await user.click(await screen.findByRole('menuitem', { name: 'Presentation' }));

    await waitFor(() => expect(openAssistant).toHaveBeenCalledTimes(1));
    const props = openAssistant.mock.calls[0][0];
    expect(props).toMatchObject({
      origin: 'grafana/dashboard-create-page',
      mode: 'assistant',
      autoSend: true,
      prompt: 'Create a presentation Page from this dashboard: slides with speaker notes for a meeting.',
    });
    const [dashboardItem, sourceItem] = props.context;
    expect(dashboardItem).toEqual({
      type: 'dashboard',
      params: { dashboardUid: 'dash-uid', dashboardTitle: 'Checkout', folderUid: undefined, folderTitle: undefined },
    });
    expect(sourceItem.type).toBe('structured');
    expect(sourceItem.params.data).toMatchObject({
      kind: 'dashboard',
      version: 1,
      uid: 'dash-uid',
      liveUrl: 'https://grafana.example/d/dash-uid?from=now-6h&to=now&timezone=browser',
      request: { kind: 'presentation' },
    });
    expect(sourceItem.params.data.panels.map(({ id, title }: { id: number; title: string }) => [id, title])).toEqual([
      [1, 'Latency'],
      [2, 'Errors (edited)'],
    ]);
  });

  it('opens the Assistant with an executive summary prompt', async () => {
    const { user } = renderSidebar();

    await user.click(await screen.findByRole('button', { name: 'Page' }));
    await user.click(await screen.findByRole('menuitem', { name: 'Executive summary' }));

    await waitFor(() => expect(openAssistant).toHaveBeenCalledTimes(1));
    const props = openAssistant.mock.calls[0][0];
    expect(props.prompt).toBe('Create an executive summary Page from this dashboard for leadership.');
    expect(props.context[1].params.data.request).toEqual({ kind: 'exec-summary' });
  });

  it('hides the button from users who cannot create pages', async () => {
    jest.spyOn(contextSrv, 'hasPermission').mockReturnValue(false);

    renderSidebar();

    expect(await screen.findByTestId(selectors.pages.Dashboard.Sidebar.outlineButton)).toBeInTheDocument();
    expect(screen.queryByRole('button', { name: 'Page' })).not.toBeInTheDocument();
  });

  it.each([
    { name: 'a dashboard that is not saved yet', state: { uid: undefined } },
    { name: 'a snapshot', state: { meta: { isSnapshot: true } } },
    { name: 'an embedded dashboard', state: { meta: { isEmbedded: true } } },
    { name: 'a dashboard without panels', state: { panels: [] } },
  ])('hides the button on $name', async ({ state }) => {
    renderSidebar(state);

    expect(await screen.findByTestId(selectors.pages.Dashboard.Sidebar.outlineButton)).toBeInTheDocument();
    expect(screen.queryByRole('button', { name: 'Page' })).not.toBeInTheDocument();
  });

  it('hides the button when the Assistant is unavailable', async () => {
    mockUseAssistant.mockReturnValue({
      isLoading: false,
      isAvailable: false,
      openAssistant: undefined,
      closeAssistant: undefined,
      toggleAssistant: undefined,
    });

    renderSidebar();

    expect(await screen.findByTestId(selectors.pages.Dashboard.Sidebar.outlineButton)).toBeInTheDocument();
    expect(screen.queryByRole('button', { name: 'Page' })).not.toBeInTheDocument();
  });
});

describe('DashboardCreatePageButton with the feature flag off', () => {
  it('hides the button', async () => {
    renderSidebar();

    expect(await screen.findByTestId(selectors.pages.Dashboard.Sidebar.outlineButton)).toBeInTheDocument();
    expect(screen.queryByRole('button', { name: 'Page' })).not.toBeInTheDocument();
  });
});
