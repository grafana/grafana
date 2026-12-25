import type { Locator } from '@playwright/test';

import { selectors } from '@grafana/e2e-selectors';
import { test, expect } from '@grafana/plugin-e2e';

import { version } from '../../package.json';

test.use({ grafanaVersion: version });

test('hover-only header actions use space only while hovered or keyboard focused', async ({ page }) => {
  await page.goto('/iframe.html?id=plugins-panelchrome--group-by-header&viewMode=story');
  const panels = page.getByRole('region', { name: /^Panel title \d+$/ });
  const toggle = page.getByRole('button', { name: 'Toggle grouping' });
  const titleWidths = () =>
    panels.getByRole('heading').evaluateAll((titles) => titles.map((title) => title.getBoundingClientRect().width));

  await expect(panels).toHaveCount(3);
  await expect(panels.first().getByRole('heading')).toBeVisible();
  const withGrouping = await titleWidths();
  await toggle.click();
  const withoutGrouping = await titleWidths();
  expect(withGrouping).toEqual(withoutGrouping);
  expect(withGrouping[0]).toBeGreaterThan(0);

  await toggle.click();
  const panel = panels.nth(1);
  const groupBy = panel.getByRole('button', { name: 'Group by', exact: true });
  await expect(groupBy).toBeHidden();
  await panel.hover();
  await expect(groupBy).toBeVisible();
  expect((await titleWidths())[1]).toBeLessThan(withoutGrouping[1]);
  await toggle.hover();
  await expect(groupBy).toBeHidden();
  expect(await titleWidths()).toEqual(withoutGrouping);

  await toggle.focus();
  await page.keyboard.press('Tab');
  await expect(panels.first()).toBeFocused();
  await expect(panels.first().getByRole('button', { name: 'Group by', exact: true })).toBeVisible();
  await panel.focus();
  // The title is a tab stop only after the revealed action makes it truncate and its tooltip trigger renders.
  await expect(panel.getByRole('heading')).toHaveAttribute('tabindex', '0');
  await page.keyboard.press('Tab');
  await expect(panel.getByRole('heading')).toBeFocused();
  await page.keyboard.press('Tab');
  await expect(page.getByRole('tooltip', { name: 'Panel description', exact: true })).toHaveText('Panel description');
  await page.keyboard.press('Tab');
  await expect(panel.getByRole('button', { name: 'Group by', exact: true })).toBeFocused();
  await page.keyboard.press('Tab');
  const menu = panel.getByRole('button', { name: /Menu for panel/ });
  await expect(menu).toBeFocused();
  await page.keyboard.press('Enter');
  await expect(page.getByRole('menuitem', { name: 'View', exact: true })).toBeVisible();
});

test('hover actions stay in the header and leave descriptions clickable', async ({ page }) => {
  await page.goto('/iframe.html?id=plugins-panelchrome--group-by-header&viewMode=story');
  const panels = page.getByRole('region', { name: /^Panel title \d+$/ });
  const tooltip = page.getByRole('tooltip', { name: 'Panel description', exact: true });

  await expect(panels).toHaveCount(3);
  for (const panel of await panels.all()) {
    await panel.getByTestId('title-items-container').click();
    await expect(tooltip).toBeVisible();
    const action = await panel.getByRole('button', { name: 'Group by', exact: true }).boundingBox();
    const header = await panel.getByTestId(selectors.components.Panels.Panel.headerContainer).boundingBox();
    const description = await panel.getByTestId('title-items-container').boundingBox();
    expect(action!.y).toBeGreaterThanOrEqual(header!.y);
    expect(action!.y + action!.height).toBeLessThanOrEqual(header!.y + header!.height);
    expect(description!.x + description!.width).toBeLessThanOrEqual(action!.x);
    await page.getByRole('button', { name: 'Toggle grouping' }).hover();
    await expect(tooltip).toBeHidden();
  }
});

