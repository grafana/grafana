import { type BrowserContext, type Locator, type Page } from '@playwright/test';
import path from 'node:path';

import { test, expect, type E2ESelectorGroups } from '@grafana/plugin-e2e';

// refresh from the grafana-dev GCOM docs manifest endpoint for this plugin version, keeping the index and markdown-tests pages
import docsFixture from '../fixtures/test-datasource-docs.json';

const PLUGIN_ID = 'grafana-test-datasource';
const PLUGIN_VERSION = '0.1.1';
const FIXTURES_DIR = path.join(__dirname, '../fixtures');
const CDN_BASE_URL = docsFixture.cdnDocsBaseUrl;

const MEDIA_FIXTURES: Record<string, { file: string; contentType: string }> = {
  'sample.png': { file: 'sample.png', contentType: 'image/png' },
  'sample.webm': { file: 'sample.webm', contentType: 'video/webm' },
};

const remotePlugin = {
  id: 1,
  slug: PLUGIN_ID,
  name: 'Test-Datasource',
  description: 'A data source that publishes markdown test pages',
  version: PLUGIN_VERSION,
  status: 'active',
  typeCode: 'datasource',
  orgName: 'Grafana Labs',
  signatureType: 'community',
  versionSignatureType: 'community',
  internal: false,
  keywords: [],
  downloads: 0,
  popularity: 0,
  createdAt: '2026-01-01T00:00:00.000Z',
  updatedAt: '2026-01-01T00:00:00.000Z',
  url: `https://grafana.com/grafana/plugins/${PLUGIN_ID}`,
  json: { dependencies: { grafanaDependency: '>=11.0.0', plugins: [] }, info: { links: [] } },
};

const remoteVersions = {
  items: [
    {
      version: PLUGIN_VERSION,
      status: 'active',
      isCompatible: true,
      hasDocumentation: true,
      grafanaDependency: '>=11.0.0',
      angularDetected: false,
      createdAt: '2026-01-01T00:00:00.000Z',
      updatedAt: '2026-01-01T00:00:00.000Z',
    },
  ],
};

const GCOM_ROUTES: Record<string, unknown> = {
  '/api/gnet/plugins': { items: [remotePlugin] },
  [`/api/gnet/plugins/${PLUGIN_ID}`]: remotePlugin,
  [`/api/gnet/plugins/${PLUGIN_ID}/versions`]: remoteVersions,
  [`/api/gnet/plugins/${PLUGIN_ID}/versions/${PLUGIN_VERSION}/docs/manifest`]: docsFixture,
};

async function mockExternalRequests(context: BrowserContext) {
  await context.route('**/api/gnet/**', (route) => {
    const { pathname } = new URL(route.request().url());
    const body = GCOM_ROUTES[pathname];
    return body ? route.fulfill({ json: body }) : route.fulfill({ status: 404, json: {} });
  });

  await context.route('**/catalogDocs/**', (route) => {
    const pathname = new URL(route.request().url()).pathname;
    // browsers sniff image bytes, so one png stands in for every authored image format
    const media =
      MEDIA_FIXTURES[pathname.split('/').pop() ?? ''] ??
      (pathname.includes('/img/') ? MEDIA_FIXTURES['sample.png'] : undefined);
    return media
      ? route.fulfill({
          path: path.join(FIXTURES_DIR, media.file),
          contentType: media.contentType,
          headers: { 'access-control-allow-origin': '*' },
        })
      : route.fulfill({ status: 404 });
  });

  await context.route('https://i.ytimg.com/**', (route) =>
    route.fulfill({ path: path.join(FIXTURES_DIR, 'sample.png'), contentType: 'image/png' })
  );
  await context.route(/^https:\/\/(grafana\.com|www\.youtube-nocookie\.com)\//, (route) =>
    route.fulfill({ contentType: 'text/html', body: '' })
  );
}

const docUrl = (slug = '', hash = '') =>
  `/plugins/${PLUGIN_ID}?page=documentation${slug ? `&docPage=${slug}` : ''}${hash}`;
const markdownTests = (page = '') => (page ? `markdown-tests/${page}` : 'markdown-tests');

const DOC_PAGES = [
  '',
  markdownTests(),
  markdownTests('text-formatting'),
  markdownTests('tables'),
  markdownTests('code-blocks'),
  markdownTests('links'),
  markdownTests('images-and-videos'),
  markdownTests('callouts'),
  markdownTests('collapsible'),
  markdownTests('nested'),
  markdownTests('nested/page'),
  markdownTests('snippets'),
  markdownTests('snippet-problems'),
];

