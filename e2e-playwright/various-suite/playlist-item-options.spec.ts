import { type Page } from '@playwright/test';

import { expect, test } from '@grafana/plugin-e2e';

const suffix = Date.now().toString(36);
const firstDashboardUID = `playlist-options-a-${suffix}`;
const secondDashboardUID = `playlist-options-b-${suffix}`;
const playlistUID = `playlist-options-${suffix}`;
const legacyPlaylistUID = `playlist-legacy-${suffix}`;
const tabbedDashboardUID = `playlist-tabs-${suffix}`;
const tabbedPlaylistUID = `playlist-tab-views-${suffix}`;
let playlistAPI = '';

function dashboard(title: string, uid: string) {
  return {
    id: null,
    uid,
    title,
    schemaVersion: 41,
    panels: [
      {
        id: 1,
        type: 'text',
        title: 'Selected host',
        gridPos: { h: 8, w: 12, x: 0, y: 0 },
        options: { content: 'Current host: $host', mode: 'markdown' },
      },
    ],
    templating: {
      list: [
        {
          name: 'host',
          label: 'Host',
          type: 'custom',
          query: 'dev,prod',
          current: { selected: true, text: 'dev', value: 'dev' },
          options: [
            { selected: true, text: 'dev', value: 'dev' },
            { selected: false, text: 'prod', value: 'prod' },
          ],
        },
      ],
    },
  };
}

function itemRow(page: Page, itemUID: string) {
  return page.getByRole('row').filter({
    has: page.getByRole('cell', { name: `Playlist item, dashboard_by_uid, ${itemUID}` }),
  });
}