test('normal header actions stay visible and hover headers retain their actions', async ({ page }) => {
  await page.goto('/iframe.html?id=plugins-panelchrome--examples&viewMode=story');
  const panel = page.getByTestId(selectors.components.Panels.Panel.title('Action and menu (should be rare)'));
  await expect(panel.getByRole('button', { name: 'Breakdown' })).toBeVisible();
  await panel.hover();
  const action = await panel.getByRole('button', { name: 'Breakdown' }).boundingBox();
  const menu = await panel.getByRole('button', { name: /Menu for panel/ }).boundingBox();
  expect(action!.x + action!.width).toBeLessThan(menu!.x);

  await page.goto('/iframe.html?id=plugins-panelchrome--examples-hover-header&viewMode=story');
  const hoverPanel = page.getByTestId(selectors.components.Panels.Panel.title('With link in hover header'));
  await hoverPanel.focus();
  await expect(hoverPanel.getByRole('link', { name: 'Error details' })).toBeVisible();
});

test('an open header popover keeps its anchor while its search input is used', async ({ page }) => {
  await page.goto('/iframe.html?id=plugins-panelchrome--group-by-header&viewMode=story');
  const panel = page.getByTestId(selectors.components.Panels.Panel.title('Panel title 210'));
  const groupBy = panel.getByRole('button', { name: 'Group by', exact: true });
  await panel.hover();
  await groupBy.click();
  const anchor = await groupBy.boundingBox();
  const search = page.getByRole('textbox', { name: 'Search group keys' });
  await search.click();
  await search.fill('cluster');
  await expect(search).toHaveValue('cluster');
  await expect(groupBy).toBeVisible();
  expect(await groupBy.boundingBox()).toEqual(anchor);
  await page.getByRole('button', { name: 'Close', exact: true }).click();
  await expect(search).toBeHidden();
  await expect(groupBy).toHaveAttribute('aria-expanded', 'false');
  const toggle = page.getByRole('button', { name: 'Toggle grouping' });
  await toggle.focus();
  await toggle.hover();
  await expect(groupBy).toBeHidden();
});

type ContentGeometry = {
  topOffset: number;
  height: number;
};

async function getContentGeometry(panel: Locator): Promise<ContentGeometry> {
  const content = panel.getByTestId(selectors.components.Panels.Panel.content);
  await expect(content).toBeVisible();
  const panelBox = await panel.boundingBox();
  const contentBox = await content.boundingBox();
  if (!panelBox || !contentBox) {
    throw new Error('Expected the panel and its content to be visible');
  }
  return { topOffset: contentBox.y - panelBox.y, height: contentBox.height };
}

// PanelChrome measures the subheader's height with a ResizeObserver after mount. Wait for the
// content geometry to stop changing so a stale first paint cannot hide a taller empty subheader.
async function getSettledContentGeometry(panel: Locator): Promise<ContentGeometry> {
  let previous = await getContentGeometry(panel);
  let stableReads = 0;
  await expect
    .poll(
      async () => {
        const current = await getContentGeometry(panel);
        const unchanged =
          Math.abs(current.topOffset - previous.topOffset) < 0.01 && Math.abs(current.height - previous.height) < 0.01;
        stableReads = unchanged ? stableReads + 1 : 0;
        previous = current;
        return stableReads;
      },
      { intervals: [50], timeout: 3000 }
    )
    .toBeGreaterThanOrEqual(3);
  return previous;
}

test('an empty subheader does not change the panel content position or height', async ({ page }) => {
  await page.goto('/iframe.html?id=plugins-panelchrome--empty-sub-header&viewMode=story');

  const title = 'Panel title';
  const panelWithoutSubheader = page
    .getByTestId('panel-without-subheader')
    .getByTestId(selectors.components.Panels.Panel.title(title));
  const panelWithEmptySubheader = page
    .getByTestId('panel-with-empty-subheader')
    .getByTestId(selectors.components.Panels.Panel.title(title));
  await expect(panelWithoutSubheader).toBeVisible();
  await expect(panelWithEmptySubheader).toBeVisible();

  const withoutSubheader = await getSettledContentGeometry(panelWithoutSubheader);
  const withEmptySubheader = await getSettledContentGeometry(panelWithEmptySubheader);

  expect(withoutSubheader.topOffset).toBeGreaterThan(0);
  expect(withoutSubheader.height).toBeGreaterThan(0);
  // Allow for subpixel rounding in the measured boxes; a padded empty subheader row costs 8px.
  expect(Math.abs(withEmptySubheader.topOffset - withoutSubheader.topOffset)).toBeLessThan(1);
  expect(Math.abs(withEmptySubheader.height - withoutSubheader.height)).toBeLessThan(1);
});
