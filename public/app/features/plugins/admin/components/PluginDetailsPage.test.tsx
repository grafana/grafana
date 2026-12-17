import { act } from '@testing-library/react';
import { render, screen, waitFor } from 'test/test-utils';

import { PluginSignatureStatus, PluginSignatureType, PluginType } from '@grafana/data';
import { type BackendSrv, getBackendSrv, setBackendSrv } from '@grafana/runtime';
import { FlagKeys } from '@grafana/runtime/internal';
import { setTestFlags } from '@grafana/test-utils/unstable';
import { interceptLinkClicks } from 'app/core/navigation/patch/interceptLinkClicks';

import { captureReportedEvents } from '../mocks/reportedEvents';
import { type CatalogPlugin } from '../types';

import { PluginDetailsPage } from './PluginDetailsPage';
import { takePendingDocsSource } from './PluginDocs/tracking';

const plugin: CatalogPlugin = {
  description: 'Test plugin description',
  downloads: 1000,
  hasUpdate: false,
  id: 'test-plugin',
  info: {
    logos: {
      small: 'small-logo-url',
      large: 'large-logo-url',
    },
    keywords: ['test', 'plugin'],
  },
  isDev: false,
  isCore: false,
  isEnterprise: false,
  isInstalled: true,
  isDisabled: false,
  isDeprecated: false,
  isPreinstalled: { found: false, withVersion: false },
  isPublished: true,
  name: 'Test Plugin',
  orgName: 'Test Org',
  signature: PluginSignatureStatus.valid,
  signatureType: PluginSignatureType.grafana,
  signatureOrg: 'Test Signature Org',
  popularity: 4,
  publishedAt: '2023-01-01',
  type: PluginType.app,
  updatedAt: '2023-12-01',
  installedVersion: '1.0.0',
  details: {
    readme: 'Test readme',
    versions: [
      {
        version: '1.0.0',
        createdAt: '2023-01-01',
        isCompatible: true,
        grafanaDependency: '>=9.0.0',
        angularDetected: false,
      },
    ],
    links: [
      {
        name: 'Website',
        url: 'https://test-plugin.com',
      },
    ],
    grafanaDependency: '>=9.0.0',
    statusContext: 'stable',
    changelog: 'Test changelog',
  },
  angularDetected: false,
  isFullyInstalled: true,
  accessControl: {},
  insights: { id: 1, name: 'test-plugin', version: '1.0.0', insights: [] },
  managed: {
    enabled: false,
    strategy: undefined,
  },
};

jest.mock('../state/hooks', () => ({
  useGetSingle: jest.fn(),
  useGetPluginInsights: jest.fn(),
  useFetchStatus: jest.fn().mockReturnValue({ isLoading: false }),
  useFetchDetailsStatus: jest.fn().mockReturnValue({ isLoading: false }),
  useIsRemotePluginsAvailable: () => false,
  useInstallStatus: () => ({ error: null, isInstalling: false }),
  useUninstallStatus: () => ({ error: null, isUninstalling: false }),
  useInstall: () => jest.fn(),
  useUninstall: () => jest.fn(),
  useUnsetInstall: () => jest.fn(),
  useFetchDetailsLazy: () => jest.fn(),
}));

jest.mock('../hooks/usePluginConfig', () => ({
  usePluginConfig: jest.fn().mockReturnValue({ value: {}, loading: false }),
}));

const mockUseGetSingle = jest.requireMock('../state/hooks').useGetSingle;
const mockUsePluginConfig = jest.requireMock('../hooks/usePluginConfig').usePluginConfig;

