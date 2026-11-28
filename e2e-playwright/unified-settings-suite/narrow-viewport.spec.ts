import { expect, test } from '@playwright/test';

import { login, openSettingsOverview, shot } from './helpers';

test.use({ viewport: { width: 390, height: 844 } });

test('at 390x844 the section nav is a Menu dropdown with the topic groups', async ({ page }) => {
  await login(page);
  await openSettingsOverview(page);
  await expect(page.getByRole('navigation', { name: 'Administration' })).toBeHidden();
  const menu = page.getByRole('button', { name: /^Menu\b/ });
  await expect(menu).toBeVisible();
  await menu.click();
  const list = page.getByRole('menu');
  await expect(list).toBeVisible();
  for (const group of ['AI', 'Observability']) {
    await expect(list.getByText(group, { exact: true })).toBeVisible();
  }
  await expect(list.getByRole('menuitem', { name: 'LLM' })).toBeVisible();
  await shot(page, 'narrow-menu');
});
