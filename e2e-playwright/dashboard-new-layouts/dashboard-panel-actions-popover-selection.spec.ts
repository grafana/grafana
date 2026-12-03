import { test, expect } from './fixtures';

const DASHBOARD_UID = 'gdev-view-panel-tests';
const PANEL_TITLE = 'Time series panel';

test.use({
  featureToggles: {
    dashboardNewLayouts: true,
  },
  openFeature: {
    flags: {
      'grafana.panelActionsPopover': true,
      // Selecting a panel then doesn't open the sidebar, so the panel stays under the pointer
      'grafana.dashboardSidebarExplicitOpen': true,
    },
  },
});

test.describe('Panel actions popover and panel selection', { tag: ['@dashboards'] }, () => {
  test('selecting a panel by clicking its header keeps the popover open', async ({
    gotoDashboardPage,
    controls,
    panels,
  }) => {
    await gotoDashboardPage({ uid: DASHBOARD_UID });
    await controls.enterEditMode();

    await panels.openActionsPopover(PANEL_TITLE);
    await expect(panels.getActionsPopover()).toBeVisible();

    await panels.selectByTitle(PANEL_TITLE);

    // The popover used to close as the selection settled, so check it once the panel is selected
    await expect(panels.getPanel(PANEL_TITLE)).toHaveClass(/dashboard-selected-element/);
    await expect(panels.getActionsPopover().getByRole('button', { name: 'Duplicate' })).toBeVisible();
  });
});
