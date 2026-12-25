import { type Page } from '@playwright/test';

import { test, expect } from '@grafana/plugin-e2e';

// Explore and its first query can take a while to load, especially against a dev frontend.
const firstLoadTimeout = 30_000;

// Queries take the pane's datasource, which Explore can resolve by name.
const logsQuery = { refId: 'A', scenarioId: 'logs', lines: 200 };
// TestData's node graph frames have no refId, so they're keyed as A; the logs move to B so neither replaces the other.
const nodeGraphQuery = { refId: 'A', scenarioId: 'node_graph' };
const logsAfterNodeGraphQuery = { ...logsQuery, refId: 'B' };

function exploreUrl(queries: object[]) {
  const panes = { a: { datasource: 'gdev-testdata', queries, range: { from: 'now-1h', to: 'now' } } };
  return `/explore?schemaVersion=1&orgId=1&panes=${encodeURIComponent(JSON.stringify(panes))}`;
}

// Layout read from the browser: jsdom can't lay out, so unit tests can't check these.
async function measureLogs(page: Page, scrollViewTestId: string) {
  return page.evaluate((testId) => {
    // ScrollContainer puts the test id on its wrapper; its first child is what scrolls.
    const scroller = document.querySelector(`[data-testid="${testId}"]`)?.firstElementChild;
    const logRows = document.querySelector('[data-testid="logRows"]');
    if (!(scroller instanceof HTMLElement) || !logRows) {
      return null;
    }
    const rows = logRows.getBoundingClientRect();
    return {
      paneOverflow: scroller.scrollHeight - scroller.clientHeight,
      gapBelowLogs: scroller.getBoundingClientRect().bottom - rows.bottom,
      logRowsHeight: rows.height,
    };
  }, scrollViewTestId);
}

test.describe(
  'Explore logs fill the pane',
  {
    tag: ['@various'],
  },
  () => {
    test.slow();

    test('fills the pane with the log list when the logs are the last panel', async ({ page, selectors }) => {
      await page.setViewportSize({ width: 1280, height: 1000 });
      await page.goto(exploreUrl([logsQuery]));
      await expect(page.getByTestId('logRows')).toBeVisible({ timeout: firstLoadTimeout });

      const scrollView = selectors.pages.Explore.General.scrollView;
      // One scroll bar: the list's own, not the pane's.
      await expect.poll(async () => (await measureLogs(page, scrollView))?.paneOverflow).toBeLessThanOrEqual(1);
      // The list reaches the bottom of the pane, apart from the panel's padding and margins.
      await expect.poll(async () => (await measureLogs(page, scrollView))?.gapBelowLogs).toBeLessThan(64);
    });

    test('keeps a 300px log list and scrolls the pane when the window is short', async ({ page, selectors }) => {
      await page.setViewportSize({ width: 1280, height: 450 });
      await page.goto(exploreUrl([logsQuery]));
      await expect(page.getByTestId('logRows')).toBeVisible({ timeout: firstLoadTimeout });

      const scrollView = selectors.pages.Explore.General.scrollView;
      await expect.poll(async () => (await measureLogs(page, scrollView))?.logRowsHeight).toBeCloseTo(300, 0);
      expect((await measureLogs(page, scrollView))?.paneOverflow).toBeGreaterThan(0);
    });

    test('keeps the log list at 80vh when a panel follows the logs', async ({ page, selectors }) => {
      await page.setViewportSize({ width: 1280, height: 1000 });
      await page.goto(exploreUrl([nodeGraphQuery, logsAfterNodeGraphQuery]));
      await expect(page.getByTestId('logRows')).toBeVisible({ timeout: firstLoadTimeout });
      await expect(page.getByText('Node graph', { exact: true }).first()).toBeVisible();

      const scrollView = selectors.pages.Explore.General.scrollView;
      await expect.poll(async () => (await measureLogs(page, scrollView))?.logRowsHeight).toBeCloseTo(800, 0);
    });

    test('keeps the log list at 80vh after the fill is turned off, across reloads', async ({ page, selectors }) => {
      await page.setViewportSize({ width: 1280, height: 1000 });
      await page.goto(exploreUrl([logsQuery]));
      await expect(page.getByTestId('logRows')).toBeVisible({ timeout: firstLoadTimeout });

      await page.getByRole('button', { name: 'Use a fixed height' }).click();
      const scrollView = selectors.pages.Explore.General.scrollView;
      await expect.poll(async () => (await measureLogs(page, scrollView))?.logRowsHeight).toBeCloseTo(800, 0);

      await page.reload();
      await expect(page.getByRole('button', { name: 'Fill the available space' })).toBeVisible({
        timeout: firstLoadTimeout,
      });
      await expect.poll(async () => (await measureLogs(page, scrollView))?.logRowsHeight).toBeCloseTo(800, 0);
    });
  }
);
