import { test, expect } from '@grafana/plugin-e2e';

test.use({
  openFeature: { flags: { 'dataviz.statRefresh': true } },
  viewport: { width: 960, height: 600 },
});

test.describe('Panels test: Stat v2', { tag: ['@panels', '@stat'] }, () => {
  test('medium wide sparkline clears the label, value and full comparison as the card shrinks', async ({
    gotoDashboardPage,
    page,
  }) => {
    // Showcase panel 55 has a long label, an Area sparkline and Full comparison.
    const dashboard = await gotoDashboardPage({
      uid: 'panel-tests-stat-v2',
      queryParams: new URLSearchParams({ viewPanel: 'panel-55', kiosk: 'true' }),
    });
    const card = dashboard.getPanelById('55').locator.locator('[data-layout="wide"]');
    const chart = card.getByTestId('stat-chart').locator('canvas');
    const label = card.getByText(/^A very long label/);
    const value = card.getByText(/^\d+(\.\d+)?$/);
    const badge = card.getByTestId('stat-comparison-badge');
    const basis = card.getByText(/^over /);

    await expect(chart).toBeVisible();
    await page.evaluate(() => document.fonts.ready);
    // Account for the dashboard controls above the panel in single-panel view.
    const controlsHeight = await card.evaluate((el) => window.innerHeight - el.clientHeight);
    await page.setViewportSize({ width: 960, height: controlsHeight + 180 });
    await expect.poll(() => card.evaluate((el) => el.clientHeight)).toBeLessThan(200);

    await expect(chart).toBeVisible();
    const text = [label, value, badge, basis];
    for (const item of text) {
      await expect(item).toBeVisible();
    }
    await expect
      .poll(async () => {
        const top = await chart.evaluate((el) => el.getBoundingClientRect().top);
        const bottoms = await Promise.all(text.map((item) => item.evaluate((el) => el.getBoundingClientRect().bottom)));
        return top - Math.max(...bottoms);
      }, 'sparkline clearance in pixels')
      .toBeGreaterThanOrEqual(0);

    await page.setViewportSize({ width: 960, height: controlsHeight + 110 });
    await expect(chart).toBeHidden();
    await expect(badge).toBeVisible();
    await expect(value).toBeVisible();
  });
});
