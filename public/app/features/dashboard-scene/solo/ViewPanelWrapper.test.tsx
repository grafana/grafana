import { type MemoryHistoryBuildOptions } from 'history';
import { type ReactNode } from 'react';
import { act, render, screen } from 'test/test-utils';

import { FieldType, getDefaultTimeRange, LoadingState, type PanelPlugin, store, toDataFrame } from '@grafana/data';
import { getPanelPlugin } from '@grafana/data/test';
import { setPluginImportUtils } from '@grafana/runtime';
import { FlagKeys } from '@grafana/runtime/internal';
import { SceneDataNode, SceneGridLayout, SceneTimeRange, VizPanel, VizPanelMenu } from '@grafana/scenes';
import { setTestFlags } from '@grafana/test-utils/unstable';
import { Sidebar, useSidebar } from '@grafana/ui';

import { ComposerSession } from '../composer/ComposerSession';
import { DashboardComposerDocument } from '../composer/DashboardComposerDocument';
import { DashboardScene } from '../scene/DashboardScene';
import { hasPanelActionsPopover } from '../scene/edit-actions-popover/PanelActionsPopover';
import { DashboardGridItem } from '../scene/layout-default/DashboardGridItem';
import { DefaultGridLayoutManager } from '../scene/layout-default/DefaultGridLayoutManager';
import { ToggleViewPanePaneEvent } from '../sidebar/events';
import { activateFullSceneTree } from '../utils/test-utils';

import { bySeriesMode, hasViewPanelPaneContent, ViewPanelSidePane } from './ViewPanelSidePane';
import { VIEW_PANEL_PANE_CLOSED_KEY, ViewPanelWrapper } from './ViewPanelWrapper';

let mockPlugin: PanelPlugin = getPanelPlugin({ id: 'test-panel' });

setPluginImportUtils({
  importPanelPlugin: () => Promise.resolve(mockPlugin),
  getPanelPluginFromCache: () => mockPlugin,
});

jest.mock('app/features/plugins/importPanelPlugin', () => ({
  importPanelPlugin: () => Promise.resolve(mockPlugin),
}));

jest.mock('app/core/hooks/useMediaQueryMinWidth', () => ({
  useMediaQueryMinWidth: () => true,
}));

jest.mock('@grafana/runtime/internal', () => ({
  ...jest.requireActual('@grafana/runtime/internal'),
  useFlagGrafanaViewPanelPane: jest.fn().mockReturnValue(true),
}));

function pluginWithViewPanelOptions() {
  return getPanelPlugin({ id: 'test-panel' }).setViewPanelOptions({
    quickToggles: { optionProperties: ['legend.showLegend'], fieldConfigProperties: [] },
  });
}

function setupViewedPanel({ isEmbedded = false, hasMenu = true } = {}) {
  const panel = new VizPanel({
    title: 'Test panel',
    pluginId: 'test-panel',
    key: 'panel-1',
    menu: hasMenu ? new VizPanelMenu({}) : undefined,
    $data: new SceneDataNode({
      data: { series: [], state: LoadingState.Done, timeRange: getDefaultTimeRange() },
    }),
  });
  const dashboard = new DashboardScene({
    viewPanel: 'panel-1',
    meta: { isEmbedded },
    body: DefaultGridLayoutManager.fromVizPanels([panel]),
  });
  const openPane = jest.spyOn(dashboard.state.sidebar, 'openPane');

  return { panel, dashboard, openPane };
}

async function setFlags(flags: Record<string, boolean>) {
  await act(async () => {
    setTestFlags(flags);
  });
}

describe('hasViewPanelPaneContent', () => {
  it('is true when the panel plugin has view panel options', () => {
    mockPlugin = pluginWithViewPanelOptions();
    const { panel } = setupViewedPanel();
    panel.activate();

    expect(hasViewPanelPaneContent(panel)).toBe(true);
  });

  it('is false when the panel plugin has no view panel options', () => {
    mockPlugin = getPanelPlugin({ id: 'test-panel' });
    const { panel } = setupViewedPanel();
    panel.activate();

    expect(hasViewPanelPaneContent(panel)).toBe(false);
  });
});

describe('hasPanelActionsPopover', () => {
  it('is true for a panel with a menu on a dashboard', () => {
    expect(hasPanelActionsPopover(setupViewedPanel().panel)).toBe(true);
  });

  it('is false for a panel without a menu, as on public dashboards', () => {
    expect(hasPanelActionsPopover(setupViewedPanel({ hasMenu: false }).panel)).toBe(false);
  });

  it('is false on an embedded dashboard', () => {
    expect(hasPanelActionsPopover(setupViewedPanel({ isEmbedded: true }).panel)).toBe(false);
  });
});

