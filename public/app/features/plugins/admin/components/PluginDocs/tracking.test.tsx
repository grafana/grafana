import { act, fireEvent } from '@testing-library/react';
import { StrictMode } from 'react';
import { render, screen, waitFor, within } from 'test/test-utils';

import { PluginType } from '@grafana/data';
import { type BackendSrv, getBackendSrv, locationService, setBackendSrv } from '@grafana/runtime';

import { type DocsEventBase } from '../../analytics/types';
import { captureReportedEvents } from '../../mocks/reportedEvents';
import { type CatalogPlugin } from '../../types';

import { PluginDocsProvider } from './PluginDocsContext';
import { PluginDocsNavBox } from './PluginDocsNav';
import { PluginDocsTab } from './PluginDocsTab';
import { getDocsEventBase, setPendingDocsSource, takePendingDocsSource } from './tracking';

const content = [
  'Welcome to the docs.',
  '',
  '[External](https://example.com/path) [Root relative](/docs/grafana/latest/) [Setup page](./setup.md) [Missing page](./nope.md) [Same page](./index.md) [Fragment](#details) [Mail](mailto:team@example.com)',
  '',
  'Some plain prose to select.',
  '',
  '```bash',
  'echo "hello"',
  '```',
  '',
  '[Watch the demo](https://www.youtube.com/watch?v=dQw4w9WgXcQ)',
  '',
  '## Details',
  '',
  'Details text.',
].join('\n');

const manifest = {
  title: 'Test docs',
  version: '1',
  pages: [
    { title: 'Overview', slug: 'index', file: 'index.md', content },
    { title: 'Setup', slug: 'setup', file: 'setup.md', content: 'Run the installer.' },
  ],
};

const manifestResponse = { cdnDocsBaseUrl: 'https://cdn.example.com/docs', manifest };

const tracking: DocsEventBase = { plugin_id: 'test-plugin', plugin_type: 'panel', version: '1.0.0', installed: true };
const baseProperties = { schema_version: 1, ...tracking };

const PAGE_VIEWED = 'grafana_plugins_catalog_docs_page_viewed';
const STATE_SHOWN = 'grafana_plugins_catalog_docs_state_shown';
const LINK_CLICKED = 'grafana_plugins_catalog_docs_link_clicked';
const CONTENT_COPIED = 'grafana_plugins_catalog_docs_content_copied';
const VIDEO_PLAYED = 'grafana_plugins_catalog_docs_video_played';

function renderTab(doc?: string, { strict = false } = {}) {
  const search = doc === undefined ? '' : `&docPage=${doc}`;
  const tab = (
    <PluginDocsProvider pluginId="test-plugin" version="1.0.0" isInstalled tracking={tracking}>
      <PluginDocsNavBox />
      <PluginDocsTab pluginId="test-plugin" pluginName="Test Plugin" kind="docs" version="1.0.0" tracking={tracking} />
    </PluginDocsProvider>
  );
  return render(strict ? <StrictMode>{tab}</StrictMode> : tab, {
    historyOptions: { initialEntries: [`/plugins/test-plugin?page=documentation${search}`] },
  });
}