test.describe('Playlist item options', { tag: ['@various'] }, () => {
  test.beforeAll(async ({ request }) => {
    const settingsResponse = await request.get('/api/frontend/settings');
    expect(settingsResponse.ok()).toBe(true);
    const { namespace } = await settingsResponse.json();
    expect(namespace).toBeTruthy();
    playlistAPI = `/apis/playlist.grafana.app/v1/namespaces/${encodeURIComponent(namespace)}/playlists`;

    for (const [title, uid] of [
      ['Playlist options first dashboard', firstDashboardUID],
      ['Playlist options second dashboard', secondDashboardUID],
    ]) {
      const response = await request.post('/api/dashboards/db', {
        data: { dashboard: dashboard(title, uid), overwrite: true },
      });
      expect(response.ok()).toBe(true);
    }

    const tabbedDashboard = await request.post(
      `/apis/dashboard.grafana.app/v2beta1/namespaces/${encodeURIComponent(namespace)}/dashboards`,
      {
        data: {
          apiVersion: 'dashboard.grafana.app/v2beta1',
          kind: 'Dashboard',
          metadata: { name: tabbedDashboardUID },
          spec: {
            title: 'Playlist tabbed dashboard',
            elements: {},
            layout: {
              kind: 'TabsLayout',
              spec: {
                tabs: ['Overview', 'Details'].map((title) => ({
                  kind: 'TabsLayoutTab',
                  spec: { title, layout: { kind: 'GridLayout', spec: { items: [] } } },
                })),
              },
            },
          },
        },
      }
    );
    expect(tabbedDashboard.ok(), await tabbedDashboard.text()).toBe(true);

    const tabbedPlaylist = await request.post(playlistAPI, {
      data: {
        apiVersion: 'playlist.grafana.app/v1',
        kind: 'Playlist',
        metadata: { name: tabbedPlaylistUID },
        spec: {
          title: 'Playlist with consecutive dashboard views',
          interval: '6s',
          items: [
            {
              type: 'dashboard_by_uid',
              value: tabbedDashboardUID,
              interval: '30s',
              dashboardView: { queryString: 'dtab=Details' },
            },
            { type: 'dashboard_by_uid', value: tabbedDashboardUID },
            { type: 'dashboard_by_uid', value: secondDashboardUID },
          ],
        },
      },
    });
    expect(tabbedPlaylist.ok(), await tabbedPlaylist.text()).toBe(true);

    const response = await request.post(playlistAPI, {
      data: {
        apiVersion: 'playlist.grafana.app/v1',
        kind: 'Playlist',
        metadata: { name: playlistUID },
        spec: {
          title: `Playlist item options ${suffix}`,
          interval: '30s',
          items: [
            { type: 'dashboard_by_uid', value: firstDashboardUID },
            { type: 'dashboard_by_uid', value: secondDashboardUID },
          ],
        },
      },
    });
    expect(response.ok()).toBe(true);

    const legacyResponse = await request.post('/api/playlists', {
      data: {
        uid: legacyPlaylistUID,
        name: `Existing playlist ${suffix}`,
        interval: '5s',
        items: [
          { type: 'dashboard_by_uid', value: firstDashboardUID },
          { type: 'dashboard_by_uid', value: secondDashboardUID },
        ],
      },
    });
    expect(legacyResponse.ok()).toBe(true);
  });

  test.afterAll(async ({ request }) => {
    if (playlistAPI) {
      await request.delete(`${playlistAPI}/${playlistUID}`);
      await request.delete(`${playlistAPI}/${tabbedPlaylistUID}`);
    }
    await request.delete(`/api/playlists/${legacyPlaylistUID}`);
    await request.delete(`/api/dashboards/uid/${firstDashboardUID}`);
    await request.delete(`/api/dashboards/uid/${secondDashboardUID}`);
    await request.delete(`/api/dashboards/uid/${tabbedDashboardUID}`);
  });

  test('restores the default tab in the next playlist entry for the same dashboard', async ({ page, selectors }) => {
    test.slow();
    const { next, prev } = selectors.pages.Dashboard.DashNav.playlistControls;
    const overview = page.getByRole('tab', { name: 'Overview' });
    const details = page.getByRole('tab', { name: 'Details' });

    await page.goto(`/playlists/play/${tabbedPlaylistUID}`);
    await expect(details).toHaveAttribute('aria-selected', 'true');
    await page.getByTestId(next).click();
    await expect(page).toHaveURL((url) => url.pathname.includes(tabbedDashboardUID) && !url.searchParams.has('dtab'));
    await expect(overview).toHaveAttribute('aria-selected', 'true', { timeout: 4_000 });

    await page.getByTestId(prev).click();
    await expect(details).toHaveAttribute('aria-selected', 'true');
    await page.getByTestId(next).click();
    await expect(overview).toHaveAttribute('aria-selected', 'true');
    await expect(page).toHaveURL(new RegExp(`/d/${secondDashboardUID}(?:/|\\\\?|$)`), { timeout: 12_000 });
  });

  test('edits and plays a playlist created without per-item options', async ({ page, request }) => {
    test.slow();
    await page.goto(`/playlists/edit/${legacyPlaylistUID}`);
    const firstRow = itemRow(page, firstDashboardUID);
    await expect(firstRow.getByRole('textbox', { name: `Interval for ${firstDashboardUID}` })).toHaveAttribute(
      'placeholder',
      'Default (5s)'
    );
    await firstRow.getByRole('button', { name: 'Settings' }).click();
    await expect(firstRow.getByText('Uses dashboard defaults')).toBeVisible();

    await page.getByRole('textbox', { name: 'Name' }).fill(`Renamed existing playlist ${suffix}`);
    await page.getByRole('button', { name: 'Save' }).click();
    await expect(page).toHaveURL(/\/playlists$/);
    const saved = await request.get(`${playlistAPI}/${legacyPlaylistUID}`);
    expect(saved.ok()).toBe(true);
    expect((await saved.json()).spec).toEqual({
      title: `Renamed existing playlist ${suffix}`,
      interval: '5s',
      items: [
        { type: 'dashboard_by_uid', value: firstDashboardUID },
        { type: 'dashboard_by_uid', value: secondDashboardUID },
      ],
    });

    await page.goto(`/playlists/play/${legacyPlaylistUID}?kiosk`);
    await expect(page).toHaveURL(new RegExp(`/d/${firstDashboardUID}(?:/|\\?|$)`));
    const firstDashboardURL = new URL(page.url());
    expect(firstDashboardURL.searchParams.has('kiosk')).toBe(true);
    expect(firstDashboardURL.searchParams.get('var-host')).not.toBe('prod');
    await expect(page).toHaveURL(new RegExp(`/d/${secondDashboardUID}(?:/|\\?|$)`), { timeout: 10_000 });
  });

  test('persists a custom view and per-item interval and applies both during playback', async ({ page, request }) => {
    test.slow();
    await page.goto(`/playlists/edit/${playlistUID}`);

    const firstRow = itemRow(page, firstDashboardUID);
    await expect(firstRow).toBeVisible();
    await firstRow.getByRole('button', { name: 'Settings' }).click();
    await firstRow.getByRole('textbox', { name: `Interval for ${firstDashboardUID}` }).fill('4s');
    await firstRow.getByRole('radio', { name: 'Paste a link to this dashboard' }).click();
    await firstRow
      .getByRole('textbox', { name: `Dashboard state for ${firstDashboardUID}` })
      .fill(`https://grafana.example.com/d/${firstDashboardUID}/playlist-options?var-host=prod&from=now-6h&to=now`);
    await firstRow.getByRole('button', { name: 'Apply' }).click();
    await expect(firstRow.getByText('Configured')).toBeVisible();

    await firstRow.getByRole('button', { name: 'Duplicate playlist item' }).click();
    const duplicatedRows = itemRow(page, firstDashboardUID);
    await expect(duplicatedRows).toHaveCount(2);
    await expect(duplicatedRows.nth(1).getByText('Custom view')).toBeVisible();
    await expect(duplicatedRows.nth(1).getByRole('textbox', { name: `Interval for ${firstDashboardUID}` })).toHaveValue(
      '4s'
    );

    const replaceResponsePromise = page.waitForResponse(
      (response) => response.request().method() === 'PUT' && response.url().endsWith(`/playlists/${playlistUID}`)
    );
    await page.getByRole('button', { name: 'Save' }).click();
    expect((await replaceResponsePromise).ok()).toBe(true);
    await expect(page).toHaveURL(/\/playlists$/);

    const persistedResponse = await request.get(`${playlistAPI}/${playlistUID}`);
    expect(persistedResponse.ok()).toBe(true);
    const persisted = await persistedResponse.json();
    expect(persisted.spec.items).toEqual([
      {
        type: 'dashboard_by_uid',
        value: firstDashboardUID,
        interval: '4s',
        dashboardView: { queryString: 'var-host=prod&from=now-6h&to=now' },
      },
      {
        type: 'dashboard_by_uid',
        value: firstDashboardUID,
        interval: '4s',
        dashboardView: { queryString: 'var-host=prod&from=now-6h&to=now' },
      },
      { type: 'dashboard_by_uid', value: secondDashboardUID },
    ]);

    await page.goto(`/playlists/edit/${playlistUID}`);
    await expect(itemRow(page, firstDashboardUID)).toHaveCount(2);
    await expect(itemRow(page, firstDashboardUID).first().getByText('Custom view')).toBeVisible();

    await page.goto(`/playlists/play/${playlistUID}`);
    await expect(page).toHaveURL(new RegExp(`/d/${firstDashboardUID}(?:/|\\?|$)`), { timeout: 15_000 });
    const firstDashboardURL = new URL(page.url());
    expect(firstDashboardURL.searchParams.get('var-host')).toBe('prod');
    expect(firstDashboardURL.searchParams.get('from')).toBe('now-6h');
    expect(firstDashboardURL.searchParams.get('to')).toBe('now');

    await expect(page).toHaveURL(new RegExp(`/d/${secondDashboardUID}(?:/|\\?|$)`), { timeout: 12_000 });
  });
});
