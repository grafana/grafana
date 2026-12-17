import { OpenFeatureProvider } from '@openfeature/react-sdk';
import { act, cleanup, render, screen, waitFor } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { useParams } from 'react-router-dom-v5-compat';
import { of } from 'rxjs';
import { TestProvider } from 'test/helpers/TestProvider';
import { makeDataSourceSettings } from 'test/helpers/makeDataSourceSettings';
import {
  type DataSourceFallbackWatcher,
  seedDataSources,
  watchDataSourceFallbacks,
} from 'test/helpers/seedDataSources';
import { MockDataSourceApi } from 'test/mocks/datasource_srv';
import { getGrafanaContextMock } from 'test/mocks/getGrafanaContextMock';

import { type PanelProps, store, systemDateFormats, type SystemDateFormatsState } from '@grafana/data';
import { getPanelPlugin } from '@grafana/data/test';
import { selectors } from '@grafana/e2e-selectors';
import {
  LocationServiceProvider,
  locationSearchToObject,
  locationService,
  setPluginImportUtils,
  setPluginLinksHook,
} from '@grafana/runtime';
import { setGetObservablePluginLinks, setPanelPluginMetas } from '@grafana/runtime/internal';
import { VizPanel } from '@grafana/scenes';
import { type LibraryPanel } from '@grafana/schema';
import {
  type GridLayoutItemKind,
  type Spec as DashboardV2Spec,
  defaultPanelSpec,
  defaultSpec,
} from '@grafana/schema/apis/dashboard.grafana.app/v2';
import { getTestFeatureFlagClient } from '@grafana/test-utils/unstable';
import { getRouteComponentProps } from 'app/core/navigation/mocks/routeProps';
import { type GrafanaRouteComponentProps } from 'app/core/navigation/types';
import { type DashboardWithAccessInfo } from 'app/features/dashboard/api/types';
import { getLibraryPanel } from 'app/features/library-panels/state/api';
import { DASHBOARD_FROM_LS_KEY, DashboardRoutes } from 'app/types/dashboard';

import { setPublicDashboardConfigFn } from '../../dashboard/components/PublicDashboard/usePublicDashboardConfig';
import { dashboardViews } from '../scene/dashboardViewRegistry';
import { dashboardSceneGraph } from '../utils/dashboardSceneGraph';
import { createDeferred } from '../utils/test-utils';

import { DashboardScenePage, type Props } from './DashboardScenePage';
import {
  DashboardScenePageStateManagerV2,
  getDashboardScenePageStateManager,
  loadDraftOfTemplate,
} from './DashboardScenePageStateManager';

jest.mock('app/features/library-panels/state/api', () =>
  jest
    .requireActual('test/helpers/partialMock')
    .partialMock(jest.requireActual('app/features/library-panels/state/api'), {
      getLibraryPanel: jest.fn(),
    })
);

const mockBackendGet = jest.fn();

jest.mock('@grafana/runtime', () => ({
  ...jest.requireActual('@grafana/runtime'),
  setPluginExtensionGetter: jest.fn(),
  useChromeHeaderHeight: jest.fn().mockReturnValue(80),
  getBackendSrv: () => {
    return {
      get: (url: string, ...rest: unknown[]) => mockBackendGet(url, ...rest),
    };
  },
  getAppEvents: () => ({
    publish: jest.fn(),
  }),
}));

jest.mock('./DashboardScenePageStateManager', () => ({
  ...jest.requireActual('./DashboardScenePageStateManager'),
  loadDraftOfTemplate: jest.fn(),
}));

jest.mock('react-router-dom-v5-compat', () => ({
  ...jest.requireActual('react-router-dom-v5-compat'),
  useParams: jest.fn().mockReturnValue({ uid: 'my-dash-uid' }),
}));

const getObservablePluginLinks = jest.fn().mockReturnValue(of([]));
setGetObservablePluginLinks(getObservablePluginLinks);
setPluginLinksHook(() => ({ links: [], isLoading: false }));

