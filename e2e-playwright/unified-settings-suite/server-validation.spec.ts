import { expect, test } from '@playwright/test';

import { AGENTHUB, POC, SettingsApi, login, openSettingsPage, shot } from './helpers';

test.describe('unified settings: validation', () => {
  let api: SettingsApi;
  let hub: Awaited<ReturnType<SettingsApi['snapshot']>>;
  let poc: Awaited<ReturnType<SettingsApi['snapshot']>>;

  test.beforeEach(async ({ page }) => {
    await login(page);
    api = new SettingsApi(page.request);
    hub = await api.snapshot(AGENTHUB);
    poc = await api.snapshot(POC);
  });

  test.afterEach(async () => {
    await api.restore(hub);
    await api.restore(poc);
  });

  test('a too short webhook signing key shows one error summary, focuses the field and saves nothing', async ({
    page,
  }) => {
    await openSettingsPage(page, AGENTHUB);
    let posted = false;
    page.on('request', (req) => {
      posted ||= req.method() === 'POST' && req.url().includes(`/api/plugins/${AGENTHUB}/settings`);
    });
    const input = page.locator('#settings-input-webhookSigningKey');
    await input.fill('abcde');
    await page.getByRole('button', { name: 'Save' }).click();

    const alerts = page.locator('form').getByRole('alert');
    await expect(alerts).toHaveCount(1);
    await expect(alerts).toContainText('Some settings need your attention');
    await expect(input).toBeFocused();
    await shot(page, 'validation-summary');

    expect(posted).toBe(false);
    expect(await api.snapshot(AGENTHUB)).toEqual(hub);
  });

  test('the API rejects invalid bodies with 422 and field paths, and stores nothing', async ({ page }) => {
    const res = await api.post(POC, {
      enabled: true,
      jsonData: { ...poc.jsonData, maxRetries: 'many', timeout: 'soon' },
    });
    expect(res.status()).toBe(422);
    const body = await res.json();
    expect(Array.isArray(body.errors)).toBe(true);
    expect(body.errors.length).toBeGreaterThan(0);
    for (const error of body.errors) {
      expect(typeof error.path).toBe('string');
      expect(error.path).not.toBe('');
    }
    expect(body.errors.map((e: { path: string }) => e.path).join(' ')).toContain('maxRetries');

    // A secret that is too short is rejected by the server as well, and nothing of it is echoed or stored
    const secret = await api.post(AGENTHUB, {
      enabled: true,
      jsonData: {},
      secureJsonData: { webhookSigningKey: 'abcde' },
    });
    expect(secret.status()).toBe(422);
    const secretText = await secret.text();
    expect(secretText).not.toContain('abcde');
    expect((JSON.parse(secretText).errors as Array<{ path: string }>).map((e) => e.path)).toContain(
      'secureJsonData.webhookSigningKey'
    );
    expect((await api.get(AGENTHUB)).secureJsonFields?.webhookSigningKey ?? false).toBeFalsy();

    // A required field missing is rejected too (the server, unlike the form, never trusts the client)
    const missing = await api.post(POC, { enabled: true, jsonData: { region: 'eu-west-1' } });
    expect(missing.status()).toBe(422);
    expect(((await missing.json()).errors as Array<{ path: string }>).some((e) => e.path.includes('url'))).toBe(true);

    expect(await api.snapshot(POC)).toEqual(poc);
    expect(await api.snapshot(AGENTHUB)).toEqual(hub);
  });
});
