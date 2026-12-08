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

// The top-left corner is over the drawer's mask and the modal's backdrop rather
// than the dialog. Wheel up from there, since the opener sits near the bottom of
// the page, and give the page two frames to scroll.
async function wheelUpFromCorner(page: Page) {
  await page.mouse.move(5, 5);
  await page.mouse.wheel(0, -500);
  await page.evaluate(() => new Promise((resolve) => requestAnimationFrame(() => requestAnimationFrame(resolve))));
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

      // The page behind the overlay doesn't scroll.
      await wheelUpFromCorner(page);
      expect(await pageOffset(page)).toBe(offset);

      // A Select's menu locks scrolling its own way: it writes the body's inline
      // overflow while the menu is open and writes back the earlier value (none
      // here) when it closes. The overlay's lock has to hold through both.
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

      // Once the overlay closes, the same wheel scrolls the page, so the check
      // above saw a lock rather than a wheel that never reached the page.
      await wheelUpFromCorner(page);
      await expect.poll(() => pageOffset(page)).toBeLessThan(offset);
    });
  }
});
