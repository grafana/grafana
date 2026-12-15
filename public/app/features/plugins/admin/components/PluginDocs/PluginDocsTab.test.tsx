import { render, screen, within } from 'test/test-utils';

import { type BackendSrv, getBackendSrv, setBackendSrv } from '@grafana/runtime';

import { PluginDocsProvider } from './PluginDocsContext';
import { PluginDocsNavBox } from './PluginDocsNav';
import { PluginDocsTab } from './PluginDocsTab';

const manifest = {
  title: 'Test docs',
  version: '1',
  pages: [
    {
      title: 'Overview',
      slug: 'index',
      file: 'index.md',
      content: '# Overview\n\nWelcome to **the plugin**.',
    },
    {
      title: 'Setup',
      slug: 'setup',
      file: 'setup.md',
      headings: [{ text: 'Install', level: 2, id: 'install' }],
      content: '## Install\n\nRun the installer.\n\nSee [the guide](./guide/intro.md).',
    },
    {
      title: 'Guide',
      slug: 'guide',
      file: '',
      children: [
        { title: 'Intro', slug: 'guide/intro', file: 'guide/intro.md', content: 'Intro body text.' },
        { title: 'Empty', slug: 'guide/empty', file: 'guide/empty.md' },
      ],
    },
  ],
};

const manifestResponse = { cdnDocsBaseUrl: 'https://cdn.example.com/docs', manifest };

const tracking = { plugin_id: 'test-plugin', plugin_type: 'panel', version: '1.0.0', installed: false };

function renderTab(doc?: string, { showNav = false, isInstalled = false } = {}) {
  const search = doc === undefined ? '' : `&docPage=${doc}`;
  return render(
    <PluginDocsProvider pluginId="test-plugin" version="1.0.0" isInstalled={isInstalled} tracking={tracking}>
      {!showNav && <PluginDocsNavBox />}
      <PluginDocsTab
        pluginId="test-plugin"
        pluginName="Test Plugin"
        kind="docs"
        version="1.0.0"
        tracking={tracking}
        showNav={showNav}
      />
    </PluginDocsProvider>,
    { historyOptions: { initialEntries: [`/plugins/test-plugin?page=documentation${search}`] } }
  );
}

