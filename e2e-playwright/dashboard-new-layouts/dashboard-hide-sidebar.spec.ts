import { expect, test } from './fixtures';
import { PINNED_FLAGS } from './pinnedFlags';

test.use({
  openFeature: { flags: PINNED_FLAGS },
  viewport: { width: 1920, height: 1080 },
});

const PAGE_UNDER_TEST = '5SdHCadmz/panel-tests-graph';

test.describe(
  'Dashboard hide sidebar',
  {
    tag: ['@dashboards'],
  },
  () => {
    test('hide button is available in view mode on desktop', async ({ gotoDashboardPage, sidebar }) => {
      await gotoDashboardPage({ uid: PAGE_UNDER_TEST });
      await expect(sidebar.getContainer()).toBeVisible();
      await expect(sidebar.toolbar.getVisibilityToggle()).toBeVisible();
    });

    test('hide button is available in edit mode on desktop', async ({ gotoDashboardPage, controls, sidebar }) => {
      await gotoDashboardPage({ uid: PAGE_UNDER_TEST });
      await controls.enterEditMode();

      await expect(sidebar.getContainer()).toBeVisible();
      await expect(sidebar.toolbar.getVisibilityToggle()).toBeVisible();
    });

    test('clicking hide in view mode hides the sidebar and shows the toggle', async ({
      gotoDashboardPage,
      sidebar,
    }) => {
      await gotoDashboardPage({ uid: PAGE_UNDER_TEST });
      await sidebar.toolbar.getVisibilityToggle().click();

      await expect(sidebar.getContainer()).not.toBeVisible();
      // The show toggle (rendered when hidden) remains so the user can re-show
      await expect(sidebar.toolbar.getVisibilityToggle()).toBeVisible();
    });

    test('clicking show re-displays the sidebar after hiding it', async ({ gotoDashboardPage, sidebar }) => {
      await gotoDashboardPage({ uid: PAGE_UNDER_TEST });
      await sidebar.toolbar.getVisibilityToggle().click();
      await expect(sidebar.getContainer()).not.toBeVisible();

      await sidebar.toolbar.getVisibilityToggle().click();
      await expect(sidebar.getContainer()).toBeVisible();
    });

    test('hidden state is shared between view mode and edit mode', async ({ gotoDashboardPage, controls, sidebar }) => {
      await gotoDashboardPage({ uid: PAGE_UNDER_TEST });
      // Hide in view mode
      await sidebar.toolbar.getVisibilityToggle().click();
      await expect(sidebar.getContainer()).not.toBeVisible();

      // Enter edit mode — sidebar should still be hidden
      await controls.enterEditMode();
      await expect(sidebar.getContainer()).not.toBeVisible();
      await expect(sidebar.toolbar.getVisibilityToggle()).toBeVisible();
    });

    test('opening panel settings temporarily reveals the hidden sidebar and closing the pane hides it again', async ({
      gotoDashboardPage,
      controls,
      sidebar,
      panels,
    }) => {
      await gotoDashboardPage({ uid: PAGE_UNDER_TEST });
      // Enter edit mode
      await controls.enterEditMode();

      await expect(sidebar.getContainer()).toBeVisible();

      // Hide the sidebar
      await sidebar.toolbar.getVisibilityToggle().click();
      await expect(sidebar.getContainer()).not.toBeVisible();

      // Open the settings of a panel — sidebar should reappear temporarily
      await panels.openSettings('No Data Points Warning');

      await expect(sidebar.getContainer()).toBeVisible();
      // The dock toggle is hidden during temp-show — the user shouldn't dock from this state
      await expect(sidebar.getDockToggle()).not.toBeVisible();

      // Close the pane (de-select) via the X button — sidebar should re-hide
      await sidebar.closePane();

      await expect(sidebar.getContainer()).not.toBeVisible();
      await expect(sidebar.toolbar.getVisibilityToggle()).toBeVisible();
    });
  }
);