function setup({ routeProps }: { routeProps?: Partial<GrafanaRouteComponentProps> } = {}) {
  const context = getGrafanaContextMock();
  const defaultRouteProps = getRouteComponentProps();
  const props: Props = {
    ...defaultRouteProps,
    ...routeProps,
  };

  const renderResult = render(
    <TestProvider grafanaContext={context}>
      <OpenFeatureProvider client={getTestFeatureFlagClient()}>
        <LocationServiceProvider service={locationService}>
          <DashboardScenePage {...props} />
        </LocationServiceProvider>
      </OpenFeatureProvider>
    </TestProvider>
  );

  const rerender = (newProps: Props) => {
    renderResult.rerender(
      <TestProvider grafanaContext={context}>
        <OpenFeatureProvider client={getTestFeatureFlagClient()}>
          <LocationServiceProvider service={locationService}>
            <DashboardScenePage {...newProps} />
          </LocationServiceProvider>
        </OpenFeatureProvider>
      </TestProvider>
    );
  };

  return { rerender, context, props, unmount: renderResult.unmount };
}

const panelPlugin = getPanelPlugin(
  {
    skipDataQuery: true,
  },
  CustomVizPanel
);
panelPlugin.meta.info.logos.small = 'public/build/img/grafana_icon.svg';

beforeEach(() => {
  jest
    .mocked(getLibraryPanel)
    .mockReset()
    .mockImplementation(jest.requireActual('app/features/library-panels/state/api').getLibraryPanel);
  setPanelPluginMetas({ 'custom-viz-panel': panelPlugin.meta });
  const grafanaSettings = makeDataSourceSettings('-- Grafana --', 'Grafana', 'grafana');
  seedDataSources([{ settings: grafanaSettings, api: new MockDataSourceApi(grafanaSettings) }], { legacySrv: 'mock' });
});

afterEach(() => {
  setPanelPluginMetas({});
});

setPluginImportUtils({
  importPanelPlugin: (id: string) => Promise.resolve(panelPlugin),
  getPanelPluginFromCache: (id: string) => undefined,
});

interface TestPanel {
  id: number;
  title: string;
  content: string;
  libraryPanel?: { uid: string; name: string };
}

const defaultPanels: TestPanel[] = [
  { id: 1, title: 'Panel A', content: 'Content A' },
  { id: 2, title: 'Panel B', content: 'Content B' },
];

function buildV2Dashboard({
  panels = defaultPanels,
  version = 1,
  access = {},
}: { panels?: TestPanel[]; version?: number; access?: DashboardWithAccessInfo<DashboardV2Spec>['access'] } = {}) {
  const elements: DashboardV2Spec['elements'] = {};
  const items: GridLayoutItemKind[] = [];

  panels.forEach(({ id, title, content, libraryPanel }, index) => {
    const name = `panel-${id}`;
    elements[name] = libraryPanel
      ? { kind: 'LibraryPanel', spec: { id, title, libraryPanel } }
      : {
          kind: 'Panel',
          spec: {
            ...defaultPanelSpec(),
            id,
            title,
            vizConfig: {
              kind: 'VizConfig',
              group: 'custom-viz-panel',
              version: '',
              spec: { options: { content }, fieldConfig: { defaults: {}, overrides: [] } },
            },
          },
        };
    items.push({
      kind: 'GridLayoutItem',
      spec: { x: 0, y: index * 10, width: 10, height: 10, element: { kind: 'ElementReference', name } },
    });
  });

  const dashboard: DashboardWithAccessInfo<DashboardV2Spec> = {
    apiVersion: 'dashboard.grafana.app/v2beta1',
    kind: 'DashboardWithAccessInfo',
    metadata: {
      name: 'my-dash-uid',
      generation: version,
      resourceVersion: String(version),
      creationTimestamp: '2024-01-01T00:00:00Z',
    },
    spec: { ...defaultSpec(), title: 'My cool dashboard', elements, layout: { kind: 'GridLayout', spec: { items } } },
    access,
  };
  return dashboard;
}

function setDashboardResponse(resource: unknown) {
  mockBackendGet.mockImplementation((url: string) => {
    if (url === '/apis/dashboard.grafana.app/') {
      return Promise.reject({ status: 404, data: { message: 'not found' } });
    }
    return Promise.resolve(resource);
  });
}

let dataSourceFallbacks: DataSourceFallbackWatcher;

beforeEach(() => {
  dataSourceFallbacks = watchDataSourceFallbacks();
});

afterEach(() => {
  dataSourceFallbacks.expectNoFallbacks(['instance', 'settings', 'list']);
});

