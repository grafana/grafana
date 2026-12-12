import { test, expect } from '@playwright/test';

import { selectors } from '@grafana/e2e-selectors';

test('absolute time range controls stay reachable in a short viewport', async ({ page }) => {
  await page.setViewportSize({ width: 1200, height: 260 });
  await page.goto('/iframe.html?id=date-time-pickers-timerangepicker--basic&viewMode=story');
  await page.getByTestId(selectors.components.TimePicker.openButton).click();

  await expect(page.getByRole('button', { name: 'Change time settings' })).toBeInViewport({ ratio: 1 });
  const documentation = page.getByRole('link', { name: 'Read the documentation' });
  await documentation.scrollIntoViewIfNeeded();
  await expect(documentation).toBeInViewport({ ratio: 1 });
});

for (const height of [360, 700]) {
  test(`compact picker stays anchored across tabs in an 800 by ${height} viewport`, async ({ page }) => {
    await page.setViewportSize({ width: 800, height });
    await page.goto('/iframe.html?id=date-time-pickers-timerangepicker--compact&viewMode=story');
    await page.getByTestId(selectors.components.TimePicker.openButton).click();
    const picker = page.locator('#TimePickerContent');
    await expect(picker).toBeInViewport({ ratio: 1 });
    await expect.poll(async () => (await picker.boundingBox())!.height).toBeLessThanOrEqual(500);
    const relative = (await picker.boundingBox())!;
    const trigger = (await page.getByTestId(selectors.components.TimePicker.openButton).boundingBox())!;
    expect(relative.x).toBeLessThan(trigger.x + trigger.width);
    expect(relative.x + relative.width).toBeGreaterThan(trigger.x);
    await page.getByRole('tab', { name: 'Absolute', exact: true }).click();
    await expect(page.getByRole('button', { name: 'Apply time range', exact: true })).toBeVisible();
    await expect.poll(async () => (await picker.boundingBox())!.x).toBe(relative.x);
    await expect.poll(async () => (await picker.boundingBox())!.y).toBe(relative.y);
    await expect(picker).toBeInViewport({ ratio: 1 });
  });
}

test('compact picker opens above a toolbar near the bottom', async ({ page }) => {
  await page.setViewportSize({ width: 800, height: 600 });
  await page.goto('/iframe.html?id=date-time-pickers-timerangepicker--compact&viewMode=story');
  const trigger = page.getByTestId(selectors.components.TimePicker.openButton);
  await trigger.evaluate((element) => {
    element.parentElement!.style.position = 'fixed';
    element.parentElement!.style.bottom = '100px';
  });
  await trigger.click();
  const picker = page.locator('#TimePickerContent');
  await expect(picker).toBeInViewport({ ratio: 1 });
  const button = (await trigger.boundingBox())!;
  await expect
    .poll(async () => {
      const box = (await picker.boundingBox())!;
      return box.y + box.height;
    })
    .toBeLessThanOrEqual(button.y);
});

test('small-screen modal keeps its viewport cap', async ({ page }) => {
  await page.setViewportSize({ width: 375, height: 700 });
  await page.goto('/iframe.html?id=date-time-pickers-timerangepicker--compact&viewMode=story');
  await page.getByTestId(selectors.components.TimePicker.openButton).click();
  const picker = page.locator('#TimePickerContent');
  await expect(picker).toBeInViewport({ ratio: 1 });
  await expect.poll(async () => (await picker.boundingBox())!.height).toBe(668);
});

test('compact picker stays within a very short frame on both tabs', async ({ page }) => {
  await page.setViewportSize({ width: 800, height: 200 });
  await page.goto('/iframe.html?id=date-time-pickers-timerangepicker--compact&viewMode=story');
  await page.getByTestId(selectors.components.TimePicker.openButton).click();
  const picker = page.locator('#TimePickerContent');
  await expect(picker).toBeInViewport({ ratio: 1 });
  await page.getByRole('tab', { name: 'Absolute', exact: true }).click();
  await expect(picker).toBeInViewport({ ratio: 1 });
  await page.getByRole('button', { name: 'Apply time range', exact: true }).scrollIntoViewIfNeeded();
  await expect(page.getByRole('button', { name: 'Apply time range', exact: true })).toBeInViewport({ ratio: 1 });
});
