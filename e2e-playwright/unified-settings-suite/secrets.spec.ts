import { expect, test } from '@playwright/test';

import {
  POC,
  SettingsApi,
  expectNoSecretIn,
  isSettingsRead,
  isSettingsWrite,
  login,
  namespaceOf,
  openSettingsPage,
  saveStatus,
  secretsIn,
  settingsObjectPath,
  shot,
} from './helpers';

const SECRET = 'REPLACE_ME_e2e_secret_canary_0001';

test.describe('unified settings: secrets', () => {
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

  test('a typed secret is write-only on the wire and in the page, and Reset removes it', async ({ page }) => {
    const readBodies: string[] = [];
    const writes: unknown[] = [];
    page.on('response', async (res) => {
      if (isSettingsRead(res.request())) {
        readBodies.push(await res.text().catch(() => ''));
      }
    });
    page.on('request', (req) => {
      if (isSettingsWrite(req, POC)) {
        writes.push(req.postDataJSON());
      }
    });

    await openSettingsPage(page, POC);
    await page.getByRole('radio', { name: 'API key' }).check();
    const input = page.locator('#settings-input-apiKey');
    await expect(input).toBeVisible();
    await input.fill(SECRET);
    const first = page.waitForResponse((r) => isSettingsWrite(r.request(), POC));
    await page.getByRole('button', { name: 'Save' }).click();
    expect((await first).ok()).toBeTruthy();
    await expect(saveStatus(page).filter({ hasText: /^Saved$/ })).toBeVisible();

    // The write carries the secret as a secure value, only that one, and nowhere else in the body
    expect(writes).toHaveLength(1);
    expect(secretsIn(writes[0])).toEqual({ apiKey: SECRET });
    expect(JSON.stringify(writes[0]).split(SECRET)).toHaveLength(2);

    // The page shows "Configured" and nothing of the value
    await expect(page.getByRole('button', { name: 'Reset' })).toBeVisible();
    await expectNoSecretIn(page, SECRET);
    await shot(page, 'secret-configured');
    await page.reload();
    await expect(page.getByRole('button', { name: 'Reset' })).toBeVisible();
    await expectNoSecretIn(page, SECRET);

    expect(readBodies.length).toBeGreaterThan(0);
    for (const body of readBodies) {
      expect(body).not.toContain(SECRET);
    }
    expect((await api.get(POC)).secureJsonFields).toMatchObject({ apiKey: true });
    const raw = await (await page.request.get(`/api/plugins/${POC}/settings`)).text();
    expect(raw).not.toContain(SECRET);
    const object = await page.request.get(settingsObjectPath(POC, await namespaceOf(page)));
    expect(await object.text()).not.toContain(SECRET);

    // Reset + Save removes it
    await page.getByRole('button', { name: 'Reset' }).click();
    const second = page.waitForResponse((r) => isSettingsWrite(r.request(), POC));
    await page.getByRole('button', { name: 'Save' }).click();
    expect((await second).ok()).toBeTruthy();
    await expect(saveStatus(page).filter({ hasText: /^Saved$/ })).toBeVisible();
    const after = await api.get(POC);
    expect(after.secureJsonFields?.apiKey ?? false).toBeFalsy();
    expect(Object.values(after.secureJsonFields ?? {}).some(Boolean)).toBe(false);
    await expectNoSecretIn(page, SECRET);
  });
});
