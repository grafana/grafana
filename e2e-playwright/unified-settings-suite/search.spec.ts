import { expect, test } from '@playwright/test';

import { login, openSettingsOverview, searchBox, shot } from './helpers';

test.describe('unified settings: field search', () => {
  test('"token" finds field-level results from several plugins and deep-links to the field', async ({ page }) => {
    await login(page);
    await openSettingsOverview(page);
    await searchBox(page).fill('token');

    const results = page.getByRole('list', { name: 'Search results' });
    await expect(results).toBeVisible();
    const fieldResults = results.getByRole('listitem').filter({ has: page.getByText('Setting', { exact: true }) });
    await expect(fieldResults.first()).toBeVisible();
    expect(await fieldResults.count()).toBeGreaterThanOrEqual(1);

    const hrefs = await fieldResults
      .getByRole('link')
      .evaluateAll((els) => els.map((el) => el.getAttribute('href') ?? ''));
    const plugins = new Set(hrefs.map((href) => /\/admin\/plugin-settings\/([^#/?]+)/.exec(href)?.[1]).filter(Boolean));
    expect(plugins.size, `plugins with a field result: ${hrefs.join(', ')}`).toBeGreaterThanOrEqual(2);
    await shot(page, 'search-token');

    const target = hrefs.find((href) => href.includes('#'))!;
    expect(target, 'a field result with a #fieldKey link').toBeTruthy();
    const fieldKey = decodeURIComponent(target.split('#')[1]);
    await fieldResults
      .getByRole('link')
      .and(page.locator(`[href="${target}"]`))
      .first()
      .click();

    await expect(page).toHaveURL(new RegExp(`#${fieldKey}$`));
    await expect(page.locator('form[aria-label]')).toBeVisible();
    await expect(page.locator(`#settings-field-${fieldKey}`)).toBeVisible();
    await expect(
      page.locator(`#settings-field-${fieldKey} :focus, #settings-field-${fieldKey}:focus-within`).first()
    ).toBeVisible();
    await shot(page, 'search-deeplink');
  });
});
