import { test, expect } from '@grafana/plugin-e2e';

import { PINNED_FLAGS } from '../dashboard-new-layouts/pinnedFlags';

import { waitForTableLoad } from './table-utils';

test.use({
  openFeature: { flags: { ...PINNED_FLAGS, 'table.refresh': true } },
  viewport: { width: 1600, height: 1200 },
});

test.describe('Panels test: Table - ad-hoc range filters', { tag: ['@panels', '@table'] }, () => {
  test('previews a numeric range, keeps it across refresh and hiding, and clears it', async ({
    gotoDashboardPage,
    page,
    selectors,
  }) => {
    const dashboard = await gotoDashboardPage({
      uid: 'dcb9f5e9-8066-4397-889e-864b99555dbb',
      queryParams: new URLSearchParams({ viewPanel: 'panel-5', timezone: 'America/New_York' }),
    });
    await dashboard.getByGrafanaSelector(selectors.components.Sidebar.closePane).click();
    const panel = dashboard.getByGrafanaSelector(selectors.components.Panels.Panel.title('Apply to row - gradient'));
    const table = selectors.components.Panels.Visualization.TableNG;
    const range = table.Filters.Range;
    await waitForTableLoad(panel);
    await expect(panel.getByRole('row')).toHaveCount(11);
    await panel.getByRole('button', { name: 'Column options for A' }).click();
    await page.getByTestId(table.headerColumnMenu.filterItem).click();
    await expect(page.getByTestId(range.histogram)).toBeVisible();
    await page.getByTestId(range.minimumInput).fill('90');
    await page.getByTestId(range.maximumInput).fill('91');
    await expect(page.getByRole('status')).toHaveText('4 of 10 rows');
    await expect(panel.getByRole('row')).toHaveCount(11);
    await page.getByTestId(range.applyButton).click();
    await expect(panel.getByRole('row')).toHaveCount(5);
    // The raw-frame scenario refreshes in the browser without a datasource request.
    await page.getByRole('button', { name: 'Refresh', exact: true }).click();
    await expect(panel.getByRole('row')).toHaveCount(5);
    await panel.getByRole('button', { name: 'Column options for A' }).click();
    await page.getByTestId(table.headerColumnMenu.hideItem).click();
    await expect(panel.getByRole('button', { name: 'Column options for A' })).toBeHidden();
    await expect(panel.getByRole('row')).toHaveCount(5);
    await panel.getByRole('button', { name: 'Column options for Time' }).click();
    await page.getByTestId(table.headerColumnMenu.manageColumnsItem).click();
    await panel.getByTestId(table.columnsSidebar.row('A')).getByRole('checkbox').click({ force: true });
    await panel.getByRole('button', { name: 'Column options for A' }).click();
    await page.getByTestId(table.headerColumnMenu.filterItem).click();
    await page.getByTestId(range.clearButton).click();
    await expect(panel.getByRole('row')).toHaveCount(11);
  });

  test(
    'supports keyboard range editing with an accessible popup',
    { tag: ['@a11y'] },
    async ({ gotoDashboardPage, page, selectors, scanForA11yViolations }) => {
      const dashboard = await gotoDashboardPage({
        uid: 'dcb9f5e9-8066-4397-889e-864b99555dbb',
        queryParams: new URLSearchParams({ viewPanel: 'panel-5', timezone: 'America/New_York' }),
      });
      await dashboard.getByGrafanaSelector(selectors.components.Sidebar.closePane).click();
      const panel = dashboard.getByGrafanaSelector(selectors.components.Panels.Panel.title('Apply to row - gradient'));
      const table = selectors.components.Panels.Visualization.TableNG;
      await waitForTableLoad(panel);
      await panel.getByRole('button', { name: 'Column options for A' }).click();
      await page.getByTestId(table.headerColumnMenu.filterItem).click();
      await expect(page.getByTestId(table.Filters.Range.minimumInput)).toBeFocused();
      await page.getByRole('slider', { name: 'Minimum', exact: true }).press('ArrowRight');
      await expect(page.getByTestId(table.Filters.Range.minimumInput)).not.toHaveValue('');
      const report = await scanForA11yViolations({
        include: `[data-testid="${table.Filters.Container}"]`,
        options: { runOnly: ['wcag2a', 'wcag2aa', 'wcag21a', 'wcag21aa', 'best-practice'] },
      });
      expect(report.violations).toEqual([]);
      await page.keyboard.press('Escape');
      await expect(panel.getByRole('button', { name: 'Column options for A' })).toBeFocused();
    }
  );

  test('keeps the numeric filter open after dragging a slider handle outside the popup', async ({
    gotoDashboardPage,
    page,
    selectors,
  }) => {
    const dashboard = await gotoDashboardPage({
      uid: 'dcb9f5e9-8066-4397-889e-864b99555dbb',
      queryParams: new URLSearchParams({ viewPanel: 'panel-5' }),
    });
    await dashboard.getByGrafanaSelector(selectors.components.Sidebar.closePane).click();
    const panel = dashboard.getByGrafanaSelector(selectors.components.Panels.Panel.title('Apply to row - gradient'));
    const table = selectors.components.Panels.Visualization.TableNG;
    await waitForTableLoad(panel);
    await panel.getByRole('button', { name: 'Column options for A' }).click();
    await page.getByTestId(table.headerColumnMenu.filterItem).click();

    const popup = page.getByTestId(table.Filters.Container);
    const handle = page.getByRole('slider', { name: 'Minimum' });
    const handleBox = await handle.boundingBox();
    const popupBox = await popup.boundingBox();
    if (!handleBox || !popupBox) {
      throw new Error('Numeric range slider and filter popup must be visible');
    }
    await page.mouse.move(handleBox.x + handleBox.width / 2, handleBox.y + handleBox.height / 2);
    await page.mouse.down();
    await page.mouse.move(popupBox.x - 30, handleBox.y + handleBox.height / 2, { steps: 5 });
    await page.mouse.up();

    await expect(popup).toBeVisible();
    await page.mouse.click(popupBox.x - 30, handleBox.y + handleBox.height / 2);
    await expect(popup).toBeHidden();
  });

  test('sizes string filters to visible values within the popup width limits', async ({
    gotoDashboardPage,
    page,
    selectors,
  }) => {
    const dashboard = await gotoDashboardPage({
      uid: 'dcb9f5e9-8066-4397-889e-864b99555dbb',
      queryParams: new URLSearchParams({ viewPanel: 'panel-1' }),
    });
    await dashboard.getByGrafanaSelector(selectors.components.Sidebar.closePane).click();
    const panel = dashboard.getByGrafanaSelector(selectors.components.Panels.Panel.title('Table - Kitchen Sink'));
    const table = selectors.components.Panels.Visualization.TableNG;
    await waitForTableLoad(panel);

    await panel.getByRole('button', { name: 'Column options for Info' }).click();
    await page.getByTestId(table.headerColumnMenu.filterItem).click();
    const popup = page.getByTestId(table.Filters.Container);
    await expect(popup).toBeVisible();
    await expect(popup).toHaveCSS('width', '280px');
    await expect(popup.getByPlaceholder('Filter values')).toBeFocused();

    await page.keyboard.press('Escape');
    await expect(popup).toBeHidden();
    await panel.getByRole('button', { name: 'Column options for Long Text' }).click();
    await page.getByTestId(table.headerColumnMenu.filterItem).click();
    await expect(popup).toBeVisible();
    await expect(popup).toHaveCSS('width', '360px');
    await expect(popup.getByRole('checkbox', { name: /Lorem ipsum dolor sit amet/ })).toBeVisible();
  });

  test('applies absolute date bounds in the dashboard timezone', async ({ gotoDashboardPage, page, selectors }) => {
    const dashboard = await gotoDashboardPage({
      uid: 'dcb9f5e9-8066-4397-889e-864b99555dbb',
      queryParams: new URLSearchParams({ viewPanel: 'panel-5', timezone: 'America/New_York' }),
    });
    await dashboard.getByGrafanaSelector(selectors.components.Sidebar.closePane).click();
    const panel = dashboard.getByGrafanaSelector(selectors.components.Panels.Panel.title('Apply to row - gradient'));
    const table = selectors.components.Panels.Visualization.TableNG;
    await waitForTableLoad(panel);
    await panel.getByRole('button', { name: 'Column options for Time' }).click();
    await page.getByTestId(table.headerColumnMenu.filterItem).click();
    await expect(page.getByTestId(table.Filters.Range.minimumInput)).toHaveAttribute(
      'placeholder',
      '2025-08-07 11:03:28.785'
    );
    await expect(page.getByTestId(table.Filters.Range.maximumInput)).toHaveAttribute(
      'placeholder',
      '2025-08-07 15:33:28.785'
    );
    await expect(page.getByTestId(table.Filters.Range.minimumInput).locator('..').locator('..')).toHaveCSS(
      'width',
      '240px'
    );
    await page.getByTestId(table.Filters.Range.minimumInput).fill('2025-08-07 11:00:00.000');
    await page.getByTestId(table.Filters.Range.maximumInput).fill('2025-08-07 12:30:00.000');
    await expect(page.getByTestId(table.Filters.Range.minimumInput)).toHaveJSProperty('scrollLeft', 0);
    await expect(page.getByTestId(table.Filters.Range.maximumInput)).toHaveJSProperty('scrollLeft', 0);
    await expect(page.getByRole('status')).toHaveText('3 of 10 rows');
    await page.getByTestId(table.Filters.Range.applyButton).click();
    await expect(panel.getByRole('row')).toHaveCount(4);
  });
});
