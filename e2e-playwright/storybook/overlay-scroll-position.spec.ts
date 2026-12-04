import { test, expect, type Locator, type Page } from '@playwright/test';

const pageOffset = (page: Page) => page.evaluate(() => window.scrollY);

// The stories are short, so pad the page above the opener to give it room to
// scroll, then bring the opener into view: the page is now scrolled, and
// clicking the opener won't scroll it again.
async function scrollToOpener(page: Page, opener: Locator) {
  await page.evaluate(() => {
    const spacer = document.createElement('div');
    spacer.style.height = '3000px';
    document.body.prepend(spacer);
  });
  await opener.scrollIntoViewIfNeeded();

  const offset = await pageOffset(page);
  expect(offset).toBeGreaterThan(0);

  return offset;
}

test.describe('Overlay scroll lock', () => {
  for (const { overlay, story, open, close } of [
    { overlay: 'drawer', story: 'overlays-drawer--global', open: 'Open drawer', close: 'Close' },
    { overlay: 'modal', story: 'overlays-modal--basic&args=isOpen:!false', open: 'Open modal', close: 'Cancel' },
  ]) {
    test(`keeps the page where it was while a ${overlay} is open`, async ({ page }) => {
      await page.goto(`/iframe.html?id=${story}&viewMode=story`);
      const opener = page.getByRole('button', { name: open });
      const offset = await scrollToOpener(page, opener);

      await opener.click();
      await expect(page.getByRole('dialog')).toBeVisible();
      expect(await pageOffset(page)).toBe(offset);

      // A Select's menu locks scrolling its own way, by writing the body's inline
      // overflow and clearing it when the menu closes; the overlay's lock has to
      // hold through both.
      await page.evaluate(() => {
        document.body.style.overflow = 'hidden';
      });
      expect(await pageOffset(page)).toBe(offset);
      await page.evaluate(() => {
        document.body.style.overflow = '';
      });
      expect(await pageOffset(page)).toBe(offset);

      await page.getByRole('dialog').getByRole('button', { name: close }).click();
      await expect(page.getByRole('dialog')).toBeHidden();
      expect(await pageOffset(page)).toBe(offset);
    });
  }
});
