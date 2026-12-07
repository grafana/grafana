import { expect, request, test } from '@playwright/test';

import { ADMIN, POC, SettingsApi, login, openSettingsOverview, skipPasswordChange } from './helpers';

// The stack to copy from, with the same admin. It must be on another host than GRAFANA_URL (127.0.0.1 next to
// localhost): cookies do not tell ports apart, so two stacks on one host log each other out.
const OLD_URL = process.env.GRAFANA_OLD_URL;
const CANARY = 'REPLACE_ME_e2e_copy_canary_0003';
const TYPED = 'REPLACE_ME_e2e_copy_typed_0004';

test.describe('unified settings: copy from another stack', () => {
  test.skip(!OLD_URL, 'needs GRAFANA_OLD_URL, a second stack to copy from');

  let api: SettingsApi;
  let oldApi: SettingsApi;
  let snapshot: Awaited<ReturnType<SettingsApi['snapshot']>>;
  let oldSnapshot: Awaited<ReturnType<SettingsApi['snapshot']>>;

  test.beforeEach(async ({ page }) => {
    await login(page);
    api = new SettingsApi(page.request);
    snapshot = await api.snapshot(POC);
    const oldRequest = await request.newContext({ baseURL: OLD_URL });
    const res = await oldRequest.post('/login', { data: { user: ADMIN.user, password: ADMIN.password } });
    expect(res.ok(), `login to the old stack failed: ${res.status()}`).toBeTruthy();
    oldApi = new SettingsApi(oldRequest);
    oldSnapshot = await oldApi.snapshot(POC);
  });

  test.afterEach(async () => {
    await api.restore(snapshot);
    await oldApi.restore(oldSnapshot);
  });

  test('copies the ticked values and a typed secret through the pop-up; no secret leaves the old stack', async ({
    page,
  }) => {
    const source = 'https://copy-source.example.invalid';
    const seeded = await oldApi.post(POC, {
      enabled: true,
      jsonData: { ...oldSnapshot.jsonData, url: source, authMode: 'apiKey', notes: 'Notes of the old stack' },
      secureJsonData: { apiKey: CANARY },
    });
    expect(seeded.ok(), `seed: ${seeded.status()}`).toBeTruthy();

    await openSettingsOverview(page);
    // Keep what crosses between the windows, to check that it carries no secret value
    await page.evaluate(() =>
      window.addEventListener('message', (event) => {
        (window as unknown as { crossed: string }).crossed = JSON.stringify(event.data);
      })
    );
    await page.getByRole('button', { name: 'Import settings' }).click();
    await page.getByRole('menuitem', { name: 'From another stack…' }).click();
    const drawer = page.getByRole('dialog', { name: 'Import from another stack' });
    await drawer.getByLabel(/Address of the other stack/).fill(OLD_URL!);
    const popupOpened = page.waitForEvent('popup');
    await drawer.getByRole('button', { name: 'Connect' }).click();
    const popup = await popupOpened;
    await expect(drawer.getByText(`Waiting for ${new URL(OLD_URL!).host}`)).toBeVisible();

    // Signed out there: Grafana's login brings the admin back to the send page with `to` intact
    await popup.getByTestId('data-testid Username input field').fill(ADMIN.user);
    await popup.getByTestId('data-testid Password input field').fill(ADMIN.password);
    await popup.getByTestId('data-testid Login button').click();
    await skipPasswordChange(popup);
    const send = popup.getByRole('button', { name: `Send settings to ${new URL(page.url()).origin}` });
    await expect(send).toBeVisible();
    await expect(popup.getByRole('main')).toContainText('Settings reference');
    const closed = popup.waitForEvent('close');
    await send.click();
    await closed;

    await expect(drawer.getByText('Dry run: nothing has been saved')).toBeVisible();
    await expect(drawer).toContainText(source);
    const crossed = await page.evaluate(() => (window as unknown as { crossed?: string }).crossed);
    expect(crossed).toContain(source);
    expect(crossed).not.toContain(CANARY);
    await drawer.getByRole('checkbox', { name: 'Import Notes (Settings reference)' }).uncheck({ force: true });
    await drawer.getByLabel(/API key/).fill(TYPED);
    await drawer.getByRole('button', { name: /^Apply \d+ changes?$/ }).click();
    await expect(drawer.getByText(/^Applied to 1 plugin$/)).toBeVisible();

    const copied = await api.get(POC);
    expect(copied.jsonData).toMatchObject({ url: source, authMode: 'apiKey' });
    expect(copied.jsonData?.notes).toEqual(snapshot.jsonData.notes);
    expect(copied.secureJsonFields?.apiKey).toBe(true);

    await drawer.getByRole('link', { name: 'Open settings' }).click();
    await expect(page.locator('#settings-input-url')).toHaveValue(source);
    await page.getByRole('button', { name: 'History' }).click();
    const history = page.getByRole('dialog', { name: 'Settings history' });
    await expect(history.getByRole('row').nth(1)).toContainText(`Imported from ${new URL(OLD_URL!).host}`);
  });
});
