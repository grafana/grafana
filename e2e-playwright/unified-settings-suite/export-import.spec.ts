import { expect, test } from '@playwright/test';
import * as fs from 'fs';

import { POC, SettingsApi, login, openSettingsOverview, shot } from './helpers';

interface ExportedSettings {
  apiVersion: string;
  kind: string;
  metadata: { name: string; annotations?: Record<string, string> };
  spec: { jsonData: Record<string, unknown> };
}

const CANARY = 'REPLACE_ME_e2e_export_canary_0002';

test.describe('unified settings: export and import', () => {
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

  test('export has no secret values; an edited file is imported through a dry run', async ({ page }, testInfo) => {
    // A configured secret and a known value so that the export has something to leak and something to change
    const seeded = await api.post(POC, {
      enabled: true,
      jsonData: { ...snapshot.jsonData, url: 'https://export.example.invalid', authMode: 'apiKey' },
      secureJsonData: { apiKey: CANARY },
    });
    expect(seeded.ok(), `seed: ${seeded.status()}`).toBeTruthy();

    await openSettingsOverview(page);
    const downloadPromise = page.waitForEvent('download');
    await page.getByRole('button', { name: 'Export settings' }).click();
    const download = await downloadPromise;
    const file = testInfo.outputPath('bundle.json');
    await download.saveAs(file);
    const text = fs.readFileSync(file, 'utf8');
    expect(text).not.toContain(CANARY);
    const bundle: { apiVersion: string; kind: string; items: ExportedSettings[] } = JSON.parse(text);
    expect(bundle).toMatchObject({ apiVersion: 'v1', kind: 'List' });
    const item = bundle.items.find((candidate) => candidate.apiVersion === `${POC}/v0alpha1`);
    expect(item).toMatchObject({ kind: 'Settings', metadata: { name: 'instance' } });
    expect(item?.spec.jsonData.url).toBe('https://export.example.invalid');
    expect(JSON.parse(item?.metadata.annotations?.['settings.grafana.app/required-secrets'] ?? '[]')).toContain(
      'apiKey'
    );

    // Edit one value and import the file
    const edited = `https://imported-${Date.now()}.example.invalid`;
    item!.spec.jsonData.url = edited;
    const editedFile = testInfo.outputPath('bundle-edited.json');
    fs.writeFileSync(editedFile, JSON.stringify(bundle, null, 2));

    await page.getByRole('button', { name: 'Import settings' }).click();
    await page.getByRole('menuitem', { name: 'From a file…' }).click();
    const drawer = page.getByRole('dialog', { name: 'Import from a file' });
    await expect(drawer).toBeVisible();
    await drawer.locator('input[type="file"]').setInputFiles(editedFile);

    await expect(drawer.getByText('Dry run: nothing has been saved')).toBeVisible();
    await expect(drawer).toContainText('https://export.example.invalid');
    await expect(drawer).toContainText(edited);
    expect((await api.get(POC)).jsonData).toMatchObject({ url: 'https://export.example.invalid' });
    await shot(page, 'import-dry-run');

    await drawer.getByRole('button', { name: /^Apply \d+ changes?$/ }).click();
    await expect(drawer.getByText(/Applied to 1 plugin/)).toBeVisible();
    expect((await api.get(POC)).jsonData).toMatchObject({ url: edited });
    await shot(page, 'import-applied');
  });
});
