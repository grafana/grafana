import { test, expect } from '@grafana/plugin-e2e';

test.use({
  openFeature: { flags: { 'dataviz.statRefresh': true } },
  viewport: { width: 1440, height: 4000 },
});

test.describe('Panels test: Stat v2 value only', { tag: ['@panels', '@stat'] }, () => {
  test('fits every value and names each series by pointer and keyboard', async ({ gotoDashboardPage, page }) => {
    const dashboardPage = await gotoDashboardPage({ uid: 'EJ8_d9jZk' });
    const cards = dashboardPage.getPanelById('16').locator.locator('[data-layout]');
    const tooltip = page.getByRole('tooltip');

    await expect(cards, 'every series has a card').toHaveCount(45);
    await expect(cards.last(), 'the last card is in view without scrolling').toBeInViewport({ ratio: 0.9 });
    const cut = await cards.locator('span').evaluateAll((texts) => texts.filter((e) => e.scrollWidth > e.clientWidth));
    expect(cut, 'no value or unit is cut off').toHaveLength(0);

    await cards.first().hover();
    await expect(tooltip, 'the pointer names the first series').toHaveText('Backend-ops-01');
    await cards.first().click();
    await expect(tooltip, 'a click closes the name').toBeHidden();
    await page.keyboard.press('Tab');
    await expect(tooltip, 'the keyboard names the next series').toHaveText('Backend-ops-02');
  });
});
