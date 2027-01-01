import { render, screen } from 'test/test-utils';

import { toDocsTree } from '@grafana/plugin-docs-parser';
import { type BackendSrv, getBackendSrv, setBackendSrv } from '@grafana/runtime';

import { type DocsEventBase } from '../../analytics/types';
import { captureReportedEvents } from '../../mocks/reportedEvents';

import { PluginDocsProvider } from './PluginDocsContext';
import { PluginDocsNavBox } from './PluginDocsNav';
import { PluginDocsTab } from './PluginDocsTab';
import { renderDocHast } from './renderDocHast';

const mockLogger = {
  logDebug: jest.fn(),
  logInfo: jest.fn(),
  logWarning: jest.fn(),
  logError: jest.fn(),
  logMeasurement: jest.fn(),
};

jest.mock('@grafana/runtime/unstable', () => ({
  ...jest.requireActual('@grafana/runtime/unstable'),
  getLogger: () => mockLogger,
}));

jest.mock('@grafana/plugin-docs-parser', () => {
  const actual = jest.requireActual('@grafana/plugin-docs-parser');
  return { ...actual, toDocsTree: jest.fn(actual.toDocsTree) };
});

jest.mock('./renderDocHast', () => {
  const actual = jest.requireActual('./renderDocHast');
  return { ...actual, renderDocHast: jest.fn(actual.renderDocHast) };
});

const manifest = {
  title: 'Test docs',
  version: '1',
  pages: [
    { title: 'Overview', slug: 'index', file: 'index.md', content: 'Welcome to the docs.' },
    { title: 'Broken', slug: 'broken', file: 'broken.md', content: '---\ntitle: [unclosed\n---\nBody' },
  ],
};
const manifestResponse = { cdnDocsBaseUrl: 'https://cdn.example.com/docs', manifest };
const tracking: DocsEventBase = { plugin_id: 'test-plugin', plugin_type: 'panel', version: '1.0.0', installed: true };
const context = { feature: 'catalog-docs', plugin_id: 'test-plugin', version: '1.0.0' };

function renderTab(doc?: string) {
  const search = doc === undefined ? '' : `&docPage=${doc}`;
  return render(
    <PluginDocsProvider pluginId="test-plugin" version="1.0.0" isInstalled tracking={tracking}>
      <PluginDocsTab pluginId="test-plugin" pluginName="Test Plugin" kind="docs" version="1.0.0" tracking={tracking} />
    </PluginDocsProvider>,
    { historyOptions: { initialEntries: [`/plugins/test-plugin?page=documentation${search}`] } }
  );
}

describe('docs monitoring', () => {
  const originalBackendSrv = getBackendSrv();
  const get = jest.fn();
  let reported: ReturnType<typeof captureReportedEvents>;

  beforeEach(() => {
    jest.clearAllMocks();
    jest.mocked(renderDocHast).mockImplementation(jest.requireActual('./renderDocHast').renderDocHast);
    jest.mocked(toDocsTree).mockImplementation(jest.requireActual('@grafana/plugin-docs-parser').toDocsTree);
    reported = captureReportedEvents();
    get.mockReset().mockResolvedValue(manifestResponse);
    setBackendSrv({ get } as unknown as BackendSrv);
  });

  afterAll(() => {
    setBackendSrv(originalBackendSrv);
  });

  it('logs nothing when a page renders', async () => {
    renderTab();

    expect(await screen.findByText('Welcome to the docs.')).toBeInTheDocument();
    expect(mockLogger.logError).not.toHaveBeenCalled();
    expect(mockLogger.logWarning).not.toHaveBeenCalled();
  });

  it('logs an error with the status when the manifest request fails', async () => {
    get.mockRejectedValue({ status: 500, data: {} });
    renderTab();

    await screen.findByText('Failed to load the documentation');
    expect(mockLogger.logError).toHaveBeenCalledTimes(1);
    expect(mockLogger.logError).toHaveBeenCalledWith(
      new Error('Failed to load the docs manifest (status 500)'),
      context
    );
  });

  it('logs a warning when a version with documentation has no manifest', async () => {
    get.mockRejectedValue({ status: 404, data: {} });
    renderTab();

    await screen.findByText('No documentation is available for this version');
    expect(mockLogger.logWarning).toHaveBeenCalledWith('No docs manifest for a version with documentation', context);
  });

  it('logs a warning when the manifest has no landing page', async () => {
    get.mockResolvedValue({ ...manifestResponse, manifest: { ...manifest, pages: manifest.pages.slice(1) } });
    renderTab();

    await screen.findByText('No documentation is available for this version');
    expect(mockLogger.logWarning).toHaveBeenCalledWith('Docs manifest has no landing page', context);
  });

  it('logs a warning with the schema version when the manifest schema is unsupported', async () => {
    get.mockResolvedValue({ ...manifestResponse, manifest: { ...manifest, version: '2' } });
    renderTab();

    await screen.findByText(/needs a newer version of Grafana/);
    expect(mockLogger.logWarning).toHaveBeenCalledWith('Unsupported docs manifest schema', {
      ...context,
      schema_version: '2',
    });
  });

  it('logs an error with the page when a page fails to parse', async () => {
    renderTab('broken');

    await screen.findByText('Failed to load the documentation');
    expect(mockLogger.logError).toHaveBeenCalledTimes(1);
    expect(mockLogger.logError).toHaveBeenCalledWith(expect.any(Error), { ...context, doc: 'broken' });
  });

  it('contains a render crash to the tab, logs it and reports load_error', async () => {
    jest.spyOn(console, 'error').mockImplementation();
    // react retries a failed render once, so a one-off throw would recover before the boundary sees it
    jest.mocked(renderDocHast).mockImplementation(() => {
      throw new Error('render crash');
    });
    renderTab();

    expect(await screen.findByText('Failed to load the documentation')).toBeInTheDocument();
    expect(mockLogger.logError).toHaveBeenCalledWith(new Error('render crash'), { ...context, doc: 'index' });
    expect(reported()).toEqual([
      {
        name: 'grafana_plugins_catalog_docs_state_shown',
        properties: { schema_version: 1, ...tracking, state: 'load_error' },
      },
    ]);
  });

  it('hides the nav on a render crash, logs it and keeps the page', async () => {
    jest.spyOn(console, 'error').mockImplementation();
    jest.mocked(toDocsTree).mockImplementation(() => {
      throw new Error('nav crash');
    });
    render(
      <PluginDocsProvider pluginId="test-plugin" version="1.0.0" isInstalled tracking={tracking}>
        <PluginDocsNavBox />
        <PluginDocsTab
          pluginId="test-plugin"
          pluginName="Test Plugin"
          kind="docs"
          version="1.0.0"
          tracking={tracking}
        />
      </PluginDocsProvider>,
      { historyOptions: { initialEntries: ['/plugins/test-plugin?page=documentation'] } }
    );

    expect(await screen.findByText('Welcome to the docs.')).toBeInTheDocument();
    expect(screen.queryByRole('navigation')).not.toBeInTheDocument();
    expect(mockLogger.logError).toHaveBeenCalledWith(new Error('nav crash'), context);
  });
});