describe('PluginDetailsPage', () => {
  beforeEach(() => {
    jest.spyOn(console, 'error').mockImplementation();
    mockUseGetSingle.mockReturnValue(plugin);
  });

  afterEach(async () => {
    jest.clearAllMocks();
    await act(async () => {
      setTestFlags({});
    });
  });

  it('should show loader on initial load when no plugin is available yet', () => {
    mockUseGetSingle.mockReturnValue(undefined);
    jest.requireMock('../state/hooks').useFetchStatus.mockReturnValueOnce({ isLoading: true });
    render(<PluginDetailsPage pluginId="test-plugin" />);
    expect(screen.getByText('Loading...')).toBeInTheDocument();
  });

  it('should keep the page mounted when re-fetching while a plugin is already loaded', () => {
    // Simulates the post-install fetchDetails refresh: useFetchDetailsStatus reports loading,
    // but useGetSingle already returns the cached plugin (with details). The page must NOT swap
    // to <Loader />, otherwise transient state in the actions slot (the "Refresh the page" notice)
    // is lost.
    jest.requireMock('../state/hooks').useFetchDetailsStatus.mockReturnValueOnce({ isLoading: true });
    render(<PluginDetailsPage pluginId="test-plugin" />);
    expect(screen.queryByText('Loading...')).not.toBeInTheDocument();
    expect(screen.getByText('Test Plugin')).toBeInTheDocument();
  });

  it('should still show loader on initial details fetch when only the plugin shell is available', () => {
    // useFetchAll populates the shell first (no `details`), then useFetchDetails kicks in. Without
    // gating on `plugin.details` the page would render mid-fetch and flash empty fallbacks in
    // Overview/Changelog/Screenshots/Versions.
    const { details, ...shellOnly } = plugin;
    mockUseGetSingle.mockReturnValue(shellOnly as CatalogPlugin);
    jest.requireMock('../state/hooks').useFetchDetailsStatus.mockReturnValueOnce({ isLoading: true });
    render(<PluginDetailsPage pluginId="test-plugin" />);
    expect(screen.getByText('Loading...')).toBeInTheDocument();
  });

  it('should show not found component when plugin doesnt exist', () => {
    mockUseGetSingle.mockReturnValue(undefined);
    render(<PluginDetailsPage pluginId="not-exist" />);
    expect(screen.getByText('Plugin not found')).toBeInTheDocument();
  });

  it('should show right panel when screen is wide', () => {
    window.matchMedia = jest.fn().mockImplementation((query) => ({
      matches: query !== '(max-width: 600px)',
      media: query,
      onchange: null,
      addEventListener: jest.fn(),
      removeEventListener: jest.fn(),
      dispatchEvent: jest.fn(),
    }));

    render(<PluginDetailsPage pluginId="test-plugin" />);
    expect(screen.getByTestId('plugin-details-panel')).toBeInTheDocument();
  });

  describe('documentation page', () => {
    beforeEach(() => {
      window.matchMedia = jest.fn().mockImplementation((query) => ({
        matches: query !== '(max-width: 600px)',
        media: query,
        onchange: null,
        addEventListener: jest.fn(),
        removeEventListener: jest.fn(),
        dispatchEvent: jest.fn(),
      }));
    });

    it('should show only the docs nav in the right column on the documentation page', async () => {
      const originalBackendSrv = getBackendSrv();
      const manifest = { title: 'Docs', version: '1', pages: [{ title: 'Overview', slug: 'index', file: 'index.md' }] };
      setBackendSrv({ get: jest.fn().mockResolvedValue({ manifest }) } as unknown as BackendSrv);
      setTestFlags({ [FlagKeys.GrafanaPluginCatalogDocs]: true });
      mockUseGetSingle.mockReturnValue({
        ...plugin,
        details: { ...plugin.details!, versions: [{ ...plugin.details!.versions![0], hasDocumentation: true }] },
      });

      render(<PluginDetailsPage pluginId="test-plugin" />, {
        historyOptions: { initialEntries: ['/?page=documentation'] },
      });

      expect(await screen.findByRole('navigation', { name: 'Documentation' })).toBeInTheDocument();
      expect(screen.queryByTestId('plugin-details-panel')).not.toBeInTheDocument();
      setBackendSrv(originalBackendSrv);
    });

    it('should render the documentation body instead of the not found fallback', async () => {
      setTestFlags({ [FlagKeys.GrafanaPluginCatalogDocs]: true });
      mockUseGetSingle.mockReturnValue({
        ...plugin,
        details: { ...plugin.details!, versions: [{ ...plugin.details!.versions![0], hasDocumentation: true }] },
      });

      render(<PluginDetailsPage pluginId="test-plugin" />, {
        historyOptions: { initialEntries: ['/?page=documentation'] },
      });

      expect(await screen.findByRole('tab', { name: 'Documentation', selected: true })).toBeInTheDocument();
      expect(screen.queryByText('Page not found.')).not.toBeInTheDocument();
    });

    it('should link to the documentation tab from the right panel on other tabs', () => {
      setTestFlags({ [FlagKeys.GrafanaPluginCatalogDocs]: true });
      mockUseGetSingle.mockReturnValue({
        ...plugin,
        details: { ...plugin.details!, versions: [{ ...plugin.details!.versions![0], hasDocumentation: true }] },
      });

      render(<PluginDetailsPage pluginId="test-plugin" />);

      expect(screen.getByTestId('plugin-details-docs-tab-link')).toHaveAttribute(
        'href',
        expect.stringMatching(/\?page=documentation$/)
      );
    });

    it('should not link to the documentation tab when the plugin has no docs', () => {
      setTestFlags({ [FlagKeys.GrafanaPluginCatalogDocs]: true });

      render(<PluginDetailsPage pluginId="test-plugin" />);

      expect(screen.queryByTestId('plugin-details-docs-tab-link')).not.toBeInTheDocument();
    });

    it('should render the newer version alert when only a newer version has documentation', async () => {
      setTestFlags({ [FlagKeys.GrafanaPluginCatalogDocs]: true });
      mockUseGetSingle.mockReturnValue({
        ...plugin,
        details: {
          ...plugin.details!,
          versions: [
            { ...plugin.details!.versions![0], version: '1.1.0', hasDocumentation: true },
            plugin.details!.versions![0],
          ],
        },
      });

      render(<PluginDetailsPage pluginId="test-plugin" />, {
        historyOptions: { initialEntries: ['/?page=documentation'] },
      });

      expect(await screen.findByText('Documentation is available for a newer version of this plugin')).toBeVisible();
      expect(screen.getByTestId('plugin-details-panel')).toBeInTheDocument();
      expect(screen.getByRole('link', { name: /View the documentation on grafana.com/ })).toHaveAttribute(
        'href',
        'https://grafana.com/grafana/plugins/test-plugin/'
      );
      expect(screen.queryByText('Page not found.')).not.toBeInTheDocument();
    });

    it('should not label the docs version as installed when the installed version is unknown', async () => {
      const originalBackendSrv = getBackendSrv();
      const manifest = { title: 'Docs', version: '1', pages: [{ title: 'Overview', slug: 'index', file: 'index.md' }] };
      setBackendSrv({ get: jest.fn().mockResolvedValue({ manifest }) } as unknown as BackendSrv);
      setTestFlags({ [FlagKeys.GrafanaPluginCatalogDocs]: true });
      mockUseGetSingle.mockReturnValue({
        ...plugin,
        installedVersion: undefined,
        details: { ...plugin.details!, versions: [{ ...plugin.details!.versions![0], hasDocumentation: true }] },
      });

      render(<PluginDetailsPage pluginId="test-plugin" />, {
        historyOptions: { initialEntries: ['/?page=documentation'] },
      });

      expect(await screen.findByRole('navigation', { name: 'Documentation' })).toBeInTheDocument();
      expect(screen.queryByText('Version 1.0.0')).not.toBeInTheDocument();
      setBackendSrv(originalBackendSrv);
    });

    it('should render the right panel on the overview page', () => {
      render(<PluginDetailsPage pluginId="test-plugin" />);

      expect(screen.getByTestId('plugin-details-panel')).toBeInTheDocument();
    });

    describe('tracking', () => {
      const originalBackendSrv = getBackendSrv();
      const docsPlugin: CatalogPlugin = {
        ...plugin,
        details: { ...plugin.details!, versions: [{ ...plugin.details!.versions![0], hasDocumentation: true }] },
      };
      const manifest = {
        version: '1',
        pages: [{ title: 'Overview', slug: 'index', file: 'index.md', content: 'Hello docs' }],
      };
      const TAB_AVAILABLE = 'grafana_plugins_catalog_docs_tab_available';
      const PAGE_VIEWED = 'grafana_plugins_catalog_docs_page_viewed';
      const baseProperties = {
        schema_version: 1,
        plugin_id: 'test-plugin',
        plugin_type: 'app',
        version: '1.0.0',
        installed: true,
      };
      let reported: ReturnType<typeof captureReportedEvents>;

      beforeEach(() => {
        reported = captureReportedEvents();
        setBackendSrv({ get: jest.fn().mockResolvedValue({ cdnDocsBaseUrl: '', manifest }) } as unknown as BackendSrv);
        setTestFlags({ [FlagKeys.GrafanaPluginCatalogDocs]: true });
        mockUseGetSingle.mockReturnValue(docsPlugin);
        takePendingDocsSource();
        // the tabs are plain anchors that the app routes through this global listener
        document.addEventListener('click', interceptLinkClicks);
      });

      afterEach(() => {
        document.removeEventListener('click', interceptLinkClicks);
      });

      afterAll(() => {
        setBackendSrv(originalBackendSrv);
      });

      it('reports docs_tab_available once per visit and not again when switching tabs', async () => {
        const { user } = render(<PluginDetailsPage pluginId="test-plugin" />);

        await screen.findByRole('tab', { name: 'Documentation' });
        await user.click(screen.getByRole('tab', { name: 'Documentation' }));
        await screen.findByText('Hello docs');
        await user.click(screen.getByRole('tab', { name: 'Overview' }));
        await user.click(screen.getByRole('tab', { name: 'Documentation' }));

        expect(reported(TAB_AVAILABLE)).toEqual([
          { name: TAB_AVAILABLE, properties: { ...baseProperties, active_tab: 'overview', kind: 'docs' } },
        ]);
      });

      it('reports docs_tab_available with the active tab when the visit starts on another tab', async () => {
        render(<PluginDetailsPage pluginId="test-plugin" />, {
          historyOptions: { initialEntries: ['/?page=changelog'] },
        });

        await screen.findByRole('tab', { name: 'Documentation' });

        expect(reported(TAB_AVAILABLE)).toEqual([
          { name: TAB_AVAILABLE, properties: { ...baseProperties, active_tab: 'changelog', kind: 'docs' } },
        ]);
      });

      it('reports docs_tab_available on the documentation tab', async () => {
        render(<PluginDetailsPage pluginId="test-plugin" />, {
          historyOptions: { initialEntries: ['/?page=documentation'] },
        });

        await screen.findByText('Hello docs');

        expect(reported(TAB_AVAILABLE)).toEqual([
          { name: TAB_AVAILABLE, properties: { ...baseProperties, active_tab: 'documentation', kind: 'docs' } },
        ]);
      });

      it('reports docs_tab_available with the newer version and kind newer_only', async () => {
        mockUseGetSingle.mockReturnValue({
          ...plugin,
          details: {
            ...plugin.details!,
            versions: [
              { ...plugin.details!.versions![0], version: '1.1.0', hasDocumentation: true },
              plugin.details!.versions![0],
            ],
          },
        });
        render(<PluginDetailsPage pluginId="test-plugin" />);

        await screen.findByRole('tab', { name: 'Documentation' });

        expect(reported(TAB_AVAILABLE)).toEqual([
          {
            name: TAB_AVAILABLE,
            properties: { ...baseProperties, version: '1.1.0', active_tab: 'overview', kind: 'newer_only' },
          },
        ]);
      });

      it('reports docs_tab_available again when returning to a plugin after one without docs', async () => {
        const otherPlugin = { ...plugin, id: 'other-plugin' };
        const { rerender } = render(<PluginDetailsPage pluginId="test-plugin" />);
        await screen.findByRole('tab', { name: 'Documentation' });

        mockUseGetSingle.mockReturnValue(otherPlugin);
        rerender(<PluginDetailsPage pluginId="other-plugin" />);
        await waitFor(() => expect(screen.queryByRole('tab', { name: 'Documentation' })).not.toBeInTheDocument());

        mockUseGetSingle.mockReturnValue(docsPlugin);
        rerender(<PluginDetailsPage pluginId="test-plugin" />);
        await screen.findByRole('tab', { name: 'Documentation' });

        expect(reported(TAB_AVAILABLE)).toHaveLength(2);
      });

      it('does not report docs_tab_available when there is no Documentation tab', async () => {
        mockUseGetSingle.mockReturnValue(plugin);
        render(<PluginDetailsPage pluginId="test-plugin" />);

        await screen.findByRole('tab', { name: 'Overview' });
        expect(reported(TAB_AVAILABLE)).toHaveLength(0);
      });

      it('does not report docs_tab_available when the feature toggle is off', async () => {
        setTestFlags({});
        render(<PluginDetailsPage pluginId="test-plugin" />);

        await screen.findByRole('tab', { name: 'Overview' });
        expect(reported(TAB_AVAILABLE)).toHaveLength(0);
      });

      it('reports source tab for the landing page after a click on the Documentation tab', async () => {
        const { user } = render(<PluginDetailsPage pluginId="test-plugin" />);

        await user.click(await screen.findByRole('tab', { name: 'Documentation' }));
        await screen.findByText('Hello docs');

        expect(reported(PAGE_VIEWED)).toEqual([
          { name: PAGE_VIEWED, properties: { ...baseProperties, doc: 'index', source: 'tab' } },
        ]);
      });

      it('reports source url for the landing page after a full load', async () => {
        render(<PluginDetailsPage pluginId="test-plugin" />, {
          historyOptions: { initialEntries: ['/?page=documentation'] },
        });
        await screen.findByText('Hello docs');

        expect(reported(PAGE_VIEWED)).toEqual([
          { name: PAGE_VIEWED, properties: { ...baseProperties, doc: 'index', source: 'url' } },
        ]);
      });
    });
  });

  it('should show "Plugin details" tab when screen is narrow', () => {
    window.matchMedia = jest.fn().mockImplementation((query) => ({
      matches: query === '(max-width: 600px)',
      media: query,
      onchange: null,
      addEventListener: jest.fn(),
      removeEventListener: jest.fn(),
      dispatchEvent: jest.fn(),
    }));

    render(<PluginDetailsPage pluginId="test-plugin" />);
    expect(screen.getByRole('tab', { name: 'Plugin details' })).toBeInTheDocument();
  });

  it('should show "Datasource connections" tab when plugin is type of datasource', () => {
    setTestFlags({ [FlagKeys.DatasourceConnectionsTab]: true });
    mockUseGetSingle.mockReturnValue({ ...plugin, type: PluginType.datasource });
    mockUsePluginConfig.mockReturnValue({ value: {}, loading: false });
    render(<PluginDetailsPage pluginId={plugin.id} />);
    expect(screen.getByRole('tab', { name: 'Data source connections' })).toBeVisible();
  });

  it('should not show version and changelog tabs when plugin is core', () => {
    mockUseGetSingle.mockReturnValue({ ...plugin, isCore: true });
    render(<PluginDetailsPage pluginId={plugin.id} />);
    expect(screen.queryByRole('tab', { name: 'Version history' })).not.toBeInTheDocument();
    expect(screen.queryByRole('tab', { name: 'Changelog' })).not.toBeInTheDocument();
  });

  it('should not show last version in plugin details panel when plugin is core', () => {
    window.matchMedia = jest.fn().mockImplementation((query) => ({
      matches: query !== '(max-width: 600px)',
      media: query,
      onchange: null,
      addEventListener: jest.fn(),
      removeEventListener: jest.fn(),
      dispatchEvent: jest.fn(),
    }));

    mockUseGetSingle.mockReturnValue({ ...plugin, isCore: true, latestVersion: '1.2.0' });

    render(<PluginDetailsPage pluginId={plugin.id} />);
    expect(screen.queryByText('Latest Version:')).not.toBeInTheDocument();
  });
});
