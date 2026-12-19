import { type Page } from '@playwright/test';

import { type Components, type DashboardPage, type E2ESelectorGroups } from '@grafana/plugin-e2e';

import { expect, test } from './fixtures';
import { Controls, Panels, Sidebar } from './page-objects';
import { PINNED_FLAGS } from './pinnedFlags';

test.use({ openFeature: { flags: PINNED_FLAGS } });

const PAGE_UNDER_TEST = '5SdHCadmz/panel-tests-graph';

test.describe(
  'Dashboard edit - Panel title and description',
  {
    tag: ['@dashboards'],
  },
  () => {
    test('can edit panel title and description', async ({ gotoDashboardPage, page, controls, sidebar, panels }) => {
      await gotoDashboardPage({ uid: PAGE_UNDER_TEST });
      await controls.enterEditMode();

      const oldTitle = /^No Data Points Warning$/;
      await panels.selectByTitle(oldTitle);

      const titleInput = sidebar.panelOptions.getTitleInput();
      await expect(titleInput).toHaveValue(oldTitle);

      const newTitle = `New panel title (${Date.now()})`;
      await titleInput.fill(newTitle);

      const newDescription = `New panel description (${Date.now()})`;
      await sidebar.panelOptions.getDescriptionTextarea().fill(newDescription);

      await expect(panels.getHeader(oldTitle)).toBeHidden();

      const header = panels.getHeader(newTitle);
      await expect(header).toBeVisible();
    });

    test('can edit panel description', async ({ gotoDashboardPage, selectors, page, components }) => {
      const dashboardPage = await gotoDashboardPage({ uid: PAGE_UNDER_TEST });

      const { controls, panel, sidebar } = getTestObjects(page, dashboardPage, selectors, components);

      await controls.enterEditMode();

      await panel.selectByTitle(/^No Data Points Warning$/);

      const newDescription = `New panel description (${Date.now()})`;
      await sidebar.panelOptions.getDescriptionTextarea().fill(newDescription);

      const header = panel.getHeader(/^No Data Points Warning$/);

      // Reveal description tooltip and check that its value is as expected
      const descriptionIcon = header.locator('[data-testid="title-items-container"] > span').first();
      await descriptionIcon.hover();
      await expect(page.getByRole('tooltip')).toHaveText(newDescription);
    });

    test('can switch to a short subtitle without adding a tab stop', async ({
      gotoDashboardPage,
      page,
      controls,
      panels,
      sidebar,
    }) => {
      await gotoDashboardPage({ uid: PAGE_UNDER_TEST });
      await controls.enterEditMode();
      const title = 'No Data Points Warning';
      await panels.selectByTitle(title);
      const panel = panels.getPanel(title);

      await sidebar.panelOptions.getDescriptionTextarea().fill('test description');
      await sidebar.panelOptions.getSubtitleSwitch().click();

      await expect(panel.getByText('test description', { exact: true })).toBeInViewport();
      await panel.focus();
      await page.keyboard.press('Tab');
      await expect(panel.getByRole('button', { name: 'Menu for panel No Data Points Warning' })).toBeFocused();
      await page.keyboard.press('Tab');
      // A subtitle that fits gets no role, label or tab stop, so the next Tab leaves this no-data panel.
      await expect(panel.getByRole('group', { name: 'Panel description' })).toHaveCount(0);
      await expect.poll(() => panel.evaluate((element) => element.contains(document.activeElement))).toBe(false);
    });

    test('can tab to a long plain-text subtitle and scroll to the last line', async ({
      gotoDashboardPage,
      page,
      controls,
      panels,
      sidebar,
    }) => {
      await gotoDashboardPage({ uid: PAGE_UNDER_TEST });
      await controls.enterEditMode();
      const title = 'No Data Points Warning';
      await panels.selectByTitle(title);
      const panel = panels.getPanel(title);
      const endLine = 'Last line of the description.';

      await sidebar.panelOptions
        .getDescriptionTextarea()
        .fill(['Reading the chart.', ...Array(16).fill('Details about the chart.'), endLine].join('\n\n'));
      await sidebar.panelOptions.getSubtitleSwitch().click();

      const description = panel.getByRole('group', { name: 'Panel description' });
      await expect(description.getByText('Reading the chart.', { exact: true })).toBeInViewport({ ratio: 0.99 });
      const end = description.getByText(endLine, { exact: true });
      await expect(end).not.toBeInViewport();

      await panel.focus();
      await page.keyboard.press('Tab');
      await expect(panel.getByRole('button', { name: 'Menu for panel No Data Points Warning' })).toBeFocused();
      await page.keyboard.press('Tab');
      await expect(description).toBeFocused();
      await page.keyboard.press('ArrowDown');
      await expect.poll(() => description.evaluate((element) => element.scrollTop)).toBeGreaterThan(0);
      await page.keyboard.press('End');
      await expect(end).toBeInViewport({ ratio: 0.99 });
    });

    test('can read both ends of a long inline description without crowding the plot', async ({
      gotoDashboardPage,
      page,
      controls,
      sidebar,
      panels,
    }) => {
      await gotoDashboardPage({ uid: PAGE_UNDER_TEST });
      await controls.enterEditMode();
      await panels.selectByTitle(/^No Data Points Warning$/);
      const panel = panels.getPanel('No Data Points Warning');

      const description = [
        '[Reading the chart](#start)',
        ...Array(16).fill('Details about the chart.'),
        '[More details](#end)',
      ];
      await sidebar.panelOptions.getDescriptionTextarea().fill(description.join('\n\n'));
      await sidebar.panelOptions.getSubtitleSwitch().click();

      const start = panel.getByRole('link', { name: 'Reading the chart' });
      await expect(start).toBeInViewport({ ratio: 1 });
      const plot = panels.getBody('No Data Points Warning');
      await expect.poll(async () => (await plot.boundingBox())?.height ?? 0).toBeGreaterThanOrEqual(100);

      const end = panel.getByRole('link', { name: 'More details' });
      await start.focus();
      await page.keyboard.press('Tab');
      await expect(end).toBeFocused();
      await expect(end).toBeInViewport({ ratio: 1 });
    });
  }
);
function getTestObjects(
  page: Page,
  dashboardPage: DashboardPage,
  selectors: E2ESelectorGroups,
  components: Components
) {
  const controls = new Controls({
    page,
    getByGrafanaSelector: dashboardPage.getByGrafanaSelector.bind(dashboardPage),
    selectors,
    components,
  });
  const panel = new Panels({
    page,
    getByGrafanaSelector: dashboardPage.getByGrafanaSelector.bind(dashboardPage),
    selectors,
    components,
  });
  const sidebar = new Sidebar({
    page,
    getByGrafanaSelector: dashboardPage.getByGrafanaSelector.bind(dashboardPage),
    selectors,
    components,
  });
  return { controls, panel, sidebar };
}
