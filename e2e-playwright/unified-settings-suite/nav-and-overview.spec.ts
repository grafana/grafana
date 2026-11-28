import { expect, test } from '@playwright/test';

import { adminNav, login, openSettingsOverview, shot, sidePanelSearch } from './helpers';

test.describe('unified settings: navigation and overview', () => {
  test.beforeEach(async ({ page }) => {
    await login(page);
    await openSettingsOverview(page);
  });

  test('side panel: the search box, then General led by Default preferences, then the topic groups', async ({
    page,
  }) => {
    const nav = adminNav(page);
    const box = sidePanelSearch(page);
    await expect(box).toBeVisible();
    const boxFirst = await box.evaluate((input) => {
      const heading = input.closest('nav')?.querySelector('h2');
      return Boolean(heading && input.compareDocumentPosition(heading) & Node.DOCUMENT_POSITION_FOLLOWING);
    });
    expect(boxFirst, 'the search box comes before the first group').toBe(true);

    const lines = (await nav.innerText())
      .split('\n')
      .map((line) => line.trim())
      .filter(Boolean);
    const at = (text: string) => {
      const index = lines.indexOf(text);
      expect(index, `"${text}" in the Administration nav: ${lines.join(' | ')}`).toBeGreaterThanOrEqual(0);
      return index;
    };
    expect(lines[0]).toBe('General');
    expect(at('Default preferences')).toBe(at('General') + 1);
    await expect(nav.getByRole('link', { name: 'Default preferences', exact: true })).toHaveAttribute(
      'href',
      '/admin/plugin-settings/grafana/org-preferences'
    );
    for (const group of ['AI', 'Observability']) {
      expect(at(group)).toBeGreaterThan(at('Users and access'));
    }
    expect(at('LLM')).toBeGreaterThan(at('AI'));
    expect(at('LLM')).toBeLessThan(at('Observability'));

    // The overview is reached from the box and the breadcrumb, not from a nav item of its own
    await expect(nav.locator('[aria-current="page"]')).toHaveCount(0);
    await expect(page.getByRole('navigation', { name: 'Breadcrumbs' })).toContainText('Search settings');
    await shot(page, 'overview');
  });

  test('side panel search shows results in place of the nav, Escape brings the nav back', async ({ page }) => {
    const nav = adminNav(page);
    const box = sidePanelSearch(page);
    await box.fill('llm');
    const results = nav.getByRole('list', { name: 'Search results' });
    await expect(results.getByRole('link', { name: /LLM/ }).first()).toBeVisible();
    await expect(nav.getByRole('heading', { name: 'General' })).toBeHidden();

    await box.press('Escape');
    await expect(box).toHaveValue('');
    await expect(results).toBeHidden();
    await expect(nav.getByRole('link', { name: 'LLM', exact: true })).toBeVisible();

    // Enter opens the overview with the query
    await box.fill('llm');
    await box.press('Enter');
    await expect(page).toHaveURL(/\/admin\/plugin-settings\?q=llm$/);
  });

  test('clicking LLM opens its settings page and marks it current', async ({ page }) => {
    const nav = adminNav(page);
    await nav.getByRole('link', { name: 'LLM', exact: true }).click();
    await expect(page).toHaveURL(/\/admin\/plugin-settings\/grafana-llm-app(\?|#|$)/);
    await expect(page.locator('form[aria-label]')).toBeVisible();
    await expect(nav.getByRole('link', { name: 'LLM', exact: true })).toHaveAttribute('aria-current', 'page');
    await expect(nav.locator('[aria-current="page"]')).toHaveCount(1);
    await shot(page, 'llm-page');
  });

  test('a plugin with several pages is one nav item and several overview cards', async ({ page }) => {
    const nav = adminNav(page);
    await expect(nav.getByRole('link', { name: 'Synthetics', exact: true })).toHaveCount(1);
    const cards = page.getByRole('main').locator('a[href^="/a/grafana-synthetic-monitoring-app/"]');
    await expect(cards).toHaveCount(3);
    const titles = (await cards.allInnerTexts()).map((text) => text.split('\n')[0].trim());
    expect(titles.sort()).toEqual(['Access tokens', 'Configuration', 'Secrets']);
  });

  test('command palette finds the Agenthub settings under Administration and opens them', async ({ page }) => {
    await page.keyboard.press('Control+k');
    const input = page.getByPlaceholder(/search or jump to/i);
    await expect(input).toBeVisible();
    await input.fill('Agenthub');
    const option = page.getByRole('option').filter({ hasText: 'Administration > AI' });
    await expect(option).toHaveCount(1);
    await option.click();
    await expect(page).toHaveURL(/\/admin\/plugin-settings\/grafana-agenthub-app(\?|#|$)/);
    await expect(page.locator('form[aria-label]')).toBeVisible();
  });
});