describe('docs tracking', () => {
  const originalBackendSrv = getBackendSrv();
  const get = jest.fn();
  let reported: ReturnType<typeof captureReportedEvents>;

  beforeEach(() => {
    takePendingDocsSource();
    reported = captureReportedEvents();
    get.mockReset().mockResolvedValue(manifestResponse);
    setBackendSrv({ get } as unknown as BackendSrv);
  });

  afterAll(() => {
    setBackendSrv(originalBackendSrv);
  });

  describe('getDocsEventBase', () => {
    it('reports installed only when the installed version is known', () => {
      const plugin = { id: 'test-plugin', type: PluginType.panel, isInstalled: true } as CatalogPlugin;

      expect(getDocsEventBase({ ...plugin, installedVersion: '1.0.0' }, '1.0.0').installed).toBe(true);
      expect(getDocsEventBase({ ...plugin, installedVersion: undefined }, '1.1.0').installed).toBe(false);
      expect(getDocsEventBase({ ...plugin, isInstalled: false }, '1.1.0').installed).toBe(false);
    });
  });

  describe('docs_page_viewed', () => {
    it('reports the landing page with every property after a full load', async () => {
      renderTab();

      await screen.findByRole('heading', { name: 'Overview', level: 2 });
      expect(reported()).toEqual([
        { name: PAGE_VIEWED, properties: { ...baseProperties, doc: 'index', source: 'url' } },
      ]);
    });

    it('reports the decoded slug of a sub page', async () => {
      renderTab('setup');

      await screen.findByRole('heading', { name: 'Setup', level: 2 });
      expect(reported()).toEqual([
        { name: PAGE_VIEWED, properties: { ...baseProperties, doc: 'setup', source: 'url' } },
      ]);
    });

    it('reports source tab when the Documentation tab was clicked', async () => {
      setPendingDocsSource('tab');
      renderTab();

      await screen.findByRole('heading', { name: 'Overview', level: 2 });
      expect(reported()[0].properties).toMatchObject({ doc: 'index', source: 'tab' });
    });

    it('reports source nav for the page nav and url after back and forward', async () => {
      const { user } = renderTab();
      await screen.findByRole('heading', { name: 'Overview', level: 2 });

      await user.click(
        within(screen.getByRole('navigation', { name: 'Documentation' })).getByRole('link', { name: 'Setup' })
      );
      await screen.findByRole('heading', { name: 'Setup', level: 2 });
      act(() => locationService.getHistory().goBack());
      await screen.findByRole('heading', { name: 'Overview', level: 2 });
      act(() => locationService.getHistory().goForward());
      await screen.findByRole('heading', { name: 'Setup', level: 2 });

      expect(reported().map((event) => [event.name, event.properties.doc, event.properties.source])).toEqual([
        [PAGE_VIEWED, 'index', 'url'],
        [PAGE_VIEWED, 'setup', 'nav'],
        [PAGE_VIEWED, 'index', 'url'],
        [PAGE_VIEWED, 'setup', 'url'],
      ]);
    });

    it('reports source content_link for a link inside a page', async () => {
      const { user } = renderTab();
      await user.click(await screen.findByRole('link', { name: 'Setup page' }));

      await screen.findByRole('heading', { name: 'Setup', level: 2 });
      expect(reported().map((event) => [event.properties.doc, event.properties.source])).toEqual([
        ['index', 'url'],
        ['setup', 'content_link'],
      ]);
    });

    it('reports source breadcrumb for a breadcrumb link', async () => {
      const guide = {
        title: 'Guide',
        slug: 'guide',
        file: 'guide/index.md',
        content: 'Guide body.',
        children: [{ title: 'Intro', slug: 'guide/intro', file: 'guide/intro.md', content: 'Intro body.' }],
      };
      get.mockResolvedValue({ ...manifestResponse, manifest: { ...manifest, pages: [...manifest.pages, guide] } });
      const { user } = renderTab('guide/intro');

      const breadcrumb = await screen.findByRole('navigation', { name: 'Documentation breadcrumb' });
      await user.click(within(breadcrumb).getByRole('link', { name: 'Guide' }));
      await screen.findByText('Guide body.');

      expect(reported().map((event) => [event.properties.doc, event.properties.source])).toEqual([
        ['guide/intro', 'url'],
        ['guide', 'breadcrumb'],
      ]);
    });

    it('does not leave a stale source behind for a link to the page that is already shown', async () => {
      const { user } = renderTab();
      await user.click(await screen.findByRole('link', { name: 'Same page' }));
      act(() => locationService.getHistory().push('/plugins/test-plugin?page=documentation&docPage=setup'));
      await screen.findByRole('heading', { name: 'Setup', level: 2 });

      expect(reported().map((event) => event.properties.source)).toEqual(['url', 'url']);
    });

    it('drops the source of a click whose new URL resolves to the page already shown', async () => {
      renderTab();
      await screen.findByRole('heading', { name: 'Overview', level: 2 });

      act(() => {
        setPendingDocsSource('nav');
        locationService.push('/plugins/test-plugin?page=documentation&docPage=index');
      });
      act(() => locationService.getHistory().push('/plugins/test-plugin?page=documentation&docPage=setup'));
      await screen.findByRole('heading', { name: 'Setup', level: 2 });

      expect(reported().map((event) => [event.properties.doc, event.properties.source])).toEqual([
        ['index', 'url'],
        ['setup', 'url'],
      ]);
    });

    it('does not report the same page twice on a hash change', async () => {
      renderTab();
      await screen.findByRole('heading', { name: 'Overview', level: 2 });

      act(() => locationService.push('/plugins/test-plugin?page=documentation#details'));
      act(() => locationService.push('/plugins/test-plugin?page=documentation#other'));

      expect(reported()).toHaveLength(1);
    });

    it('reports once under StrictMode double effects', async () => {
      renderTab(undefined, { strict: true });

      await screen.findByRole('heading', { name: 'Overview', level: 2 });
      expect(reported()).toHaveLength(1);
    });

    it('does not report a page view when a state shows instead', async () => {
      renderTab('does-not-exist');

      await screen.findByText('Page not found');
      expect(reported().map((event) => event.name)).toEqual([STATE_SHOWN]);
    });
  });

  describe('docs_state_shown', () => {
    it('reports page_not_found with the requested doc and the source', async () => {
      renderTab('does-not-exist');

      await screen.findByText('Page not found');
      expect(reported()).toEqual([
        {
          name: STATE_SHOWN,
          properties: { ...baseProperties, state: 'page_not_found', doc: 'does-not-exist', source: 'url' },
        },
      ]);
    });

    it('reports page_not_found with source content_link for an unresolved link in a page', async () => {
      const { user } = renderTab();
      await user.click(await screen.findByRole('link', { name: 'Missing page' }));

      await screen.findByText('Page not found');
      expect(reported()[1]).toEqual({
        name: STATE_SHOWN,
        properties: { ...baseProperties, state: 'page_not_found', doc: 'nope', source: 'content_link' },
      });
    });

    it('reports page_not_found once under StrictMode', async () => {
      renderTab('does-not-exist', { strict: true });

      await screen.findByText('Page not found');
      expect(reported()).toHaveLength(1);
    });

    it('reports manifest_missing when the manifest is a 404', async () => {
      get.mockRejectedValue({ status: 404, data: {} });
      renderTab();

      await screen.findByText('No documentation is available for this version');
      expect(reported()).toEqual([{ name: STATE_SHOWN, properties: { ...baseProperties, state: 'manifest_missing' } }]);
    });

    it('reports manifest_missing when the manifest has no landing page', async () => {
      get.mockResolvedValue({ ...manifestResponse, manifest: { ...manifest, pages: manifest.pages.slice(1) } });
      renderTab('setup');

      await screen.findByText('No documentation is available for this version');
      expect(reported()).toEqual([{ name: STATE_SHOWN, properties: { ...baseProperties, state: 'manifest_missing' } }]);
    });

    it('reports unsupported_schema when the manifest schema is newer', async () => {
      get.mockResolvedValue({ ...manifestResponse, manifest: { ...manifest, version: '2' } });
      renderTab();

      await screen.findByText(/needs a newer version of Grafana/);
      expect(reported()).toEqual([
        { name: STATE_SHOWN, properties: { ...baseProperties, state: 'unsupported_schema' } },
      ]);
    });

    it('reports a link click with placement alert on the link in a state alert', async () => {
      get.mockResolvedValue({ ...manifestResponse, manifest: { ...manifest, version: '2' } });
      const { user } = renderTab();

      await user.click(await screen.findByRole('link', { name: /View the documentation on grafana.com/ }));

      expect(reported()).toEqual([
        { name: STATE_SHOWN, properties: { ...baseProperties, state: 'unsupported_schema' } },
        { name: LINK_CLICKED, properties: { ...baseProperties, placement: 'alert', host: 'grafana.com' } },
      ]);
    });

    it('reports load_error when the manifest request fails', async () => {
      get.mockRejectedValue({ status: 500, data: {} });
      renderTab();

      await screen.findByText('Failed to load the documentation');
      expect(reported()).toEqual([{ name: STATE_SHOWN, properties: { ...baseProperties, state: 'load_error' } }]);
    });

    it('reports load_error and no page view when a page fails to parse', async () => {
      jest.spyOn(console, 'error').mockImplementation();
      const broken = { ...manifest.pages[1], content: '---\ntitle: [unclosed\n---\nBody' };
      get.mockResolvedValue({ ...manifestResponse, manifest: { ...manifest, pages: [manifest.pages[0], broken] } });
      const { user } = renderTab('setup');

      await screen.findByText('Failed to load the documentation');
      await user.click(screen.getByRole('link', { name: /View the documentation on grafana.com/ }));

      expect(reported()).toEqual([
        { name: STATE_SHOWN, properties: { ...baseProperties, state: 'load_error' } },
        { name: LINK_CLICKED, properties: { ...baseProperties, placement: 'alert', host: 'grafana.com' } },
      ]);
    });

    it('reports newer_only again when the alert stays mounted for another plugin', () => {
      const props = { pluginId: 'test-plugin', pluginName: 'Test Plugin', kind: 'newer-only' as const };
      const { rerender } = render(
        <PluginDocsTab {...props} version="1.1.0" tracking={{ ...tracking, version: '1.1.0' }} />
      );

      rerender(
        <PluginDocsTab
          {...props}
          pluginId="other-plugin"
          version="2.0.0"
          tracking={{ ...tracking, plugin_id: 'other-plugin', version: '2.0.0' }}
        />
      );

      expect(reported().map((event) => [event.properties.plugin_id, event.properties.version])).toEqual([
        ['test-plugin', '1.1.0'],
        ['other-plugin', '2.0.0'],
      ]);
    });

    it('reports newer_only and a link click on the alert link, with the newer version', async () => {
      const newerTracking = { ...tracking, version: '1.1.0' };
      const { user } = render(
        <PluginDocsTab
          pluginId="test-plugin"
          pluginName="Test Plugin"
          kind="newer-only"
          version="1.1.0"
          tracking={newerTracking}
        />
      );

      await user.click(screen.getByRole('link', { name: /View the documentation on grafana.com/ }));

      expect(reported()).toEqual([
        { name: STATE_SHOWN, properties: { ...baseProperties, version: '1.1.0', state: 'newer_only' } },
        {
          name: LINK_CLICKED,
          properties: { ...baseProperties, version: '1.1.0', placement: 'alert', host: 'grafana.com' },
        },
      ]);
    });
  });

  describe('docs_link_clicked', () => {
    it('reports the host of an external content link and never the full URL', async () => {
      const { user } = renderTab();
      await user.click(await screen.findByRole('link', { name: 'External' }));

      expect(reported(LINK_CLICKED)).toEqual([
        { name: LINK_CLICKED, properties: { ...baseProperties, placement: 'content', host: 'example.com' } },
      ]);
    });

    it('reports grafana.com for a root-relative content link', async () => {
      const { user } = renderTab();
      await user.click(await screen.findByRole('link', { name: 'Root relative' }));

      expect(reported(LINK_CLICKED)).toEqual([
        { name: LINK_CLICKED, properties: { ...baseProperties, placement: 'content', host: 'grafana.com' } },
      ]);
    });

    it('reports a middle-click but not another mouse button', async () => {
      renderTab();
      const link = await screen.findByRole('link', { name: 'External' });

      fireEvent(link, new MouseEvent('auxclick', { bubbles: true, button: 2 }));
      expect(reported(LINK_CLICKED)).toHaveLength(0);

      fireEvent(link, new MouseEvent('auxclick', { bubbles: true, button: 1 }));
      expect(reported(LINK_CLICKED)).toHaveLength(1);
    });

    it('does not report links that stay inside the docs or have no host', async () => {
      const { user } = renderTab();
      await screen.findByRole('link', { name: 'Setup page' });

      await user.click(screen.getByRole('link', { name: 'Setup page' }));
      await screen.findByRole('heading', { name: 'Setup', level: 2 });
      act(() => locationService.getHistory().goBack());
      await user.click(await screen.findByRole('link', { name: 'Missing page' }));
      await screen.findByText('Page not found');
      act(() => locationService.getHistory().goBack());
      await user.click(await screen.findByRole('link', { name: 'Fragment' }));
      const mailLink = screen.getByRole('link', { name: 'Mail' });
      mailLink.addEventListener('click', (event) => event.preventDefault());
      await user.click(mailLink);

      expect(reported(LINK_CLICKED)).toHaveLength(0);
    });
  });

  describe('docs_content_copied', () => {
    function select(element: Element) {
      const range = document.createRange();
      range.selectNodeContents(element);
      const selection = window.getSelection()!;
      selection.removeAllRanges();
      selection.addRange(range);
    }

    it('reports a selection copied from prose as not in code', async () => {
      renderTab();
      const prose = await screen.findByText('Some plain prose to select.');

      select(prose);
      fireEvent.copy(prose);

      expect(reported(CONTENT_COPIED)).toEqual([
        {
          name: CONTENT_COPIED,
          properties: { ...baseProperties, doc: 'index', method: 'selection', in_code: false, language: '' },
        },
      ]);
    });

    it('reports a selection copied from a code block as in code with its language', async () => {
      const { container } = renderTab();
      await screen.findByText('Some plain prose to select.');
      const code = container.querySelector('pre code')!;

      select(code);
      fireEvent.copy(code);

      expect(reported(CONTENT_COPIED)).toEqual([
        {
          name: CONTENT_COPIED,
          properties: { ...baseProperties, doc: 'index', method: 'selection', in_code: true, language: 'bash' },
        },
      ]);
    });

    it('ignores a copy with nothing selected', async () => {
      renderTab();
      const prose = await screen.findByText('Some plain prose to select.');

      window.getSelection()!.removeAllRanges();
      fireEvent.copy(prose);

      expect(reported(CONTENT_COPIED)).toHaveLength(0);
    });

    describe('copy button', () => {
      const expectedButtonCopy = {
        name: CONTENT_COPIED,
        properties: { ...baseProperties, doc: 'index', method: 'button', in_code: true, language: 'bash' },
      };

      afterEach(() => {
        Reflect.deleteProperty(document, 'execCommand');
        Reflect.deleteProperty(window, 'isSecureContext');
      });

      it('reports a button copy through the Clipboard API', async () => {
        Object.defineProperty(window, 'isSecureContext', { value: true, configurable: true });
        const { user } = renderTab();

        await user.click(await screen.findByRole('button', { name: 'Copy code' }));

        await waitFor(() => expect(reported(CONTENT_COPIED)).toHaveLength(1));
        expect(reported(CONTENT_COPIED)).toEqual([expectedButtonCopy]);
      });

      it('does not also count the copy event of the execCommand fallback as a selection copy', async () => {
        // a real browser fires a copy event at the focused element, which is the button's temporary textarea,
        // and Chrome reports the textarea's selected text as the window selection
        const execCommand = jest.fn(() => {
          select(document.querySelector('pre code')!);
          document.activeElement?.dispatchEvent(new Event('copy', { bubbles: true }));
          return true;
        });
        Object.defineProperty(document, 'execCommand', { value: execCommand, configurable: true });
        const { user } = renderTab();

        await user.click(await screen.findByRole('button', { name: 'Copy code' }));

        await waitFor(() => expect(reported(CONTENT_COPIED)).toHaveLength(1));
        expect(execCommand).toHaveBeenCalledWith('copy');
        expect(reported(CONTENT_COPIED)).toEqual([expectedButtonCopy]);
      });
    });
  });

  describe('docs_video_played', () => {
    it('reports the video id when the facade is clicked', async () => {
      const { user } = renderTab();

      await user.click(await screen.findByRole('button', { name: 'Play video: Watch the demo' }));

      expect(reported(VIDEO_PLAYED)).toEqual([
        { name: VIDEO_PLAYED, properties: { ...baseProperties, doc: 'index', video_id: 'dQw4w9WgXcQ' } },
      ]);
    });
  });
});
