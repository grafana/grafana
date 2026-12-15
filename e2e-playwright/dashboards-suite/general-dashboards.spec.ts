import { test, expect } from '@grafana/plugin-e2e';

import { PINNED_FLAGS } from '../dashboard-new-layouts/pinnedFlags';
import { clickPanelAction } from '../utils/panel-actions';

const PAGE_UNDER_TEST = 'edediimbjhdz4b/a-tall-dashboard';

test.use({
  openFeature: { flags: PINNED_FLAGS },
  featureToggles: {
    dashboardNewLayouts: true,
  },
});

test.describe(
  'Dashboards',
  {
    tag: ['@dashboards'],
  },
  () => {
    test('should restore scroll position', async ({ page, gotoDashboardPage, selectors }) => {
      const dashboardPage = await gotoDashboardPage({ uid: PAGE_UNDER_TEST });

      // Verify first panel is visible
      await expect(
        dashboardPage.getByGrafanaSelector(selectors.components.Panels.Panel.title('Panel #1'))
      ).toBeVisible();

      // Scroll to the bottom
      await page.evaluate(() => {
        window.scrollTo(0, document.body.scrollHeight);
      });

      // The last panel should be visible...
      await expect(
        dashboardPage.getByGrafanaSelector(selectors.components.Panels.Panel.title('Panel #50'))
      ).toBeVisible();

      // Then we open and close the panel editor
      await clickPanelAction(dashboardPage, selectors, 'Panel #50', 'Edit visualization (e)');

      // Go back to dashboard
      await dashboardPage
        .getByGrafanaSelector(selectors.components.NavToolbar.editDashboard.backToDashboardButton)
        .click();

      // The last panel should still be visible!
      await expect(
        dashboardPage.getByGrafanaSelector(selectors.components.Panels.Panel.title('Panel #50'))
      ).toBeVisible();
    });
  }
);
