import { type APIResponse, expect, test } from '@playwright/test';

import {
  AGENTHUB,
  POC,
  SettingsApi,
  isSettingsWrite,
  login,
  namespaceOf,
  openSettingsPage,
  settingsObjectPath,
  shot,
} from './helpers';

// The server half runs against a Grafana with `[plugins] settings_schema_validation = enforce` and the plugins'
// settings in unified storage: in `warn` mode the settings API stores the write and only answers a Warning header

interface StatusCause {
  field?: string;
  message?: string;
}

async function causesOf(res: APIResponse): Promise<{ text: string; fields: string[] }> {
  const text = await res.text();
  const status = JSON.parse(text);
  expect(status.kind).toBe('Status');
  expect(status.reason).toBe('Invalid');
  const causes: StatusCause[] = status.details?.causes ?? [];
  return { text, fields: causes.map((cause) => cause.field ?? '') };
}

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
    let written = false;
    page.on('request', (req) => {
      written ||= isSettingsWrite(req, AGENTHUB);
    });
    const input = page.locator('#settings-input-webhookSigningKey');
    await input.fill('abcde');
    await page.getByRole('button', { name: 'Save' }).click();

    const alerts = page.locator('form').getByRole('alert');
    await expect(alerts).toHaveCount(1);
    await expect(alerts).toContainText('Some settings need your attention');
    await expect(input).toBeFocused();
    await shot(page, 'validation-summary');

    expect(written).toBe(false);
    expect(await api.snapshot(AGENTHUB)).toEqual(hub);
  });

  test('the settings API rejects invalid writes in admission with 422 and field paths, and stores nothing', async ({
    page,
  }) => {
    const namespace = await namespaceOf(page);
    const patch = (pluginId: string, body: Record<string, unknown>) =>
      page.request.patch(settingsObjectPath(pluginId, namespace), {
        data: body,
        headers: { 'Content-Type': 'application/merge-patch+json' },
      });

    const invalid = await patch(POC, { spec: { jsonData: { ...poc.jsonData, maxRetries: 'many', timeout: 'soon' } } });
    expect(invalid.status()).toBe(422);
    expect((await causesOf(invalid)).fields).toContain('spec.jsonData.maxRetries');

    // A secret the schema does not declare is refused, and nothing of its value is echoed or stored
    const canary = 'REPLACE_ME_e2e_undeclared_canary_0003';
    const undeclared = await patch(POC, { secure: { notDeclared: { create: canary } } });
    expect(undeclared.status()).toBe(422);
    const { text, fields } = await causesOf(undeclared);
    expect(text).not.toContain(canary);
    expect(fields).toContain('secure.notDeclared');

    // A required field missing is rejected too: the server, unlike the form, never trusts the client
    const missing = await patch(POC, { spec: { jsonData: { url: null } } });
    expect(missing.status()).toBe(422);
    expect((await causesOf(missing)).fields).toContain('spec.jsonData.url');

    expect(await api.snapshot(POC)).toEqual(poc);
  });

  test('the legacy endpoint goes through the same validation and stores nothing', async () => {
    const res = await api.post(POC, {
      enabled: true,
      jsonData: { ...poc.jsonData, maxRetries: 'many' },
    });
    expect(res.status()).toBe(422);
    expect(await res.text()).toContain('maxRetries');
    expect(await api.snapshot(POC)).toEqual(poc);
  });
});