describe('<ViewPanelWrapper />', () => {
  afterEach(async () => {
    await setFlags({});
  });

  describe('when grafana.panelActionsPopover is on', () => {
    beforeEach(async () => {
      await setFlags({ [FlagKeys.GrafanaViewPanelPane]: true });
    });

    it('does not open the view panel pane for a plugin without view panel options', async () => {
      mockPlugin = getPanelPlugin({ id: 'test-panel' });
      const { panel, openPane } = setupViewedPanel();

      render(<ViewPanelWrapper panel={panel} showControlsPane />);
      await act(async () => {});

      expect(openPane).not.toHaveBeenCalled();
    });

    it('opens the view panel pane for a plugin with view panel options', async () => {
      mockPlugin = pluginWithViewPanelOptions();
      const { panel, openPane } = setupViewedPanel();

      render(<ViewPanelWrapper panel={panel} showControlsPane />);
      await act(async () => {});

      expect(openPane).toHaveBeenCalledWith(expect.any(ViewPanelSidePane));
    });

    it('opens the view panel pane on an embedded dashboard, which has no actions popover', async () => {
      mockPlugin = getPanelPlugin({ id: 'test-panel' });
      const { panel, openPane } = setupViewedPanel({ isEmbedded: true });

      render(<ViewPanelWrapper panel={panel} showControlsPane />);
      await act(async () => {});

      expect(openPane).toHaveBeenCalledWith(expect.any(ViewPanelSidePane));
    });
  });

  describe('when grafana.panelActionsPopover is off', () => {
    it('opens the view panel pane for a plugin without view panel options', async () => {
      await setFlags({ [FlagKeys.GrafanaViewPanelPane]: true, [FlagKeys.GrafanaPanelActionsPopover]: false });
      mockPlugin = getPanelPlugin({ id: 'test-panel' });
      const { panel, openPane } = setupViewedPanel();

      render(<ViewPanelWrapper panel={panel} showControlsPane />);
      await act(async () => {});

      expect(openPane).toHaveBeenCalledWith(expect.any(ViewPanelSidePane));
    });
  });
});

describe('<ViewPanelSidePane />', () => {
  afterEach(async () => {
    await setFlags({});
  });

  function renderPane(options?: Parameters<typeof setupViewedPanel>[0]) {
    const { panel, dashboard } = setupViewedPanel(options);
    const pane = new ViewPanelSidePane({ panelRef: panel.getRef() });
    dashboard.state.sidebar.openPane(pane);
    return render(
      <WrapSidebar>
        <pane.Component model={pane} />
      </WrapSidebar>
    );
  }

  function WrapSidebar({ children }: { children: ReactNode }) {
    const sidebarContext = useSidebar({});
    return <Sidebar contextValue={sidebarContext}>{children}</Sidebar>;
  }

  it('shows Back to dashboard when grafana.panelActionsPopover is off', async () => {
    await setFlags({ [FlagKeys.GrafanaPanelActionsPopover]: false });
    mockPlugin = pluginWithViewPanelOptions();
    renderPane();

    expect(await screen.findByRole('button', { name: 'Back to dashboard' })).toBeInTheDocument();
  });

  it('does not show Back to dashboard when grafana.panelActionsPopover is on', async () => {
    mockPlugin = pluginWithViewPanelOptions();
    renderPane();

    expect(await screen.findByText('View panel')).toBeInTheDocument();
    expect(screen.queryByRole('button', { name: 'Back to dashboard' })).not.toBeInTheDocument();
  });

  it('shows Back to dashboard on an embedded dashboard when grafana.panelActionsPopover is on', async () => {
    mockPlugin = pluginWithViewPanelOptions();
    renderPane({ isEmbedded: true });

    expect(await screen.findByRole('button', { name: 'Back to dashboard' })).toBeInTheDocument();
  });
});

function buildTestScene() {
  const panel = new VizPanel({
    key: 'panel-1',
    pluginId: 'text',
    $data: new SceneDataNode({
      data: { state: LoadingState.Done, series: [], timeRange: getDefaultTimeRange() },
    }),
  });

  const dashboard = new DashboardScene({
    $timeRange: new SceneTimeRange({ from: 'now-6h', to: 'now' }),
    viewPanel: 'panel-1',
    body: new DefaultGridLayoutManager({
      grid: new SceneGridLayout({
        children: [new DashboardGridItem({ body: panel })],
      }),
    }),
  });

  return { dashboard, panel };
}

