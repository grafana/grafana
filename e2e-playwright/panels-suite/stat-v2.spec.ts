import { test, expect } from '@grafana/plugin-e2e';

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
  viewport: { width: 1440, height: 4000 },
  openFeature: { flags: { 'dataviz.statRefresh': true } },
});

test.describe('Panels test: Stat v2', { tag: ['@panels', '@stat'] }, () => {
  test('text mode: name shows every series name in full and no values', async ({ gotoDashboardPage, selectors }) => {
    const dashboardPage = await gotoDashboardPage({ uid: DASHBOARD_UID });
    const panelContent = dashboardPage.getByGrafanaSelector(selectors.components.Panels.Panel.content, {
      root: dashboardPage.getPanelById('15').locator,
    });

    await expect(panelContent.locator('[data-layout]'), 'one v2 cell per series').toHaveCount(SERVER_NAMES.length);

    for (const name of SERVER_NAMES) {
      await expect(panelContent.getByText(name), `${name} is not clipped, truncated or scrolled away`).toBeInViewport({
        ratio: 0.95,
      });
    }

    await expect(panelContent.getByTitle(/^Backend-ops-01\n.+ m²$/), 'value is in the tooltip').toBeVisible();
    await expect(panelContent, 'no values in the cells').not.toContainText('m²');
  });
});
