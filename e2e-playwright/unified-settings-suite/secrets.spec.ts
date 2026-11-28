import { expect, test } from '@playwright/test';

import { POC, SettingsApi, expectNoSecretIn, login, openSettingsPage, saveStatus, shot } from './helpers';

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
    const getBodies: string[] = [];
    const posts: Array<{ url: string; body: { secureJsonData: Record<string, string> } }> = [];
    page.on('response', async (res) => {
      const req = res.request();
      if (req.method() === 'GET' && /\/api\/plugins\/[^/]+\/settings/.test(req.url())) {
        getBodies.push(await res.text().catch(() => ''));
      }
    });
    page.on('request', (req) => {
      if (req.method() === 'POST' && req.url().includes(`/api/plugins/${POC}/settings`)) {
        posts.push({ url: req.url(), body: req.postDataJSON() });
      }
    });

    await openSettingsPage(page, POC);
    await page.getByRole('radio', { name: 'API key' }).check({ force: true });
    const input = page.locator('#settings-input-apiKey');
    await expect(input).toBeVisible();
    await input.fill(SECRET);
    const first = page.waitForResponse(
      (r) => r.request().method() === 'POST' && r.url().includes(`/api/plugins/${POC}/settings`)
    );
    await page.getByRole('button', { name: 'Save' }).click();
    expect((await first).ok()).toBeTruthy();
    await expect(saveStatus(page).filter({ hasText: /^Saved$/ })).toBeVisible();

    // The POST carries the secret in secureJsonData, and only that one
    expect(posts).toHaveLength(1);
    expect(Object.keys(posts[0].body.secureJsonData)).toEqual(['apiKey']);
    expect(posts[0].body.secureJsonData.apiKey).toBe(SECRET);
    expect(JSON.stringify({ ...posts[0].body, secureJsonData: undefined })).not.toContain(SECRET);

    // The page shows "Configured" and nothing of the value
    await expect(page.getByRole('button', { name: 'Reset' })).toBeVisible();
    await expectNoSecretIn(page, SECRET);
    await shot(page, 'secret-configured');
    await page.reload();
    await expect(page.getByRole('button', { name: 'Reset' })).toBeVisible();
    await expectNoSecretIn(page, SECRET);

    expect(getBodies.length).toBeGreaterThan(0);
    for (const body of getBodies) {
      expect(body).not.toContain(SECRET);
    }
    expect((await api.get(POC)).secureJsonFields).toMatchObject({ apiKey: true });
    const raw = await (await page.request.get(`/api/plugins/${POC}/settings`)).text();
    expect(raw).not.toContain(SECRET);

    // Reset + Save removes it
    await page.getByRole('button', { name: 'Reset' }).click();
    const second = page.waitForResponse(
      (r) => r.request().method() === 'POST' && r.url().includes(`/api/plugins/${POC}/settings`)
    );
    await page.getByRole('button', { name: 'Save' }).click();
    expect((await second).ok()).toBeTruthy();
    await expect(saveStatus(page).filter({ hasText: /^Saved$/ })).toBeVisible();
    const after = await api.get(POC);
    expect(after.secureJsonFields?.apiKey ?? false).toBeFalsy();
    expect(Object.values(after.secureJsonFields ?? {}).some(Boolean)).toBe(false);
    await expectNoSecretIn(page, SECRET);
  });
});