async function setup(historyOptions?: MemoryHistoryBuildOptions) {
  const { dashboard, panel } = buildTestScene();
  const deactivate = activateFullSceneTree(dashboard);

  const renderResult = render(<ViewPanelWrapper panel={panel} showControlsPane={true} />, { historyOptions });

  // Let the async panel plugin load settle
  await act(async () => {});

  return { dashboard, sidebar: dashboard.state.sidebar, panel, deactivate, renderResult };
}

describe('ViewPanelWrapper', () => {
  beforeEach(() => {
    mockPlugin = getPanelPlugin({});
    window.localStorage.clear();
  });

  afterEach(() => {
    window.localStorage.clear();
  });

  it('opens the pane on mount by default', async () => {
    const { sidebar } = await setup();

    expect(sidebar.state.openPane?.getId()).toBe('view-panel-pane');
  });

  it('does not open the pane when the user closed it before', async () => {
    store.set(VIEW_PANEL_PANE_CLOSED_KEY, true);

    const { sidebar } = await setup();

    expect(sidebar.state.openPane).toBeUndefined();
  });

  it('opens the pane for a fanout url param without clearing the remembered close', async () => {
    store.set(VIEW_PANEL_PANE_CLOSED_KEY, true);

    const { sidebar } = await setup({ initialEntries: ['/?fanout=$__by_series__$'] });

    expect(sidebar.state.openPane?.getId()).toBe('view-panel-pane');
    // The forced open is not the user's choice, so the next panel view still starts closed
    expect(store.getBool(VIEW_PANEL_PANE_CLOSED_KEY, false)).toBe(true);
  });

  it('remembers when the user closes the pane in view mode', async () => {
    const { sidebar } = await setup();

    act(() => sidebar.closePane('explicit'));

    expect(store.getBool(VIEW_PANEL_PANE_CLOSED_KEY, false)).toBe(true);
  });

  it('does not remember a programmatic close while the panel is still viewed', async () => {
    const { sidebar } = await setup();

    // e.g. a dashboard rebuild closing whatever pane is open
    act(() => sidebar.closePane());

    expect(sidebar.state.openPane).toBeUndefined();
    expect(store.getBool(VIEW_PANEL_PANE_CLOSED_KEY, false)).toBe(false);
  });

  it('does not remember a click-away close', async () => {
    const { sidebar } = await setup();

    act(() => sidebar.closePane('click-away'));

    expect(sidebar.state.openPane).toBeUndefined();
    expect(store.getBool(VIEW_PANEL_PANE_CLOSED_KEY, false)).toBe(false);
  });

  it('clears the remembered close when the pane is reopened from the sidebar button', async () => {
    store.set(VIEW_PANEL_PANE_CLOSED_KEY, true);

    const { sidebar } = await setup();

    act(() => sidebar.publishEvent(new ToggleViewPanePaneEvent()));

    expect(sidebar.state.openPane?.getId()).toBe('view-panel-pane');
    expect(store.getBool(VIEW_PANEL_PANE_CLOSED_KEY, false)).toBe(false);
  });

  it('does not remember a close once view mode has been left, whatever the reason', async () => {
    const { dashboard, sidebar } = await setup();

    act(() => {
      dashboard.setState({ viewPanel: undefined });
      sidebar.closePane('explicit');
    });

    expect(store.getBool(VIEW_PANEL_PANE_CLOSED_KEY, false)).toBe(false);
  });
});

