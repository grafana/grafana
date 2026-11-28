import { expect, test } from '@playwright/test';

import { POC, SettingsApi, login, openSettingsPage, saveStatus, shot } from './helpers';

test.describe('unified settings: form save', () => {
  let api: SettingsApi;
  let snapshot: Awaited<ReturnType<SettingsApi['snapshot']>>;

  test.beforeEach(async ({ page }) => {
    await login(page);
    api = new SettingsApi(page.request);
    snapshot = await api.snapshot(POC);
  });

  test.afterEach(async () => {
    await api.restore(snapshot);
  });

  test('url and timeout are saved once and survive a reload', async ({ page }) => {
    const url = `https://e2e-${Date.now()}.example.invalid`;
    const timeout = snapshot.jsonData.timeout === '45s' ? '50s' : '45s';
    await openSettingsPage(page, POC);

    const posts: string[] = [];
    page.on('request', (req) => {
      if (req.method() === 'POST' && req.url().includes(`/api/plugins/${POC}/settings`)) {
        posts.push(req.url());
      }
    });

    await page.locator('#settings-input-url').fill(url);
    await page.locator('#settings-input-timeout').fill(timeout);
    await expect(saveStatus(page).filter({ hasText: 'Unsaved changes' })).toBeVisible();
    const saved = page.waitForResponse(
      (r) => r.request().method() === 'POST' && r.url().includes(`/api/plugins/${POC}/settings`)
    );
    await page.getByRole('button', { name: 'Save' }).click();
    expect((await saved).ok()).toBeTruthy();

    await expect(saveStatus(page).filter({ hasText: /^Saved$/ })).toBeVisible();
    // One confirmation: the inline status line. Alerts inside the form are the post-save check and the reload hint;
    // anything outside the form is a toast, and there must not be two of them
    await expect(page.locator('form').getByText('The saved settings work.')).toHaveCount(1);
    await expect(page.getByText('Saved', { exact: true })).toHaveCount(1);
    const toasts = page.locator('[data-testid^="data-testid Alert"]:not(form *)');
    expect(await toasts.count()).toBeLessThanOrEqual(1);
    expect(posts).toHaveLength(1);
    await shot(page, 'form-saved');

    const stored = await api.get(POC);
    expect(stored.jsonData).toMatchObject({ url, timeout });

    await page.reload();
    await expect(page.locator('#settings-input-url')).toHaveValue(url);
    await expect(page.locator('#settings-input-timeout')).toHaveValue(timeout);
  });
});
