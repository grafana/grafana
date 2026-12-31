import { expect, test } from '@grafana/plugin-e2e';

import { WCAG_AA_TAGS } from '../utils/axe-a11y/tags';

const DASHBOARD_UID = 'EJ8_d9jZk';

test.use({
  viewport: { width: 1440, height: 900 },
  openFeature: { flags: { 'dataviz.statRefresh': true } },
});

test.describe('Panels test: Stat v2', { tag: ['@panels', '@stat'] }, () => {
  test('text mode: none shows all 200 series by color alone', async ({ gotoDashboardPage, selectors }) => {
    const dashboardPage = await gotoDashboardPage({
      uid: DASHBOARD_UID,
      queryParams: new URLSearchParams({ viewPanel: 'panel-17' }),
    });
    const content = dashboardPage.getByGrafanaSelector(selectors.components.Panels.Panel.content, {
      root: dashboardPage.getPanelById('17').locator,
    });
    const cells = content.getByRole('img');

    await expect(cells, 'every series has a cell').toHaveCount(200);
    await expect(cells.last(), 'the last cell is in view without scrolling').toBeInViewport({ ratio: 0.9 });
    await expect(cells.first(), 'the series is named on hover').toHaveAttribute('title', /^Backend-ops-01\n.+ m²$/);
    await expect(content, 'no text covers the color').toHaveText('');
  });

  test(
    'text mode: none keeps the percent change of 50 series accessible',
    { tag: ['@a11y'] },
    async ({ gotoDashboardPage, scanForA11yViolations, selectors }) => {
      const dashboardPage = await gotoDashboardPage({
        uid: DASHBOARD_UID,
        queryParams: new URLSearchParams({ viewPanel: 'panel-28' }),
      });
      const content = dashboardPage.getByGrafanaSelector(selectors.components.Panels.Panel.content, {
        root: dashboardPage.getPanelById('28').locator,
      });

      await expect(content.getByTestId('stat-comparison-badge'), 'every series shows its change').toHaveCount(50);
      await expect(content.getByTestId('stat-comparison-badge').last()).toBeInViewport({ ratio: 0.99 });

      const report = await scanForA11yViolations({
        options: { runOnly: WCAG_AA_TAGS },
        include: `[data-testid="${selectors.components.Panels.Panel.title('No text')}"]`,
      });
      expect(report).toHaveNoA11yViolations();
    }
  );
});
