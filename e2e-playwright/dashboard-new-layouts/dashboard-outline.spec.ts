import { expect, test } from './fixtures';
import { PINNED_FLAGS } from './pinnedFlags';

test.use({ openFeature: { flags: PINNED_FLAGS } });

const PAGE_UNDER_TEST = 'edediimbjhdz4b/a-tall-dashboard';

test.describe(
  'Dashboard Outline',
  {
    tag: ['@dashboards'],
  },
  () => {
    test('can use dashboard outline', async ({ gotoDashboardPage, selectors, page, controls, sidebar }) => {
      const dashboardPage = await gotoDashboardPage({ uid: PAGE_UNDER_TEST });
      await controls.enterEditMode();
      await sidebar.toolbar.clickButton('Outline');

      // Should be able to click Variables item in outline to see add variable button
      await sidebar.contentOutline.clickItem('Variables');
      await expect(
        dashboardPage.getByGrafanaSelector(selectors.components.PanelEditor.ElementEditPane.addVariableButton)
      ).toBeVisible();

      await sidebar.toolbar.clickButton('Outline');

      // Clicking a panel should scroll that panel in view
      await expect(page.getByText('Dashboard panel 48')).not.toBeInViewport();

      await sidebar.contentOutline.clickItem('Panel #48');
      await expect(page.getByText('Dashboard panel 48')).toBeInViewport();
    });

    test('outline expanded state persists after closing and reopening the pane', async ({
      gotoDashboardPage,
      controls,
      sidebar,
    }) => {
      await gotoDashboardPage({ uid: PAGE_UNDER_TEST });
      await controls.enterEditMode();
      await sidebar.toolbar.clickButton('Outline');

      const outlineTree = sidebar.contentOutline.getTree();
      const emptyIndicator = outlineTree.getByText('(empty)').first();

      await expect(emptyIndicator).not.toBeVisible();

      await sidebar.contentOutline.toggleNode('Variables');
      await expect(emptyIndicator).toBeVisible();

      await sidebar.toolbar.clickButton('Outline');
      await expect(outlineTree).not.toBeVisible();

      await sidebar.toolbar.clickButton('Outline');
      await expect(emptyIndicator).toBeVisible();
    });

    test('outline expanded state persists after discarding edit mode changes', async ({
      gotoDashboardPage,
      selectors,
      controls,
      panels,
      sidebar,
    }) => {
      const dashboardPage = await gotoDashboardPage({ uid: PAGE_UNDER_TEST });
      await controls.enterEditMode();

      await panels.selectByTitle('Panel #1');
      await sidebar.panelOptions.setTitle('Renamed panel');
      await sidebar.toolbar.clickButton('Outline');
      await expect(sidebar.contentOutline.getItem('Renamed panel')).toBeVisible();

      const emptyIndicator = sidebar.contentOutline.getTree().getByText('(empty)').first();
      await sidebar.contentOutline.toggleNode('Variables');
      await expect(emptyIndicator).toBeVisible();

      // Exit edit only prompts once the change tracker has marked the dashboard dirty.
      await expect(
        dashboardPage.getByGrafanaSelector(selectors.components.NavToolbar.editDashboard.saveButton)
      ).toHaveAttribute('data-testactive');
      await controls.exitEditMode({ discardChanges: true });

      await controls.enterEditMode();
      await sidebar.toolbar.clickButton('Outline');
      await expect(sidebar.contentOutline.getItem('Panel #1')).toBeVisible();
      await expect(emptyIndicator).toBeVisible();
    });
  }
);
