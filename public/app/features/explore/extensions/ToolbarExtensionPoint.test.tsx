import { OpenFeatureProvider } from '@openfeature/react-sdk';
import { cleanup, render, screen, waitFor } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { type ReactNode } from 'react';
import { Provider } from 'react-redux';

import {
  type ExplorePanelsState,
  type PluginExtensionLink,
  PluginExtensionPoints,
  PluginExtensionTypes,
} from '@grafana/data';
import { usePluginLinks } from '@grafana/runtime';
import { type DataQuery, LogsSortOrder } from '@grafana/schema';
import { getTestFeatureFlagClient, setTestFlags } from '@grafana/test-utils/unstable';
import { contextSrv } from 'app/core/services/context_srv';
import {
  setDesktopViewport,
  setMobileViewport,
  setNarrowDesktopViewport,
} from 'app/features/dashboard-scene/utils/mobileViewportTestUtils';
import { configureStore } from 'app/store/configureStore';
import { type ExplorePanelData, type ExploreState } from 'app/types/explore';

import { createEmptyQueryResponse } from '../state/utils';

import { type PluginExtensionExploreContext, ToolbarExtensionPoint } from './ToolbarExtensionPoint';

jest.mock('@grafana/runtime', () => ({
  ...jest.requireActual('@grafana/runtime'),
  usePluginLinks: jest.fn(),
}));

jest.mock('app/core/services/context_srv');

const contextSrvMock = jest.mocked(contextSrv);
const usePluginLinksMock = jest.mocked(usePluginLinks);

type storeOptions = {
  targets: DataQuery[];
  data: ExplorePanelData;
  panelsState?: ExplorePanelsState;
};

function renderWithExploreStore(
  children: ReactNode,
  options: storeOptions = { targets: [{ refId: 'A' }], data: createEmptyQueryResponse() }
) {
  const { targets, data, panelsState } = options;
  const store = configureStore({
    explore: {
      panes: {
        left: {
          queries: targets,
          queryResponse: data,
          range: {
            raw: { from: 'now-1h', to: 'now' },
          },
          panelsState,
        },
      },
    } as unknown as ExploreState,
  });

  render(
    <OpenFeatureProvider client={getTestFeatureFlagClient()}>
      <Provider store={store}>{children}</Provider>
    </OpenFeatureProvider>,
    {}
  );
}

function setupToolbarExtensionPoint(
  { noTimezone, showQuerylessApps }: { noTimezone?: boolean; showQuerylessApps?: boolean } = { noTimezone: false }
) {
  return (
    <ToolbarExtensionPoint
      exploreId="left"
      timeZone={noTimezone ? '' : 'browser'}
      extensionsToShow={showQuerylessApps ? 'queryless' : 'basic'}
    />
  );
}

