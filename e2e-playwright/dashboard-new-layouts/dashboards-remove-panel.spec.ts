import { expect, test } from './fixtures';
import { PINNED_FLAGS } from './pinnedFlags';

const PAGE_UNDER_TEST = 'edediimbjhdz4b/a-tall-dashboard';

test.use({
  openFeature: { flags: PINNED_FLAGS },
  viewport: { width: 1920, height: 1080 },
});

test.describe(
  'Dashboard panels',
  {
    tag: ['@dashboards'],
  },
  () => {
    test('can remove a panel', async ({ gotoDashboardPage, selectors, page, controls, sidebar, panels }) => {
      const dashboardPage = await gotoDashboardPage({ uid: PAGE_UNDER_TEST });
      await controls.enterEditMode();

      const panelTitle = /^Panel #1$/;
      await panels.openSettings(panelTitle);

      await sidebar.deleteSelection();

      await expect(page.getByRole('dialog', { name: 'Delete panel?' })).toBeVisible();
      await dashboardPage.getByGrafanaSelector(selectors.pages.ConfirmModal.delete).click();

      await expect(panels.getHeader(panelTitle)).toBeHidden();
    });

    test('can remove several panels at once', async ({
      gotoDashboardPage,
      selectors,
      page,
      controls,
      sidebar,
      panels,
    }) => {
      const dashboardPage = await gotoDashboardPage({ uid: PAGE_UNDER_TEST });
      await controls.enterEditMode();

      const panelTitles = [/^Panel #1$/, /^Panel #2$/, /^Panel #3$/];
      await panels.selectByTitle(panelTitles);
      await panels.clickActionsPopoverButton(panelTitles[2], 'Delete');

      await expect(page.getByRole('dialog', { name: 'Multiple panels' })).toBeVisible();
      await dashboardPage.getByGrafanaSelector(selectors.pages.ConfirmModal.delete).click();

      for (const panelTitle of panelTitles) {
        await expect(panels.getHeader(panelTitle)).toBeHidden();
      }
    });
  }
);
