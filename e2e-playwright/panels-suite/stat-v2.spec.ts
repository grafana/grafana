import { expect, test } from '@grafana/plugin-e2e';

const DASHBOARD_UID = 'EJ8_d9jZk';

const SERVER_NAMES = [
  'Backend-ops-01',
  'Backend-ops-02',
  'Backend-ops-03',
  'Backend-ops-04',
  'Frontend-web-01',
  'Frontend-web-02',
  'Frontend-web-03',
];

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
        include: `[data-testid="${selectors.components.Panels.Panel.title('No text')}"]`,
      });
      expect(report).toHaveNoA11yViolations();
    }
  );

  test.describe('on the dashboard', () => {
    test.use({ viewport: { width: 1440, height: 4000 } });

    test('text mode: name shows every series name in full and no values', async ({ gotoDashboardPage, selectors }) => {
      const dashboardPage = await gotoDashboardPage({ uid: DASHBOARD_UID });
      const panelContent = dashboardPage.getByGrafanaSelector(selectors.components.Panels.Panel.content, {
        root: dashboardPage.getPanelById('15').locator,
      });

      await expect(panelContent.locator('[data-layout]'), 'one v2 cell per series').toHaveCount(SERVER_NAMES.length);

      for (const name of SERVER_NAMES) {
        await expect(panelContent.getByText(name), `${name} is not clipped, truncated or scrolled away`).toBeInViewport(
          {
            ratio: 0.95,
          }
        );
      }

      await expect(panelContent.getByTitle(/^Backend-ops-01\n.+ m²$/), 'value is in the tooltip').toBeVisible();
      await expect(panelContent, 'no values in the cells').not.toContainText('m²');
    });
  });
});
