import { expect, test } from '@playwright/test';

import { adminNav, login, openSettingsOverview, shot } from './helpers';

test.describe('unified settings: navigation and overview', () => {
  test.beforeEach(async ({ page }) => {
    await login(page);
    await openSettingsOverview(page);
  });

  test('side panel lists Search settings after Default preferences, then topic groups', async ({ page }) => {
    const nav = adminNav(page);
    await expect(nav.getByRole('link', { name: 'Search settings' })).toHaveAttribute('aria-current', 'page');
    const lines = (await nav.innerText())
      .split('\n')
      .map((line) => line.trim())
      .filter(Boolean);
    const at = (text: string) => {
      const index = lines.indexOf(text);
      expect(index, `"${text}" in the Administration nav: ${lines.join(' | ')}`).toBeGreaterThanOrEqual(0);
      return index;
    };
    expect(at('Search settings')).toBe(at('Default preferences') + 1);
    for (const group of ['AI', 'Observability']) {
      expect(at(group)).toBeGreaterThan(at('Search settings'));
    }
    expect(at('LLM')).toBeGreaterThan(at('AI'));
    expect(at('LLM')).toBeLessThan(at('Observability'));
    await shot(page, 'overview');
  });

  test('clicking LLM opens its settings page and marks it current', async ({ page }) => {
    const nav = adminNav(page);
    await nav.getByRole('link', { name: 'LLM', exact: true }).click();
    await expect(page).toHaveURL(/\/admin\/plugin-settings\/grafana-llm-app(\?|#|$)/);
    await expect(nav.getByRole('link', { name: 'LLM', exact: true })).toHaveAttribute('aria-current', 'page');
    await expect(nav.getByRole('link', { name: 'Search settings' })).not.toHaveAttribute('aria-current', 'page');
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

  test('command palette finds Agent Hub', async ({ page }) => {
    await page.keyboard.press('Control+k');
    const input = page.getByPlaceholder(/search or jump to/i);
    await expect(input).toBeVisible();
    await input.fill('Agent Hub');
    await expect(page.getByRole('option', { name: /Agent Hub/ }).first()).toBeVisible();
  });
});
