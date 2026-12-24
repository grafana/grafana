import { act, screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { Component, useEffect } from 'react';
import { Routes, Route, Link } from 'react-router-dom-v5-compat';
import { render } from 'test/test-utils';

import { AppPlugin, PluginType, type AppRootProps, type NavModelItem, PluginIncludeType, OrgRole } from '@grafana/data';
import { getMockPlugin } from '@grafana/data/test';
import { selectors } from '@grafana/e2e-selectors';
import { getPluginSettings, setEchoSrv } from '@grafana/runtime';
import { refetchPluginSettings } from '@grafana/runtime/internal';
import { GrafanaRouteWrapper } from 'app/core/navigation/GrafanaRoute';
import { contextSrv } from 'app/core/services/context_srv';
import { Echo } from 'app/core/services/echo/Echo';

import { ExtensionRegistriesProvider } from '../extensions/ExtensionRegistriesContext';
import { AddedComponentsRegistry } from '../extensions/registry/AddedComponentsRegistry';
import { AddedFunctionsRegistry } from '../extensions/registry/AddedFunctionsRegistry';
import { AddedLinksRegistry } from '../extensions/registry/AddedLinksRegistry';
import { ExposedComponentsRegistry } from '../extensions/registry/ExposedComponentsRegistry';
import { pluginImporter } from '../importer/pluginImporter';
import { createPluginFileFetchError } from '../loader/pluginFilesLoadError';

import AppRootPage from './AppRootPage';

jest.mock('@grafana/runtime/internal', () => ({
  ...jest.requireActual('@grafana/runtime/internal'),
  refetchPluginSettings: jest.fn(),
}));
jest.mock('../importer/pluginImporter', () => ({
  pluginImporter: { importApp: jest.fn() },
}));
jest.mock('./pluginNavFallbacks', () => ({
  pluginNavFallbacks: {
    'my-awesome-plugin': () => <div>Assistant onboarding fallback</div>,
  },
}));

jest.mock('@grafana/runtime', () => ({
  ...jest.requireActual('@grafana/runtime'),
  getPluginSettings: jest.fn(),
  config: {
    featureToggles: {},
    apps: {},
    theme2: {
      breakpoints: {
        values: {
          sm: 576,
          md: 768,
          lg: 992,
          xl: 1200,
        },
      },
    },
    unifiedAlerting: {
      minInterval: '10s',
    },
  },
}));

const importAppPluginMock = pluginImporter.importApp as jest.Mock<
  ReturnType<typeof pluginImporter.importApp>,
  Parameters<typeof pluginImporter.importApp>
>;

const getPluginSettingsMock = getPluginSettings as jest.Mock<
  ReturnType<typeof getPluginSettings>,
  Parameters<typeof getPluginSettings>
>;
const refetchPluginSettingsMock = refetchPluginSettings as jest.Mock<
  ReturnType<typeof refetchPluginSettings>,
  Parameters<typeof refetchPluginSettings>
>;

// don't care about this component - it's just for a test
// eslint-disable-next-line react-prefer-function-component/react-prefer-function-component
class RootComponent extends Component<AppRootProps> {
  static timesRendered = 0;
  render() {
    RootComponent.timesRendered += 1;
    return <p>my great component</p>;
  }
}

function renderUnderRouter(page = '', pluginId = 'my-awesome-plugin') {
  const appPluginNavItem: NavModelItem = {
    text: 'App',
    id: 'plugin-page-app',
    url: '/a/plugin-page-app',
    children: [
      {
        text: 'Page 1',
        url: '/a/plugin-page-app/page-1',
      },
      {
        text: 'Page 2',
        url: '/a/plugin-page-app/page-2',
      },
    ],
  };

  const appsSection = {
    text: 'apps',
    id: 'apps',
    children: [appPluginNavItem],
  };

  appPluginNavItem.parentItem = appsSection;

  const registries = {
    addedComponentsRegistry: new AddedComponentsRegistry([]),
    exposedComponentsRegistry: new ExposedComponentsRegistry([]),
    addedLinksRegistry: new AddedLinksRegistry([]),
    addedFunctionsRegistry: new AddedFunctionsRegistry([]),
  };
  const pagePath = page ? `/${page}` : '';
  const route = {
    path: `/a/:pluginId/*`,
    component: () => <AppRootPage pluginId={pluginId} pluginNavSection={appsSection} />,
  };

  const Foo = () => {
    return <Link to={`/a/${pluginId}${pagePath}`}>Navigate</Link>;
  };

  return render(
    <ExtensionRegistriesProvider registries={registries}>
      <Routes>
        <Route
          path={route.path}
          element={
            <>
              <GrafanaRouteWrapper route={route} />
              {/* Add Link to trigger navigation instead of using locationService */}
              <Link to={'/foo'}>Navigate</Link>
            </>
          }
        />
        <Route path={'/foo'} element={<Foo />} />
      </Routes>
    </ExtensionRegistriesProvider>,
    {
      historyOptions: {
        initialEntries: [`/a/${pluginId}${pagePath}`],
      },
    }
  );
}

describe('AppRootPage', () => {
  beforeEach(() => {
    jest.resetAllMocks();
    setEchoSrv(new Echo());
  });

  const pluginMeta = getMockPlugin({
    id: 'my-awesome-plugin',
    type: PluginType.app,
    enabled: true,
  });

  it("should show a not found page if the plugin settings can't load", async () => {
    jest.spyOn(console, 'error').mockImplementation();
    refetchPluginSettingsMock.mockRejectedValue(new Error('Unknown Plugin'));
    // Renders once for the first time
    renderUnderRouter();
    expect(await screen.findByText('App not found')).toBeVisible();
  });

  it('renders a registered nav fallback when plugin settings return 404', async () => {
    jest.spyOn(console, 'error').mockImplementation();
    refetchPluginSettingsMock.mockRejectedValue(
      new Error('Unknown Plugin', { cause: { status: 404, data: { message: 'Plugin not found' } } })
    );

    renderUnderRouter();

    expect(await screen.findByText('Assistant onboarding fallback')).toBeVisible();
    expect(screen.queryByText('App not found')).not.toBeInTheDocument();
  });

  it.each([
    ['a 500 response', new Error('Unknown Plugin', { cause: { status: 500, data: {} } })],
    ['a 403 response', { status: 403, data: {} }],
    ['a non-fetch error', new Error('Import failed')],
  ])('does not render a registered nav fallback for %s', async (_name, error) => {
    jest.spyOn(console, 'error').mockImplementation();
    refetchPluginSettingsMock.mockRejectedValue(error);

    renderUnderRouter();

    expect(await screen.findByText('App not found')).toBeVisible();
    expect(screen.queryByText('Assistant onboarding fallback')).not.toBeInTheDocument();
  });

  it('renders a registered nav fallback without plugin install permission', async () => {
    jest.spyOn(console, 'error').mockImplementation();
    contextSrv.user.permissions = {};
    refetchPluginSettingsMock.mockRejectedValue(
      new Error('Unknown Plugin', { cause: { status: 404, data: { message: 'Plugin not found' } } })
    );

    renderUnderRouter();

    expect(await screen.findByText('Assistant onboarding fallback')).toBeVisible();
    expect(screen.queryByText('App not found')).not.toBeInTheDocument();
  });

  it('does not render a fallback for an unregistered plugin', async () => {
    jest.spyOn(console, 'error').mockImplementation();
    getPluginSettingsMock.mockRejectedValue(
      new Error('Unknown Plugin', { cause: { status: 404, data: { message: 'Plugin not found' } } })
    );

    renderUnderRouter('', 'unregistered-plugin');

    expect(await screen.findByText('App not found')).toBeVisible();
    expect(screen.queryByText('Assistant onboarding fallback')).not.toBeInTheDocument();
  });

  it('should not render the component if we are not under a plugin path', async () => {
    refetchPluginSettingsMock.mockResolvedValue(pluginMeta);

    const plugin = new AppPlugin();
    plugin.meta = pluginMeta;
    plugin.root = RootComponent;

    importAppPluginMock.mockResolvedValue(plugin);

    // Renders once for the first time
    renderUnderRouter();
    expect(await screen.findByText('my great component')).toBeVisible();
    expect(RootComponent.timesRendered).toEqual(1);

    // Does not render again when navigating to a non-plugin path
    await act(async () => {
      screen.getByRole('link', { name: 'Navigate' }).click();
    });
    expect(RootComponent.timesRendered).toEqual(1);

    // Renders it again when navigating back to a plugin path
    await act(async () => {
      screen.getByRole('link', { name: 'Navigate' }).click();
    });
    expect(RootComponent.timesRendered).toEqual(2);
  });

  it('should mark the plugin boundary on the page when the plugin provides its own nav', async () => {
    refetchPluginSettingsMock.mockResolvedValue(pluginMeta);

    const NavChangingRootComponent = ({ onNavChanged }: AppRootProps) => {
      useEffect(() => {
        onNavChanged({
          main: { text: 'My awesome plugin' },
          node: { text: 'My awesome plugin' },
        });
      }, [onNavChanged]);

      return <p>my great component</p>;
    };

    const plugin = new AppPlugin();
    plugin.meta = pluginMeta;
    plugin.root = NavChangingRootComponent;
    importAppPluginMock.mockResolvedValue(plugin);

    renderUnderRouter();

    expect(await screen.findByTestId(selectors.components.Plugins.appPage('my-awesome-plugin'))).toHaveAttribute(
      'data-plugin-id',
      'my-awesome-plugin'
    );
    expect(await screen.findByText('my great component')).toBeVisible();
  });

  it('refetches registered plugin settings when re-entering the route after uninstall', async () => {
    jest.spyOn(console, 'error').mockImplementation();
    refetchPluginSettingsMock
      .mockResolvedValueOnce(pluginMeta)
      .mockRejectedValueOnce(
        new Error('Unknown Plugin', { cause: { status: 404, data: { message: 'Plugin not found' } } })
      );

    const plugin = new AppPlugin();
    plugin.meta = pluginMeta;
    plugin.root = RootComponent;
    importAppPluginMock.mockResolvedValue(plugin);

    renderUnderRouter();
    expect(await screen.findByText('my great component')).toBeVisible();

    await act(async () => {
      screen.getByRole('link', { name: 'Navigate' }).click();
    });
    await act(async () => {
      screen.getByRole('link', { name: 'Navigate' }).click();
    });

    expect(await screen.findByText('Assistant onboarding fallback')).toBeVisible();
    expect(refetchPluginSettingsMock).toHaveBeenCalledTimes(2);
  });

  describe('when the plugin files fail to load', () => {
    const pluginId = 'files-app';
    const moduleUrl = `http://localhost/public/plugins/${pluginId}/module.js?_cache=1.0.0`;
    const systemJSError = (code: number, message: string) =>
      new Error(
        `${message} (SystemJS Error#${code} https://github.com/systemjs/systemjs/blob/main/docs/errors.md#${code})`
      );
    const importError = (cause: unknown) => new Error('Could not load plugin', { cause });
    const appWithRoot = (root: AppPlugin['root']) => {
      const plugin = new AppPlugin();
      plugin.meta = getMockPlugin({ id: pluginId, type: PluginType.app, enabled: true });
      plugin.root = root;
      return plugin;
    };
    const ChunkFailingRoot = () => {
      throw Object.assign(new Error('Loading chunk 7053 failed.'), { name: 'ChunkLoadError' });
    };

    const originalLocation = window.location;
    let reload: jest.Mock;
    let hrefSetter: jest.Mock;

    beforeEach(() => {
      jest.spyOn(console, 'error').mockImplementation();
      reload = jest.fn();
      hrefSetter = jest.fn();
      const { origin, protocol, host, hostname, port, pathname, search, hash } = originalLocation;
      const stub = { origin, protocol, host, hostname, port, pathname, search, hash, reload };
      Object.defineProperty(stub, 'href', { get: () => originalLocation.href, set: hrefSetter });
      Object.defineProperty(window, 'location', { configurable: true, value: stub });
      getPluginSettingsMock.mockImplementation(async (id) => {
        if (id === pluginId) {
          return getMockPlugin({ id: pluginId, type: PluginType.app, enabled: true });
        }
        throw new Error('Unknown Plugin', { cause: { status: 404, data: {} } });
      });
    });

    afterEach(() => {
      Object.defineProperty(window, 'location', { configurable: true, value: originalLocation });
    });

    it('shows the message and does not reload when a chunk fails while the plugin renders', async () => {
      importAppPluginMock.mockResolvedValue(appWithRoot(ChunkFailingRoot));

      renderUnderRouter('', pluginId);

      expect(await screen.findByText('Unable to load the plugin files')).toBeVisible();
      expect(screen.getByText('Unable to load the plugin files').closest('[data-page-card]')).toBeInTheDocument();
      expect(screen.queryByText('Plugin failed to load')).not.toBeInTheDocument();
      expect(reload).not.toHaveBeenCalled();
      expect(hrefSetter).not.toHaveBeenCalled();
      expect(importAppPluginMock).toHaveBeenCalledTimes(1);
    });

    it.each([
      { name: 'module.js gives a 404', cause: systemJSError(7, `404 Not Found, loading ${moduleUrl}`) },
      { name: 'the module.js script tag fails', cause: systemJSError(3, `Error loading ${moduleUrl}`) },
      {
        name: 'module.js is not JavaScript',
        cause: systemJSError(4, `Unknown Content-Type "text/html", loading ${moduleUrl}`),
      },
      {
        name: 'the integrity check fails',
        cause: createPluginFileFetchError(moduleUrl, new TypeError('Failed to fetch')),
      },
      { name: 'a chunk fails in module.js', cause: { name: 'ChunkLoadError', message: 'Loading chunk 1 failed.' } },
    ])('shows the message and does not reload when $name', async ({ cause }) => {
      importAppPluginMock.mockRejectedValue(importError(cause));

      renderUnderRouter('', pluginId);

      expect(await screen.findByText('Unable to load the plugin files')).toBeVisible();
      expect(screen.getByText('Unable to load the plugin files').closest('[data-page-card]')).toBeInTheDocument();
      expect(screen.queryByText('App not found')).not.toBeInTheDocument();
      expect(reload).not.toHaveBeenCalled();
      expect(hrefSetter).not.toHaveBeenCalled();
    });

    it('reloads the page when the user clicks the reload button', async () => {
      importAppPluginMock.mockRejectedValue(importError(systemJSError(7, `404 Not Found, loading ${moduleUrl}`)));

      renderUnderRouter('', pluginId);
      await userEvent.click(await screen.findByRole('button', { name: 'Reload page' }));

      expect(reload).toHaveBeenCalledTimes(1);
    });

    it('keeps the current error for an error in the plugin code while it renders', async () => {
      const FailingRoot = () => {
        throw new TypeError("Cannot read properties of undefined (reading 'x')");
      };
      importAppPluginMock.mockResolvedValue(appWithRoot(FailingRoot));

      renderUnderRouter('', pluginId);

      expect(await screen.findByText('Plugin failed to load')).toBeVisible();
      expect(screen.queryByText('Unable to load the plugin files')).not.toBeInTheDocument();
    });

    it('keeps the current error for an error in the plugin code while module.js runs', async () => {
      importAppPluginMock.mockRejectedValue(
        importError(new TypeError("Cannot read properties of undefined (reading 'x')"))
      );

      renderUnderRouter('', pluginId);

      expect(await screen.findByText('App not found')).toBeVisible();
      expect(screen.queryByText('Unable to load the plugin files')).not.toBeInTheDocument();
    });

    const renderWithAppLink = () => {
      const registries = {
        addedComponentsRegistry: new AddedComponentsRegistry([]),
        exposedComponentsRegistry: new ExposedComponentsRegistry([]),
        addedLinksRegistry: new AddedLinksRegistry([]),
        addedFunctionsRegistry: new AddedFunctionsRegistry([]),
      };
      render(
        <ExtensionRegistriesProvider registries={registries}>
          <Routes>
            <Route path="/a/:pluginId/*" element={<AppRootPage />} />
          </Routes>
          <Link to="/a/other-app">Other app</Link>
        </ExtensionRegistriesProvider>,
        { historyOptions: { initialEntries: [`/a/${pluginId}`] } }
      );
    };

    it('shows the error of the next app after the message of the previous app', async () => {
      importAppPluginMock.mockRejectedValue(importError(systemJSError(7, `404 Not Found, loading ${moduleUrl}`)));
      renderWithAppLink();
      expect(await screen.findByText('Unable to load the plugin files')).toBeVisible();

      await act(async () => {
        screen.getByRole('link', { name: 'Other app' }).click();
      });

      expect(await screen.findByText('App not found')).toBeVisible();
      expect(screen.queryByText('Unable to load the plugin files')).not.toBeInTheDocument();
      expect(reload).not.toHaveBeenCalled();
      expect(hrefSetter).not.toHaveBeenCalled();
    });

    it('shows the loader, not the previous message, while the next app loads', async () => {
      getPluginSettingsMock.mockImplementation(async (id) =>
        getMockPlugin({ id, type: PluginType.app, enabled: true })
      );
      importAppPluginMock.mockImplementation((meta) =>
        meta.id === pluginId
          ? Promise.reject(importError(systemJSError(3, `Error loading ${moduleUrl}`)))
          : new Promise(() => {})
      );
      renderWithAppLink();
      expect(await screen.findByText('Unable to load the plugin files')).toBeVisible();

      await act(async () => {
        screen.getByRole('link', { name: 'Other app' }).click();
      });

      expect(await screen.findByRole('status', { name: 'Loading' })).toBeInTheDocument();
      expect(screen.queryByText('Unable to load the plugin files')).not.toBeInTheDocument();
      expect(screen.queryByText('App not found')).not.toBeInTheDocument();
    });

    it('shows the failed chunk URL under the error details', async () => {
      const ChunkFailingWithUrl = () => {
        const chunkUrl = `http://localhost/public/plugins/${pluginId}/7053.js`;
        throw Object.assign(new Error('Loading chunk 7053 failed.\n(error: integrity)'), {
          name: 'ChunkLoadError',
          request: chunkUrl,
        });
      };
      importAppPluginMock.mockResolvedValue(appWithRoot(ChunkFailingWithUrl));

      renderUnderRouter('', pluginId);
      await userEvent.click(await screen.findByRole('button', { name: 'Error details' }));

      expect(screen.getByText(/Loading chunk 7053 failed\./)).toHaveTextContent(
        `Loading chunk 7053 failed. (error: integrity) http://localhost/public/plugins/${pluginId}/7053.js`
      );
    });
  });

  describe('When accessing using different roles', () => {
    beforeEach(() => {
      const pluginMetaWithIncludes = getMockPlugin({
        id: 'my-awesome-plugin',
        type: PluginType.app,
        enabled: true,
        includes: [
          {
            type: PluginIncludeType.page,
            name: 'Awesome page 1',
            path: '/a/my-awesome-plugin/viewer-page',
            role: 'Viewer',
          },
          {
            type: PluginIncludeType.page,
            name: 'Awesome page 2',
            path: '/a/my-awesome-plugin/editor-page',
            role: 'Editor',
          },
          {
            type: PluginIncludeType.page,
            name: 'Awesome page 2',
            path: '/a/my-awesome-plugin/admin-page',
            role: 'Admin',
          },
          {
            type: PluginIncludeType.page,
            name: 'Awesome page with mistake',
            path: '/a/my-awesome-plugin/mistake-page',
            role: 'NotExistingRole',
          },
          {
            type: PluginIncludeType.page,
            name: 'Awesome page 2',
            path: '/a/my-awesome-plugin/page-without-role',
          },
          {
            type: PluginIncludeType.page,
            name: 'Awesome page 3',
            path: '/a/my-awesome-plugin/page-with-action-no-role',
            action: 'grafana-awesomeapp.user-settings:read',
          },
          {
            type: PluginIncludeType.page,
            name: 'Awesome page 4',
            path: '/a/my-awesome-plugin/page-with-action-and-role',
            role: 'Viewer',
            action: 'grafana-awesomeapp.user-settings:read',
          },
        ],
      });

      refetchPluginSettingsMock.mockResolvedValue(pluginMetaWithIncludes);

      const plugin = new AppPlugin();
      plugin.meta = pluginMetaWithIncludes;
      plugin.root = RootComponent;

      importAppPluginMock.mockResolvedValue(plugin);
    });

    it('an User should not be able to see page with not existing role', async () => {
      contextSrv.user.orgRole = OrgRole.Editor;

      renderUnderRouter('mistake-page');
      expect(await screen.findByText('Access denied')).toBeVisible();
    });

    describe('Plugin page access control', () => {
      beforeEach(() => {
        // Reset context and permissions before each test
        contextSrv.user.orgRole = OrgRole.None;
        contextSrv.user.permissions = {};
        contextSrv.isEditor = false;
        contextSrv.isGrafanaAdmin = false;
      });

      it('should allow access to plugin entry page by default', async () => {
        renderUnderRouter('');
        expect(await screen.findByText('my great component')).toBeVisible();
      });

      it('should deny access to page with action but no role when user has no permissions', async () => {
        renderUnderRouter('page-with-action-no-role');
        expect(await screen.findByText('Access denied')).toBeVisible();
      });

      it('should deny access to page with action and role when user has no permissions', async () => {
        renderUnderRouter('page-with-action-and-role');
        expect(await screen.findByText('Access denied')).toBeVisible();
      });

      it('should allow access to page without roles', async () => {
        renderUnderRouter('page-without-role');
        expect(await screen.findByText('my great component')).toBeVisible();
      });

      it('should deny access to viewer page when user has no permissions', async () => {
        renderUnderRouter('viewer-page');
        expect(await screen.findByText('Access denied')).toBeVisible();
      });

      describe('with user permissions', () => {
        beforeEach(() => {
          contextSrv.user.permissions = {
            'grafana-awesomeapp.user-settings:read': true,
          };
        });

        it('should allow access to page with action but no role when user has permissions', async () => {
          renderUnderRouter('page-with-action-no-role');
          expect(await screen.findByText('my great component')).toBeVisible();
        });

        it('should allow access to page with action and role when user has permissions', async () => {
          renderUnderRouter('page-with-action-and-role');
          expect(await screen.findByText('my great component')).toBeVisible();
        });
      });
      describe('Viewer role access', () => {
        beforeEach(() => {
          contextSrv.user.orgRole = OrgRole.Viewer;
        });

        it('should allow access to plugin entry page', async () => {
          renderUnderRouter('');
          expect(await screen.findByText('my great component')).toBeVisible();
        });

        it('should deny access to page with action but no role', async () => {
          renderUnderRouter('page-with-action-no-role');
          expect(await screen.findByText('Access denied')).toBeVisible();
        });

        it('should deny access to page with action and role', async () => {
          renderUnderRouter('page-with-action-and-role');
          expect(await screen.findByText('Access denied')).toBeVisible();
        });

        it('should allow access to page without roles', async () => {
          renderUnderRouter('page-without-role');
          expect(await screen.findByText('my great component')).toBeVisible();
        });

        it('should allow access to viewer page', async () => {
          renderUnderRouter('viewer-page');
          expect(await screen.findByText('my great component')).toBeVisible();
        });

        it('should deny access to editor page', async () => {
          renderUnderRouter('editor-page');
          expect(await screen.findByText('Access denied')).toBeVisible();
        });

        it('should deny access to admin page', async () => {
          renderUnderRouter('admin-page');
          expect(await screen.findByText('Access denied')).toBeVisible();
        });
      });
      describe('Editor role access', () => {
        beforeEach(() => {
          contextSrv.user.orgRole = OrgRole.Editor;
          contextSrv.isEditor = true;
        });

        describe('without permissions', () => {
          it('should deny access to pages with actions', async () => {
            renderUnderRouter('page-with-action-no-role');
            expect(await screen.findByText('Access denied')).toBeVisible();

            renderUnderRouter('page-with-action-and-role');
            expect(await screen.findByText('Access denied')).toBeVisible();
          });

          it('should allow access to basic pages', async () => {
            renderUnderRouter('');
            expect(await screen.findByText('my great component')).toBeVisible();

            renderUnderRouter('page-without-role');
            expect(await screen.findByText('my great component')).toBeVisible();
          });

          it('should allow access to viewer and editor pages', async () => {
            renderUnderRouter('viewer-page');
            expect(await screen.findByText('my great component')).toBeVisible();

            renderUnderRouter('editor-page');
            expect(await screen.findByText('my great component')).toBeVisible();
          });

          it('should deny access to admin page', async () => {
            renderUnderRouter('admin-page');
            expect(await screen.findByText('Access denied')).toBeVisible();
          });
        });

        describe('with permissions', () => {
          beforeEach(() => {
            contextSrv.user.permissions = {
              'grafana-awesomeapp.user-settings:read': true,
            };
          });

          it('should allow access to pages with actions', async () => {
            renderUnderRouter('page-with-action-no-role');
            expect(await screen.findByText('my great component')).toBeVisible();

            renderUnderRouter('page-with-action-and-role');
            expect(await screen.findByText('my great component')).toBeVisible();
          });
        });
      });

      describe('Admin role access', () => {
        beforeEach(() => {
          contextSrv.user.orgRole = OrgRole.Admin;
        });

        describe('without permissions', () => {
          it('should deny access to pages with actions', async () => {
            renderUnderRouter('page-with-action-no-role');
            expect(await screen.findByText('Access denied')).toBeVisible();

            renderUnderRouter('page-with-action-and-role');
            expect(await screen.findByText('Access denied')).toBeVisible();
          });

          it('should allow access to plugin entry page', async () => {
            renderUnderRouter('');
            expect(await screen.findByText('my great component')).toBeVisible();
          });

          it('should allow access to page without role', async () => {
            renderUnderRouter('page-without-role');
            expect(await screen.findByText('my great component')).toBeVisible();
          });

          it('should allow access to viewer page', async () => {
            renderUnderRouter('viewer-page');
            expect(await screen.findByText('my great component')).toBeVisible();
          });

          it('should allow access to editor page', async () => {
            renderUnderRouter('editor-page');
            expect(await screen.findByText('my great component')).toBeVisible();
          });

          it('should allow access to admin page', async () => {
            renderUnderRouter('admin-page');
            expect(await screen.findByText('my great component')).toBeVisible();
          });
        });
      });

      describe('Grafana Admin access', () => {
        beforeEach(() => {
          contextSrv.isGrafanaAdmin = true;
        });

        it('should deny access to pages with actions', async () => {
          renderUnderRouter('page-with-action-no-role');
          expect(await screen.findByText('Access denied')).toBeVisible();

          renderUnderRouter('page-with-action-and-role');
          expect(await screen.findByText('Access denied')).toBeVisible();
        });

        it('should allow access to plugin entry page', async () => {
          renderUnderRouter('');
          expect(await screen.findByText('my great component')).toBeVisible();
        });

        it('should allow access to page without role', async () => {
          renderUnderRouter('page-without-role');
          expect(await screen.findByText('my great component')).toBeVisible();
        });

        it('should allow access to viewer page', async () => {
          renderUnderRouter('viewer-page');
          expect(await screen.findByText('my great component')).toBeVisible();
        });

        it('should allow access to editor page', async () => {
          renderUnderRouter('editor-page');
          expect(await screen.findByText('my great component')).toBeVisible();
        });

        it('should allow access to admin page', async () => {
          renderUnderRouter('admin-page');
          expect(await screen.findByText('my great component')).toBeVisible();
        });
      });
    });
  });
});