describe('ToolbarExtensionPoint', () => {
  describe('with extension points', () => {
    beforeAll(() => {
      contextSrvMock.hasPermission.mockReturnValue(false);
      usePluginLinksMock.mockReturnValue({
        links: [
          {
            pluginId: 'grafana',
            id: '1',
            type: PluginExtensionTypes.link,
            title: 'Add to dashboard',
            category: 'Dashboards',
            description: 'Add the current query as a panel to a dashboard',
            onClick: jest.fn(),
          },
          {
            pluginId: 'grafana-ml-app',
            id: '2',
            type: PluginExtensionTypes.link,
            title: 'ML: Forecast',
            description: 'Add the query as a ML forecast',
            path: '/a/grafana-ml-ap/forecast',
          },
        ],
        isLoading: false,
      });
    });
    beforeEach(() => {
      jest.mocked(usePluginLinksMock).mockClear();
    });

    it('should render "Add" extension point menu button', () => {
      renderWithExploreStore(setupToolbarExtensionPoint());

      expect(screen.getByRole('button', { name: 'Add' })).toBeVisible();
    });

    it('should render menu with extensions when "Add" is clicked', async () => {
      renderWithExploreStore(setupToolbarExtensionPoint());

      await userEvent.click(screen.getByRole('button', { name: 'Add' }));

      expect(screen.getByRole('group', { name: 'Dashboards' })).toBeVisible();
      expect(screen.getByRole('menuitem', { name: 'Add to dashboard' })).toBeVisible();
      expect(screen.getByRole('menuitem', { name: 'ML: Forecast' })).toBeVisible();
    });

    it('keeps the fourth Grafana action without showing a fourth action from another plugin', async () => {
      const links = ['grafana', 'example-app'].flatMap((pluginId) =>
        [1, 2, 3, 4].map((i): PluginExtensionLink => ({
          pluginId,
          id: `${pluginId}-${i}`,
          type: PluginExtensionTypes.link,
          category: 'Dashboards',
          title: `${pluginId} action ${i}`,
          description: 'Test extension',
          onClick: jest.fn(),
        }))
      );
      const defaultLinks = usePluginLinksMock.getMockImplementation();
      usePluginLinksMock.mockReturnValue({ links, isLoading: false });
      try {
        renderWithExploreStore(setupToolbarExtensionPoint());
        await userEvent.click(screen.getByRole('button', { name: 'Add' }));

        expect(screen.getByRole('menuitem', { name: 'grafana action 4' })).toBeVisible();
        expect(screen.getByRole('menuitem', { name: 'example-app action 3' })).toBeVisible();
        expect(screen.queryByRole('menuitem', { name: 'example-app action 4' })).not.toBeInTheDocument();
      } finally {
        usePluginLinksMock.mockImplementation(defaultLinks!);
      }
    });

    it('should call onClick from extension when menu item is clicked', async () => {
      renderWithExploreStore(setupToolbarExtensionPoint());

      await userEvent.click(screen.getByRole('button', { name: 'Add' }));
      await userEvent.click(screen.getByRole('menuitem', { name: 'Add to dashboard' }));

      const { links } = usePluginLinksMock({
        extensionPointId: PluginExtensionPoints.ExploreToolbarAction,
      });
      const [extension] = links;

      expect(jest.mocked(extension.onClick)).toBeCalledTimes(1);
    });

    it('should render confirm navigation modal when extension with path is clicked', async () => {
      renderWithExploreStore(setupToolbarExtensionPoint());

      await userEvent.click(screen.getByRole('button', { name: 'Add' }));
      await userEvent.click(screen.getByRole('menuitem', { name: 'ML: Forecast' }));

      expect(screen.getByRole('button', { name: 'Open in new tab' })).toBeVisible();
      expect(screen.getByRole('button', { name: 'Open' })).toBeVisible();
      expect(screen.getByRole('button', { name: 'Cancel' })).toBeVisible();
    });

    it('should pass a correct constructed context when fetching extensions', async () => {
      const targets = [{ refId: 'A' }];
      const data = createEmptyQueryResponse();

      renderWithExploreStore(setupToolbarExtensionPoint(), {
        targets,
        data,
      });

      const [options] = usePluginLinksMock.mock.calls[0];
      const { context } = options;

      expect(context).toEqual({
        exploreId: 'left',
        targets,
        data: expect.objectContaining({
          ...data,
          timeRange: expect.any(Object),
        }),
        timeZone: 'browser',
        timeRange: { from: 'now-1h', to: 'now' },
        shouldShowAddCorrelation: false,
      });
    });

    it('should pass a context with correct timeZone when fetching extensions', async () => {
      const targets = [{ refId: 'A' }];
      const data = createEmptyQueryResponse();

      renderWithExploreStore(setupToolbarExtensionPoint({ noTimezone: true }), {
        targets,
        data,
      });

      const [options] = usePluginLinksMock.mock.calls[0];
      const { context } = options;

      expect(context).toHaveProperty('timeZone', 'browser');
    });

    it('should correct extension point id when fetching extensions', async () => {
      renderWithExploreStore(setupToolbarExtensionPoint());

      const [options] = usePluginLinksMock.mock.calls[0];
      const { extensionPointId } = options;

      expect(extensionPointId).toBe(PluginExtensionPoints.ExploreToolbarAction);
    });

    it('should pass panelsState to the extensions', async () => {
      const panelsState: ExplorePanelsState = {
        logs: { sortOrder: LogsSortOrder.Ascending, displayedFields: ['time', 'body'] },
      };
      const targets = [{ refId: 'A' }];
      const data = createEmptyQueryResponse();
      renderWithExploreStore(setupToolbarExtensionPoint(), { targets, data, panelsState });

      const [options] = usePluginLinksMock.mock.calls[0];
      const { context } = options;

      expect(context).toHaveProperty('panelsState', panelsState);
    });

    it('types the extension context with `panelsState` (guards against the `panelsSate` typo)', () => {
      const panelsState: ExplorePanelsState = {
        logs: { sortOrder: LogsSortOrder.Ascending, displayedFields: ['time', 'body'] },
      };

      // Compile-time regression guard (2026-07-02 DataPro code audit, finding #28): assigning a
      // fresh object literal to `PluginExtensionExploreContext` triggers excess-property checking,
      // so if the field regresses to the misspelled `panelsSate`, `panelsState` becomes an unknown
      // property and `pnpm typecheck` fails. Extension authors read `context.panelsState`, so the
      // type must expose it under that name.
      const context: PluginExtensionExploreContext = {
        exploreId: 'left',
        targets: [{ refId: 'A' }],
        data: createEmptyQueryResponse(),
        timeRange: { from: 'now-1h', to: 'now' },
        timeZone: 'browser',
        shouldShowAddCorrelation: false,
        panelsState,
      };

      expect(context.panelsState).toBe(panelsState);
    });
  });

  describe('with extension points without categories', () => {
    beforeAll(() => {
      contextSrvMock.hasPermission.mockReturnValue(false);
      usePluginLinksMock.mockReturnValue({
        links: [
          {
            pluginId: 'grafana',
            id: '1',
            type: PluginExtensionTypes.link,
            title: 'Dashboard',
            description: 'Add the current query as a panel to a dashboard',
            onClick: jest.fn(),
          },
          {
            pluginId: 'grafana-ml-app',
            id: '2',
            type: PluginExtensionTypes.link,
            title: 'ML: Forecast',
            description: 'Add the query as a ML forecast',
            path: '/a/grafana-ml-ap/forecast',
          },
        ],
        isLoading: false,
      });
    });

    it('should render "Add" extension point menu button', () => {
      renderWithExploreStore(setupToolbarExtensionPoint());

      expect(screen.getByRole('button', { name: 'Add' })).toBeVisible();
    });

    it('should render menu with extensions when "Add" is clicked', async () => {
      renderWithExploreStore(setupToolbarExtensionPoint());

      await userEvent.click(screen.getByRole('button', { name: 'Add' }));

      // Make sure we don't have anything related to categories rendered
      expect(screen.queryAllByRole('group').length).toBe(0);
      expect(screen.getByRole('menuitem', { name: 'Dashboard' })).toBeVisible();
      expect(screen.getByRole('menuitem', { name: 'ML: Forecast' })).toBeVisible();
    });
  });

  describe('without extension points', () => {
    beforeAll(() => {
      contextSrvMock.hasPermission.mockReturnValue(true);
      usePluginLinksMock.mockReturnValue({ links: [], isLoading: false });
    });

    it('should render "add to dashboard" action button if one pane is visible', async () => {
      renderWithExploreStore(setupToolbarExtensionPoint());

      await waitFor(() => {
        const button = screen.getByRole('button', { name: /add to dashboard/i });

        expect(button).toBeVisible();
        expect(button).toBeEnabled();
      });
    });

    describe('when mobileEditDeprecation is enabled', () => {
      afterEach(() => {
        cleanup();
        setTestFlags({});
      });

      it('should not render "add to dashboard" action button on mobile', async () => {
        setTestFlags({ 'grafana.mobileEditDeprecation': true });
        setMobileViewport();

        renderWithExploreStore(setupToolbarExtensionPoint());

        expect(screen.queryByRole('button', { name: /add to dashboard/i })).not.toBeInTheDocument();
      });

      it('should render "add to dashboard" action button on desktop', async () => {
        setTestFlags({ 'grafana.mobileEditDeprecation': true });
        setDesktopViewport();

        renderWithExploreStore(setupToolbarExtensionPoint());

        expect(await screen.findByRole('button', { name: /add to dashboard/i })).toBeVisible();
      });

      it('should render "add to dashboard" action button on a narrow desktop window, such as a zoomed browser', async () => {
        setTestFlags({ 'grafana.mobileEditDeprecation': true });
        setNarrowDesktopViewport();

        renderWithExploreStore(setupToolbarExtensionPoint());

        expect(await screen.findByRole('button', { name: /add to dashboard/i })).toBeVisible();
      });
    });
  });

  describe('with a single non-dashboard extension on mobile', () => {
    beforeAll(() => {
      contextSrvMock.hasPermission.mockReturnValue(true);
      usePluginLinksMock.mockReturnValue({
        links: [
          {
            pluginId: 'grafana',
            id: '1',
            type: PluginExtensionTypes.link,
            title: 'Add to notebook',
            category: 'Dashboards',
            description: 'Add the query and panel from explore to a notebook',
            onClick: jest.fn(),
          },
        ],
        isLoading: false,
      });
    });

    afterEach(() => {
      cleanup();
      setTestFlags({});
    });

    it('should keep the remaining extension reachable from the "Add" menu', async () => {
      setTestFlags({ 'grafana.mobileEditDeprecation': true });
      setMobileViewport();

      renderWithExploreStore(setupToolbarExtensionPoint());

      await userEvent.click(screen.getByRole('button', { name: 'Add' }));

      expect(screen.getByRole('menuitem', { name: 'Add to notebook' })).toBeVisible();
      expect(screen.queryByRole('button', { name: /add to dashboard/i })).not.toBeInTheDocument();
    });
  });

  describe('with insufficient permissions', () => {
    beforeAll(() => {
      contextSrvMock.hasPermission.mockReturnValue(false);
      usePluginLinksMock.mockReturnValue({ links: [], isLoading: false });
    });

    it('should not render "add to dashboard" action button', async () => {
      renderWithExploreStore(setupToolbarExtensionPoint());

      expect(screen.queryByRole('button', { name: /add to dashboard/i })).not.toBeInTheDocument();
    });
  });

  describe('with multiple queryless apps links', () => {
    beforeAll(() => {
      contextSrvMock.hasPermission.mockReturnValue(false);
      usePluginLinksMock.mockReturnValue({
        links: [
          {
            pluginId: 'grafana',
            id: '1',
            type: PluginExtensionTypes.link,
            title: 'Add to dashboard',
            category: 'Dashboards',
            description: 'Add the current query as a panel to a dashboard',
            onClick: jest.fn(),
          },
          {
            pluginId: 'grafana-ml-app',
            id: '2',
            type: PluginExtensionTypes.link,
            title: 'ML: Forecast',
            description: 'Add the query as a ML forecast',
            path: '/a/grafana-ml-ap/forecast',
          },
          {
            pluginId: 'grafana-pyroscope-app',
            id: '3',
            type: PluginExtensionTypes.link,
            title: 'Explore Profiles',
            description: 'Explore Profiles',
            path: '/a/grafana-pyroscope-app',
          },
          {
            pluginId: 'grafana-lokiexplore-app',
            id: '4',
            type: PluginExtensionTypes.link,
            title: 'Explore Logs',
            description: 'Explore Logs',
            path: '/a/grafana-lokiexplore-app',
          },
        ],
        isLoading: false,
      });
    });

    it('should render menu with extensions without queryless apps when "Add" is clicked', async () => {
      renderWithExploreStore(setupToolbarExtensionPoint());

      await userEvent.click(screen.getByRole('button', { name: 'Add' }));

      expect(screen.getByRole('group', { name: 'Dashboards' })).toBeVisible();
      expect(screen.getByRole('menuitem', { name: 'Add to dashboard' })).toBeVisible();
      expect(screen.getByRole('menuitem', { name: 'ML: Forecast' })).toBeVisible();
      expect(screen.queryByRole('menuitem', { name: 'Explore Profiles' })).not.toBeInTheDocument();
    });

    it('should render queryless apps links', async () => {
      renderWithExploreStore(setupToolbarExtensionPoint({ showQuerylessApps: true }));

      await userEvent.click(screen.getByRole('button', { name: /go queryless/i }));

      expect(screen.queryByRole('group', { name: 'Dashboards' })).not.toBeInTheDocument();
      expect(screen.queryByRole('menuitem', { name: 'Add to dashboard' })).not.toBeInTheDocument();
      expect(screen.queryByRole('menuitem', { name: 'ML: Forecast' })).not.toBeInTheDocument();
      expect(screen.getByRole('menuitem', { name: 'Explore Profiles' })).toBeVisible();
      expect(screen.getByRole('menuitem', { name: 'Explore Logs' })).toBeVisible();
    });
  });

  describe('with single queryless apps link', () => {
    beforeAll(() => {
      contextSrvMock.hasPermission.mockReturnValue(false);
      usePluginLinksMock.mockReturnValue({
        links: [
          {
            pluginId: 'grafana',
            id: '1',
            type: PluginExtensionTypes.link,
            title: 'Add to dashboard',
            category: 'Dashboards',
            description: 'Add the current query as a panel to a dashboard',
            onClick: jest.fn(),
          },
          {
            pluginId: 'grafana-ml-app',
            id: '2',
            type: PluginExtensionTypes.link,
            title: 'ML: Forecast',
            description: 'Add the query as a ML forecast',
            path: '/a/grafana-ml-ap/forecast',
          },
          {
            pluginId: 'grafana-pyroscope-app',
            id: '3',
            type: PluginExtensionTypes.link,
            title: 'Explore Profiles',
            description: 'Explore Profiles',
            path: '/a/grafana-pyroscope-app',
          },
        ],
        isLoading: false,
      });
    });

    it('should render single queryless app link', async () => {
      renderWithExploreStore(setupToolbarExtensionPoint({ showQuerylessApps: true }));

      await userEvent.click(screen.getByRole('button', { name: /go queryless/i }));

      expect(screen.queryByRole('menuitem', { name: 'Explore Profiles' })).not.toBeInTheDocument();
      expect(screen.queryByRole('menuitem', { name: 'Explore Logs' })).not.toBeInTheDocument();
    });
  });
});
