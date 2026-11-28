import { expect, test } from '@playwright/test';

import { adminNav, login, namespaceOf, openSettingsOverview, searchBox, shot } from './helpers';

// The legacy endpoints were /api/plugins/settings-schemas and /api/plugins/<id>/settings-schema
const isSchemaRequest = (url: string) => url.includes('/settingsschemas') || url.includes('/settings-schema');

test.describe('unified settings: App Platform sources', () => {
  test('boot and the overview list destinations from plugin.json; schemas load on the first search only', async ({
    page,
  }) => {
    const schemaRequests: string[] = [];
    page.on('request', (req) => {
      if (isSchemaRequest(req.url())) {
        schemaRequests.push(req.url());
      }
    });

    await login(page);
    await openSettingsOverview(page);
    await expect(adminNav(page).getByRole('link', { name: 'LLM', exact: true })).toBeVisible();
    expect(schemaRequests, 'schema requests before any search').toEqual([]);

    const list = page.waitForRequest((req) => new URL(req.url()).pathname.endsWith('/settingsschemas'));
    await searchBox(page).fill('t');
    await list;
    expect(schemaRequests.every((url) => url.includes('/apis/plugins.grafana.app/v0alpha1/'))).toBe(true);
  });

  test("Grafana's org preferences are Default preferences, rendered from the preferences kind with core's pickers", async ({
    page,
  }) => {
    await login(page);
    const namespace = await namespaceOf(page);
    const object = page.waitForResponse(
      (res) =>
        res.request().method() === 'GET' &&
        res.url().includes(`/apis/preferences.grafana.app/v1/namespaces/${namespace}/preferences/namespace`)
    );
    const openapi = page.waitForResponse((res) => res.url().includes('/openapi/v3/apis/preferences.grafana.app/v1'));

    await openSettingsOverview(page);
    await adminNav(page).getByRole('link', { name: 'Default preferences', exact: true }).click();
    await expect(page).toHaveURL(/\/admin\/plugin-settings\/grafana\/org-preferences(\?|#|$)/);
    expect((await object).ok()).toBeTruthy();
    expect((await openapi).ok()).toBeTruthy();
    await expect(page.getByRole('heading', { level: 1, name: 'Default preferences' })).toBeVisible();

    const form = page.locator('form');
    const theme = form.getByRole('group', { name: 'Interface theme' });
    for (const choice of ['System preference', 'Dark', 'Light']) {
      await expect(theme.getByRole('radio', { name: choice })).toBeVisible();
    }
    await expect(theme.getByRole('radio', { checked: true })).toHaveCount(1);
    await expect(form.getByRole('combobox', { name: 'Home Dashboard' })).toBeVisible();
    await expect(form.getByRole('combobox', { name: 'Time zone picker' })).toBeVisible();
    await expect(form.getByRole('combobox', { name: 'Week start' })).toBeVisible();
    // Nothing changed yet, so nothing to save; a change can be discarded without saving
    const save = form.getByRole('button', { name: 'Save' });
    await expect(save).toBeDisabled();
    const unchecked = theme.getByRole('radio', { checked: false }).first();
    const choice = await unchecked.getAttribute('title');
    await unchecked.check();
    await expect(save).toBeEnabled();
    await form.getByRole('button', { name: 'Discard changes' }).click();
    await expect(theme.getByRole('radio', { name: choice ?? '' })).not.toBeChecked();
    await expect(save).toBeDisabled();
    await expect(page.getByRole('link', { name: 'Plugin details' })).toHaveCount(0);
    await shot(page, 'org-preferences-resource');
  });
});
