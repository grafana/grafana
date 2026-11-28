import { type APIRequestContext, type Page, expect } from '@playwright/test';

// Plain @playwright/test helpers: no @grafana/plugin-e2e dependency, so the specs run in the repo config and in the
// standalone harness config (harness.config.ts) next to this file.

export const ADMIN = {
  user: process.env.GRAFANA_ADMIN_USER ?? 'admin',
  password: process.env.GRAFANA_ADMIN_PASSWORD ?? 'admin',
};

export const POC = 'grafana-pocsettings-app';
export const AGENTHUB = 'grafana-agenthub-app';
export const bundleKind = 'grafana.settings-bundle/v0alpha1';

/** Logs in through POST /login (cookies land in the page's context) and gets past the "Update your password" page. */
export async function login(page: Page) {
  const res = await page.request.post('/login', { data: { user: ADMIN.user, password: ADMIN.password } });
  expect(res.ok(), `login failed: ${res.status()}`).toBeTruthy();
  await page.goto('/');
  await skipPasswordChange(page);
  await expect(page.locator('nav').first()).toBeAttached();
}

export async function skipPasswordChange(page: Page) {
  const skip = page.getByRole('link', { name: 'Skip' }).or(page.getByRole('button', { name: 'Skip' }));
  const heading = page.getByText('Update your password');
  // Either the password page or the app shell shows up; skip only when it is the password page
  await expect(heading.or(page.locator('nav').first())).toBeAttached();
  if (await heading.isVisible()) {
    await skip.first().click();
    await expect(heading).toBeHidden();
  }
}

export interface PluginSettings {
  enabled?: boolean;
  pinned?: boolean | null;
  jsonData?: Record<string, unknown> | null;
  secureJsonFields?: Record<string, boolean>;
}

/** Reads and restores `/api/plugins/<id>/settings` through the page's authenticated request context. */
export class SettingsApi {
  constructor(private readonly request: APIRequestContext) {}

  async get(id: string): Promise<PluginSettings> {
    const res = await this.request.get(`/api/plugins/${id}/settings`);
    expect(res.ok(), `GET settings ${id}: ${res.status()}`).toBeTruthy();
    return res.json();
  }

  /** Raw POST, for tests that bypass the client. */
  post(id: string, body: Record<string, unknown>) {
    return this.request.post(`/api/plugins/${id}/settings`, { data: body });
  }

  /** Snapshot the parts of a plugin's settings that a POST can change. Secrets cannot be read back. */
  async snapshot(id: string) {
    const s = await this.get(id);
    return {
      id,
      enabled: s.enabled ?? true,
      pinned: s.pinned ?? false,
      jsonData: s.jsonData ?? {},
      secureJsonFields: s.secureJsonFields ?? {},
    };
  }

  /**
   * Put a snapshot back. jsonData is replaced; secrets that were not configured before are removed (empty string);
   * secrets that were configured stay as they are (their values cannot be read, and tests only touch unconfigured keys
   * or restore them with `restoreSecureValues`).
   */
  async restore(snap: Awaited<ReturnType<SettingsApi['snapshot']>>, restoreSecureValues: Record<string, string> = {}) {
    const wanted = (fields: Record<string, boolean>) =>
      Object.keys(fields)
        .filter((key) => fields[key])
        .sort();
    const expectedSecrets = wanted({
      ...snap.secureJsonFields,
      ...Object.fromEntries(Object.keys(restoreSecureValues).map((key) => [key, true])),
    });
    // The instance is shared with other people's tests: write, read back, and write again if somebody raced us
    await expect(async () => {
      const now = await this.get(snap.id);
      const secureJsonData: Record<string, string> = {};
      for (const key of Object.keys(now.secureJsonFields ?? {})) {
        if (now.secureJsonFields?.[key] && !snap.secureJsonFields[key]) {
          secureJsonData[key] = '';
        }
      }
      Object.assign(secureJsonData, restoreSecureValues);
      const res = await this.post(snap.id, {
        enabled: snap.enabled,
        pinned: snap.pinned,
        jsonData: snap.jsonData,
        secureJsonData,
      });
      expect(res.ok(), `restore ${snap.id}: ${res.status()}`).toBeTruthy();
      const restored = await this.snapshot(snap.id);
      expect(wanted(restored.secureJsonFields), `secrets of ${snap.id} after restore`).toEqual(expectedSecrets);
      expect(restored.jsonData, `jsonData of ${snap.id} after restore`).toEqual(snap.jsonData);
    }).toPass({ timeout: 15_000, intervals: [250, 500, 1000] });
  }
}

export async function openSettingsOverview(page: Page) {
  await page.goto('/admin/plugin-settings');
  await expect(
    page.getByRole('searchbox', { name: 'Search settings' }).or(page.getByRole('textbox', { name: 'Search settings' }))
  ).toBeVisible();
}

export function searchBox(page: Page) {
  return page
    .getByRole('textbox', { name: 'Search settings' })
    .or(page.getByRole('searchbox', { name: 'Search settings' }));
}

/** Waits until the schema form of a settings page is rendered. */
export async function openSettingsPage(page: Page, pluginId: string, hash = '') {
  await page.goto(`/admin/plugin-settings/${pluginId}${hash}`);
  await expect(page.locator('form[aria-label]')).toBeVisible();
}

export async function expectNoSecretIn(page: Page, secret: string) {
  await expect(page.locator('body')).not.toContainText(secret);
  const values = await page.$$eval('input, textarea', (els) =>
    els.map((el) => ('value' in el && typeof el.value === 'string' ? el.value : ''))
  );
  expect(values.filter((v) => v.includes(secret))).toEqual([]);
  expect(page.url()).not.toContain(secret);
}

export const SHOTS = process.env.SHOTS_DIR ?? '/tmp/h19-e2e/shots';

export async function shot(page: Page, name: string) {
  await page.screenshot({ path: `${SHOTS}/${name}.png`, fullPage: true });
}

/** The Administration section nav (the side panel next to the page). */
export function adminNav(page: Page) {
  return page.getByRole('navigation', { name: 'Administration' });
}

/** The inline "Saved" / "Unsaved changes" line next to the Save button of a schema form. */
export function saveStatus(page: Page) {
  return page.locator('form span[role="status"]');
}