describe('DashboardScenePage', () => {
  beforeEach(() => {
    setDashboardResponse(buildV2Dashboard());
    setPublicDashboardConfigFn({
      footerHide: false,
      footerText: 'Powered by',
      footerLogo: 'grafana-logo',
      footerLink: 'https://grafana.com/?src=grafananet&cnt=public-dashboards',
      headerLogoHide: false,
    });
    locationService.push('/d/my-dash-uid');
    (useParams as jest.Mock).mockReturnValue({ uid: 'my-dash-uid' });
    // The v2 loader caches DTOs on the standalone v2 manager, which is a different
    // instance from the unified manager's scene cache.
    getDashboardScenePageStateManager('v2').clearDashboardCache();
    getDashboardScenePageStateManager().clearDashboardCache();
    getDashboardScenePageStateManager().clearSceneCache();
    // hacky way because mocking autosizer does not work
    Object.defineProperty(HTMLElement.prototype, 'offsetHeight', { configurable: true, value: 1000 });
    Object.defineProperty(HTMLElement.prototype, 'offsetWidth', { configurable: true, value: 1000 });
    getObservablePluginLinks.mockRestore();
    getObservablePluginLinks.mockReturnValue(of([]));
    store.delete(DASHBOARD_FROM_LS_KEY);
  });

  afterEach(() => {
    cleanup();
  });

  it('Can render dashboard', async () => {
    setup();

    await waitForDashboardToRender();

    expect(await screen.findByTitle('Panel A')).toBeInTheDocument();
    expect(await screen.findByText('Content A')).toBeInTheDocument();

    expect(await screen.findByTitle('Panel B')).toBeInTheDocument();
    expect(await screen.findByText('Content B')).toBeInTheDocument();
  });

  it('keeps the page loader until the editor is ready and opens it only once when the URL normalizes', async () => {
    const pending = createDeferred<void>();
    const original = dashboardViews.editPanel;
    const loadEditor = jest.spyOn(dashboardViews, 'editPanel').mockImplementation((...args) => {
      const view = original(...args);
      return {
        ...view,
        load: async (signal) => {
          await pending.promise;
          return view.load(signal);
        },
      };
    });
    locationService.push('/d/my-dash-uid?editPanel=panel-1&from=now-6h&to=now&var-team=frontend');
    try {
      setup();
      await waitFor(() => expect(loadEditor).toHaveBeenCalled());
      expect(screen.getByText('Loading ...')).toBeInTheDocument();
      expect(screen.queryByTitle('Panel B')).not.toBeInTheDocument();
      await act(async () => pending.resolve());
      expect(await screen.findByText('Panel options')).toBeInTheDocument();
      expect(loadEditor).toHaveBeenCalledTimes(1);
      expect(screen.queryByText('Loading ...')).not.toBeInTheDocument();
      expect(screen.queryByTitle('Panel B')).not.toBeInTheDocument();
      expect(locationService.getSearchObject()).toMatchObject({
        editPanel: '1',
        from: 'now-6h',
        to: 'now',
        'var-team': 'frontend',
      });
    } finally {
      loadEditor.mockRestore();
    }
  });

  it('restores dashboard scroll position after loading and closing the panel editor', async () => {
    const ready = createDeferred<void>();
    const original = dashboardViews.editPanel;
    const loadEditor = jest.spyOn(dashboardViews, 'editPanel').mockImplementation((...args) => {
      const view = original(...args);
      return {
        ...view,
        load: async (signal) => {
          await ready.promise;
          return view.load(signal);
        },
      };
    });
    try {
      setup();
      expect(await screen.findByTitle('Panel B')).toBeInTheDocument();
      const scene = getDashboardScenePageStateManager().getCache()['my-dash-uid'];
      const scroll = { scrollTop: 420, scrollTo: jest.fn() };
      scene.onSetScrollRef(scroll);
      // Keep a measurable scroll surface across Page remounts; jsdom has no layout or scrolling.
      const setScrollRef = jest.spyOn(scene, 'onSetScrollRef').mockImplementation(() => {});
      const remember = jest.spyOn(scene, 'rememberScrollPos');
      const restore = jest.spyOn(scene, 'restoreScrollPos');
      try {
        act(() => locationService.partial({ editPanel: 'panel-1' }));
        expect(await screen.findByText('Loading ...')).toBeInTheDocument();
        expect(remember).toHaveBeenCalledTimes(1);
        scroll.scrollTop = 0;
        await act(async () => ready.resolve());
        expect(await screen.findByText('Panel options')).toBeInTheDocument();
        expect(remember).toHaveBeenCalledTimes(1);
        expect(restore).not.toHaveBeenCalled();
        act(() => locationService.partial({ editPanel: null }));
        expect(await screen.findByTitle('Panel B')).toBeInTheDocument();
        expect(scroll.scrollTo).toHaveBeenCalledWith(0, 420);
      } finally {
        setScrollRef.mockRestore();
        remember.mockRestore();
        restore.mockRestore();
      }
    } finally {
      cleanup();
      loadEditor.mockRestore();
    }
  });

  it('leaves the page loader when editing a mounted library panel whose fetch fails', async () => {
    const { pending, fetchPanel } = mockPendingLibraryPanel();

    try {
      setup();
      expect(await screen.findByTitle('Panel A')).toBeInTheDocument();
      expect(fetchPanel).toHaveBeenCalledWith('library-a', true);
      act(() => locationService.partial({ editPanel: 'panel-1' }));
      expect(await screen.findByText('Loading ...')).toBeInTheDocument();
      expect(screen.queryByTitle('Panel B')).not.toBeInTheDocument();

      await act(async () => pending.reject(new Error('Library panel unavailable')));

      expect(await screen.findByTestId(selectors.components.Panels.Panel.status('error'))).toBeInTheDocument();
      expect(screen.queryByText('Loading ...')).not.toBeInTheDocument();
    } finally {
      cleanup();
      fetchPanel
        .mockReset()
        .mockImplementation(jest.requireActual('app/features/library-panels/state/api').getLibraryPanel);
    }
  });

  it.each(['mounted dashboard', 'direct URL'])(
    'keeps the loader through library resolution and editor loading from a %s',
    async (entry) => {
      const { pending, fetchPanel, libraryPanel } = mockPendingLibraryPanel();
      const editorReady = createDeferred<void>();
      const original = dashboardViews.editPanel;
      const loadEditor = jest.spyOn(dashboardViews, 'editPanel').mockImplementation((...args) => {
        const view = original(...args);
        return {
          ...view,
          load: async (signal) => {
            await editorReady.promise;
            return view.load(signal);
          },
        };
      });

      try {
        if (entry === 'direct URL') {
          locationService.partial({ editPanel: 'panel-1' });
        }
        setup();
        if (entry === 'mounted dashboard') {
          expect(await screen.findByTitle('Panel A')).toBeInTheDocument();
          act(() => locationService.partial({ editPanel: 'panel-1' }));
        }
        await waitFor(() => expect(fetchPanel).toHaveBeenCalledWith('library-a', true));
        const loader = screen.getByText('Loading ...');
        expect(screen.queryByTitle('Panel B')).not.toBeInTheDocument();

        await act(async () => pending.resolve(libraryPanel));

        await waitFor(() => expect(loadEditor).toHaveBeenCalled());
        expect(loader).toBeInTheDocument();
        expect(screen.queryByTitle('Panel B')).not.toBeInTheDocument();
        expect(screen.queryByText('Panel options')).not.toBeInTheDocument();

        await act(async () => editorReady.resolve());

        expect(await screen.findByText('Panel options')).toBeInTheDocument();
        expect(screen.queryByTitle('Panel B')).not.toBeInTheDocument();
        expect(screen.queryByText('Loading ...')).not.toBeInTheDocument();
      } finally {
        cleanup();
        fetchPanel
          .mockReset()
          .mockImplementation(jest.requireActual('app/features/library-panels/state/api').getLibraryPanel);
        loadEditor.mockRestore();
      }
    }
  );

  it.each([
    { action: 'closing', editPanel: undefined },
    { action: 'replacing', editPanel: 'panel-2' },
  ])('ignores a late library response after $action the pending editor', async ({ editPanel }) => {
    const { pending, fetchPanel, libraryPanel } = mockPendingLibraryPanel();

    try {
      const { unmount } = setup();
      expect(await screen.findByTitle('Panel A')).toBeInTheDocument();
      const scene = getDashboardScenePageStateManager().getCache()['my-dash-uid'];
      const panel = dashboardSceneGraph.getVizPanels(scene)[0];
      act(() => locationService.partial({ editPanel: 'panel-1' }));
      expect(await screen.findByText('Loading ...')).toBeInTheDocument();

      act(() => locationService.partial({ editPanel }));

      expect(await screen.findByText(editPanel ? 'Panel options' : 'Content B')).toBeInTheDocument();
      expect(screen.queryByText('Loading ...')).not.toBeInTheDocument();
      expect(locationService.getSearchObject().editPanel).toBe(editPanel ? '2' : undefined);
      if (editPanel) {
        expect(panel.isActive).toBe(false);
      }
      await act(async () => pending.resolve(libraryPanel));
      expect(scene.state.editPanel?.state.panelRef.resolve().state.key).toBe(editPanel);
      expect(screen.getByText(editPanel ? 'Panel options' : 'Content B')).toBeInTheDocument();

      unmount();
      expect(panel.isActive).toBe(false);
    } finally {
      cleanup();
      fetchPanel
        .mockReset()
        .mockImplementation(jest.requireActual('app/features/library-panels/state/api').getLibraryPanel);
    }
  });

  it.each(['library fetch', 'editor bundle'])(
    'preserves the replacement editor URL and loader while the previous %s finishes',
    async (phase) => {
      const { pending, fetchPanel, libraryPanel } = mockPendingLibraryPanel();
      const firstEditorReady = createDeferred<void>();
      const secondEditorReady = createDeferred<void>();
      const original = dashboardViews.editPanel;
      const loadEditor = jest.spyOn(dashboardViews, 'editPanel').mockImplementation((...args) => {
        const view = original(...args);
        const ready = args[0].state.key === 'panel-1' ? firstEditorReady : secondEditorReady;
        return {
          ...view,
          load: async (signal) => {
            await ready.promise;
            return view.load(signal);
          },
        };
      });

      try {
        setup();
        expect(await screen.findByTitle('Panel A')).toBeInTheDocument();
        act(() => locationService.partial({ editPanel: 'panel-1' }));
        const loader = await screen.findByText('Loading ...');
        if (phase === 'editor bundle') {
          await act(async () => pending.resolve(libraryPanel));
          expect(loadEditor).toHaveBeenCalledTimes(1);
        }

        act(() => locationService.partial({ editPanel: 'panel-2', 'var-team': 'frontend' }));

        expect(locationService.getSearchObject()).toMatchObject({ editPanel: 'panel-2', 'var-team': 'frontend' });
        expect(loader).toBeInTheDocument();
        expect(screen.queryByTitle('Panel B')).not.toBeInTheDocument();

        await act(async () => {
          pending.resolve(libraryPanel);
          firstEditorReady.resolve();
        });

        expect(loader).toBeInTheDocument();
        expect(locationService.getSearchObject().editPanel).toBe('panel-2');
        expect(screen.queryByText('Panel options')).not.toBeInTheDocument();
        await act(async () => secondEditorReady.resolve());

        expect(await screen.findByText('Panel options')).toBeInTheDocument();
        expect(locationService.getSearchObject()).toMatchObject({ editPanel: '2', 'var-team': 'frontend' });
        const scene = getDashboardScenePageStateManager().getCache()['my-dash-uid'];
        expect(scene.state.editPanel?.state.panelRef.resolve().state.key).toBe('panel-2');
        expect(screen.queryByText('Loading ...')).not.toBeInTheDocument();
      } finally {
        cleanup();
        fetchPanel
          .mockReset()
          .mockImplementation(jest.requireActual('app/features/library-panels/state/api').getLibraryPanel);
        loadEditor.mockRestore();
      }
    }
  );

  it('shows Powered by footer in kiosk mode', async () => {
    setup({ routeProps: { queryParams: { kiosk: true } } });

    await waitForDashboardToRender();

    expect(await screen.findByTestId(selectors.pages.PublicDashboard.footer)).toBeInTheDocument();
  });

  it('shows kiosk Powered by footer even when public dashboard footerHide is enabled', async () => {
    setPublicDashboardConfigFn({
      footerHide: true,
      footerText: 'Powered by',
      footerLogo: 'grafana-logo',
      footerLink: 'https://grafana.com/?src=grafananet&cnt=public-dashboards',
      headerLogoHide: false,
    });

    setup({ routeProps: { queryParams: { kiosk: true } } });

    await waitForDashboardToRender();

    expect(await screen.findByTestId(selectors.pages.PublicDashboard.footer)).toBeInTheDocument();
  });

  it('shows Powered by footer when kiosk query param is present with no value (?kiosk)', async () => {
    setup({ routeProps: { queryParams: locationSearchToObject('?kiosk') } });

    await waitForDashboardToRender();

    expect(await screen.findByTestId(selectors.pages.PublicDashboard.footer)).toBeInTheDocument();
  });

  it('does not show Powered by footer when kiosk=false', async () => {
    setup({ routeProps: { queryParams: { kiosk: 'false' } } });

    await waitForDashboardToRender();

    expect(screen.queryByTestId(selectors.pages.PublicDashboard.footer)).not.toBeInTheDocument();
  });

  it('uses kiosk dashboard CTA url', async () => {
    setup({ routeProps: { queryParams: { kiosk: true } } });

    await waitForDashboardToRender();

    const footer = await screen.findByTestId(selectors.pages.PublicDashboard.footer);
    const link = footer.querySelector('a');
    expect(link).toHaveAttribute('href', 'https://grafana.com/?src=grafananet&cnt=kiosk-dashboard');
  });

  it('hides Powered by footer in kiosk mode when hideLogo is present', async () => {
    setup({ routeProps: { queryParams: { kiosk: true, hideLogo: true } } });

    await waitForDashboardToRender();

    expect(screen.queryByTestId(selectors.pages.PublicDashboard.footer)).not.toBeInTheDocument();
  });

  it('routeReloadCounter should trigger reload', async () => {
    const { rerender, props } = setup();

    await waitForDashboardToRender();

    expect(await screen.findByTitle('Panel A')).toBeInTheDocument();

    getDashboardScenePageStateManager().clearDashboardCache();
    getDashboardScenePageStateManager('v2').clearDashboardCache();
    setDashboardResponse(
      buildV2Dashboard({ version: 2, panels: [{ ...defaultPanels[0], title: 'Updated title' }, defaultPanels[1]] })
    );

    props.location.state = { routeReloadCounter: 1 };

    rerender(props);

    expect(await screen.findByTitle('Updated title')).toBeInTheDocument();
  });

  it('Can inspect panel', async () => {
    setup();

    await waitForDashboardToRender();

    expect(screen.queryByText('Inspect: Panel B')).not.toBeInTheDocument();

    // Wish I could use the menu here but unable t get it to open when I click the menu button
    // Somethig with Dropdown that is not working inside react-testing
    await userEvent.click(screen.getByLabelText('Menu for panel Panel B'));

    const inspectMenuItem = await screen.findAllByText('Inspect');

    await userEvent.click(inspectMenuItem[0]);

    expect(await screen.findByText('Inspect: Panel B')).toBeInTheDocument();

    await userEvent.click(screen.getByTestId(selectors.components.Drawer.General.close));

    expect(screen.queryByText('Inspect: Panel B')).not.toBeInTheDocument();
  });

  it('Can view panel in fullscreen', async () => {
    setup();

    await waitForDashboardToRender();

    expect(await screen.findByTitle('Panel A')).toBeInTheDocument();

    act(() => locationService.partial({ viewPanel: '2' }));

    expect(screen.queryByTitle('Panel A')).not.toBeInTheDocument();
    expect(await screen.findByTitle('Panel B')).toBeInTheDocument();
  });

  describe('absolute time range', () => {
    it('should render with absolute time range when use_browser_locale is true', async () => {
      locationService.push('/d/my-dash-uid?from=2025-03-11T07:09:37.253Z&to=2025-03-12T07:09:37.253Z');
      systemDateFormats.update({
        fullDate: 'YYYY-MM-DD HH:mm:ss.SSS',
        interval: {} as SystemDateFormatsState['interval'],
        useBrowserLocale: true,
      });
      setup();

      await waitForDashboardToRenderWithTimeRange({
        from: '03/11/2025, 02:09:37 AM',
        to: '03/12/2025, 02:09:37 AM',
      });
    });

    it('should render correct time range when use_browser_locale is true and time range is other than default system date format', async () => {
      locationService.push('/d/my-dash-uid?from=2025-03-11T07:09:37.253Z&to=2025-03-12T07:09:37.253Z');
      // mocking navigator.languages to return 'de'
      // this property configured in the browser settings
      Object.defineProperty(navigator, 'languages', { value: ['de'] });
      systemDateFormats.update({
        // left fullDate empty to show that this should be overridden by the browser locale
        fullDate: '',
        interval: {} as SystemDateFormatsState['interval'],
        useBrowserLocale: true,
      });
      setup();

      await waitForDashboardToRenderWithTimeRange({
        from: '11.03.2025, 02:09:37',
        to: '12.03.2025, 02:09:37',
      });
    });
  });

  describe('empty state', () => {
    it('Shows empty state when dashboard is empty', async () => {
      setDashboardResponse(buildV2Dashboard({ panels: [] }));
      setup();

      expect(await screen.findByText('Select layout')).toBeInTheDocument();
    });

    it('shows and hides empty state when panels are added and removed', async () => {
      setup();

      await waitForDashboardToRender();

      expect(screen.queryByText('Select layout')).not.toBeInTheDocument();

      // Hacking a bit, accessing private cache property to get access to the underlying DashboardScene object
      const dashboardScenesCache = getDashboardScenePageStateManager().getCache();
      const dashboard = dashboardScenesCache['my-dash-uid'];
      const panels = dashboardSceneGraph.getVizPanels(dashboard);

      act(() => {
        dashboard.removePanel(panels[0]);
      });
      expect(screen.queryByText('Select layout')).not.toBeInTheDocument();

      act(() => {
        dashboard.removePanel(panels[1]);
      });
      expect(await screen.findByText('Select layout')).toBeInTheDocument();

      act(() => {
        dashboard.addPanel(new VizPanel({ title: 'Panel Added', key: 'panel-4', pluginId: 'timeseries' }));
      });

      expect(await screen.findByTitle('Panel Added')).toBeInTheDocument();
      expect(screen.queryByText('Select layout')).not.toBeInTheDocument();
    });
  });

  describe('home page', () => {
    it('should render the dashboard when the route is home', async () => {
      (useParams as jest.Mock).mockReturnValue({});
      setup({
        routeProps: {
          route: {
            ...getRouteComponentProps().route,
            routeName: DashboardRoutes.Home,
          },
        },
      });

      await waitForDashboardToRender();

      expect(await screen.findByTitle('Panel A')).toBeInTheDocument();
      expect(await screen.findByText('Content A')).toBeInTheDocument();

      expect(await screen.findByTitle('Panel B')).toBeInTheDocument();
      expect(await screen.findByText('Content B')).toBeInTheDocument();
    });

    it('should show controls', async () => {
      getDashboardScenePageStateManager().clearDashboardCache();

      setup();

      await waitFor(() => expect(screen.queryByRole('button', { name: 'Refresh' })).toBeInTheDocument());
      await waitFor(() => expect(screen.queryByText('Last 6 hours')).toBeInTheDocument());
    });
  });

  describe('errors rendering', () => {
    const origError = console.error;
    const consoleErrorMock = jest.fn();
    afterEach(() => (console.error = origError));
    beforeEach(() => (console.error = consoleErrorMock));

    it('should render dashboard not found notice when dashboard... not found', async () => {
      const notFound = {
        status: 404,
        statusText: 'Not Found',
        data: {
          message: 'Dashboard not found',
        },
        config: {
          method: 'GET',
          url: 'api/dashboards/uid/adfjq9edwm0hsdsa',
          retry: 0,
          headers: {
            'X-Grafana-Org-Id': 1,
          },
          hideFromInspector: true,
        },
        isHandled: true,
      };
      mockBackendGet.mockRejectedValue(notFound);

      setup();

      expect(await screen.findByTestId(selectors.components.EntityNotFound.container)).toBeInTheDocument();
    });

    it('should render error alert for backend errors', async () => {
      const serverError = {
        status: 500,
        statusText: 'internal server error',
        data: {
          message: 'Internal server error',
        },
        config: {
          method: 'GET',
          url: 'api/dashboards/uid/adfjq9edwm0hsdsa',
          retry: 0,
          headers: {
            'X-Grafana-Org-Id': 1,
          },
          hideFromInspector: true,
        },
        isHandled: true,
      };
      mockBackendGet.mockRejectedValue(serverError);

      setup();

      expect(await screen.findByTestId('dashboard-page-error')).toBeInTheDocument();
      expect(await screen.findByTestId('dashboard-page-error')).toHaveTextContent('Internal server error');
    });

    it('should render error alert for runtime errors', async () => {
      mockBackendGet.mockImplementation(() => {
        throw new Error('Runtime error');
      });

      setup();

      expect(await screen.findByTestId('dashboard-page-error')).toBeInTheDocument();
      expect(await screen.findByTestId('dashboard-page-error')).toHaveTextContent('Runtime error');
    });
  });

  it('keeps showing a template while the draft it became loads', async () => {
    const manager = getDashboardScenePageStateManager();
    const load = manager.loadDashboard.bind(manager);
    // The dashboard the test serves stands in for the template.
    jest
      .spyOn(manager, 'loadDashboard')
      .mockImplementationOnce((options) => load({ ...options, uid: 'my-dash-uid', route: DashboardRoutes.Normal }));
    (useParams as jest.Mock).mockReturnValue({});
    const route = { ...getRouteComponentProps().route, routeName: DashboardRoutes.Template };
    const { rerender, props } = setup({ routeProps: { route } });
    await waitForDashboardToRender();
    const template = manager.state.dashboard;
    const panel = screen.getByTitle('Panel A');

    // As the Assistant opens the draft: the URL changes, then the page renders for it.
    (useParams as jest.Mock).mockReturnValue({ uid: 'new-dash' });
    act(() => {
      locationService.replace('/d/new-dash?pendingChanges=chat-1');
      rerender({
        ...props,
        route: { ...route, routeName: DashboardRoutes.Normal },
        location: locationService.getLocation(),
        queryParams: { pendingChanges: 'chat-1' },
      });
    });

    expect(screen.getByTitle('Panel A')).toBe(panel);
    expect(manager.state.dashboard?.state.key).toBe(template?.state.key);
    const [, shown, options] = jest.mocked(loadDraftOfTemplate).mock.calls[0];
    expect(shown.state.key).toBe(template?.state.key);
    expect(options).toMatchObject({ uid: 'new-dash', route: DashboardRoutes.Normal });
  });

  describe('UnifiedDashboardScenePageStateManager', () => {
    it('should reset active manager when unmounting', async () => {
      const manager = getDashboardScenePageStateManager();
      manager.setActiveManager('v2');

      // This test is only validating manager cleanup on unmount.
      // Prevent the component from triggering a real v2 dashboard load (which requires extra setup).
      const loadDashboardSpy = jest.spyOn(manager, 'loadDashboard').mockResolvedValue(undefined);

      try {
        const { unmount } = setup();

        expect(manager['activeManager']).toBeInstanceOf(DashboardScenePageStateManagerV2);
        unmount();
        expect(manager['activeManager']).toBeInstanceOf(DashboardScenePageStateManagerV2);
      } finally {
        loadDashboardSpy.mockRestore();
      }
    });
  });
});

