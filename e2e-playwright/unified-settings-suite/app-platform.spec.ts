import { expect, test } from '@playwright/test';
import * as fs from 'fs';

import { POC, SettingsApi, isSettingsWrite, login, openSettingsOverview, openSettingsPage, shot } from './helpers';

// conf/provisioning/plugins/hosted-grafana.yaml provisions pocsettings' enableTelemetry (x-grafana-managed: cloud,
// so locked) and region (cloud-optional, so editable). The settings API records them in the object's annotations
// and refuses a write that changes a locked key.

test.describe('unified settings: App Platform', () => {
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

  test('a provisioned field is locked in the form, and a forced change gets a 403 that lands on that field', async ({
    page,
  }) => {
    await openSettingsPage(page, POC);
    const field = page.locator('#settings-field-enableTelemetry');
    await field.scrollIntoViewIfNeeded();
    await expect(field).toContainText('Managed by Grafana Cloud');
    await expect(field).toContainText('This value cannot be changed here.');
    await expect(field.getByRole('switch').or(field.getByRole('checkbox'))).toBeDisabled();
    // A cloud-optional key is badged but stays editable
    await expect(page.locator('#settings-input-region')).toBeEnabled();
    await shot(page, 'provisioned-locked');

    // A client that ignores the lock: the save of an unlocked edit also flips the locked key
    const telemetry = snapshot.jsonData.enableTelemetry === true;
    await page.route(
      (url) => url.pathname.includes(`/apis/${POC}/`),
      async (route) => {
        const req = route.request();
        if (!isSettingsWrite(req, POC)) {
          return route.fallback();
        }
        const body = req.postDataJSON();
        if (Array.isArray(body)) {
          body.push({ op: 'add', path: '/spec/jsonData/enableTelemetry', value: !telemetry });
        } else {
          body.spec.jsonData.enableTelemetry = !telemetry;
        }
        return route.fallback({ postData: JSON.stringify(body) });
      }
    );
    const notes = page.locator('#settings-input-notes');
    await notes.fill(`${await notes.inputValue()} (e2e forced lock)`);
    const write = page.waitForResponse((res) => isSettingsWrite(res.request(), POC));
    await page.getByRole('button', { name: 'Save' }).click();
    const res = await write;
    expect(res.status()).toBe(403);
    const status = await res.json();
    const cause = status.details?.causes?.find(
      (candidate: { field?: string }) => candidate.field === 'spec.jsonData.enableTelemetry'
    );
    expect(cause, `causes: ${JSON.stringify(status.details?.causes)}`).toBeTruthy();

    // The cause is shown on the locked field and in the summary that points to it, not as a generic failure
    await expect(field).toContainText(cause.message);
    const summary = page.locator('form').getByRole('alert');
    await expect(summary).toContainText('Some settings need your attention');
    await expect(summary).toContainText(`Send usage telemetry: ${cause.message}`);
    await expect(page.getByRole('button', { name: 'Save' })).toBeEnabled();
    await shot(page, 'provisioned-forced-403');
    expect((await api.snapshot(POC)).jsonData).toEqual(snapshot.jsonData);
  });

  test('exporting and importing the same file previews no changes', async ({ page }, testInfo) => {
    await openSettingsOverview(page);
    const downloadPromise = page.waitForEvent('download');
    await page.getByRole('button', { name: 'Export settings' }).click();
    const file = testInfo.outputPath('bundle.json');
    await (await downloadPromise).saveAs(file);
    const bundle: { items: Array<{ apiVersion: string }> } = JSON.parse(fs.readFileSync(file, 'utf8'));
    expect(bundle.items.map((item) => item.apiVersion)).toContain(`${POC}/v0alpha1`);

    let written = false;
    page.on('request', (req) => {
      written ||= ['POST', 'PUT', 'PATCH'].includes(req.method()) && !new URL(req.url()).searchParams.has('dryRun');
    });
    await page.getByRole('button', { name: 'Import settings' }).click();
    await page.getByRole('menuitem', { name: 'From a file…' }).click();
    const drawer = page.getByRole('dialog', { name: 'Import from a file' });
    await drawer.locator('input[type="file"]').setInputFiles(file);

    await expect(drawer.getByText('Dry run: nothing has been saved')).toBeVisible();
    await expect(drawer).toContainText('0 changes would be applied.');
    await expect(drawer.getByText('Will change')).toHaveCount(0);
    await expect(drawer.getByText('Up to date').first()).toBeVisible();
    await expect(drawer.getByRole('button', { name: /^Apply \d+ changes?$/ })).toBeDisabled();
    await shot(page, 'import-round-trip');
    expect(written, 'the preview stored something').toBe(false);
  });
});
