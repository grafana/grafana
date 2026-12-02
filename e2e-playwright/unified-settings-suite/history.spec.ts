import { expect, test } from '@playwright/test';

import { POC, SettingsApi, isSettingsWrite, login, openSettingsPage, saveStatus } from './helpers';

test.describe('unified settings: history', () => {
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

  test('a revert to the first of two saves stores its url as a new version', async ({ page }) => {
    const first = `https://e2e-${Date.now()}-a.example.invalid`;
    const second = `https://e2e-${Date.now()}-b.example.invalid`;
    await openSettingsPage(page, POC);

    const save = async (url: string): Promise<number> => {
      await page.locator('#settings-input-url').fill(url);
      const saved = page.waitForResponse((r) => isSettingsWrite(r.request(), POC));
      await page.getByRole('button', { name: 'Save' }).click();
      const res = await saved;
      expect(res.ok()).toBeTruthy();
      await expect(saveStatus(page).filter({ hasText: /^Saved$/ })).toBeVisible();
      // The log numbers versions by their generation
      return (await res.json()).metadata.generation;
    };
    const version = await save(first);
    await save(second);

    await page.getByRole('button', { name: 'History' }).click();
    const drawer = page.getByRole('dialog', { name: 'Settings history' });
    await drawer.getByRole('button', { name: `Version ${version}`, exact: true }).click();
    await drawer.getByRole('button', { name: 'Revert to this version' }).click();
    const reverted = page.waitForResponse((r) => isSettingsWrite(r.request(), POC));
    const confirm = page.getByRole('dialog', { name: `Revert to version ${version}?` });
    await confirm.getByRole('button', { name: 'Revert', exact: true }).click();
    expect((await reverted).ok()).toBeTruthy();

    await expect(page.locator('#settings-input-url')).toHaveValue(first);
    const top = drawer.getByRole('row').nth(1);
    await expect(top).toContainText(`Reverted to version ${version}`);
    await expect(top).toContainText('Current');
  });
});