function mockPendingLibraryPanel() {
  setDashboardResponse(
    buildV2Dashboard({
      panels: [{ ...defaultPanels[0], libraryPanel: { uid: 'library-a', name: 'Library A' } }, defaultPanels[1]],
      access: { url: '', canEdit: true },
    })
  );
  const pending = createDeferred<LibraryPanel>();
  const fetchPanel = jest.mocked(getLibraryPanel).mockReturnValue(pending.promise);
  const libraryPanel: LibraryPanel = {
    uid: 'library-a',
    name: 'Library A',
    type: 'custom-viz-panel',
    version: 1,
    model: {
      type: 'custom-viz-panel',
      title: 'Panel A',
      options: { content: 'Library content' },
      fieldConfig: { defaults: {}, overrides: [] },
    },
  };
  return { pending, fetchPanel, libraryPanel };
}

interface VizOptions {
  content: string;
}
interface VizProps extends PanelProps<VizOptions> {}

function CustomVizPanel(props: VizProps) {
  return <div>{props.options.content}</div>;
}

async function waitForDashboardToRender() {
  expect(await screen.findByText('Last 6 hours')).toBeInTheDocument();
  expect(await screen.findByTitle('Panel A')).toBeInTheDocument();
}

async function waitForDashboardToRenderWithTimeRange(timeRange: { from: string; to: string }) {
  expect(await screen.findByText(`${timeRange.from} to ${timeRange.to}`)).toBeInTheDocument();
  expect(await screen.findByTitle('Panel A')).toBeInTheDocument();
}
