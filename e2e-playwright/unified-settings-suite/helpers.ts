import { type APIRequestContext, type Page, type Request, expect } from '@playwright/test';

// Plain @playwright/test helpers: no @grafana/plugin-e2e dependency, so the specs run in the repo config and in the
// standalone harness config (harness.config.ts) next to this file.

export const ADMIN = {
  user: process.env.GRAFANA_ADMIN_USER ?? 'admin',
  password: process.env.GRAFANA_ADMIN_PASSWORD ?? 'admin',
};

export const POC = 'grafana-pocsettings-app';
export const AGENTHUB = 'grafana-agenthub-app';

/** The caller's App Platform namespace, as boot data carries it */
export function namespaceOf(page: Page): Promise<string> {
  return page.evaluate(() => {
    // @ts-expect-error boot data is a page global
    const namespace: unknown = window.grafanaBootData?.settings?.namespace;
    return typeof namespace === 'string' ? namespace : 'default';
  });
}

/** Path of a plugin's settings object on the per-plugin settings API */
export const settingsObjectPath = (pluginId: string, namespace: string) =>
  `/apis/${pluginId}/v0alpha1/namespaces/${namespace}/app/instance`;

/**
 * Whether a request stores a plugin's settings: a write to its settings object (JSON patch of `app/instance`, or a
 * create of `app`), or to the legacy endpoint when the settings API is off. Dry runs store nothing.
 */
export function isSettingsWrite(req: Request, pluginId: string): boolean {
  const url = new URL(req.url());
  if (!['POST', 'PUT', 'PATCH'].includes(req.method()) || url.searchParams.has('dryRun')) {
    return false;
  }
  return (
    url.pathname.endsWith(`/api/plugins/${pluginId}/settings`) ||
    new RegExp(`/apis/${pluginId}/v0alpha1/namespaces/[^/]+/app(/instance)?$`).test(url.pathname)
  );
}

/** Whether a request reads a plugin's settings, from the settings API or the legacy endpoint */
export function isSettingsRead(req: Request): boolean {
  const { pathname } = new URL(req.url());
  return (
    req.method() === 'GET' &&
    (/\/api\/plugins\/[^/]+\/settings$/.test(pathname) ||
      /\/apis\/[^/]+\/v0alpha1\/namespaces\/[^/]+\/app/.test(pathname))
  );
}

/**
 * The secret values a settings write carries, by key: `secureJsonData` of a legacy body, or the inline secure values
 * (`{create: value}`) of a JSON patch or object body. A removal shows as `null`.
 */
export function secretsIn(body: unknown): Record<string, string | null> {
  const found: Record<string, string | null> = {};
  const fromValue = (key: string, value: unknown) => {
    if (value && typeof value === 'object' && 'create' in value && typeof value.create === 'string') {
      found[key] = value.create;
    } else if (value && typeof value === 'object' && 'remove' in value) {
      found[key] = null;
    }
  };
  if (Array.isArray(body)) {
    for (const op of body) {
      const [, root, key, leaf] = String(op?.path ?? '').split('/');
      if (root !== 'secure') {
        continue;
      }
      if (!key) {
        // The object had no secure values yet: the patch adds the whole map
        for (const [name, value] of Object.entries(op.value ?? {})) {
          fromValue(name, value);
        }
      } else if (leaf === 'create' && typeof op.value === 'string') {
        found[key] = op.value;
      } else if (leaf === 'remove' || (leaf === undefined && op.op === 'remove')) {
        found[key] = null;
      } else if (leaf === undefined) {
        fromValue(key, op.value);
      }
    }
    return found;
  }
  if (body && typeof body === 'object') {
    if ('secureJsonData' in body && body.secureJsonData && typeof body.secureJsonData === 'object') {
      for (const [key, value] of Object.entries(body.secureJsonData)) {
        found[key] = value === '' ? null : String(value);
      }
    }
    if ('secure' in body && body.secure && typeof body.secure === 'object') {
      for (const [key, value] of Object.entries(body.secure)) {
        fromValue(key, value);
      }
    }
  }
  return found;
}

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

/** The overview's own search box (the side panel has one too, with the same name) */
export function searchBox(page: Page) {
  return page.getByRole('main').getByPlaceholder(/^Search settings, such as/);
}

/** The search box at the top of the Administration side panel */
export function sidePanelSearch(page: Page) {
  return adminNav(page).getByRole('textbox', { name: 'Search settings' });
}

export async function openSettingsOverview(page: Page) {
  await page.goto('/admin/plugin-settings');
  await expect(searchBox(page)).toBeVisible();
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