describe('PluginDocsTab', () => {
  const originalBackendSrv = getBackendSrv();
  const get = jest.fn();

  beforeEach(() => {
    get.mockReset().mockResolvedValue(manifestResponse);
    setBackendSrv({ get } as unknown as BackendSrv);
  });

  afterAll(() => {
    setBackendSrv(originalBackendSrv);
  });

  it('shows an info alert linking to grafana.com when docs exist only for a newer version', () => {
    render(
      <PluginDocsTab
        pluginId="test-plugin"
        pluginName="Test Plugin"
        kind="newer-only"
        version="1.1.0"
        tracking={tracking}
      />
    );

    expect(screen.getByRole('status')).toHaveTextContent('Documentation is available for a newer version');
    const link = screen.getByRole('link', { name: /View the documentation on grafana.com/ });
    expect(link).toHaveAttribute('href', 'https://grafana.com/grafana/plugins/test-plugin/');
    expect(link).toHaveAttribute('target', '_blank');
    expect(link).toHaveAttribute('rel', 'noreferrer');
    expect(get).not.toHaveBeenCalled();
  });

  it('fetches the manifest once for both the nav and the content', async () => {
    renderTab();

    await screen.findByRole('heading', { name: 'Overview', level: 2 });
    expect(screen.getByRole('navigation', { name: 'Documentation' })).toBeInTheDocument();
    expect(get).toHaveBeenCalledTimes(1);
    expect(get).toHaveBeenCalledWith(
      '/api/gnet/plugins/test-plugin/versions/1.0.0/docs/manifest',
      undefined,
      undefined,
      expect.objectContaining({ showErrorAlert: false })
    );
  });

  it('renders the landing page when there is no doc param', async () => {
    renderTab();

    expect(await screen.findByRole('heading', { name: 'Overview', level: 2 })).toBeInTheDocument();
    expect(screen.getByText('the plugin')).toBeInTheDocument();
  });

  it('marks the current page in the nav and lists only pages', async () => {
    renderTab('setup');

    expect(await screen.findByRole('heading', { name: 'Setup', level: 2 })).toBeInTheDocument();
    expect(screen.getByRole('heading', { name: 'Install', level: 3 })).toBeInTheDocument();

    const nav = screen.getByRole('navigation', { name: 'Documentation' });
    expect(within(nav).getByRole('link', { name: 'Setup' })).toHaveAttribute('aria-current', 'page');
    expect(within(nav).getByRole('link', { name: 'Overview' })).not.toHaveAttribute('aria-current');
    expect(within(nav).getByRole('link', { name: 'Overview' })).toHaveAttribute(
      'href',
      '/plugins/test-plugin?page=documentation'
    );
    expect(within(nav).getByRole('link', { name: 'Setup' })).toHaveAttribute(
      'href',
      '/plugins/test-plugin?page=documentation&docPage=setup'
    );
    expect(within(nav).queryByRole('link', { name: 'Install' })).not.toBeInTheDocument();
  });

  it('shows the nav in the tab when asked to, for narrow screens without the details panel', async () => {
    renderTab('setup', { showNav: true });

    const nav = await screen.findByRole('navigation', { name: 'Documentation' });
    expect(within(nav).getByRole('link', { name: 'Setup' })).toHaveAttribute('aria-current', 'page');
    expect(screen.getAllByRole('navigation', { name: 'Documentation' })).toHaveLength(1);
  });

  it('hides the nav of the previous version while the next version loads', async () => {
    const { rerender } = renderTab();
    expect(await screen.findByRole('navigation', { name: 'Documentation' })).toBeInTheDocument();

    get.mockReturnValue(new Promise(() => {}));
    rerender(
      <PluginDocsProvider pluginId="test-plugin" version="1.1.0" isInstalled={false} tracking={tracking}>
        <PluginDocsNavBox />
      </PluginDocsProvider>
    );

    expect(screen.queryByRole('navigation', { name: 'Documentation' })).not.toBeInTheDocument();
  });

  it('shows the installed version under the nav heading only when the plugin is installed', async () => {
    const { unmount } = renderTab(undefined, { isInstalled: true });

    const nav = await screen.findByRole('navigation', { name: 'Documentation' });
    expect(within(nav).getByText('Version 1.0.0')).toBeInTheDocument();

    unmount();
    renderTab();

    expect(await screen.findByRole('navigation', { name: 'Documentation' })).toBeInTheDocument();
    expect(screen.queryByText('Version 1.0.0')).not.toBeInTheDocument();
  });

  it('shows a breadcrumb on a nested page that links back up the tree', async () => {
    const guide = {
      title: 'Guide',
      slug: 'guide',
      file: 'guide/index.md',
      content: 'Guide body.',
      children: [{ title: 'Intro', slug: 'guide/intro', file: 'guide/intro.md', content: 'Intro body text.' }],
    };
    get.mockResolvedValue({ ...manifestResponse, manifest: { ...manifest, pages: [manifest.pages[0], guide] } });
    renderTab('guide/intro');

    const breadcrumb = await screen.findByRole('navigation', { name: 'Documentation breadcrumb' });
    expect(within(breadcrumb).getAllByRole('listitem')).toHaveLength(2);
    expect(within(breadcrumb).getByRole('link', { name: 'Guide' })).toHaveAttribute(
      'href',
      '/plugins/test-plugin?page=documentation&docPage=guide'
    );
    expect(within(breadcrumb).getByText('Intro')).toHaveAttribute('aria-current', 'page');
  });

  it('shows no breadcrumb on a top-level page', async () => {
    renderTab('setup');

    expect(await screen.findByText('Run the installer.')).toBeInTheDocument();
    expect(screen.queryByRole('navigation', { name: 'Documentation breadcrumb' })).not.toBeInTheDocument();
  });

  it('links between doc pages inside the tab', async () => {
    renderTab('setup');

    expect(await screen.findByRole('link', { name: 'the guide' })).toHaveAttribute(
      'href',
      '/plugins/test-plugin?page=documentation&docPage=guide/intro'
    );
  });

  it('renders the first page of a category without its own file', async () => {
    renderTab('guide');

    expect(await screen.findByRole('heading', { name: 'Intro', level: 2 })).toBeInTheDocument();
    expect(screen.getByText('Intro body text.')).toBeInTheDocument();
  });

  it('shows no docs at all when the manifest has no landing page', async () => {
    get.mockResolvedValue({ ...manifestResponse, manifest: { ...manifest, pages: manifest.pages.slice(1) } });
    renderTab('setup');

    expect(await screen.findByText('No documentation is available for this version')).toBeInTheDocument();
    expect(screen.queryByText('Run the installer.')).not.toBeInTheDocument();
    expect(screen.queryByRole('navigation', { name: 'Documentation' })).not.toBeInTheDocument();
  });

  it('shows page not found for an unknown page and links to the landing page', async () => {
    renderTab('does-not-exist');

    expect(await screen.findByText('Page not found')).toBeInTheDocument();
    expect(screen.getByRole('link', { name: 'Go to the documentation home' })).toHaveAttribute(
      'href',
      '/plugins/test-plugin?page=documentation'
    );
    expect(screen.getByRole('navigation', { name: 'Documentation' })).toBeInTheDocument();
  });

  it('shows page not found for a page without content', async () => {
    renderTab('guide/empty');

    expect(await screen.findByText('Page not found')).toBeInTheDocument();
  });

  it('shows an alert linking to grafana.com when the manifest schema is newer', async () => {
    get.mockResolvedValue({ ...manifestResponse, manifest: { ...manifest, version: '2' } });
    renderTab();

    expect(await screen.findByText(/needs a newer version of Grafana/)).toBeInTheDocument();
    expect(screen.getByRole('link', { name: /View the documentation on grafana.com/ })).toHaveAttribute(
      'href',
      'https://grafana.com/grafana/plugins/test-plugin/docs/'
    );
    expect(screen.queryByRole('navigation', { name: 'Documentation' })).not.toBeInTheDocument();
  });

  it('shows an empty state without an error when the manifest is a 404', async () => {
    get.mockRejectedValue({ status: 404, data: {} });
    renderTab();

    expect(await screen.findByText('No documentation is available for this version')).toBeInTheDocument();
    expect(screen.queryByText('Failed to load the documentation')).not.toBeInTheDocument();
  });

  it('shows an error alert with a grafana.com link when the manifest request fails', async () => {
    get.mockRejectedValue({ status: 500, data: {} });
    renderTab();

    expect(await screen.findByText('Failed to load the documentation')).toBeInTheDocument();
    expect(screen.getByRole('link', { name: /View the documentation on grafana.com/ })).toHaveAttribute(
      'href',
      'https://grafana.com/grafana/plugins/test-plugin/docs/'
    );
  });
});