describe('ViewPanelWrapper fanned out under Composer', () => {
  beforeEach(() => {
    // The fan-out charts render a panel root only for a plugin with a panel component.
    mockPlugin = getPanelPlugin({ id: 'text' }, () => null);
    window.localStorage.clear();
  });

  afterEach(() => {
    jest.restoreAllMocks();
    setTestFlags({});
  });

  /** Panel 1 expanded and fanned out by series into two charts, stacked 250px tall each in a 400x500 grid. */
  async function renderFannedOut() {
    const series = ['a', 'b'].map((name) =>
      toDataFrame({ name, fields: [{ name: 'Value', type: FieldType.number, values: [1] }] })
    );
    const panel = new VizPanel({
      key: 'panel-1',
      title: 'Requests',
      pluginId: 'text',
      $data: new SceneDataNode({ data: { state: LoadingState.Done, series, timeRange: getDefaultTimeRange() } }),
    });
    const dashboard = new DashboardScene({
      $timeRange: new SceneTimeRange({ from: 'now-6h', to: 'now' }),
      viewPanel: 'panel-1',
      body: DefaultGridLayoutManager.fromVizPanels([panel]),
    });
    const deactivate = activateFullSceneTree(dashboard);
    render(<ViewPanelWrapper panel={panel} showControlsPane={true} />);
    await act(async () => {});
    const pane = dashboard.state.sidebar.state.openPane;
    if (!(pane instanceof ViewPanelSidePane)) {
      throw new Error('the view panel pane did not open');
    }
    await act(async () => pane.onSetMode(bySeriesMode));

    const charts = [...document.querySelectorAll<HTMLElement>('[data-viz-panel-key]')].filter(
      (element) => element.getAttribute('data-viz-panel-key') !== 'panel-1'
    );
    expect(charts).toHaveLength(2);
    const [first, second] = charts;
    jest.spyOn(HTMLElement.prototype, 'getBoundingClientRect').mockImplementation(function (this: HTMLElement) {
      const top = this === second ? 250 : 0;
      const height = this.getAttribute('data-viz-panel-key') === 'panel-1' ? 500 : 250;
      // eslint-disable-next-line @typescript-eslint/consistent-type-assertions -- a measured rect without toJSON
      return { left: 0, top, width: 400, height, right: 400, bottom: top + height, x: 0, y: top } as DOMRect;
    });
    return {
      dashboard,
      first,
      firstKey: first.getAttribute('data-viz-panel-key')!,
      second,
      secondKey: second.getAttribute('data-viz-panel-key')!,
      deactivate,
    };
  }

  it('resolves a fanned-out chart to the expanded panel, and finds the charts by that panel', async () => {
    const { dashboard, second, secondKey, deactivate } = await renderFannedOut();
    const composerDocument = new DashboardComposerDocument(dashboard);

    // The centre of the second chart is three quarters down the grid, where its pin is drawn.
    expect(composerDocument.resolveElementPick(secondKey, { x: 0.5, y: 0.5 })).toEqual({
      ref: { kind: 'panel', panelId: 1 },
      label: 'Requests',
      tabPath: [],
      point: { x: 0.5, y: 0.75 },
    });
    expect(composerDocument.findElementRoot({ kind: 'panel', panelId: 1 })).toContainElement(second);
    deactivate();
  });

  it('keeps a Text pick in a fanned-out chart on that chart, at its point in the chart', async () => {
    const { dashboard, second, secondKey, deactivate } = await renderFannedOut();
    await setFlags({
      dashboardNewLayouts: true,
      'grafana.dashboardPreviewMode': true,
      'grafana.dashboardComposer': true,
    });
    // Opening and leaving Composer re-render the dashboard.
    let session!: ComposerSession;
    act(() => {
      session = ComposerSession.open(new DashboardComposerDocument(dashboard), { optionalTool: true });
    });
    // The end of the chart's title, near its top-left corner.
    const point = { x: 0.2, y: 0.1 };
    const rects = [{ x: 0.02, y: 0.02, width: 0.18, height: 0.08 }];

    const pick = session.resolveTextPick(secondKey, point, { quote: 'b', rects });

    expect(pick).toMatchObject({ ref: { kind: 'panel', panelId: 1 }, point, tool: 'text' });
    act(() =>
      session.setAnnotations([
        { id: 'a', ref: { kind: 'panel', panelId: 1 }, point, label: '1', state: 'active', textRects: rects },
      ])
    );
    const [annotation] = session.getOverlayState().annotations;
    expect(session.findAnnotationRoot(annotation)).toBe(second);
    act(() => {
      session.exit();
    });
    deactivate();
  });

  it('keeps alike Text picks in two fanned-out charts each on the chart it was made in', async () => {
    const { dashboard, first, firstKey, second, secondKey, deactivate } = await renderFannedOut();
    await setFlags({
      dashboardNewLayouts: true,
      'grafana.dashboardPreviewMode': true,
      'grafana.dashboardComposer': true,
    });
    let session!: ComposerSession;
    act(() => {
      session = ComposerSession.open(new DashboardComposerDocument(dashboard), { optionalTool: true });
    });
    // The same word at the same place in both charts: both picks get the same ref, point and rects.
    const point = { x: 0.5, y: 0.9 };
    const rects = [{ x: 0.4, y: 0.85, width: 0.2, height: 0.08 }];
    const annotation = (id: string) => ({
      id,
      ref: { kind: 'panel' as const, panelId: 1 },
      point,
      label: id,
      state: 'active' as const,
      textRects: rects,
    });

    session.resolveTextPick(firstKey, point, { quote: 'Value', rects });
    act(() => session.setAnnotations([annotation('a')]));
    session.resolveTextPick(secondKey, point, { quote: 'Value', rects });
    act(() => session.setAnnotations([annotation('a'), annotation('b')]));

    const [a, b] = session.getOverlayState().annotations;
    expect(session.findAnnotationRoot(a)).toBe(first);
    expect(session.findAnnotationRoot(b)).toBe(second);
    act(() => {
      session.exit();
    });
    deactivate();
  });
});
