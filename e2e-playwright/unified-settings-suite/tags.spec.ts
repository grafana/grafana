import { expect, test, type Page } from '@playwright/test';

import { adminNav, login, openSettingsOverview, searchBox, shot, sidePanelSearch } from './helpers';

const results = (page: Page) => page.getByRole('main').getByRole('list', { name: 'Search results' });
// Result rows only: each row holds a list of its tags too
const rows = (page: Page) => results(page).locator(':scope > li');
const row = (page: Page, title: string) =>
  rows(page).filter({ has: page.getByRole('link', { name: title, exact: true }) });
const tagButton = (tag: string) => ({ name: `Search for ${tag}`, exact: true });

test.describe('unified settings: tags', () => {
  test.beforeEach(async ({ page }) => {
    await login(page);
    await openSettingsOverview(page);
  });

  test('the plugin name finds every setting of the plugin, each tagged with it', async ({ page }) => {
    await searchBox(page).fill('settings reference');
    // Fields arrive with the schemas, all at once
    await expect(results(page).getByText('Setting', { exact: true }).first()).toBeVisible();
    const count = await rows(page).count();
    expect(count).toBeGreaterThan(10);
    await expect(results(page).getByRole('button', tagButton('Settings reference'))).toHaveCount(count);
    await expect(row(page, 'API key').getByRole('button')).toHaveText(['Settings reference', 'Security']);
    await shot(page, 'tags-plugin-name');

    // A hyphenated term is matched as typed
    await searchBox(page).fill('grafana-pocsettings-app');
    await expect(row(page, 'Settings reference')).toBeVisible();
  });

  test('a tag from the schema finds its fields, and clicking a tag searches for it', async ({ page }) => {
    await searchBox(page).fill('security');
    const tagged = rows(page).filter({ has: page.getByRole('button', tagButton('Security')) });
    await expect(tagged.getByRole('link')).toHaveText(['API key', 'Authentication']);
    await shot(page, 'tags-schema-tag');

    await row(page, 'API key').getByRole('button', tagButton('Security')).click();
    await expect(searchBox(page)).toHaveValue('Security');
    await expect(page).toHaveURL(/[?&]q=Security(&|$)/);

    await row(page, 'API key').getByRole('button', tagButton('Settings reference')).click();
    await expect(searchBox(page)).toHaveValue('Settings reference');
    await expect(row(page, 'Service URL')).toBeVisible();
  });

  test('the side panel finds a field by its tag and opens it', async ({ page }) => {
    await sidePanelSearch(page).fill('network');
    const found = adminNav(page).getByRole('list', { name: 'Search results' }).getByRole('link');
    await expect(found.filter({ hasText: 'Service URL' })).toBeVisible();
    await expect(found.filter({ hasText: 'Cluster' })).toBeVisible();

    await found.filter({ hasText: 'Service URL' }).click();
    await expect(page).toHaveURL(/#url$/);
    await expect(page.locator('#settings-field-url')).toBeVisible();
    await expect(page.locator('#settings-field-url :focus, #settings-field-url:focus-within').first()).toBeVisible();
  });
});