async function openDoc(page: Page, selectors: E2ESelectorGroups, slug = '', hash = ''): Promise<Locator> {
  await page.goto(docUrl(slug, hash));
  const content = page.getByTestId(selectors.pages.PluginPage.docsContent);
  await expect(content).toBeVisible();
  return content;
}

const currentDocUrl = (page: Page) => {
  const url = new URL(page.url());
  return decodeURIComponent(`${url.pathname}${url.search}${url.hash}`);
};

// the text between a heading and the next heading of the same level
const sectionText = (content: Locator, id: string) =>
  content.locator(`h3#${id}`).evaluate((heading) => {
    const parts: string[] = [];
    for (let el = heading.nextElementSibling; el && el.tagName !== 'H3'; el = el.nextElementSibling) {
      parts.push(el.textContent ?? '');
    }
    return parts.join('\n');
  });

test.use({ openFeature: { flags: { 'grafana.pluginCatalogDocs': true } } });

test.describe('plugin catalog documentation tab', { tag: ['@plugins'] }, () => {
  test.beforeEach(async ({ context }) => {
    await mockExternalRequests(context);
  });

  for (const slug of DOC_PAGES) {
    test(`renders ${slug || 'the landing page'} without page errors`, async ({ page, selectors }) => {
      const errors: string[] = [];
      page.on('pageerror', (error) => errors.push(error.message));

      const content = await openDoc(page, selectors, slug);
      await expect(content.getByRole('heading', { level: 2 }).first()).toBeVisible();
      expect(errors).toEqual([]);
    });
  }

  test('text formatting', async ({ page, selectors }) => {
    const content = await openDoc(page, selectors, markdownTests('text-formatting'));

    // the page title is the only h2, so authored headings sit one level lower
    await expect(content.locator('h2')).toHaveCount(1);
    await expect(content.locator('h4#repeated-heading')).toBeVisible();
    await expect(content.locator('h4#repeated-heading-1')).toBeVisible();
    await expect(content.locator('del', { hasText: 'struck text' })).toBeVisible();
    await expect(content.locator('hr')).toHaveCount(1);

    const tasks = content.locator('input[type="checkbox"]');
    await expect(tasks).toHaveCount(2);
    await expect(tasks.first()).toBeChecked();
    await expect(tasks.first()).toBeDisabled();
    await expect(tasks.last()).not.toBeChecked();

    await expect(content.locator('li[id*="fn-"]')).toHaveCount(2);
    await content.locator('a[data-footnote-ref]').first().click();
    await expect(page).toHaveURL(/#(user-content-)?fn-refresh$/);
  });

  test('tables scroll inside their own wrapper', async ({ page, selectors }) => {
    await page.setViewportSize({ width: 700, height: 900 });
    const content = await openDoc(page, selectors, markdownTests('tables'));

    await expect(content.locator('table')).toHaveCount(5);
    await expect(content.locator('td br')).toHaveCount(1);

    const wrapper = content.locator('div[tabindex="0"]:has(> table)').last();
    await expect(wrapper).toBeVisible();
    expect(await wrapper.evaluate((el) => el.scrollWidth > el.clientWidth)).toBe(true);
    expect(await page.evaluate(() => document.documentElement.scrollWidth > window.innerWidth)).toBe(false);

    await wrapper.focus();
    await expect(wrapper).toBeFocused();
  });

  test('code blocks are highlighted for known languages only', async ({ page, selectors }) => {
    const content = await openDoc(page, selectors, markdownTests('code-blocks'));

    const sql = content.locator('pre code.language-sql');
    const keyword = sql.locator('.hljs-keyword').first();
    await expect(keyword).toHaveText('SELECT');

    const [keywordColor, plainColor] = await Promise.all([
      keyword.evaluate((el) => getComputedStyle(el).color),
      sql.evaluate((el) => getComputedStyle(el).color),
    ]);
    expect(keywordColor).not.toBe(plainColor);

    await expect(content.locator('pre code.language-js .hljs-keyword').first()).toBeVisible();
    await expect(content.locator('pre code.language-hcl [class^="hljs-"]')).toHaveCount(0);
    await expect(content.locator('pre code.language-text [class^="hljs-"]')).toHaveCount(0);

    await expect(content.getByRole('button', { name: 'Copy code' })).toHaveCount(await content.locator('pre').count());
  });

  test('links stay in the tab or open a new one', async ({ page, context, selectors }) => {
    const content = await openDoc(page, selectors, markdownTests('links'));

    const textFormattingLink = content.getByRole('link', { name: 'Text formatting', exact: true });
    await expect(textFormattingLink).toHaveAttribute('href', docUrl(markdownTests('text-formatting')));
    await expect(content.getByRole('link', { name: 'Footnotes on the text formatting page' })).toHaveAttribute(
      'href',
      docUrl(markdownTests('text-formatting'), '#footnotes')
    );
    await expect(content.getByRole('link', { name: 'Markdown tests overview' })).toHaveAttribute(
      'href',
      docUrl(markdownTests())
    );
    await expect(content.getByRole('link', { name: 'the nested page' }).last()).toHaveAttribute(
      'href',
      docUrl(markdownTests('nested/page'))
    );

    const external = content.getByRole('link', { name: 'Grafana documentation' });
    await expect(external).toHaveAttribute('href', 'https://grafana.com/docs/');
    await expect(external).toHaveAttribute('target', '_blank');
    await expect(external).toHaveAttribute('rel', /noreferrer/);
    await expect(content.getByRole('link', { name: /^https:\/\/grafana\.com\/?$/ })).toBeVisible();

    const [popup] = await Promise.all([context.waitForEvent('page'), external.click()]);
    await expect(popup).toHaveURL('https://grafana.com/docs/');
    await popup.close();

    await content.getByRole('link', { name: 'the external links section' }).click();
    await expect(page).toHaveURL(/#external-links$/);

    await textFormattingLink.click();
    await expect.poll(() => currentDocUrl(page)).toBe(docUrl(markdownTests('text-formatting')));
    await expect(content.getByRole('heading', { level: 2, name: 'Text formatting' })).toBeVisible();
    await expect(content.locator('h3#headings')).toBeVisible();
  });

  test.describe('media', () => {
    // the e2e server's CSP sets media-src 'none', so a docs video would never load
    test.use({ contextOptions: { bypassCSP: true } });

    test('images and videos load from the docs base url', async ({ page, selectors }) => {
      const content = await openDoc(page, selectors, markdownTests('images-and-videos'));

      // youtube thumbnails are images too, so count only the authored ones
      const images = content.locator('img:not(button img)');
      await expect(images).toHaveCount(6);
      for (const image of await images.all()) {
        const src = (await image.getAttribute('src')) ?? '';
        expect(src.startsWith(`${CDN_BASE_URL}/markdown-tests/img/`), `${src} resolves against the docs base url`).toBe(
          true
        );
      }

      for (const image of await images.all()) {
        await image.scrollIntoViewIfNeeded();
        await expect(image).toHaveJSProperty('complete', true);
        expect(await image.evaluate((el: HTMLImageElement) => el.naturalWidth)).toBeGreaterThan(0);
      }

      // chromium bundled with playwright can't decode mp4, so only the webm is played
      const videos = content.locator('video');
      await expect(videos).toHaveCount(2);
      await expect(content.locator('video[src$="/video/sample.mp4"]')).toHaveAttribute(
        'src',
        `${CDN_BASE_URL}/markdown-tests/video/sample.mp4`
      );
      for (const video of await videos.all()) {
        await expect(video).toHaveAttribute('controls', '');
        await expect(video).not.toHaveAttribute('autoplay');
      }
      const webm = content.locator('video[src$="/video/sample.webm"]');
      await webm.scrollIntoViewIfNeeded();
      await expect.poll(() => webm.evaluate((el: HTMLVideoElement) => el.readyState)).toBeGreaterThanOrEqual(1);
    });
  });

  test('youtube links become click to load players', async ({ page, selectors }) => {
    const content = await openDoc(page, selectors, markdownTests('images-and-videos'));

    const players = content.getByRole('button', { name: /^Play video:/ });
    await expect(players).toHaveCount(3);
    await expect(content.locator('iframe')).toHaveCount(0);
    await expect(content.getByRole('link', { name: 'the video inline' })).toBeVisible();

    await players.first().click();
    await expect(content.locator('iframe')).toHaveAttribute(
      'src',
      'https://www.youtube-nocookie.com/embed/Qc83dSVe0vQ?autoplay=1&rel=0'
    );
    await expect(players).toHaveCount(2);
  });

  test('callouts render as notes', async ({ page, selectors }) => {
    const content = await openDoc(page, selectors, markdownTests('callouts'));

    const callouts = content.getByRole('note');
    await expect(callouts).toHaveCount(7);
    const titles = ['Note', 'Tip', 'Important', 'Warning', 'Caution', 'Note'];
    for (const [index, title] of titles.entries()) {
      await expect(callouts.nth(index)).toContainText(title);
    }

    const rich = callouts.last();
    await expect(rich.locator('li')).toHaveCount(2);
    await expect(rich.locator('pre code')).toBeVisible();

    await expect(content.locator('blockquote')).toHaveCount(1);
  });

  test('collapsible sections', async ({ page, selectors }) => {
    const content = await openDoc(page, selectors, markdownTests('collapsible'));

    const closed = content.locator('h3#closed-section + details');
    await expect(closed).not.toHaveAttribute('open');
    await expect(closed.locator('strong')).toBeHidden();
    await closed.locator('summary').click();
    await expect(closed).toHaveAttribute('open', '');
    await expect(closed.locator('strong')).toBeVisible();

    await expect(content.locator('h3#open-section + details')).toHaveAttribute('open', '');
    await expect(content.locator('h3#section-with-a-code-block + details pre code')).toBeHidden();

    const outer = content.locator('h3#nested-sections + details');
    await outer.locator(':scope > summary').click();
    await expect(outer.locator('details')).not.toHaveAttribute('open');
  });

  test('a link to a heading inside a collapsed section opens it', async ({ page, selectors }) => {
    const content = await openDoc(page, selectors, markdownTests('links'));
    await content.getByRole('link', { name: 'the hidden heading' }).click();

    const heading = content.locator('h4#heading-inside-a-collapsed-section');
    await expect(heading).toBeVisible();
    await expect(heading).toBeInViewport();
  });

  test('a direct visit to a heading inside a collapsed section opens it', async ({ page, selectors }) => {
    const content = await openDoc(page, selectors, markdownTests('collapsible'), '#heading-inside-a-collapsed-section');

    const heading = content.locator('h4#heading-inside-a-collapsed-section');
    await expect(heading).toBeVisible();
    await expect(heading).toBeInViewport();
  });

  test('nested pages resolve their own images and links', async ({ page, selectors }) => {
    const content = await openDoc(page, selectors, markdownTests('nested/page'));

    await expect(content.locator('img')).toHaveAttribute('src', `${CDN_BASE_URL}/markdown-tests/nested/pattern.png`);
    await expect(content.getByRole('link', { name: 'the folder index' })).toHaveAttribute(
      'href',
      docUrl(markdownTests('nested'))
    );
  });

  test('snippets show current text when the parser knows them and the fallback otherwise', async ({
    page,
    selectors,
  }) => {
    const content = await openDoc(page, selectors, markdownTests('snippets'));

    // the fallback of a known snippet is stale on purpose, so seeing it means the swap didn't happen
    const known = await sectionText(content, 'known-snippet');
    expect(known).not.toContain('Stale fallback text');
    expect(known).toContain('JSON Model');

    const withValue = await sectionText(content, 'snippet-with-a-value');
    expect(withValue).not.toContain('Stale add data source text');
    expect(withValue).toMatch(/test-datasource/i);

    expect(await sectionText(content, 'unknown-snippet-name')).toContain('Unknown snippet fallback is shown.');

    await expect(content.locator('h3')).toHaveCount(3);
    await expect(content).not.toContainText('snippet:');
  });

  test('a marker problem keeps every fallback on the page', async ({ page, selectors }) => {
    const content = await openDoc(page, selectors, markdownTests('snippet-problems'));

    expect(await sectionText(content, 'known-snippet-beside-a-problem')).toContain('Stale fallback text');
    expect(await sectionText(content, 'marker-inside-a-list')).toContain('Listed snippet fallback is shown.');
    expect(await sectionText(content, 'unclosed-marker')).toContain('Unclosed snippet fallback is shown.');
    await expect(content.locator('h3')).toHaveCount(3);
  });

  test('browser back and forward move between doc pages', async ({ page, selectors }) => {
    const content = await openDoc(page, selectors, markdownTests('links'));
    const title = (name: string) => content.getByRole('heading', { level: 2, name, exact: true });

    await content.getByRole('link', { name: 'Text formatting', exact: true }).click();
    await expect(title('Text formatting')).toBeVisible();

    await page.goBack();
    await expect.poll(() => currentDocUrl(page)).toBe(docUrl(markdownTests('links')));
    await expect(title('Links')).toBeVisible();

    await page.goForward();
    await expect.poll(() => currentDocUrl(page)).toBe(docUrl(markdownTests('text-formatting')));
    await expect(title('Text formatting')).toBeVisible();
  });
});
